package lc

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	maxFleetNodes           = 16
	defaultFleetCooldown    = 30
	fleetStrategyPriority   = "priority"
	fleetStrategyRoundRobin = "round-robin"
)

// FleetConfig describes a local SOCKS5 front end backed by independent lc
// clients. ConfigFile entries are resolved relative to the fleet file by
// LoadFleetConfig. A child client's own listen address is not used.
type FleetConfig struct {
	Listen               string            `json:"listen"`
	SocksUsername        string            `json:"lc_socks_username,omitempty"`
	SocksPassword        string            `json:"lc_socks_password,omitempty"`
	Strategy             string            `json:"strategy,omitempty"`
	CooldownSeconds      int               `json:"cooldown_seconds,omitempty"`
	RecoveryProbeSeconds int               `json:"recovery_probe_seconds,omitempty"`
	Nodes                []FleetNodeConfig `json:"nodes"`
}

// FleetNodeConfig names one child client configuration.
type FleetNodeConfig struct {
	Name       string `json:"name"`
	ConfigFile string `json:"config_file"`
	Disabled   bool   `json:"disabled,omitempty"`
}

// FleetNodeStatus is a point-in-time view used for diagnostics. Cooling means
// the last session acquisition failed and this node is temporarily skipped;
// it is not a target-reachability or packet-loss measurement.
type FleetNodeStatus struct {
	Name          string
	Disabled      bool
	Cooling       bool
	CooldownUntil time.Time
	Failures      uint64
	LastError     string
}

type fleetBackend struct {
	name                string
	probe               func() error
	handle              func(context.Context, net.Conn)
	handleAuthenticated func(context.Context, net.Conn)
	close               func() error
}

type fleetNode struct {
	backend  fleetBackend
	disabled bool

	// probeMu prevents a recovering node from receiving a burst of duplicate
	// handshakes. The waiter rechecks the cooldown after the first probe ends.
	probeMu   sync.Mutex
	mu        sync.Mutex
	coolUntil time.Time
	failures  uint64
	lastError string
}

// Fleet multiplexes its local listener across independent client sessions. A
// TCP connection (or UDP association's control connection) is assigned once;
// established proxy connections are never migrated to another node.
type Fleet struct {
	cfg           FleetConfig
	nodes         []*fleetNode
	cooldown      time.Duration
	recoveryEvery time.Duration
	now           func() time.Time
	closedCh      chan struct{}
	socksAuth     *socks5Auth

	mu     sync.Mutex
	closed bool
	next   uint64
}

// LoadFleetConfig reads strict JSON and resolves child configuration paths
// relative to the fleet file. It does not load keys or perform network I/O.
func LoadFleetConfig(path string) (FleetConfig, error) {
	var cfg FleetConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err = decodeStrict(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("decode fleet config: %w", err)
	}
	base := filepath.Dir(path)
	for i := range cfg.Nodes {
		cfg.Nodes[i].ConfigFile = resolvePath(base, cfg.Nodes[i].ConfigFile)
	}
	return normalizeFleetConfig(cfg)
}

func normalizeFleetConfig(cfg FleetConfig) (FleetConfig, error) {
	if strings.TrimSpace(cfg.Listen) == "" {
		return cfg, errors.New("lc fleet: listen is required")
	}
	if _, err := newSOCKS5Auth(cfg.SocksUsername, cfg.SocksPassword); err != nil {
		return cfg, fmt.Errorf("lc fleet: %w", err)
	}
	if cfg.Strategy == "" {
		cfg.Strategy = fleetStrategyPriority
	}
	if cfg.Strategy != fleetStrategyPriority && cfg.Strategy != fleetStrategyRoundRobin {
		return cfg, errors.New("lc fleet: strategy must be priority or round-robin")
	}
	if cfg.CooldownSeconds == 0 {
		cfg.CooldownSeconds = defaultFleetCooldown
	}
	if cfg.CooldownSeconds < 1 || cfg.CooldownSeconds > 3600 {
		return cfg, errors.New("lc fleet: cooldown_seconds must be between 1 and 3600")
	}
	if cfg.RecoveryProbeSeconds < 0 || cfg.RecoveryProbeSeconds > 3600 {
		return cfg, errors.New("lc fleet: recovery_probe_seconds must be 0 (disabled) or between 1 and 3600")
	}
	if len(cfg.Nodes) == 0 || len(cfg.Nodes) > maxFleetNodes {
		return cfg, fmt.Errorf("lc fleet: nodes must contain between 1 and %d entries", maxFleetNodes)
	}
	names := make(map[string]struct{}, len(cfg.Nodes))
	enabled := 0
	for i := range cfg.Nodes {
		node := &cfg.Nodes[i]
		if node.Name == "" || strings.TrimSpace(node.Name) != node.Name || utf8.RuneCountInString(node.Name) > 64 {
			return cfg, fmt.Errorf("lc fleet: node %d name must be 1..64 characters without surrounding whitespace", i+1)
		}
		if _, exists := names[node.Name]; exists {
			return cfg, fmt.Errorf("lc fleet: duplicate node name %q", node.Name)
		}
		names[node.Name] = struct{}{}
		if strings.TrimSpace(node.ConfigFile) == "" {
			return cfg, fmt.Errorf("lc fleet: node %q requires config_file", node.Name)
		}
		if !node.Disabled {
			enabled++
		}
	}
	if enabled == 0 {
		return cfg, errors.New("lc fleet: at least one node must be enabled")
	}
	return cfg, nil
}

