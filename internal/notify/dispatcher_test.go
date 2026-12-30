package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateEndpoint(t *testing.T) {
	valid := map[string]string{
		"https://hooks.example.com/services/abc?token=secret": "https://hooks.example.com/services/abc?token=secret",
		"https://hooks.example.com:8443/hook":                 "https://hooks.example.com:8443/hook",
		"https://93.184.216.34/v1/events":                     "https://93.184.216.34/v1/events",
		"https://[2606:2800:220:1:248:1893:25c8:1946]/hook":   "https://[2606:2800:220:1:248:1893:25c8:1946]/hook",
	}
	for input, want := range valid {
		got, err := ValidateEndpoint(input)
		if err != nil || got != want {
			t.Errorf("ValidateEndpoint(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	invalid := []string{
		"",
		"plain-text",
		"http://hooks.example.com/hook",
		"ftp://hooks.example.com/hook",
		"https://",
		"https://user:pass@hooks.example.com/hook",
		"https://hooks.example.com/hook#fragment",
		"https://hooks.example.com/hook\r\nX-Injected: yes",
		"https://localhost/hook",
		"https://foo.localhost/hook",
		"https://127.0.0.1/hook",
		"https://10.2.3.4/hook",
		"https://169.254.169.254/latest/meta-data",
		"https://[::1]/hook",
		"https://[fe80::1]/hook",
		"https://100.64.0.1/hook",
		"https://192.0.2.10/hook",
		"https://198.18.0.1/hook",
		"https://[2001:db8::1]/hook",
		"https://hooks_example.com/hook",
		"https://-bad.example.com/hook",
		"https://hooks.example.com:0/hook",
		"https://hooks.example.com:99999/hook",
		"https://hooks.example.com:/hook",
	}
	for _, input := range invalid {
		if got, err := ValidateEndpoint(input); err == nil {
			t.Errorf("ValidateEndpoint(%q) unexpectedly accepted as %q", input, got)
		}
	}
}

func TestValidateSigningSecret(t *testing.T) {
	key := strings.Repeat("K", 32)
	for input, want := range map[string]string{
		key:                      key,
		" \t" + key + "\r\n":     key,
		strings.Repeat("键", 11):  strings.Repeat("键", 11),
		strings.Repeat("x", 256): strings.Repeat("x", 256),
	} {
		got, err := ValidateSigningSecret(input)
		if err != nil || got != want {
			t.Errorf("ValidateSigningSecret(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	sentinel := "private-secret-echo"
	invalid := []string{
		"", "private-too-short", strings.Repeat("x", 31), strings.Repeat("x", 257),
		key[:16] + "\n" + key[17:], key[:16] + "\t" + key[17:], key[:16] + "\x00" + key[17:],
		strings.Repeat("\xff", 32),
		sentinel,
	}
	for _, input := range invalid {
		got, err := ValidateSigningSecret(input)
		if err == nil {
			t.Errorf("ValidateSigningSecret(%q) unexpectedly accepted as %q", input, got)
			continue
		}
		if strings.Contains(err.Error(), sentinel) {
			t.Errorf("validation error echoed private input: %v", err)
		}
	}
}

func TestGuardedDialerPinsPublicAnswersAndRejectsPrivate(t *testing.T) {
	lookedUp := ""
	dialed := []string{}
	guard := &guardedDialer{
		lookup: func(_ context.Context, host string) ([]net.IPAddr, error) {
			lookedUp = host
			return []net.IPAddr{
				{IP: net.ParseIP("127.0.0.1")},
				{IP: net.ParseIP("10.0.0.8")},
				{IP: net.ParseIP("169.254.169.254")},
				{IP: net.ParseIP("::1")},
				{IP: net.ParseIP("2606:2800:220:1:248:1893:25c8:1946")},
				{IP: net.ParseIP("93.184.216.34")},
			}, nil
		},
		dial: func(_ context.Context, _, address string) (net.Conn, error) {
			dialed = append(dialed, address)
			return nil, errors.New("synthetic dial failure")
		},
	}
	if _, err := guard.DialContext(context.Background(), "tcp", "hooks.example.com:443"); err == nil {
		t.Fatal("all-failing synthetic dial unexpectedly succeeded")
	}
	if lookedUp != "hooks.example.com" {
		t.Fatalf("looked up %q", lookedUp)
	}
	want := []string{"[2606:2800:220:1:248:1893:25c8:1946]:443", "93.184.216.34:443"}
	if !reflect.DeepEqual(dialed, want) {
		t.Fatalf("dialed addresses %v, want only public pinned answers %v", dialed, want)
	}

	called := false
	guard.lookup = func(context.Context, string) ([]net.IPAddr, error) {
		called = true
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	for _, address := range []string{"127.0.0.1:443", "10.1.2.3:443", "[::ffff:192.168.1.1]:443", "[::1]:443"} {
		if _, err := guard.DialContext(context.Background(), "tcp", address); err == nil {
			t.Fatalf("private literal %s was accepted", address)
		}
	}
	if called {
		t.Fatal("IP literals should not be delegated to DNS")
	}
	if _, err := guard.DialContext(context.Background(), "udp", "hooks.example.com:443"); err == nil {
		t.Fatal("non-TCP network was accepted")
	}
}

type seenRequest struct {
	header http.Header
	body   []byte
}

func waitStatus(t *testing.T, d *Dispatcher, ready func(Status) bool) Status {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for {
		status := d.Status()
		if ready(status) {
			return status
		}
		if time.Now().After(deadline) {
			t.Fatalf("notification status did not converge: %+v", status)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDispatcherPostsJSONAndRetriesTransientFailure(t *testing.T) {
	var hits atomic.Int32
	seen := make(chan seenRequest, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- seenRequest{header: r.Header.Clone(), body: body}
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	secretURL := server.URL + "/services/hook?token=top-secret-webhook-token"
	d := newWithClient(server.Client(), []time.Duration{time.Millisecond})
	defer d.Close()
	d.Configure(Config{Enabled: true, URL: secretURL})

	if !d.Emit("client.created", map[string]string{"client_id": "lc_client_123", "client_name": "E2E laptop"}) {
		t.Fatal("enabled dispatcher did not queue the event")
	}
	status := waitStatus(t, d, func(s Status) bool { return s.Delivered == 1 })
	if status.Failed != 0 || status.Queued != 1 || status.Dropped != 0 {
		t.Fatalf("unexpected counters: %+v", status)
	}
	if status.LastAttemptAt == nil || status.LastSuccessAt == nil || status.LastError != "" {
		t.Fatalf("unexpected delivery detail: %+v", status)
	}
	if status.Endpoint != server.URL+"/…" || strings.Contains(status.Endpoint, "top-secret") {
		t.Fatalf("status leaked or mislabeled endpoint: %q", status.Endpoint)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("attempts = %d, want 2", got)
	}
	first, second := <-seen, <-seen
	for i, req := range []seenRequest{first, second} {
		if req.header.Get("Content-Type") != "application/json" || req.header.Get("User-Agent") != "lc-relay-webhook/1" {
			t.Fatalf("attempt %d headers = %v", i+1, req.header)
		}
		if req.header.Get("X-LC-Timestamp") != "" || req.header.Get("X-LC-Signature") != "" {
			t.Fatalf("unsigned webhook attempt %d unexpectedly carried signature headers: %v", i+1, req.header)
		}
		if strings.Contains(string(req.body), "top-secret") {
			t.Fatal("webhook URL token leaked into request body")
		}
	}
	var envelope Envelope
	if err := json.Unmarshal(second.body, &envelope); err != nil {
		t.Fatalf("decode webhook: %v (%s)", err, second.body)
	}
	if envelope.ID == "" || !strings.HasPrefix(envelope.ID, "evt_") || envelope.Type != "client.created" || envelope.CreatedAt.IsZero() {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
	if !reflect.DeepEqual(envelope.Data, map[string]string{"client_id": "lc_client_123", "client_name": "E2E laptop"}) {
		t.Fatalf("unexpected data: %v", envelope.Data)
	}

	d.Configure(Config{Enabled: false, URL: secretURL})
	if d.Emit("client.deleted", nil) {
		t.Fatal("disabled dispatcher accepted an event")
	}
	if got := d.Status().Queued; got != 1 {
		t.Fatalf("disabled emission changed queued count to %d", got)
	}
}

func TestDispatcherSignsWebhookAttemptsWithIndependentHMAC(t *testing.T) {
	var hits atomic.Int32
	seen := make(chan seenRequest, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- seenRequest{header: r.Header.Clone(), body: body}
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	secret := "K" + strings.Repeat("secret-material-", 3)
	d := newWithClient(server.Client(), []time.Duration{time.Millisecond})
	defer d.Close()
	d.Configure(Config{Enabled: true, URL: server.URL + "/signed", SigningSecret: secret})
	if !d.Status().SignatureConfigured {
		t.Fatal("configured signing key was not reflected in status")
	}
	if !d.Emit("client.updated", map[string]string{"id": "client-1", "changed": "enabled"}) {
		t.Fatal("signed event was not queued")
	}
	waitStatus(t, d, func(s Status) bool { return s.Delivered == 1 })
	if got := hits.Load(); got != 2 {
		t.Fatalf("signed attempts = %d, want retry followed by success", got)
	}
	first, second := <-seen, <-seen
	if !reflect.DeepEqual(first.body, second.body) {
		t.Fatal("retry changed the signed JSON body")
	}
	var id string
	for i, req := range []seenRequest{first, second} {
		timestamp := req.header.Get("X-LC-Timestamp")
		stamp, err := strconv.ParseInt(timestamp, 10, 64)
		if err != nil || stamp <= 0 || strconv.FormatInt(stamp, 10) != timestamp {
			t.Fatalf("attempt %d timestamp %q is not canonical Unix seconds: %v", i+1, timestamp, err)
		}
		mac := hmac.New(sha256.New, []byte(secret))
		_, _ = fmt.Fprintf(mac, "%s.", timestamp)
		_, _ = mac.Write(req.body)
		wantSignature := "v1=" + hex.EncodeToString(mac.Sum(nil))
		if got := req.header.Get("X-LC-Signature"); got != wantSignature {
			t.Fatalf("attempt %d signature = %q, want HMAC-SHA256 %q", i+1, got, wantSignature)
		}
		var envelope Envelope
		if err := json.Unmarshal(req.body, &envelope); err != nil {
			t.Fatalf("attempt %d signed body is not JSON: %v", i+1, err)
		}
		if id == "" {
			id = envelope.ID
		} else if envelope.ID != id {
			t.Fatalf("retry changed event ID from %q to %q", id, envelope.ID)
		}
		if strings.Contains(string(req.body), secret) || strings.Contains(strings.Join(req.header.Values("X-LC-Signature"), " "), secret) {
			t.Fatal("signing secret leaked into request body or signature header")
		}
	}
}

func TestDispatcherRotationDropsQueuedEventsSignedWithOldKey(t *testing.T) {
	var hits atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	released := false
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			close(entered)
			<-release
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	d := newWithClient(server.Client(), []time.Duration{time.Millisecond})
	defer d.Close()
	defer func() {
		if !released {
			close(release)
		}
	}()
	keyA := strings.Repeat("A", 32)
	keyB := strings.Repeat("B", 32)
	d.Configure(Config{Enabled: true, URL: server.URL + "/rotate", SigningSecret: keyA})
	// Start with two jobs on A. While the first is in flight, the second
	// remains stale and can never be sent using B.
	if !d.Emit("client.created", nil) {
		t.Fatal("queued job to be retired was not enqueued")
	}
	if !d.Emit("client.created", nil) {
		t.Fatal("first signed event was not queued")
	}
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("first signed delivery did not reach receiver")
	}
	d.Configure(Config{Enabled: true, URL: server.URL + "/rotate", SigningSecret: keyB})
	if !d.Emit("client.deleted", nil) {
		t.Fatal("first post-rotation event was not queued")
	}
	close(release)
	released = true
	status := waitStatus(t, d, func(s Status) bool { return s.Queued == 3 && s.Delivered+s.Dropped == 3 && s.Failed == 0 })
	if status.Queued != 3 || status.Delivered != 2 || status.Dropped != 1 || status.Failed != 0 || hits.Load() != 2 || !status.SignatureConfigured {
		t.Fatalf("in-flight plus current job should finish once, retired job should drop: hits=%d status=%+v", hits.Load(), status)
	}
	d.Configure(Config{Enabled: true, URL: server.URL + "/rotate"})
	if d.Status().SignatureConfigured {
		t.Fatal("clearing signing key left signature status enabled")
	}
}

func TestDispatcherRefusesRedirectsAndSanitizesErrors(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/must-not-follow", http.StatusFound)
	}))
	defer server.Close()
	secretURL := server.URL + "/hook?token=redirect-secret-token"
	d := newWithClient(server.Client(), []time.Duration{10 * time.Millisecond, 10 * time.Millisecond})
	defer d.Close()
	d.Configure(Config{Enabled: true, URL: secretURL})
	if !d.Emit("notification.test", map[string]string{"message": "test"}) {
		t.Fatal("event was not queued")
	}
	status := waitStatus(t, d, func(s Status) bool { return s.Failed == 1 })
	if status.Delivered != 0 || status.LastError != "HTTP 302" || hits.Load() != 1 {
		t.Fatalf("redirect was followed or wrongly counted: hits=%d status=%+v", hits.Load(), status)
	}
	if strings.Contains(status.LastError, "secret") || strings.Contains(status.Endpoint, "secret") {
		t.Fatalf("error or endpoint leaked URL secret: %+v", status)
	}
}

func TestDispatcherStopsAfterFinalTransientFailure(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	d := newWithClient(server.Client(), []time.Duration{time.Millisecond, time.Millisecond})
	defer d.Close()
	d.Configure(Config{Enabled: true, URL: server.URL + "/hook?token=must-not-leak"})
	if !d.Emit("client.updated", map[string]string{"client_id": "lc_client_123"}) {
		t.Fatal("event was not queued")
	}
	status := waitStatus(t, d, func(s Status) bool { return s.Failed == 1 })
	if status.Delivered != 0 || status.Queued != 1 || status.Dropped != 0 || hits.Load() != 3 {
		t.Fatalf("unexpected retry outcome: hits=%d status=%+v", hits.Load(), status)
	}
	if status.LastError != "HTTP 503" || status.LastSuccessAt != nil ||
		strings.Contains(status.LastError, "must-not-leak") || strings.Contains(status.Endpoint, "must-not-leak") {
		t.Fatalf("unexpected failed status: %+v", status)
	}
}

func TestDispatcherRetiresRetriesAndAdmissionFailures(t *testing.T) {
	entered := make(chan struct{})
	var hits atomic.Int32
	release := make(chan struct{})
	canceled := make(chan struct{}, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		default:
			if hits.Add(1) == 1 {
				close(entered)
				<-canceled
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// Let the first response outlive Configure if retirement does not cancel it.
	server.Config.WriteTimeout = 0
	transport := server.Client().Transport.(*http.Transport)
	transport.ResponseHeaderTimeout = 0
	defer server.CloseClientConnections()
	d := newWithClient(server.Client(), []time.Duration{time.Millisecond, time.Millisecond})
	defer d.Close()
	if _, err := d.TryEmit("client.updated", nil); err != DeliveryDisabled {
		t.Fatalf("disabled TryEmit = %v", err)
	}
	d.Configure(Config{Enabled: true, URL: server.URL + "/original?token=original-secret"})
	id, err := d.TryEmit("client.updated", map[string]string{"id": "first"})
	if err != nil || !strings.HasPrefix(id, "evt_") {
		t.Fatalf("first admission = %q, %v", id, err)
	}
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("first request did not start")
	}
	d.Configure(Config{Enabled: true, URL: server.URL + "/replacement?token=replacement-secret"})
	close(canceled)
	_, _ = d.TryEmit("client.deleted", map[string]string{"id": "second"})
	status := waitStatus(t, d, func(s Status) bool { return s.Queued == 2 && s.Delivered+s.Failed == 1 })
	close(release)
	if status.Dropped != 0 || status.Delivered == 0 || (status.Failed == 1 && status.LastError != "HTTP 503") || hits.Load() == 0 {
		t.Fatalf("finished old request has one accounting outcome; new request may still be pending: hits=%d status=%+v", hits.Load(), status)
	}
	if terminal := waitStatus(t, d, func(s Status) bool { return s.Queued == 2 && s.Delivered+s.Failed == 2 }); terminal.Failed != 0 || terminal.LastError != "" {
		t.Fatalf("replacement response must succeed after old request count: %+v", terminal)
	}
	d.Configure(Config{Enabled: false, URL: server.URL + "/replacement"})
	// The client returns promptly even if a handler has not yet unwound.
	if _, err := d.TryEmit("client.updated", nil); err != DeliveryDisabled {
		t.Fatalf("disabled replacement = %v", err)
	}
	d.Close()
	d.mu.Lock()
	d.status.Enabled = true
	d.mu.Unlock()
	if _, err := d.TryEmit("client.updated", nil); err != DeliveryClosed {
		t.Fatalf("shutdown TryEmit = %v", err)
	}
	// Admission must not block on the single worker; full queues reject both
	// Emit and TryEmit and account for each rejected event exactly once.
	blockerEnters := make(chan struct{}, 1)
	blockerRelease := make(chan struct{})
	blocker := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		blockerEnters <- struct{}{}
		<-blockerRelease
		w.WriteHeader(http.StatusNoContent)
	}))
	defer blocker.Close()
	blocked := newWithClient(blocker.Client(), []time.Duration{time.Millisecond})
	defer blocked.Close()
	blocked.Configure(Config{Enabled: true, URL: blocker.URL})
	if !blocked.Emit("notifications.test", nil) {
		t.Fatal("test receiver did not admit the blocking event")
	}
	<-blockerEnters
	for n := 0; n < queueCapacity; n++ {
		if _, err := blocked.TryEmit("notifications.test", nil); err != nil {
			t.Fatalf("queue %d: %v", n, err)
		}
	}
	if _, err := blocked.TryEmit("notifications.test", nil); err != DeliveryQueueFull {
		t.Fatalf("full queue TryEmit = %v", err)
	}
	close(blockerRelease)
	if st := waitStatus(t, blocked, func(s Status) bool { return s.Delivered == 1 && s.Dropped == queueCapacity+1 }); st.Queued != 1+queueCapacity || st.Failed != 0 {
		t.Fatalf("full queue accounting: %+v", st)
	}

	// The fake sleep exposes the configured retry boundary for a key change.
	waiting := make(chan struct{})
	stable := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer stable.Close()
	wait := newWithClient(stable.Client(), []time.Duration{time.Hour})
	defer wait.Close()
	wait.sleep = func(ctx context.Context, _ time.Duration) bool {
		close(waiting)
		return sleepContext(ctx, time.Hour)
	}
	wait.Configure(Config{Enabled: true, URL: stable.URL + "/one", SigningSecret: strings.Repeat("A", 32)})
	if !wait.Emit("notifications.test", map[string]string{"message": "first"}) {
		t.Fatal("retry event not admitted")
	}
	select {
	case <-waiting:
	case <-time.After(4 * time.Second):
		t.Fatal("retry backoff did not start")
	}
	// Keep unchanged policy and counters intact. A key rotation interrupts
	// the delayed attempt and drops queued entries signed with A.
	wait.Configure(Config{Enabled: true, URL: stable.URL + "/one", SigningSecret: strings.Repeat("A", 32)})
	if st := wait.Status(); st.Queued != 1 || st.Failed != 0 || st.Dropped != 0 {
		t.Fatalf("no-op retry policy change affected work: %+v", st)
	}
	wait.Configure(Config{Enabled: true, URL: stable.URL + "/one", SigningSecret: strings.Repeat("B", 32)})
	wait.Configure(Config{Enabled: true, URL: stable.URL + "/two", SigningSecret: strings.Repeat("C", 32)})
	if st := wait.Status(); st.Queued != 1 || st.Failed != 0 || st.Dropped != 1 {
		t.Fatalf("rotation did not retire the retry: %+v", st)
	}
}

func TestNotificationDialerRejectsSpecialPurposeAddresses(t *testing.T) {
	for _, raw := range []string{
		"0.0.0.0", "10.0.0.1", "100.64.0.1", "127.0.0.1", "169.254.1.1",
		"192.0.2.1", "198.18.0.1", "224.0.0.1", "255.255.255.255",
		"::", "::1", "::ffff:127.0.0.1", "64:ff9b::1", "100::1",
		"2001::1", "2001:db8::1", "2002::1", "2620:4f:8000::1",
		"3fff::1", "5f00::1", "fc00::1", "fe80::1", "fec0::1", "ff02::1",
	} {
		if isPublicIP(net.ParseIP(raw)) {
			t.Errorf("special-purpose address %s passed the webhook dial guard", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if !isPublicIP(net.ParseIP(raw)) {
			t.Errorf("public address %s was rejected by the webhook dial guard", raw)
		}
	}
}
