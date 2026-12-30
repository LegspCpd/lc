package lc

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fleetTestBackend struct {
	name        string
	probeCalls  int
	handleCalls int
	closeCalls  int
	fail        bool
	marker      string
	closeErr    error
}

func (b *fleetTestBackend) backend() fleetBackend {
	return fleetBackend{
		name: b.name,
		probe: func() error {
			b.probeCalls++
			if b.fail {
				return errors.New("simulated unavailable node")
			}
			return nil
		},
		handle: func(_ context.Context, conn net.Conn) {
			b.handleCalls++
			if b.marker != "" {
				_, _ = conn.Write([]byte(b.marker))
			}
		},
		close: func() error {
			b.closeCalls++
			return b.closeErr
		},
	}
}

func fleetTestConfig(strategy string, nodes ...FleetNodeConfig) FleetConfig {
	return FleetConfig{
		Listen:          "127.0.0.1:0",
		Strategy:        strategy,
		CooldownSeconds: 30,
		Nodes:           nodes,
	}
}

func fleetNodeConfig(name string) FleetNodeConfig {
	return FleetNodeConfig{Name: name, ConfigFile: name + ".json"}
}

func fleetBackends(items []*fleetTestBackend) []fleetBackend {
	out := make([]fleetBackend, len(items))
	for i, item := range items {
		out[i] = item.backend()
	}
	return out
}

