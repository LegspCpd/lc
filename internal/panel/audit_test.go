package panel

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

type expectedAudit struct {
	action, method, path, actor, operator, role string
	status                                      int
}

func TestAdministratorMutationAuditLifecycle(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	installRecorder(root)
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Viewer Secret! Audit 2026"
		adminPassword  = "Named Admin Secret! Audit 2026"
		sparePassword  = "Spare Viewer Secret! Audit 2026"
		webhookSecret  = "https://hooks.example.test/services/audit?token=top-secret-webhook-token"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}

	readAudit := func(api *testAPI) (auditHistoryResponse, []byte) {
		t.Helper()
		status, _, body := api.request(http.MethodGet, "/api/audit", nil)
		if status != http.StatusOK {
			t.Fatalf("read audit: %d %s", status, body)
		}
		return decodeBody[auditHistoryResponse](t, body), body
	}
	initial, raw := readAudit(root)
	if initial.Capacity != maxAuditEvents || initial.TotalRecorded != 0 || initial.Events == nil || len(initial.Events) != 0 {
		t.Fatalf("initial audit: %s", raw)
	}
	if !strings.Contains(string(raw), `"events":[]`) {
		t.Fatalf("empty history must be a JSON array: %s", raw)
	}

	// Reads, setup, unauthenticated attempts and rejected inputs are not
	// mutations and must not advance the trail.
	anonymous := operatorActor(t, root, "")
	if status, _, _ := anonymous.request(http.MethodGet, "/api/audit", nil); status != http.StatusUnauthorized {
		t.Fatalf("anonymous audit read = %d", status)
	}
	if status, _, _ := anonymous.request(http.MethodPost, "/api/clients", map[string]any{"name": "Not Created"}); status != http.StatusUnauthorized {
		t.Fatalf("anonymous client create = %d", status)
	}
	if status, _, _ := root.request(http.MethodPost, "/api/clients", map[string]any{"name": ""}); status != http.StatusBadRequest {
		t.Fatalf("invalid client create = %d", status)
	}
	if status, _, _ := root.request(http.MethodGet, "/api/clients", nil); status != http.StatusOK {
		t.Fatalf("client list = %d", status)
	}
	if got, _ := readAudit(root); got.TotalRecorded != 0 {
		t.Fatalf("non-mutations advanced audit: %+v", got)
	}

	want := make([]expectedAudit, 0, 16)
	record := func(action, method, path, actor, operator, role string, status int) {
		want = append(want, expectedAudit{action, method, path, actor, operator, role, status})
	}
	rootActor := expectedAudit{actor: "Primary administrator", role: operatorRoleAdmin}

	// Every administrator mutation route is exercised through the real HTTP
	// handler so status codes and response buffering are covered as well.
	status, _, body := root.request(http.MethodPost, "/api/clients", map[string]any{"name": "Audit Phone"})
	if status != http.StatusCreated {
		t.Fatalf("create client: %d %s", status, body)
	}
	c1 := decodeBody[createdResponse](t, body)
	secrets := []string{c1.Seed, c1.Client.PublicKey}
	record("client.create", http.MethodPost, "/api/clients", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodPost, "/api/clients/"+c1.Client.ID+"/rotate", nil)
	if status != http.StatusOK {
		t.Fatalf("rotate client: %d %s", status, body)
	}
	c1rotated := decodeBody[createdResponse](t, body)
	secrets = append(secrets, c1rotated.Seed, c1rotated.Client.PublicKey)
	record("client.rotate", http.MethodPost, "/api/clients/"+c1.Client.ID+"/rotate", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodPost, "/api/clients/"+c1rotated.Client.ID+"/reset-traffic", nil)
	if status != http.StatusOK {
		t.Fatalf("reset traffic: %d %s", status, body)
	}
	record("client.reset_traffic", http.MethodPost, "/api/clients/"+c1rotated.Client.ID+"/reset-traffic", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodPatch, "/api/clients/"+c1rotated.Client.ID, map[string]any{"name": "Audit Phone Renamed"})
	if status != http.StatusOK {
		t.Fatalf("update client: %d %s", status, body)
	}
	record("client.update", http.MethodPatch, "/api/clients/"+c1rotated.Client.ID, rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodDelete, "/api/clients/"+c1rotated.Client.ID, nil)
	if status != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("delete client: %d %s", status, body)
	}
	record("client.delete", http.MethodDelete, "/api/clients/"+c1rotated.Client.ID, rootActor.actor, rootActor.operator, rootActor.role, status)

	createNamed := func(name, password string) operatorDTO {
		t.Helper()
		code, _, payload := root.request(http.MethodPost, "/api/operators", operatorCreateRequest{Name: name, Role: operatorRoleViewer, Password: password})
		if code != http.StatusCreated {
			t.Fatalf("create operator %q: %d %s", name, code, payload)
		}
		created := decodeBody[operatorEnvelope](t, payload).Operator
		record("operator.create", http.MethodPost, "/api/operators", rootActor.actor, rootActor.operator, rootActor.role, code)
		return created
	}
	viewer := createNamed("Audit Viewer", viewerPassword)
	admin := createNamed("Audit Administrator", adminPassword)
	spare := createNamed("Spare Audit Viewer", sparePassword)
	// Give the named administrator the admin role through the update API.
	status, _, body = root.request(http.MethodPatch, "/api/operators/"+admin.ID, map[string]any{"role": operatorRoleAdmin})
	if status != http.StatusOK {
		t.Fatalf("promote named administrator: %d %s", status, body)
	}
	record("operator.update", http.MethodPatch, "/api/operators/"+admin.ID, rootActor.actor, rootActor.operator, rootActor.role, status)

	viewerAPI, login, _ := operatorLogin(t, root, viewer.Name, viewerPassword)
	if login.Role != operatorRoleViewer {
		t.Fatalf("viewer login: %+v", login)
	}
	if code, _, _ := viewerAPI.request(http.MethodGet, "/api/audit", nil); code != http.StatusForbidden {
		t.Fatalf("viewer audit read = %d", code)
	}
	if code, _, _ := viewerAPI.request(http.MethodPost, "/api/clients", map[string]any{"name": "Viewer Must Not Create"}); code != http.StatusForbidden {
		t.Fatalf("viewer client create = %d", code)
	}

	adminAPI, login, _ := operatorLogin(t, root, admin.Name, adminPassword)
	if login.Role != operatorRoleAdmin || login.Name != admin.Name {
		t.Fatalf("named admin login: %+v", login)
	}
	if got, _ := readAudit(adminAPI); got.TotalRecorded != uint64(len(want)) {
		t.Fatalf("named administrator cannot read current trail: %+v", got)
	}
	status, _, body = adminAPI.request(http.MethodPost, "/api/clients", map[string]any{"name": "Named Admin Created"})
	if status != http.StatusCreated {
		t.Fatalf("named admin create client: %d %s", status, body)
	}
	c2 := decodeBody[createdResponse](t, body)
	secrets = append(secrets, c2.Seed, c2.Client.PublicKey)
	record("client.create", http.MethodPost, "/api/clients", admin.Name, admin.ID, operatorRoleAdmin, status)

	selection := lc.TransportConfig{Mode: lc.TransportWS, Path: "/v2/audit-stream", Fingerprint: lc.FingerprintChrome, PaddingBlocks: 17, IdleCoverMS: 30000}
	status, _, body = root.request(http.MethodPut, "/api/transport", map[string]any{"transport": selection})
	if status != http.StatusOK {
		t.Fatalf("update transport: %d %s", status, body)
	}
	record("transport.update", http.MethodPut, "/api/transport", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodPut, "/api/notifications", map[string]any{"enabled": true, "url": webhookSecret})
	if status != http.StatusOK {
		t.Fatalf("update notifications: %d %s", status, body)
	}
	record("notifications.update", http.MethodPut, "/api/notifications", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodPost, "/api/notifications/test", nil)
	if status != http.StatusAccepted {
		t.Fatalf("test notifications: %d %s", status, body)
	}
	record("notifications.test", http.MethodPost, "/api/notifications/test", rootActor.actor, rootActor.operator, rootActor.role, status)

	status, _, body = root.request(http.MethodDelete, "/api/operators/"+spare.ID, nil)
	if status != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("delete spare operator: %d %s", status, body)
	}
	record("operator.delete", http.MethodDelete, "/api/operators/"+spare.ID, rootActor.actor, rootActor.operator, rootActor.role, status)

	got, raw := readAudit(root)
	if got.TotalRecorded != uint64(len(want)) || len(got.Events) != len(want) {
		t.Fatalf("audit totals: got total=%d retained=%d want=%d\n%s", got.TotalRecorded, len(got.Events), len(want), raw)
	}
	// API history is newest-first; expected entries are in commit order.
	for i, expected := range want {
		event := got.Events[len(got.Events)-1-i]
		if event.Sequence != uint64(i+1) || event.Action != expected.action || event.Method != expected.method ||
			event.Path != expected.path || event.Actor != expected.actor || event.Operator != expected.operator ||
			event.Role != expected.role || event.Status != expected.status {
			t.Fatalf("event %d = %+v, want %+v", i+1, event, expected)
		}
		if event.Timestamp.IsZero() || event.Timestamp.Location() != time.UTC || event.Timestamp.After(time.Now().Add(time.Minute)) {
			t.Fatalf("event %d has invalid UTC timestamp: %v", i+1, event.Timestamp)
		}
	}
	for _, secret := range append(secrets, rootPassword, viewerPassword, adminPassword, sparePassword, webhookSecret, "top-secret-webhook-token") {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("audit API exposed request/response secret %q", secret)
		}
	}

	// Reloading the store from disk verifies durability and retention order.
	reloaded, err := newStore(dir)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	events, capacity, total := reloaded.auditHistory()
	if capacity != maxAuditEvents || total != got.TotalRecorded || len(events) != len(got.Events) {
		t.Fatalf("reloaded audit: capacity=%d total=%d retained=%d", capacity, total, len(events))
	}
	for i := range events {
		if events[i] != got.Events[i] {
			t.Fatalf("reloaded event %d = %+v, want %+v", i, events[i], got.Events[i])
		}
	}
}

