package panel

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
	"github.com/LegspCpd/lc/internal/notify"
)

type recordedEvent struct {
	kind string
	data map[string]string
}

// recordingNotifier implements the dashboard's delivery boundary without
// network I/O. The real dispatcher has its own retry, timeout and SSRF tests.
type recordingNotifier struct {
	mu     sync.Mutex
	cfg    notify.Config
	status notify.Status
	events []recordedEvent
	full   bool
	closed bool
}

func (n *recordingNotifier) Configure(cfg notify.Config) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cfg = cfg
	n.status.Enabled = cfg.Enabled && cfg.URL != ""
	n.status.Configured = cfg.URL != ""
	n.status.SignatureConfigured = cfg.SigningSecret != ""
	n.status.Endpoint = ""
	if cfg.URL != "" {
		n.status.Endpoint = "configured"
		if u, err := url.Parse(cfg.URL); err == nil && u.Scheme != "" && u.Host != "" {
			n.status.Endpoint = u.Scheme + "://" + u.Host + "/…"
		}
	}
}

func (n *recordingNotifier) Emit(kind string, data map[string]string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !n.status.Enabled || n.closed {
		return false
	}
	if n.full {
		n.status.Dropped++
		return false
	}
	copyData := make(map[string]string, len(data))
	for k, v := range data {
		copyData[k] = v
	}
	n.events = append(n.events, recordedEvent{kind: kind, data: copyData})
	n.status.Queued++
	return true
}

func (n *recordingNotifier) Status() notify.Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status
}

func (n *recordingNotifier) Close() {
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
}

func (n *recordingNotifier) snapshot() (notify.Config, []recordedEvent) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.cfg, append([]recordedEvent(nil), n.events...)
}

func installRecorder(api *testAPI) *recordingNotifier {
	api.t.Helper()
	api.app.notify.Close()
	rec := &recordingNotifier{}
	api.app.notify = rec
	return rec
}

func notificationStatus(t *testing.T, body []byte) notify.Status {
	t.Helper()
	resp := decodeBody[notificationsResponse](t, body)
	return resp.Notifications
}

func eventOfType(t *testing.T, events []recordedEvent, kind string) recordedEvent {
	t.Helper()
	for _, event := range events {
		if event.kind == kind {
			return event
		}
	}
	t.Fatalf("event %q was not emitted; got %+v", kind, events)
	return recordedEvent{}
}

