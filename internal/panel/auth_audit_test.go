package panel

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAuthAuditHistoryBoundedMonotonicAndDurable(t *testing.T) {
	dir := t.TempDir()
	store, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.state.Version = stateVersion
	for i := 0; i < maxAuthAuditEvents+7; i++ {
		at := time.Date(2026, 12, 31, 10, 0, i, 0, time.FixedZone("test", 8*3600))
		outcome := authAuditOutcomeFailure
		if i%2 == 0 {
			outcome = authAuditOutcomeSuccess
		}
		saved, err := store.appendAuthAudit(AuthAuditEvent{Timestamp: at, Outcome: outcome, Name: "operator", Method: http.MethodPost, Path: authAuditLoginPath, Status: http.StatusOK})
		if err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
		if saved.Sequence != uint64(i+1) || saved.Timestamp.Location() != time.UTC {
			t.Fatalf("append %d sequence/time = %d/%v", i, saved.Sequence, saved.Timestamp)
		}
	}
	history, capacity, total := store.authAuditHistory()
	if capacity != maxAuthAuditEvents || total != uint64(maxAuthAuditEvents+7) || len(history) != maxAuthAuditEvents {
		t.Fatalf("history capacity=%d total=%d len=%d", capacity, total, len(history))
	}
	if history[0].Sequence != total || history[len(history)-1].Sequence != 8 {
		t.Fatalf("history bounds = %d..%d, want %d..8", history[0].Sequence, history[len(history)-1].Sequence, total)
	}
	// The sign-in ring and the mutation trail have independent bounds and
	// sequence spaces: flooding failures must never evict change records.
	if events, _, mutationTotal := store.auditHistory(); mutationTotal != 0 || len(events) != 0 {
		t.Fatalf("sign-in attempts reached mutation audit: total=%d events=%+v", mutationTotal, events)
	}
	snapshot := store.snapshot()
	snapshot.AuthAudit[0].Name = "forged"
	if again, _, _ := store.authAuditHistory(); again[0].Name == "forged" {
		t.Fatal("sign-in audit history aliased an internal slice")
	}
	reopened, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	durable, _, durableTotal := reopened.authAuditHistory()
	if durableTotal != total || len(durable) != len(history) {
		t.Fatalf("durable totals: %d/%d", durableTotal, len(durable))
	}
	for i := range history {
		if durable[i] != history[i] {
			t.Fatalf("durable event %d differs: %+v != %+v", i, durable[i], history[i])
		}
	}
	next, err := reopened.appendAuthAudit(AuthAuditEvent{Outcome: authAuditOutcomeFailure, Name: "next", Method: http.MethodPost, Path: authAuditLoginPath, Status: http.StatusUnauthorized})
	if err != nil {
		t.Fatal(err)
	}
	if next.Sequence != total+1 {
		t.Fatalf("sequence reused after reload/eviction: got %d, want %d", next.Sequence, total+1)
	}
}

func TestAuthAuditAppendFailureRestoresRingAndSequence(t *testing.T) {
	dir := t.TempDir()
	store, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.state.Version = stateVersion
	first, err := store.appendAuthAudit(AuthAuditEvent{Outcome: authAuditOutcomeFailure, Name: "first", Method: http.MethodPost, Path: authAuditLoginPath, Status: http.StatusUnauthorized})
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.path = filepath.Join(blocker, "panel.json")
	if _, err := store.appendAuthAudit(AuthAuditEvent{Outcome: authAuditOutcomeFailure, Name: "must not persist", Method: http.MethodPost, Path: authAuditLoginPath, Status: http.StatusUnauthorized}); err == nil {
		t.Fatal("append with an unusable path unexpectedly succeeded")
	}
	history, _, total := store.authAuditHistory()
	if total != 1 || len(history) != 1 || history[0] != first {
		t.Fatalf("failed append changed in-memory history: total=%d events=%+v", total, history)
	}
	store.path = filepath.Join(dir, "panel.json")
	next, err := store.appendAuthAudit(AuthAuditEvent{Outcome: authAuditOutcomeSuccess, Name: "second", Method: http.MethodPost, Path: authAuditLoginPath, Status: http.StatusOK})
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
	if persisted.AuthAuditLastSequence != 2 || len(persisted.AuthAudit) != 2 || persisted.AuthAudit[1].Name != "second" {
		t.Fatalf("persisted sign-in audit = %+v", persisted.AuthAudit)
	}
	if persisted.AuditLastSequence != 0 || len(persisted.Audit) != 0 {
		t.Fatalf("sign-in writes touched mutation audit: last=%d events=%+v", persisted.AuditLastSequence, persisted.Audit)
	}
}

