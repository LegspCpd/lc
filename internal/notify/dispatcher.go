// Package notify delivers non-blocking lifecycle webhooks for the LC control
// plane. It is deliberately small: HTTPS only, public destinations only, no
// redirects, no proxy inheritance and no request or error bodies in its logs.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxEndpointLength = 2048
	minSigningKeyLen  = 32
	maxSigningKeyLen  = 256
	queueCapacity     = 64
	requestTimeout    = 5 * time.Second
	maxResponseBytes  = 4 << 10
)

// Config is the durable administrator choice. URL may contain a webhook token,
// so it is never returned by Status or written to logs.
type Config struct {
	Enabled       bool
	URL           string
	SigningSecret string
}

// Status is safe to expose through the authenticated dashboard API.
type Status struct {
	Enabled    bool `json:"enabled"`
	Configured bool `json:"configured"`
	// SignatureConfigured reports only whether a key is stored. The key is
	// write-only, just like the destination URL, and is never returned here.
	SignatureConfigured bool       `json:"signature_configured"`
	Endpoint            string     `json:"endpoint,omitempty"`
	Queued              uint64     `json:"queued"`
	Delivered           uint64     `json:"delivered"`
	Failed              uint64     `json:"failed"`
	Dropped             uint64     `json:"dropped"`
	LastAttemptAt       *time.Time `json:"last_attempt_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
}

// Envelope is the complete webhook payload. Data contains only identifiers and
// display names; keys, credentials and traffic contents are never included.
type Envelope struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	CreatedAt time.Time         `json:"created_at"`
	Data      map[string]string `json:"data,omitempty"`
}

type delivery struct {
	endpoint      string
	signingSecret string
	ctx           context.Context
	cancel        context.CancelFunc
	generation    uint64
	event         Envelope
}

// DeliveryError identifies why an event was not queued. The reasons do not
// reveal the destination or the event contents.
type DeliveryError string

const (
	DeliveryDisabled  DeliveryError = "disabled"
	DeliveryClosed    DeliveryError = "dispatcher_closed"
	DeliveryQueueFull DeliveryError = "queue_full"
)

func (e DeliveryError) Error() string { return string(e) }

// Dispatcher owns one bounded queue and one sequential delivery worker.
type Dispatcher struct {
	mu     sync.Mutex
	cfg    Config
	status Status

	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	wg     sync.WaitGroup
	queue  chan delivery

	client  *http.Client
	backoff []time.Duration
	now     func() time.Time
	sleep   func(context.Context, time.Duration) bool

	// generation changes when the delivery policy changes. activeCancel is
	// guarded by mu and is cleared when Configure cancels it or the worker
	// records a terminal result.
	generation   uint64
	activeCancel context.CancelFunc
}

// New returns a running dispatcher with a hardened production HTTP client.
func New() *Dispatcher {
	return newWithClient(newHTTPClient(), []time.Duration{time.Second, 4 * time.Second})
}

func newWithClient(client *http.Client, backoff []time.Duration) *Dispatcher {
	ctx, cancel := context.WithCancel(context.Background())
	owned := *client
	owned.CheckRedirect = denyRedirects
	d := &Dispatcher{
		ctx: ctx, cancel: cancel, queue: make(chan delivery, queueCapacity),
		client: &owned, backoff: append([]time.Duration(nil), backoff...), now: time.Now,
		sleep: sleepContext,
	}
	d.wg.Add(1)
	go d.run()
	return d
}

// Configure replaces the destination used for subsequently queued events.
func (d *Dispatcher) Configure(cfg Config) {
	d.mu.Lock()
	previous := d.cfg
	destinationChanged := previous.URL != cfg.URL || previous.SigningSecret != cfg.SigningSecret
	policyChanged := destinationChanged || previous.Enabled != cfg.Enabled
	d.cfg = cfg
	d.status.Enabled = cfg.Enabled && cfg.URL != ""
	d.status.Configured = cfg.URL != ""
	d.status.SignatureConfigured = cfg.SigningSecret != ""
	d.status.Endpoint = redactEndpoint(cfg.URL)
	if destinationChanged {
		// Counters stay process-lifetime totals, but an old destination or
		// signing key's error must not be attributed to the new configuration.
		d.status.LastError = ""
	}
	if policyChanged {
		d.generation++
		if d.activeCancel != nil {
			d.activeCancel()
			d.activeCancel = nil
			d.status.Dropped++
		}
		d.settleStale(cfg)
	}
	d.mu.Unlock()
}

// Emit queues an event without waiting for DNS, TLS or the remote endpoint.
// It returns false when notifications are disabled or the bounded queue is full.
func (d *Dispatcher) Emit(eventType string, data map[string]string) bool {
	_, err := d.TryEmit(eventType, data)
	return err == nil
}

// TryEmit queues an event and distinguishes disabled delivery, a full queue
// and shutdown. It never waits for transport work. The payload is copied under
// the same lock as admission; a configuration change retires all queue items
// using the old destination or key, and cancels an in-flight request or retry
// delay belonging to that policy. Its result is not attributed to the new policy.
func (d *Dispatcher) TryEmit(eventType string, data map[string]string) (string, error) {
	copied := make(map[string]string, len(data))
	for k, v := range data {
		copied[k] = v
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	cfg := d.cfg
	if !cfg.Enabled || cfg.URL == "" {
		return "", DeliveryDisabled
	}
	if d.ctx.Err() != nil {
		return "", DeliveryClosed
	}
	id := newEventID()
	ctx, cancel := context.WithCancel(d.ctx)
	job := delivery{
		endpoint:      cfg.URL,
		signingSecret: cfg.SigningSecret,
		ctx:           ctx,
		cancel:        cancel,
		generation:    d.generation,
		event: Envelope{
			ID: id, Type: eventType, CreatedAt: d.now().UTC(), Data: copied,
		},
	}
	select {
	case d.queue <- job:
		d.status.Queued++
		return id, nil
	default:
		cancel()
		d.status.Dropped++
		return "", DeliveryQueueFull
	}
}

// begin claims the single active slot under the same lock as Configure. A job
// dequeued just before a policy change is either canceled as active or, if the
// configuration committed first, rejected and counted as dropped here.
func (d *Dispatcher) begin(job delivery) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if job.ctx.Err() != nil {
		return false
	}
	if job.generation != d.generation || !d.cfg.Enabled || d.cfg.URL == "" || d.cfg.URL != job.endpoint || d.cfg.SigningSecret != job.signingSecret {
		job.cancel()
		d.status.Dropped++
		return false
	}
	d.activeCancel = job.cancel
	return true
}

// finish releases the per-job context. If Configure already canceled the job it
// also cleared activeCancel and accounted for the dropped event.
func (d *Dispatcher) finish(job delivery) {
	job.cancel()
	d.mu.Lock()
	d.activeCancel = nil
	d.mu.Unlock()
}

// settleStale runs with d.mu held. It cancels and counts queued jobs
// superseded by Configure; TryEmit publishes complete jobs under the same lock.
func (d *Dispatcher) settleStale(cfg Config) {
	for len(d.queue) > 0 {
		job := <-d.queue
		if job.generation == d.generation && cfg.Enabled && cfg.URL != "" && job.endpoint == cfg.URL && job.signingSecret == cfg.SigningSecret {
			d.queue <- job // preserve FIFO for jobs admitted by this configuration
			return
		}
		job.cancel()
		d.status.Dropped++
	}
}

func (d *Dispatcher) currentConfig() Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// Status returns a copy; pointer fields never alias dispatcher state.
func (d *Dispatcher) Status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.status
	if st := d.status.LastAttemptAt; st != nil {
		v := *st
		out.LastAttemptAt = &v
	}
	if st := d.status.LastSuccessAt; st != nil {
		v := *st
		out.LastSuccessAt = &v
	}
	return out
}

// Close cancels an in-flight request, stops accepting useful work and waits for
// the worker. It is safe to call more than once.
func (d *Dispatcher) Close() {
	d.once.Do(func() {
		d.cancel()
		d.wg.Wait()
		if transport, ok := d.client.Transport.(*http.Transport); ok {
			transport.CloseIdleConnections()
		}
	})
}

func (d *Dispatcher) run() {
	defer d.wg.Done()
	for {
		if d.ctx.Err() != nil {
			return
		}
		select {
		case <-d.ctx.Done():
			return
		case job := <-d.queue:
			if !d.begin(job) {
				job.cancel()
				continue
			}
			d.deliver(job)
			d.finish(job)
		}
	}
}

func (d *Dispatcher) deliver(job delivery) {
	if job.ctx.Err() != nil {
		return
	}
	payload, err := json.Marshal(job.event)
	if err != nil {
		d.mu.Lock()
		if job.ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		d.status.Failed++
		d.status.LastError = "notification could not be encoded"
		d.activeCancel = nil
		d.mu.Unlock()
		return
	}
	attempts := 1 + len(d.backoff)
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			if !d.sleep(job.ctx, d.backoff[attempt-1]) {
				return
			}
		}
		retry, reason := d.post(job.ctx, job.endpoint, job.signingSecret, payload)
		now := d.now().UTC()
		if job.ctx.Err() != nil {
			// The HTTP client may have cancelled the old request already, even
			// if post has not returned yet. Never let that cancellation race with
			// an attempt or success belonging to the replacement destination.
			return
		}
		d.mu.Lock()
		if job.ctx.Err() != nil {
			d.mu.Unlock()
			return
		}
		d.status.LastAttemptAt = &now
		if reason == "" {
			d.status.Delivered++
			d.status.LastSuccessAt = &now
			d.status.LastError = ""
			d.activeCancel = nil
			d.mu.Unlock()
			return
		}
		d.status.LastError = reason
		if !retry || attempt == attempts-1 {
			d.status.Failed++
			d.activeCancel = nil
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
	}
}

// post performs exactly one bounded request. Reasons are deliberately coarse:
// transport errors can otherwise include the token-bearing destination URL.
func (d *Dispatcher) post(ctx context.Context, endpoint, signingSecret string, payload []byte) (bool, string) {
	if parsed, err := url.Parse(endpoint); err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return false, "notification destination is not HTTPS"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return false, "notification request could not be created"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "lc-relay-webhook/1")
	if signingSecret != "" {
		// Bind the exact bytes sent and the attempt time under one versioned
		// scheme. A retry keeps the envelope ID and body but gets fresh headers.
		timestamp, signature := webhookSignature(signingSecret, payload, d.now().UTC())
		req.Header.Set("X-LC-Timestamp", timestamp)
		req.Header.Set("X-LC-Signature", signature)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ""
		}
		return true, "network or TLS failure"
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return false, ""
	}
	retry := resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
	return retry, fmt.Sprintf("HTTP %d", resp.StatusCode)
}

// webhookSignature returns the decimal Unix timestamp and versioned
// HMAC-SHA256 value for a webhook body. The signed bytes are the ASCII
// timestamp, one literal dot, then the exact JSON payload bytes.
func webhookSignature(secret string, payload []byte, at time.Time) (string, string) {
	timestamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(timestamp))
	_, _ = mac.Write([]byte("."))
	_, _ = mac.Write(payload)
	return timestamp, "v1=" + hex.EncodeToString(mac.Sum(nil))
}

// ValidateSigningSecret returns the normalized write-only HMAC key. Trimming
// matches the dashboard form; interior control characters and short keys are
// rejected without echoing the submitted value.
func ValidateSigningSecret(raw string) (string, error) {
	normalized := strings.TrimSpace(raw)
	if !utf8.ValidString(normalized) {
		return "", errors.New("webhook signing secret must be valid UTF-8")
	}
	if len(normalized) < minSigningKeyLen || len(normalized) > maxSigningKeyLen {
		return "", errors.New("webhook signing secret must be 32-256 bytes after trimming whitespace")
	}
	for _, r := range normalized {
		if unicode.IsControl(r) {
			return "", errors.New("webhook signing secret contains control characters")
		}
	}
	return normalized, nil
}

func sleepContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func newEventID() string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("evt_%d", time.Now().UnixNano())
	}
	return "evt_" + hex.EncodeToString(raw[:])
}

func redactEndpoint(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "configured"
	}
	return u.Scheme + "://" + u.Host + "/…"
}

// ValidateEndpoint checks the syntax that may be persisted. Resolution and
// address filtering happen again at connect time to prevent DNS rebinding.
func ValidateEndpoint(raw string) (string, error) {
	if raw == "" || len(raw) > maxEndpointLength {
		return "", errors.New("webhook URL must be 1-2048 characters")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("webhook URL contains control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.Host == "" {
		return "", errors.New("webhook URL must be an absolute https:// URL")
	}
	if u.User != nil {
		return "", errors.New("webhook URL must not contain user information")
	}
	if u.Fragment != "" {
		return "", errors.New("webhook URL must not contain a fragment")
	}
	host := u.Hostname()
	if host == "" || len(host) > 253 || strings.ContainsAny(host, "% \t\r\n") {
		return "", errors.New("webhook URL has an invalid host")
	}
	if ps := u.Port(); ps != "" {
		port, portErr := strconv.Atoi(ps)
		if portErr != nil || port < 1 || port > 65535 {
			return "", errors.New("webhook URL has an invalid port")
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("webhook URL has an invalid port")
	}
	if ip := net.ParseIP(host); ip != nil {
		if !isPublicIP(ip) {
			return "", errors.New("webhook URL must resolve to a public Internet address")
		}
	} else if !validHostname(host) {
		return "", errors.New("webhook URL has an invalid hostname")
	}
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "localhost" || strings.HasSuffix(lower, ".localhost") {
		return "", errors.New("webhook URL must target a public Internet address")
	}
	return u.String(), nil
}

func validHostname(host string) bool {
	h := strings.TrimSuffix(host, ".")
	if h == "" || strings.HasPrefix(h, ".") || strings.Contains(h, "..") {
		return false
	}
	for _, r := range h {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '.') {
			return false
		}
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
	}
	return true
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2620:4f:8000::/48"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

func isPublicIP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	return isPublicAddr(addr)
}

func isPublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() ||
		addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

type guardedDialer struct {
	lookup func(context.Context, string) ([]net.IPAddr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
}

func newGuardedDialer() *guardedDialer {
	nd := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 30 * time.Second}
	return &guardedDialer{lookup: net.DefaultResolver.LookupIPAddr, dial: nd.DialContext}
}

func (g *guardedDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, errors.New("notification transport requires TCP")
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" || port == "" {
		return nil, errors.New("notification destination is invalid")
	}
	var answers []net.IPAddr
	if literal := net.ParseIP(host); literal != nil {
		answers = []net.IPAddr{{IP: literal}}
	} else {
		var err error
		answers, err = g.lookup(ctx, host)
		if err != nil {
			return nil, errors.New("notification destination lookup failed")
		}
	}
	public := make([]net.IPAddr, 0, len(answers))
	for _, answer := range answers {
		if isPublicIP(answer.IP) {
			public = append(public, answer)
		}
	}
	if len(public) == 0 {
		return nil, errors.New("notification destination has no public address")
	}
	for _, answer := range public {
		conn, dialErr := g.dial(ctx, network, net.JoinHostPort(answer.IP.String(), port))
		if dialErr == nil {
			return conn, nil
		}
	}
	return nil, errors.New("notification destination could not be reached")
}

func newHTTPClient() *http.Client {
	guard := newGuardedDialer()
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           guard.DialContext,
		ForceAttemptHTTP2:     true,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:   3 * time.Second,
		ResponseHeaderTimeout: 3 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConns:          4,
		MaxIdleConnsPerHost:   1,
		DisableKeepAlives:     true,
		DisableCompression:    true,
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       requestTimeout,
		CheckRedirect: denyRedirects,
	}
}

func denyRedirects(_ *http.Request, _ []*http.Request) error {
	return http.ErrUseLastResponse
}