func TestAuditHistoryBoundedMonotonicAndDurable(t *testing.T) {
	dir := t.TempDir()
	store, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Bootstrap normally initializes the file before any API request. This
	// low-level fixture starts from that persisted format version directly.
	store.state.Version = stateVersion
	for i := 0; i < maxAuditEvents+7; i++ {
		at := time.Date(2026, 12, 30, 10, 0, i, 0, time.FixedZone("test", 8*3600))
		saved, err := store.appendAudit(AuditEvent{Timestamp: at, Actor: "operator", Role: operatorRoleAdmin, Action: "test", Method: http.MethodPost, Path: "/api/test", Status: http.StatusOK})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if saved.Sequence != uint64(i+1) || saved.Timestamp.Location() != time.UTC {
			t.Fatalf("append %d sequence/time = %d/%v", i, saved.Sequence, saved.Timestamp)
		}
	}
	history, capacity, total := store.auditHistory()
	if capacity != maxAuditEvents || total != uint64(maxAuditEvents+7) || len(history) != maxAuditEvents {
		t.Fatalf("history capacity=%d total=%d len=%d", capacity, total, len(history))
	}
	if history[0].Sequence != total || history[len(history)-1].Sequence != 8 {
		t.Fatalf("history bounds = %d..%d, want %d..8", history[0].Sequence, history[len(history)-1].Sequence, total)
	}
	// A copy obtained through snapshot, reset, or normal API reads cannot
	// modify the store's retained records.
	snapshot := store.snapshot()
	snapshot.Audit[0].Action = "forged"
	if again, _, _ := store.auditHistory(); again[0].Action == "forged" {
		t.Fatal("audit history aliased an internal slice")
	}

	reopened, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	durable, _, durableTotal := reopened.auditHistory()
	if durableTotal != total || len(durable) != len(history) {
		t.Fatalf("durable totals: %d/%d", durableTotal, len(durable))
	}
	for i := range history {
		if durable[i] != history[i] {
			t.Fatalf("durable event %d differs: %+v != %+v", i, durable[i], history[i])
		}
	}
	next, err := reopened.appendAudit(AuditEvent{Actor: "operator", Action: "next", Method: http.MethodPost, Path: "/api/test", Status: http.StatusOK})
	if err != nil {
		t.Fatal(err)
	}
	if next.Sequence != total+1 {
		t.Fatalf("sequence reused after reload/eviction: got %d, want %d", next.Sequence, total+1)
	}
}