func TestNotificationSettingsAPI(t *testing.T) {
	dir := t.TempDir()
	api := newTestAPI(t, dir)
	rec := installRecorder(api)

	if status, _, _ := api.request(http.MethodGet, "/api/notifications", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated notification read = %d", status)
	}
	if status, _, _ := api.request(http.MethodPost, "/api/notifications/test", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated test notification = %d", status)
	}
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}

	status, _, body := api.request(http.MethodGet, "/api/notifications", nil)
	if status != http.StatusOK || notificationStatus(t, body).Configured {
		t.Fatalf("initial notification settings: %d %s", status, body)
	}
	for _, payload := range []map[string]any{
		{},
		{"enabled": true},
		{"url": ""},
		{"url": "http://hooks.example.test/hook"},
		{"url": "https://127.0.0.1/hook"},
		{"url": "https://hooks.example.test/hook", "clear_url": true, "enabled": false},
		{"signing_secret": "short-secret-never-echoed"},
		{"signing_secret": strings.Repeat("x", 31)},
		{"signing_secret": strings.Repeat("x", 257)},
		{"signing_secret": strings.Repeat("x", 16) + "\n" + strings.Repeat("x", 16)},
		{"signing_secret": strings.Repeat("s", 32), "clear_signing_secret": true},
		{"clear_signing_secret": true, "enabled": false},
		{"clear_url": true, "signing_secret": strings.Repeat("s", 32)},
		{"clear_url": true, "clear_signing_secret": true},
		{"enabled": true, "url": "https://hooks.example.test/hook", "unexpected": true},
	} {
		if status, _, _ = api.request(http.MethodPut, "/api/notifications", payload); status != http.StatusBadRequest {
			t.Fatalf("invalid notification update %v = %d", payload, status)
		}
	}
	if cfg, events := rec.snapshot(); cfg != (notify.Config{}) || len(events) != 0 {
		t.Fatalf("rejected updates reached notifier: cfg=%+v events=%+v", cfg, events)
	}
	if status, _, _ := api.request(http.MethodPost, "/api/notifications/test", nil); status != http.StatusConflict {
		t.Fatalf("test while disabled = %d, want 409", status)
	}

	const secretURL = "https://hooks.example.test/services/private-route?token=top-secret-webhook-token"
	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"enabled": true, "url": secretURL})
	if status != http.StatusOK {
		t.Fatalf("enable notifications: %d %s", status, body)
	}
	if strings.Contains(string(body), "top-secret") || strings.Contains(string(body), "private-route") {
		t.Fatalf("notification response leaked write-only URL: %s", body)
	}
	got := notificationStatus(t, body)
	if !got.Enabled || !got.Configured || got.Endpoint != "https://hooks.example.test/…" {
		t.Fatalf("unexpected enabled status: %+v", got)
	}
	if cfg, _ := rec.snapshot(); !cfg.Enabled || cfg.URL != secretURL {
		t.Fatalf("dispatcher config = %+v, want enabled normalized URL", cfg)
	}
	persisted := api.app.store.snapshot().Notifications
	if !persisted.Enabled || persisted.URL != secretURL {
		t.Fatalf("persisted notifications = %+v", persisted)
	}

	const signingKey = "hmac-key-0123456789abcdef0123456789abcdef"
	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"signing_secret": " \t" + signingKey + "\r\n"})
	if status != http.StatusOK {
		t.Fatalf("configure signing key: %d %s", status, body)
	}
	if strings.Contains(string(body), signingKey) {
		t.Fatalf("notification response leaked write-only signing secret: %s", body)
	}
	got = notificationStatus(t, body)
	if !got.Enabled || !got.Configured || !got.SignatureConfigured {
		t.Fatalf("signed webhook status = %+v", got)
	}
	if cfg, _ := rec.snapshot(); cfg.SigningSecret != signingKey {
		t.Fatal("normalized signing secret did not reach dispatcher")
	}
	persisted = api.app.store.snapshot().Notifications
	if !persisted.Enabled || persisted.URL != secretURL || persisted.SigningSecret != signingKey {
		t.Fatal("signed webhook settings were not persisted with normalized key")
	}

	// The durable choice is loaded when a fresh app starts. This app uses the
	// real dispatcher; no event is emitted merely by reading its status.
	restarted := newTestAPI(t, dir)
	live := restarted.app.notify.Status()
	if !live.Enabled || !live.Configured || live.Endpoint != "https://hooks.example.test/…" || strings.Contains(live.Endpoint, "top-secret") {
		t.Fatalf("restarted dispatcher status = %+v", live)
	}
	if !live.SignatureConfigured {
		t.Fatal("restart lost the persisted signing-key choice")
	}

	status, _, body = api.request(http.MethodPost, "/api/notifications/test", nil)
	if status != http.StatusAccepted {
		t.Fatalf("test notification: %d %s", status, body)
	}
	if got = notificationStatus(t, body); got.Queued != 1 {
		t.Fatalf("test notification was not queued: %+v", got)
	}
	_, events := rec.snapshot()
	testEvent := eventOfType(t, events, "notifications.test")
	if !reflect.DeepEqual(testEvent.data, map[string]string{"message": "Test notification from the LC control plane", "version": "test"}) {
		t.Fatalf("test event data = %v", testEvent.data)
	}

	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"enabled": false})
	if status != http.StatusOK {
		t.Fatalf("disable notifications: %d %s", status, body)
	}
	if got = notificationStatus(t, body); got.Enabled || !got.Configured || got.Endpoint == "" {
		t.Fatalf("disable should retain destination but stop delivery: %+v", got)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/notifications/test", nil); status != http.StatusConflict {
		t.Fatalf("test while disabled = %d, want 409", status)
	}
	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"enabled": true})
	if status != http.StatusOK || !notificationStatus(t, body).Enabled {
		t.Fatalf("re-enable with stored URL: %d %s", status, body)
	}
	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"clear_signing_secret": true})
	if status != http.StatusOK {
		t.Fatalf("clear signing key: %d %s", status, body)
	}
	got = notificationStatus(t, body)
	if !got.Enabled || !got.Configured || got.SignatureConfigured {
		t.Fatalf("clearing signature should retain destination and delivery: %+v", got)
	}
	if cfg, _ := rec.snapshot(); !cfg.Enabled || cfg.URL != secretURL || cfg.SigningSecret != "" {
		t.Fatalf("cleared signing key left stale dispatcher state: %+v", cfg)
	}
	if persisted = api.app.store.snapshot().Notifications; persisted.SigningSecret != "" || persisted.URL != secretURL {
		t.Fatalf("clearing signature altered unrelated settings or retained key: %+v", persisted)
	}
	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"signing_secret": signingKey})
	if status != http.StatusOK || !notificationStatus(t, body).SignatureConfigured {
		t.Fatalf("restore signing key for clear_url check: %d %s", status, body)
	}
	rec.mu.Lock()
	rec.full = true
	rec.mu.Unlock()
	if status, _, _ = api.request(http.MethodPost, "/api/notifications/test", nil); status != http.StatusServiceUnavailable {
		t.Fatalf("full queue status = %d, want 503", status)
	}
	rec.mu.Lock()
	rec.full = false
	rec.mu.Unlock()

	status, _, body = api.request(http.MethodPut, "/api/notifications", map[string]any{"clear_url": true})
	if status != http.StatusOK {
		t.Fatalf("clear notifications: %d %s", status, body)
	}
	if got = notificationStatus(t, body); got.Enabled || got.Configured || got.Endpoint != "" {
		t.Fatalf("cleared status = %+v", got)
	}
	if persisted = api.app.store.snapshot().Notifications; persisted != (NotificationSettings{}) {
		t.Fatalf("cleared settings persisted as %+v", persisted)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("panel.json permissions = %v, want 0600", info.Mode().Perm())
	}
	var onDisk State
	if err = json.Unmarshal(raw, &onDisk); err != nil || onDisk.Notifications != (NotificationSettings{}) {
		t.Fatalf("cleared notification setting on disk: %+v, %v", onDisk.Notifications, err)
	}
}