// NewFleet loads and validates each enabled child client. Disabled nodes are
// retained in Status but load no key material and receive no traffic.
func NewFleet(cfg FleetConfig) (*Fleet, error) {
	normalized, err := normalizeFleetConfig(cfg)
	if err != nil {
		return nil, err
	}
	// The fleet's local SOCKS5 endpoint is shared by every child. Its own
	// credential pair, when configured, therefore applies once at that
	// endpoint before selection. Child credentials are ignored, just like
	// their listen addresses. Keep only the private immutable auth copy.
	socksAuth, err := newSOCKS5Auth(normalized.SocksUsername, normalized.SocksPassword)
	if err != nil {
		return nil, fmt.Errorf("lc fleet: %w", err)
	}
	normalized.SocksUsername = ""
	normalized.SocksPassword = ""
	clients := make([]*Client, len(normalized.Nodes))
	backends := make([]fleetBackend, len(normalized.Nodes))
	closeClients := func() {
		for _, client := range clients {
			if client != nil {
				_ = client.Close()
			}
		}
	}
	for i, node := range normalized.Nodes {
		if node.Disabled {
			backends[i] = fleetBackend{name: node.Name}
			continue
		}
		childCfg, err := LoadClientConfig(node.ConfigFile)
		if err != nil {
			closeClients()
			return nil, fmt.Errorf("lc fleet: load node %q: %w", node.Name, err)
		}
		childCfg.SocksUsername = ""
		childCfg.SocksPassword = ""
		client, err := NewClient(childCfg)
		if err != nil {
			closeClients()
			return nil, fmt.Errorf("lc fleet: initialize node %q: %w", node.Name, err)
		}
		clients[i] = client
		c := client
		backends[i] = fleetBackend{
			name: node.Name,
			probe: func() error {
				_, err := c.acquire()
				return err
			},
			handle:              c.handleSOCKS5,
			handleAuthenticated: c.handleSOCKS5Request,
			close:               c.Close,
		}
	}
	fleet, err := newFleetWithBackends(normalized, backends)
	if err != nil {
		closeClients()
		return nil, err
	}
	fleet.socksAuth = socksAuth
	return fleet, nil
}

// newFleetWithBackends is the dependency-injected core used by tests.
// Disabled entries may have only a name; enabled entries need probe and handle.
func newFleetWithBackends(cfg FleetConfig, backends []fleetBackend) (*Fleet, error) {
	if cfg.SocksUsername != "" || cfg.SocksPassword != "" {
		return nil, errors.New("lc fleet: injected backends do not support local SOCKS5 credentials")
	}
	normalized, err := normalizeFleetConfig(cfg)
	if err != nil {
		return nil, err
	}
	if len(backends) != len(normalized.Nodes) {
		return nil, errors.New("lc fleet: backend count does not match nodes")
	}
	nodes := make([]*fleetNode, len(normalized.Nodes))
	for i, spec := range normalized.Nodes {
		backend := backends[i]
		if backend.name != spec.Name {
			return nil, fmt.Errorf("lc fleet: backend name %q does not match node %q", backend.name, spec.Name)
		}
		if !spec.Disabled && (backend.probe == nil || backend.handle == nil) {
			return nil, fmt.Errorf("lc fleet: node %q is missing probe or handler", spec.Name)
		}
		nodes[i] = &fleetNode{backend: backend, disabled: spec.Disabled}
	}
	return &Fleet{
		cfg:           normalized,
		nodes:         nodes,
		cooldown:      time.Duration(normalized.CooldownSeconds) * time.Second,
		recoveryEvery: time.Duration(normalized.RecoveryProbeSeconds) * time.Second,
		now:           time.Now,
		closedCh:      make(chan struct{}),
	}, nil
}

// ListenAndServe binds the fleet's own SOCKS5 listener and calls Serve.
func (f *Fleet) ListenAndServe(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return f.Serve(ctx, ln)
}

// Serve accepts local SOCKS5 connections until ctx is cancelled or the
// listener fails. Cancelling ctx closes ln, but does not call Close: the
// caller should Close the fleet to release child sessions and idle sockets.
func (f *Fleet) Serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	serveCtx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	if f.recoveryEvery > 0 {
		go f.serveRecovery(serveCtx)
	}
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-stopped:
		}
	}()
	defer close(stopped)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go f.handle(ctx, conn)
	}
}