func TestAuditAppendFailureRestoresRingAndSequence(t *testing.T) {
	dir := t.TempDir()
	store, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.state.Version = stateVersion
	first, err := store.appendAudit(AuditEvent{Actor: "root", Role: operatorRoleAdmin, Action: "first", Method: http.MethodPost, Path: "/api/first", Status: http.StatusOK})
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.path = filepath.Join(blocker, "panel.json")
	if _, err := store.appendAudit(AuditEvent{Actor: "root", Role: operatorRoleAdmin, Action: "must not persist", Method: http.MethodPost, Path: "/api/fail", Status: http.StatusOK}); err == nil {
		t.Fatal("append with an unusable path unexpectedly succeeded")
	}
	history, _, total := store.auditHistory()
	if total != 1 || len(history) != 1 || history[0] != first {
		t.Fatalf("failed append changed in-memory history: total=%d events=%+v", total, history)
	}
	store.path = filepath.Join(dir, "panel.json")
	next, err := store.appendAudit(AuditEvent{Actor: "root", Role: operatorRoleAdmin, Action: "second", Method: http.MethodPost, Path: "/api/second", Status: http.StatusOK})
	if err != nil {
		t.Fatal(err)
	}
	if next.Sequence != 2 {
		t.Fatalf("failed append consumed sequence: got %d, want 2", next.Sequence)
	}
	raw, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	var persisted State
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatal(err)
	}
	if persisted.AuditLastSequence != 2 || len(persisted.Audit) != 2 || persisted.Audit[1].Action != "second" {
		t.Fatalf("persisted audit = %+v", persisted.Audit)
	}
}