func TestAuthAuditAttemptNameBoundsUntrustedInput(t *testing.T) {
	raw := " \x00 " + strings.Repeat("界", operatorNameMax+20) + "\r\nnext "
	got := authAuditAttemptName(raw)
	runes := []rune(got)
	if len(runes) != operatorNameMax {
		t.Fatalf("sanitized name length = %d, want %d", len(runes), operatorNameMax)
	}
	if strings.ContainsAny(got, "\x00\r\n") {
		t.Fatalf("sanitized name retained control characters: %q", got)
	}
	if got := authAuditAttemptName(" \t\n"); got != authAuditUnnamedAttempt {
		t.Fatalf("blank name = %q, want %q", got, authAuditUnnamedAttempt)
	}
	if got := authAuditAttemptName("ab\xffcd"); got != "ab\uFFFDcd" {
		t.Fatalf("invalid UTF-8 name = %q", got)
	}
}

func TestAuthAuditLoginOutcomesAndAdministratorOnlyRead(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Viewer Secret! Sign-in Audit 2027"
		wrongPassword  = "Never Persist This Wrong Secret! 2027"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	readHistory := func(api *testAPI) (authAuditHistoryResponse, []byte) {
		t.Helper()
		status, _, body := api.request(http.MethodGet, "/api/auth-audit", nil)
		if status != http.StatusOK {
			t.Fatalf("read sign-in audit: %d %s", status, body)
		}
		return decodeBody[authAuditHistoryResponse](t, body), body
	}
	initial, raw := readHistory(root)
	if initial.Capacity != maxAuthAuditEvents || initial.TotalRecorded != 0 || initial.Events == nil || len(initial.Events) != 0 {
		t.Fatalf("initial sign-in audit: %s", raw)
	}
	if !strings.Contains(string(raw), `"events":[]`) {
		t.Fatalf("empty sign-in history must be a JSON array: %s", raw)
	}
	anonymous := operatorActor(t, root, "")
	if status, _, _ := anonymous.request(http.MethodGet, "/api/auth-audit", nil); status != http.StatusUnauthorized {
		t.Fatalf("anonymous sign-in audit read = %d", status)
	}
	if got, _ := readHistory(root); got.TotalRecorded != 0 {
		t.Fatalf("rejected read advanced sign-in audit: %+v", got)
	}
	// Setup itself is not a sign-in attempt.
	if got, _ := readHistory(root); got.TotalRecorded != 0 {
		t.Fatalf("setup created a sign-in event: %+v", got)
	}

	status, _, body := root.request(http.MethodPost, "/api/operators", map[string]any{"name": "Audit Viewer", "role": operatorRoleViewer, "password": viewerPassword})
	if status != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", status, body)
	}
	created := decodeBody[operatorEnvelope](t, body)

	// 1. Primary administrator wrong password.
	if status, _, _ := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword}); status != http.StatusUnauthorized || anonymous.token != "" {
		t.Fatalf("wrong primary password: status=%d token=%q", status, anonymous.token)
	}
	// 2. Unknown operator with control characters in the attempted name.
	if status, _, _ := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Ghost\nOperator", Password: wrongPassword}); status != http.StatusUnauthorized || anonymous.token != "" {
		t.Fatalf("unknown operator: status=%d token=%q", status, anonymous.token)
	}
	// 3. Known operator with wrong password, then 4. the real named login.
	if status, _, _ := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Audit Viewer", Password: wrongPassword}); status != http.StatusUnauthorized || anonymous.token != "" {
		t.Fatalf("wrong viewer password: status=%d token=%q", status, anonymous.token)
	}
	viewer, login, _ := operatorLogin(t, root, "Audit Viewer", viewerPassword)
	if login.Name != "Audit Viewer" || login.Role != operatorRoleViewer || viewer.token == "" {
		t.Fatalf("viewer login response = %+v", login)
	}
	// Named viewers cannot read the sign-in history even with a live session.
	if status, _, _ := viewer.request(http.MethodGet, "/api/auth-audit", nil); status != http.StatusForbidden {
		t.Fatalf("viewer sign-in audit read = %d", status)
	}
	// A named administrator may read it and gets the same bounded view.
	const adminPassword = "Named Audit Administrator! 2027"
	if status, _, body := root.request(http.MethodPost, "/api/operators", map[string]any{"name": "Audit Admin", "role": operatorRoleAdmin, "password": adminPassword}); status != http.StatusCreated {
		t.Fatalf("create named admin: %d %s", status, body)
	}
	adminLogin, adminResp, _ := operatorLogin(t, root, "Audit Admin", adminPassword)
	if adminResp.Role != operatorRoleAdmin {
		t.Fatalf("named admin login response = %+v", adminResp)
	}
	// 5. A fresh primary administrator login; logout is deliberately not an
	// authentication outcome and must not create another row.
	primary := operatorActor(t, root, "")
	if status, _, body := primary.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: rootPassword}); status != http.StatusOK {
		t.Fatalf("primary login: %d %s", status, body)
	}
	if status, _, _ := primary.request(http.MethodPost, "/api/auth/logout", nil); status != http.StatusNoContent {
		t.Fatalf("logout = %d", status)
	}
	// 6. Named administrator success was recorded between the viewer and the
	// primary sign-in above.
	got, raw := readHistory(adminLogin)
	if got.TotalRecorded != 6 || len(got.Events) != 6 || got.Capacity != maxAuthAuditEvents {
		t.Fatalf("sign-in history: total=%d retained=%d capacity=%d raw=%s", got.TotalRecorded, len(got.Events), got.Capacity, raw)
	}
	type expectedAuth struct {
		outcome, name, operator, role string
		status                        int
	}
	want := []expectedAuth{
		{authAuditOutcomeFailure, authAuditPrimaryName, "", "", http.StatusUnauthorized},
		{authAuditOutcomeFailure, "Ghost Operator", "", "", http.StatusUnauthorized},
		{authAuditOutcomeFailure, "Audit Viewer", "", "", http.StatusUnauthorized},
		{authAuditOutcomeSuccess, "Audit Viewer", created.Operator.ID, operatorRoleViewer, http.StatusOK},
		{authAuditOutcomeSuccess, "Audit Admin", "", operatorRoleAdmin, http.StatusOK},
		{authAuditOutcomeSuccess, authAuditPrimaryName, "", operatorRoleAdmin, http.StatusOK},
	}
	var namedAdminID string
	for i, expected := range want {
		event := got.Events[len(got.Events)-1-i]
		operator := expected.operator
		if i == 4 {
			// The named administrator record was not decoded above; its ID is
			// carried only by the sign-in event and must be non-empty.
			if event.Operator == "" {
				t.Fatalf("named admin event lacks operator record ID: %+v", event)
			}
			namedAdminID = event.Operator
		} else if event.Operator != operator {
			t.Fatalf("event %d operator = %q, want %q", i+1, event.Operator, operator)
		}
		if event.Sequence != uint64(i+1) || event.Outcome != expected.outcome || event.Name != expected.name ||
			event.Role != expected.role || event.Status != expected.status || event.Method != http.MethodPost || event.Path != authAuditLoginPath {
			t.Fatalf("event %d = %+v, want %+v", i+1, event, expected)
		}
		if event.Timestamp.IsZero() || event.Timestamp.Location() != time.UTC || event.Timestamp.After(time.Now().Add(time.Minute)) {
			t.Fatalf("event %d has invalid UTC timestamp: %v", i+1, event.Timestamp)
		}
	}
	if namedAdminID == "" {
		t.Fatal("named admin record ID was not observed")
	}
	for _, secret := range []string{rootPassword, viewerPassword, adminPassword, wrongPassword} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("sign-in audit API exposed a password %q", secret)
		}
	}
	if strings.Contains(string(raw), "Ghost\nOperator") {
		t.Fatalf("sign-in audit API returned an unsanitized control character: %s", raw)
	}

	// Login outcomes stay out of the mutation audit; only the two operator
	// creations belong there.
	status, _, body = root.request(http.MethodGet, "/api/audit", nil)
	if status != http.StatusOK {
		t.Fatalf("read mutation audit: %d %s", status, body)
	}
	mutations := decodeBody[auditHistoryResponse](t, body)
	if mutations.TotalRecorded != 2 || len(mutations.Events) != 2 {
		t.Fatalf("sign-in attempts reached mutation audit: %+v", mutations)
	}

	// The sign-in ring survives a store reload with the same newest-first
	// ordering and high-water total.
	reloaded, err := newStore(dir)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	events, capacity, total := reloaded.authAuditHistory()
	if capacity != maxAuthAuditEvents || total != got.TotalRecorded || len(events) != len(got.Events) {
		t.Fatalf("reloaded sign-in audit: capacity=%d total=%d retained=%d", capacity, total, len(events))
	}
	for i := range events {
		if events[i] != got.Events[i] {
			t.Fatalf("reloaded event %d = %+v, want %+v", i, events[i], got.Events[i])
		}
	}
}