func (f *Fleet) handle(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	if f.socksAuth != nil {
		// Authenticate at the shared entry before round-robin advancement or
		// any child session acquisition. A rejected client cannot make an
		// enabled relay perform an unauthenticated probe on its behalf.
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		if !negotiateSOCKS5(conn, f.socksAuth) {
			return
		}
	}
	backend, ok := f.selectBackend()
	if !ok {
		writeSOCKSFailure(conn, 0x01)
		return
	}
	if f.socksAuth != nil {
		if backend.handleAuthenticated == nil {
			writeSOCKSFailure(conn, 0x01)
			return
		}
		// The shared greeting is complete; allow the selected child to read
		// its already-authenticated request and clear the handshake deadline.
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
		backend.handleAuthenticated(ctx, conn)
		return
	}
	// The selected client owns the SOCKS5 exchange and stream lifetime. Fleet
	// keeps a deferred Close as a final backstop for unusual backend errors.
	backend.handle(ctx, conn)
}

// selectBackend chooses starting positions without holding the fleet lock
// during network I/O. Priority always starts at the first enabled node;
// round-robin advances the starting position once per local connection.
func (f *Fleet) selectBackend() (fleetBackend, bool) {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return fleetBackend{}, false
	}
	nodes := f.nodes
	start := 0
	if f.cfg.Strategy == fleetStrategyRoundRobin {
		start = int(f.next % uint64(len(nodes)))
		f.next++
	}
	f.mu.Unlock()
	for offset := 0; offset < len(nodes); offset++ {
		node := nodes[(start+offset)%len(nodes)]
		if !f.tryProbe(node, false) {
			continue
		}
		return node.backend, true
	}
	return fleetBackend{}, false
}

// tryProbe serializes acquisition attempts for one node. recoveryOnly limits
// the attempt to a node that is still marked cooling; the caller's due choice
// is rechecked under probeMu so a concurrent selection or recovery cannot
// cause a duplicate probe after the node has already recovered.
func (f *Fleet) tryProbe(node *fleetNode, recoveryOnly bool) bool {
	if node.disabled || node.backend.probe == nil {
		return false
	}
	node.probeMu.Lock()
	defer node.probeMu.Unlock()
	node.mu.Lock()
	cooling := !node.coolUntil.IsZero()
	if (cooling && f.now().Before(node.coolUntil)) || (recoveryOnly && !cooling) {
		node.mu.Unlock()
		return false
	}
	node.mu.Unlock()
	if err := node.backend.probe(); err != nil {
		node.mu.Lock()
		node.failures++
		node.coolUntil = f.now().Add(f.cooldown)
		node.lastError = err.Error()
		node.mu.Unlock()
		return false
	}
	node.mu.Lock()
	node.coolUntil = time.Time{}
	node.lastError = ""
	node.mu.Unlock()
	return true
}

// serveRecovery runs only while Serve is active and the opt-in interval is
// positive. Ticks are opportunities to inspect cooling nodes, not a promise
// that every tick performs a probe.
func (f *Fleet) serveRecovery(ctx context.Context) {
	ticker := time.NewTicker(f.recoveryEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.closedCh:
			return
		case <-ticker.C:
			f.probeDueRecoveries()
		}
	}
}

// probeDueRecoveries actively retries only enabled nodes that are cooling.
// Healthy nodes are never touched, disabled nodes never load or run anything,
// and a failed retry starts another cooldown instead of probing on every tick.
func (f *Fleet) probeDueRecoveries() {
	f.mu.Lock()
	closed := f.closed
	nodes := f.nodes
	f.mu.Unlock()
	if closed {
		return
	}
	for _, node := range nodes {
		if node.disabled || node.backend.probe == nil {
			continue
		}
		node.mu.Lock()
		cooling := !node.coolUntil.IsZero()
		node.mu.Unlock()
		if !cooling {
			continue
		}
		_ = f.tryProbe(node, true)
	}
}

// Status returns one entry per configured node in file order. Failures counts
// failed session acquisitions, including opt-in recovery probes, since process
// start; successful probes do not erase that diagnostic counter.
func (f *Fleet) Status() []FleetNodeStatus {
	now := f.now()
	out := make([]FleetNodeStatus, len(f.nodes))
	for i, node := range f.nodes {
		node.mu.Lock()
		out[i] = FleetNodeStatus{
			Name:          node.backend.name,
			Disabled:      node.disabled,
			Cooling:       now.Before(node.coolUntil),
			CooldownUntil: node.coolUntil,
			Failures:      node.failures,
			LastError:     node.lastError,
		}
		node.mu.Unlock()
	}
	return out
}

// Close permanently stops selection and closes every enabled child client.
// It is idempotent. Close does not close a listener supplied to Serve;
// cancel that listener's context as well when shutting down a running server.
func (f *Fleet) Close() error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return nil
	}
	f.closed = true
	close(f.closedCh)
	nodes := f.nodes
	f.mu.Unlock()
	var errs []error
	for _, node := range nodes {
		if node.backend.close != nil {
			if err := node.backend.close(); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", node.backend.name, err))
			}
		}
	}
	return errors.Join(errs...)
}