func TestLoadFleetConfigResolvesPathsAndDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fleet.json")
	raw := `{"listen":"127.0.0.1:0","nodes":[{"name":"tokyo","config_file":"nodes/tokyo.json"},{"name":"off","config_file":"` + filepath.ToSlash(filepath.Join(dir, "off.json")) + `","disabled":true}]}`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadFleetConfig(path)
	if err != nil {
		t.Fatalf("LoadFleetConfig: %v", err)
	}
	if cfg.Strategy != fleetStrategyPriority || cfg.CooldownSeconds != defaultFleetCooldown || cfg.RecoveryProbeSeconds != 0 {
		t.Fatalf("defaults = strategy %q, cooldown %d, recovery probe %d", cfg.Strategy, cfg.CooldownSeconds, cfg.RecoveryProbeSeconds)
	}
	want := filepath.Join(dir, "nodes", "tokyo.json")
	if cfg.Nodes[0].ConfigFile != want {
		t.Fatalf("resolved config = %q, want %q", cfg.Nodes[0].ConfigFile, want)
	}
	if !cfg.Nodes[1].Disabled || cfg.Nodes[1].ConfigFile != filepath.Join(dir, "off.json") {
		t.Fatalf("disabled node = %+v", cfg.Nodes[1])
	}

	if err := os.WriteFile(path, []byte(`{"listen":"127.0.0.1:0","unknown":true,"nodes":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFleetConfig(path); err == nil || !strings.Contains(err.Error(), "decode fleet config") {
		t.Fatalf("unknown field error = %v", err)
	}
}

func TestNormalizeFleetConfigRejectsInvalidLayouts(t *testing.T) {
	tooMany := make([]FleetNodeConfig, maxFleetNodes+1)
	for i := range tooMany {
		tooMany[i] = FleetNodeConfig{Name: "node", ConfigFile: "same.json"}
	}
	for i := range tooMany {
		tooMany[i].Name = strings.Repeat("x", i+1)
	}
	cases := map[string]FleetConfig{
		"missing listen":   {Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"unknown strategy": {Listen: "127.0.0.1:0", Strategy: "random", Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"negative cooldown": {Listen: "127.0.0.1:0", CooldownSeconds: -1,
			Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"excessive cooldown": {Listen: "127.0.0.1:0", CooldownSeconds: 3601,
			Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"negative recovery probe": {Listen: "127.0.0.1:0", RecoveryProbeSeconds: -1,
			Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"excessive recovery probe": {Listen: "127.0.0.1:0", RecoveryProbeSeconds: 3601,
			Nodes: []FleetNodeConfig{fleetNodeConfig("a")}},
		"too many":     {Listen: "127.0.0.1:0", Nodes: tooMany},
		"no nodes":     {Listen: "127.0.0.1:0"},
		"empty name":   {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{fleetNodeConfig("")}},
		"padded name":  {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{fleetNodeConfig(" a ")}},
		"long name":    {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{fleetNodeConfig(strings.Repeat("x", 65))}},
		"duplicate":    {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{fleetNodeConfig("a"), fleetNodeConfig("a")}},
		"empty path":   {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{{Name: "a", ConfigFile: "  "}}},
		"all disabled": {Listen: "127.0.0.1:0", Nodes: []FleetNodeConfig{{Name: "a", ConfigFile: "a.json", Disabled: true}}},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := normalizeFleetConfig(cfg); err == nil {
				t.Fatal("normalizeFleetConfig accepted invalid layout")
			}
		})
	}
	ok := fleetTestConfig("", fleetNodeConfig("a"), FleetNodeConfig{Name: "b", ConfigFile: "b.json", Disabled: true})
	got, err := normalizeFleetConfig(ok)
	if err != nil || got.Strategy != fleetStrategyPriority || got.CooldownSeconds != defaultFleetCooldown || got.RecoveryProbeSeconds != 0 {
		t.Fatalf("normalize valid = %+v, %v", got, err)
	}
	for _, seconds := range []int{1, 3600} {
		optIn := ok
		optIn.RecoveryProbeSeconds = seconds
		got, err := normalizeFleetConfig(optIn)
		if err != nil || got.RecoveryProbeSeconds != seconds {
			t.Fatalf("normalize recovery probe %d = %+v, %v", seconds, got, err)
		}
	}
}

func TestNewFleetRejectsBrokenBackendLayout(t *testing.T) {
	cfg := fleetTestConfig(fleetStrategyPriority, fleetNodeConfig("a"))
	if _, err := newFleetWithBackends(cfg, nil); err == nil {
		t.Fatal("accepted missing backend")
	}
	if _, err := newFleetWithBackends(cfg, []fleetBackend{{name: "other"}}); err == nil {
		t.Fatal("accepted mismatched backend name")
	}
	if _, err := newFleetWithBackends(cfg, []fleetBackend{{name: "a"}}); err == nil {
		t.Fatal("accepted missing probe and handler")
	}
	disabled := fleetTestConfig(fleetStrategyPriority,
		FleetNodeConfig{Name: "a", ConfigFile: "a.json", Disabled: true}, fleetNodeConfig("b"))
	if _, err := newFleetWithBackends(disabled, []fleetBackend{{name: "a"}, {name: "b"}}); err == nil {
		t.Fatal("accepted enabled backend without probe and handler")
	}
}

func TestFleetPriorityCoolsFailedNodeAndRecovers(t *testing.T) {
	a := &fleetTestBackend{name: "primary", fail: true}
	b := &fleetTestBackend{name: "backup"}
	disabled := &fleetTestBackend{name: "off"}
	cfg := fleetTestConfig(fleetStrategyPriority,
		fleetNodeConfig("primary"), FleetNodeConfig{Name: "off", ConfigFile: "off.json", Disabled: true}, fleetNodeConfig("backup"))
	fleet, err := newFleetWithBackends(cfg, fleetBackends([]*fleetTestBackend{a, disabled, b}))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(1000, 0)
	fleet.now = func() time.Time { return clock }
	fleet.cooldown = time.Minute

	for i := 0; i < 2; i++ {
		selected, ok := fleet.selectBackend()
		if !ok || selected.name != "backup" {
			t.Fatalf("selection %d = %q, %v; want backup", i, selected.name, ok)
		}
	}
	if a.probeCalls != 1 || b.probeCalls != 2 || disabled.probeCalls != 0 {
		t.Fatalf("calls while cooling: primary=%d backup=%d disabled=%d", a.probeCalls, b.probeCalls, disabled.probeCalls)
	}
	status := fleet.Status()
	if !status[0].Cooling || status[0].Failures != 1 || status[0].LastError != "simulated unavailable node" {
		t.Fatalf("cooled status = %+v", status[0])
	}
	if status[1].Cooling || !status[1].Disabled || status[2].Cooling || status[2].Failures != 0 {
		t.Fatalf("other statuses = %+v", status)
	}

	a.fail = false
	clock = clock.Add(time.Minute - time.Nanosecond)
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "backup" {
		t.Fatalf("selection before cooldown expiry = %q, %v", selected.name, ok)
	}
	clock = clock.Add(time.Nanosecond)
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "primary" {
		t.Fatalf("recovered selection = %q, %v; want primary", selected.name, ok)
	}
	status = fleet.Status()
	if status[0].Cooling || status[0].LastError != "" || status[0].Failures != 1 {
		t.Fatalf("recovered status = %+v", status[0])
	}
}

func TestFleetRoundRobinAndFailover(t *testing.T) {
	a := &fleetTestBackend{name: "a"}
	b := &fleetTestBackend{name: "b", fail: true}
	c := &fleetTestBackend{name: "c"}
	fleet, err := newFleetWithBackends(fleetTestConfig(fleetStrategyRoundRobin,
		fleetNodeConfig("a"), fleetNodeConfig("b"), fleetNodeConfig("c")),
		fleetBackends([]*fleetTestBackend{a, b, c}))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(2000, 0)
	fleet.now = func() time.Time { return clock }
	fleet.cooldown = 10 * time.Second

	want := []string{"a", "c", "c", "a"}
	for i, name := range want {
		selected, ok := fleet.selectBackend()
		if !ok || selected.name != name {
			t.Fatalf("round-robin selection %d = %q, %v; want %q", i, selected.name, ok, name)
		}
	}
	if a.probeCalls != 2 || b.probeCalls != 1 || c.probeCalls != 2 {
		t.Fatalf("probe calls = a:%d b:%d c:%d", a.probeCalls, b.probeCalls, c.probeCalls)
	}
	if status := fleet.Status(); !status[1].Cooling || status[1].Failures != 1 {
		t.Fatalf("failed node status = %+v", status[1])
	}

	b.fail = false
	clock = clock.Add(10 * time.Second)
	selected, ok := fleet.selectBackend()
	if !ok || selected.name != "b" || b.probeCalls != 2 {
		t.Fatalf("recovery selection = %q, %v, probes=%d; want b", selected.name, ok, b.probeCalls)
	}
	if status := fleet.Status(); status[1].Cooling || status[1].LastError != "" {
		t.Fatalf("recovered node status = %+v", status[1])
	}
}

func TestFleetAllCoolingFailsWithoutProbeFlood(t *testing.T) {
	a := &fleetTestBackend{name: "a", fail: true}
	b := &fleetTestBackend{name: "b", fail: true}
	fleet, err := newFleetWithBackends(fleetTestConfig(fleetStrategyPriority,
		fleetNodeConfig("a"), fleetNodeConfig("b")), fleetBackends([]*fleetTestBackend{a, b}))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(3000, 0)
	fleet.now = func() time.Time { return clock }
	fleet.cooldown = time.Hour
	for i := 0; i < 3; i++ {
		if selected, ok := fleet.selectBackend(); ok {
			t.Fatalf("all-failed selection %d unexpectedly chose %q", i, selected.name)
		}
	}
	if a.probeCalls != 1 || b.probeCalls != 1 {
		t.Fatalf("probe calls while all cooling = a:%d b:%d", a.probeCalls, b.probeCalls)
	}
	if status := fleet.Status(); !status[0].Cooling || !status[1].Cooling {
		t.Fatalf("statuses = %+v", status)
	}
}

func TestFleetRecoveryProbeRestoresOnlyCoolingNode(t *testing.T) {
	primary := &fleetTestBackend{name: "primary", fail: true}
	disabled := &fleetTestBackend{name: "off"}
	backup := &fleetTestBackend{name: "backup"}
	healthyIdle := &fleetTestBackend{name: "idle"}
	cfg := fleetTestConfig(fleetStrategyPriority,
		fleetNodeConfig("primary"), fleetNodeConfig("off"), fleetNodeConfig("backup"), fleetNodeConfig("idle"))
	cfg.RecoveryProbeSeconds = 5
	cfg.Nodes[1].Disabled = true
	fleet, err := newFleetWithBackends(cfg, fleetBackends([]*fleetTestBackend{primary, disabled, backup, healthyIdle}))
	if err != nil {
		t.Fatal(err)
	}
	if fleet.recoveryEvery != 5*time.Second {
		t.Fatalf("recovery interval = %v, want 5s", fleet.recoveryEvery)
	}
	clock := time.Unix(4000, 0)
	fleet.now = func() time.Time { return clock }
	selected, ok := fleet.selectBackend()
	if !ok || selected.name != "backup" {
		t.Fatalf("initial selection = %q, %v; want backup", selected.name, ok)
	}
	if primary.probeCalls != 1 || backup.probeCalls != 1 || disabled.probeCalls != 0 || healthyIdle.probeCalls != 0 {
		t.Fatalf("initial probes = primary:%d backup:%d off:%d idle:%d", primary.probeCalls, backup.probeCalls, disabled.probeCalls, healthyIdle.probeCalls)
	}
	status := fleet.Status()
	if !status[0].Cooling || status[0].Failures != 1 || !status[0].CooldownUntil.Equal(clock.Add(30*time.Second)) {
		t.Fatalf("initial primary status = %+v", status[0])
	}

	clock = clock.Add(29 * time.Second)
	fleet.probeDueRecoveries()
	if primary.probeCalls != 1 {
		t.Fatalf("primary probed before cooldown expiry: calls=%d", primary.probeCalls)
	}

	clock = clock.Add(time.Second)
	primary.fail = false
	fleet.probeDueRecoveries()
	if primary.probeCalls != 2 || backup.probeCalls != 1 || disabled.probeCalls != 0 || healthyIdle.probeCalls != 0 {
		t.Fatalf("recovery probes = primary:%d backup:%d off:%d idle:%d", primary.probeCalls, backup.probeCalls, disabled.probeCalls, healthyIdle.probeCalls)
	}
	status = fleet.Status()
	if status[0].Cooling || status[0].LastError != "" || status[0].Failures != 1 || !status[0].CooldownUntil.IsZero() {
		t.Fatalf("recovered primary status = %+v", status[0])
	}
	if status[2].Cooling || status[2].Failures != 0 || !status[2].CooldownUntil.IsZero() {
		t.Fatalf("healthy backup changed during background recovery = %+v", status[2])
	}

	fleet.probeDueRecoveries()
	if primary.probeCalls != 2 {
		t.Fatalf("healthy recovered node was actively probed again: calls=%d", primary.probeCalls)
	}
	selected, ok = fleet.selectBackend()
	if !ok || selected.name != "primary" || primary.probeCalls != 3 || backup.probeCalls != 1 {
		t.Fatalf("post-recovery selection = %q, %v; probes primary:%d backup:%d", selected.name, ok, primary.probeCalls, backup.probeCalls)
	}
}

func TestFleetRecoveryProbeFailureRestartsCooldown(t *testing.T) {
	primary := &fleetTestBackend{name: "primary", fail: true}
	backup := &fleetTestBackend{name: "backup"}
	cfg := fleetTestConfig(fleetStrategyPriority, fleetNodeConfig("primary"), fleetNodeConfig("backup"))
	cfg.RecoveryProbeSeconds = 3
	fleet, err := newFleetWithBackends(cfg, fleetBackends([]*fleetTestBackend{primary, backup}))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(5000, 0)
	fleet.now = func() time.Time { return clock }
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "backup" {
		t.Fatalf("initial selection = %q, %v; want backup", selected.name, ok)
	}

	clock = clock.Add(30 * time.Second)
	fleet.probeDueRecoveries()
	if primary.probeCalls != 2 || backup.probeCalls != 1 {
		t.Fatalf("failed recovery probes = primary:%d backup:%d", primary.probeCalls, backup.probeCalls)
	}
	status := fleet.Status()[0]
	if !status.Cooling || status.Failures != 2 || status.LastError == "" || !status.CooldownUntil.Equal(clock.Add(30*time.Second)) {
		t.Fatalf("status after failed recovery = %+v", status)
	}

	clock = clock.Add(29 * time.Second)
	fleet.probeDueRecoveries()
	if primary.probeCalls != 2 {
		t.Fatalf("failed recovery ignored new cooldown: calls=%d", primary.probeCalls)
	}
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "backup" {
		t.Fatalf("selection during renewed cooldown = %q, %v; want backup", selected.name, ok)
	}
	if primary.probeCalls != 2 || backup.probeCalls != 2 {
		t.Fatalf("probes during renewed cooldown = primary:%d backup:%d", primary.probeCalls, backup.probeCalls)
	}

	clock = clock.Add(time.Second)
	primary.fail = false
	fleet.probeDueRecoveries()
	status = fleet.Status()[0]
	if primary.probeCalls != 3 || status.Cooling || status.LastError != "" || status.Failures != 2 || !status.CooldownUntil.IsZero() {
		t.Fatalf("status after second cooldown = probes %d, %+v", primary.probeCalls, status)
	}
}

func TestFleetRecoveryProbeSkipsNodeAlreadyRestoredBySelection(t *testing.T) {
	primary := &fleetTestBackend{name: "primary", fail: true}
	backup := &fleetTestBackend{name: "backup"}
	cfg := fleetTestConfig(fleetStrategyPriority, fleetNodeConfig("primary"), fleetNodeConfig("backup"))
	cfg.RecoveryProbeSeconds = 3
	fleet, err := newFleetWithBackends(cfg, fleetBackends([]*fleetTestBackend{primary, backup}))
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Unix(6000, 0)
	fleet.now = func() time.Time { return clock }
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "backup" {
		t.Fatalf("initial selection = %q, %v; want backup", selected.name, ok)
	}
	clock = clock.Add(30 * time.Second)
	primary.fail = false
	if selected, ok := fleet.selectBackend(); !ok || selected.name != "primary" {
		t.Fatalf("on-demand recovery selection = %q, %v; want primary", selected.name, ok)
	}
	fleet.probeDueRecoveries()
	if primary.probeCalls != 2 || backup.probeCalls != 1 {
		t.Fatalf("background duplicated on-demand recovery: primary:%d backup:%d", primary.probeCalls, backup.probeCalls)
	}
}

func TestFleetServeActivelyRecoversCoolingNode(t *testing.T) {
	var calls atomic.Int64
	var fail atomic.Bool
	fail.Store(true)
	backend := fleetBackend{
		name: "recoverable",
		probe: func() error {
			calls.Add(1)
			if fail.Load() {
				return errors.New("temporarily unavailable")
			}
			return nil
		},
		handle: func(context.Context, net.Conn) {},
		close:  func() error { return nil },
	}
	cfg := fleetTestConfig(fleetStrategyPriority, fleetNodeConfig("recoverable"))
	cfg.RecoveryProbeSeconds = 1
	fleet, err := newFleetWithBackends(cfg, []fleetBackend{backend})
	if err != nil {
		t.Fatal(err)
	}
	fleet.cooldown = 10 * time.Millisecond
	fleet.recoveryEvery = 5 * time.Millisecond
	if selected, ok := fleet.selectBackend(); ok || selected.name != "" || calls.Load() != 1 {
		t.Fatalf("initial all-cooling selection = %q, %v; calls=%d", selected.name, ok, calls.Load())
	}
	if status := fleet.Status(); !status[0].Cooling || status[0].Failures != 1 {
		t.Fatalf("initial status = %+v", status)
	}
	fail.Store(false)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- fleet.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		_ = fleet.Close()
	})
	deadline := time.Now().Add(3 * time.Second)
	for {
		status, gotCalls := fleet.Status()[0], calls.Load()
		// The short cooldown can elapse before a loaded -race runner observes
		// it. Require the successful probe itself, not just Cooling=false,
		// which can also mean that time-based cooldown expiry alone occurred.
		if gotCalls >= 2 && status.Failures == 1 && status.LastError == "" && status.CooldownUntil.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Serve did not actively recover and clear the cooling node: status=%+v calls=%d", status, gotCalls)
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("active probe calls after recovery = %d, want initial failure + one success only", got)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatalf("Fleet.Serve: %v", err)
	}
}

func TestFleetHandleAndClose(t *testing.T) {
	a := &fleetTestBackend{name: "a", marker: "from-a"}
	b := &fleetTestBackend{name: "b", closeErr: errors.New("close b")}
	fleet, err := newFleetWithBackends(fleetTestConfig(fleetStrategyPriority,
		fleetNodeConfig("a"), fleetNodeConfig("b")), fleetBackends([]*fleetTestBackend{a, b}))
	if err != nil {
		t.Fatal(err)
	}

	server, client := net.Pipe()
	done := make(chan struct{})
	go func() {
		fleet.handle(context.Background(), server)
		close(done)
	}()
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(a.marker))
	if _, err := client.Read(buf); err != nil {
		t.Fatalf("read backend marker: %v", err)
	}
	if string(buf) != a.marker || a.handleCalls != 1 || a.probeCalls != 1 {
		t.Fatalf("marker=%q handle=%d probe=%d", buf, a.handleCalls, a.probeCalls)
	}
	_ = client.Close()
	<-done

	a.fail = true
	b.fail = true
	server, client = net.Pipe()
	done = make(chan struct{})
	go func() {
		fleet.handle(context.Background(), server)
		close(done)
	}()
	if err := client.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, 10)
	if _, err := client.Read(response); err != nil {
		t.Fatalf("read SOCKS failure: %v", err)
	}
	wantFailure := []byte{socksVersion, 0x01, 0, 1, 0, 0, 0, 0, 0, 0}
	if !bytes.Equal(response, wantFailure) {
		t.Fatalf("SOCKS failure = %x, want %x", response, wantFailure)
	}
	_ = client.Close()
	<-done

	if err := fleet.Close(); err == nil || !strings.Contains(err.Error(), "close b") {
		t.Fatalf("first Close error = %v", err)
	}
	if a.closeCalls != 1 || b.closeCalls != 1 {
		t.Fatalf("close calls = a:%d b:%d", a.closeCalls, b.closeCalls)
	}
	if err := fleet.Close(); err != nil {
		t.Fatalf("second Close = %v", err)
	}
	if a.closeCalls != 1 || b.closeCalls != 1 {
		t.Fatalf("Close not idempotent: a:%d b:%d", a.closeCalls, b.closeCalls)
	}
	before := a.probeCalls + b.probeCalls
	if selected, ok := fleet.selectBackend(); ok {
		t.Fatalf("closed fleet selected %q", selected.name)
	}
	if after := a.probeCalls + b.probeCalls; after != before {
		t.Fatalf("closed fleet probed nodes: %d -> %d", before, after)
	}
}

func TestNewFleetReportsMissingChildConfig(t *testing.T) {
	cfg := fleetTestConfig(fleetStrategyPriority, FleetNodeConfig{
		Name: "missing", ConfigFile: filepath.Join(t.TempDir(), "missing.json"),
	})
	if _, err := NewFleet(cfg); err == nil || !strings.Contains(err.Error(), "load node") {
		t.Fatalf("missing child error = %v", err)
	}
}

// startFleetChildConfig creates a real loopback relay and returns a loadable
// client config for it. The caller may clone the config to point at a dead
// endpoint without starting another relay.
func startFleetChildConfig(t *testing.T) (ClientConfig, string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)

	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
		t.Fatalf("write test CA: %v", err)
	}
	raw, err := json.Marshal(cc)
	if err != nil {
		t.Fatalf("marshal child config: %v", err)
	}
	path := filepath.Join(dir, "fleet-child.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write child config: %v", err)
	}
	return cc, path
}

func TestFleetRealLoopbackFailsOverToHealthyNode(t *testing.T) {
	healthy, healthyPath := startFleetChildConfig(t)
	dead := healthy
	dead.ServerURL = "https://127.0.0.1:1" + StreamPath
	deadRaw, err := json.Marshal(dead)
	if err != nil {
		t.Fatal(err)
	}
	deadPath := filepath.Join(t.TempDir(), "dead.json")
	if err := os.WriteFile(deadPath, deadRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := fleetTestConfig(fleetStrategyPriority,
		FleetNodeConfig{Name: "dead", ConfigFile: deadPath},
		FleetNodeConfig{Name: "off", ConfigFile: filepath.Join(t.TempDir(), "not-needed.json"), Disabled: true},
		FleetNodeConfig{Name: "healthy", ConfigFile: healthyPath})
	fleet, err := NewFleet(cfg)
	if err != nil {
		t.Fatalf("NewFleet: %v", err)
	}
	defer func() {
		if err := fleet.Close(); err != nil {
			t.Errorf("Fleet.Close: %v", err)
		}
	}()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- fleet.Serve(ctx, ln) }()

	echoAddr := startTCPEcho(t)
	conn, err := dialSOCKSConnect(ln.Addr().String(), echoAddr, 15*time.Second)
	if err != nil {
		t.Fatalf("SOCKS CONNECT through fleet: %v", err)
	}
	payload := []byte("real loopback relay through healthy fleet node")
	if _, err := conn.Write(payload); err != nil {
		_ = conn.Close()
		t.Fatalf("write echo: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		_ = conn.Close()
		t.Fatalf("read echo: %v", err)
	}
	_ = conn.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
	status := fleet.Status()
	if !status[0].Cooling || status[0].Failures != 1 || status[1].Failures != 0 || status[2].Cooling || status[2].Failures != 0 {
		t.Fatalf("real fleet status = %+v", status)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatalf("Fleet.Serve: %v", err)
	}
}