func TestClientAndTransportEvents(t *testing.T) {
	api := newTestAPI(t, t.TempDir())
	rec := installRecorder(api)
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	if status, _, body := api.request(http.MethodPut, "/api/notifications", map[string]any{
		"enabled": true, "url": "https://hooks.example.test/hook",
	}); status != http.StatusOK {
		t.Fatalf("configure notifications: %d %s", status, body)
	}

	status, _, body := api.request(http.MethodPost, "/api/clients", map[string]any{"name": "Laptop"})
	if status != http.StatusCreated {
		t.Fatalf("create client: %d %s", status, body)
	}
	created := decodeBody[createdResponse](t, body)
	if created.Client.ID == "" || created.Seed == "" {
		t.Fatalf("incomplete created response: %+v", created)
	}

	status, _, body = api.request(http.MethodPatch, "/api/clients/"+created.Client.ID, map[string]any{"name": "Travel laptop", "enabled": false})
	if status != http.StatusOK {
		t.Fatalf("update client: %d %s", status, body)
	}
	// Re-applying identical values is not a lifecycle change.
	if status, _, body = api.request(http.MethodPatch, "/api/clients/"+created.Client.ID, map[string]any{"name": "Travel laptop", "enabled": false}); status != http.StatusOK {
		t.Fatalf("idempotent update: %d %s", status, body)
	}
	status, _, body = api.request(http.MethodPost, "/api/clients/"+created.Client.ID+"/rotate", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("rotate client: %d %s", status, body)
	}
	rotated := decodeBody[createdResponse](t, body)
	if rotated.Client.ID == "" || rotated.Client.ID == created.Client.ID || rotated.Client.Name != "Travel laptop" {
		t.Fatalf("unexpected rotation: %+v", rotated.Client)
	}
	if status, _, body = api.request(http.MethodDelete, "/api/clients/"+rotated.Client.ID, nil); status != http.StatusNoContent {
		t.Fatalf("delete client: %d %s", status, body)
	}
	// A rejected operation must not produce a notification.
	if status, _, _ = api.request(http.MethodDelete, "/api/clients/"+rotated.Client.ID, nil); status != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", status)
	}

	selection := lc.TransportConfig{Mode: lc.TransportWS, Path: "/events/stream", Fingerprint: lc.FingerprintChrome, PaddingBlocks: 12, IdleCoverMS: 30000}
	if status, _, body = api.request(http.MethodPut, "/api/transport", map[string]any{"transport": selection}); status != http.StatusOK {
		t.Fatalf("update transport: %d %s", status, body)
	}
	if status, _, body = api.request(http.MethodPut, "/api/transport", map[string]any{"transport": lc.TransportConfig{Mode: "invalid"}}); status != http.StatusBadRequest {
		t.Fatalf("invalid transport = %d, want 400 (%s)", status, body)
	}

	_, events := rec.snapshot()
	kinds := make([]string, 0, len(events))
	for _, event := range events {
		kinds = append(kinds, event.kind)
	}
	wantKinds := []string{"client.created", "client.updated", "client.rotated", "client.deleted", "transport.updated"}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatalf("event sequence = %v, want %v", kinds, wantKinds)
	}
	createEvent := eventOfType(t, events, "client.created")
	if !reflect.DeepEqual(createEvent.data, map[string]string{"id": created.Client.ID, "name": "Laptop"}) {
		t.Fatalf("created event = %v", createEvent.data)
	}
	if got := eventOfType(t, events, "client.updated").data; !reflect.DeepEqual(got, map[string]string{
		"id": created.Client.ID, "name": "Travel laptop", "enabled": "false", "changed": "name,enabled",
	}) {
		t.Fatalf("updated event = %v", got)
	}
	if got := eventOfType(t, events, "client.rotated").data; !reflect.DeepEqual(got, map[string]string{
		"id": rotated.Client.ID, "previous_id": created.Client.ID, "name": "Travel laptop",
	}) {
		t.Fatalf("rotated event = %v", got)
	}
	if got := eventOfType(t, events, "client.deleted").data; !reflect.DeepEqual(got, map[string]string{
		"id": rotated.Client.ID, "name": "Travel laptop",
	}) {
		t.Fatalf("deleted event = %v", got)
	}
	if got := eventOfType(t, events, "transport.updated").data; !reflect.DeepEqual(got, map[string]string{
		"mode": "ws", "fingerprint": "chrome", "padding_blocks": "12", "idle_cover_ms": "30000",
	}) {
		t.Fatalf("transport event = %v", got)
	}
	// The randomized stream path is part of the connection secret and must not
	// be copied to a third-party webhook either.
	for _, event := range events {
		for _, value := range event.data {
			if strings.Contains(value, selection.Path) {
				t.Fatalf("event %q leaked the stream path: %v", event.kind, event.data)
			}
		}
	}
	// Notifications contain no key material, even though the create/rotate
	// responses legitimately returned the one-time private key seed.
	for _, event := range events {
		for _, value := range event.data {
			if strings.Contains(value, created.Seed) || strings.Contains(value, rotated.Seed) || strings.Contains(value, created.Client.PublicKey) || strings.Contains(value, rotated.Client.PublicKey) {
				t.Fatalf("event %q leaked identity material: %v", event.kind, event.data)
			}
		}
	}
}