func TestAuthAuditLoginFailsClosedWhenOutcomeCannotBeSaved(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	const rootPassword = "correct horse battery staple"
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	store := root.app.store
	goodPath := store.path
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.path = filepath.Join(blocker, "panel.json")
	store.mu.Unlock()

	// A valid credential must not receive a session when its success outcome
	// cannot be persisted. This exercises the real cookie-writing handler.
	anonymous := operatorActor(t, root, "")
	status, header, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: rootPassword})
	if status != http.StatusInternalServerError || anonymous.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("login with failing audit store: status=%d token=%q cookies=%q body=%s", status, anonymous.token, header.Values("Set-Cookie"), body)
	}
	if !strings.Contains(string(body), "sign-in audit record could not be saved") {
		t.Fatalf("login failure body = %s", body)
	}
	// Rejected credentials still fail as rejected credentials; an audit disk
	// fault must not convert them into a different status or a session.
	if status, _, _ := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "definitely wrong"}); status != http.StatusUnauthorized || anonymous.token != "" {
		t.Fatalf("wrong password with failing audit store: status=%d token=%q", status, anonymous.token)
	}

	store.mu.Lock()
	store.path = goodPath
	store.mu.Unlock()
	history, _, total := store.authAuditHistory()
	if total != 0 || len(history) != 0 {
		t.Fatalf("failed writes changed sign-in history: total=%d events=%+v", total, history)
	}
	// The already-authenticated primary session remains usable after the
	// transient write fault, and the audit history is still empty.
	after, raw := func() (authAuditHistoryResponse, []byte) {
		status, _, body := root.request(http.MethodGet, "/api/auth-audit", nil)
		if status != http.StatusOK {
			t.Fatalf("root history after restored store: %d %s", status, body)
		}
		return decodeBody[authAuditHistoryResponse](t, body), body
	}()
	if after.TotalRecorded != 0 || len(after.Events) != 0 {
		t.Fatalf("sign-in history after failed writes: %s", raw)
	}
}
