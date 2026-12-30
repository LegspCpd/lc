package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
)

type operatorListResponse struct {
	Operators []operatorDTO `json:"operators"`
}

type operatorEnvelope struct {
	Operator operatorDTO `json:"operator"`
}

type operatorLoginResponse struct {
	Authenticated bool   `json:"authenticated"`
	Role          string `json:"role,omitempty"`
	Name          string `json:"name,omitempty"`
}

type operatorAuthStatus struct {
	Initialized   bool   `json:"initialized"`
	Authenticated bool   `json:"authenticated"`
	Role          string `json:"role,omitempty"`
	Name          string `json:"name,omitempty"`
}

func operatorActor(t *testing.T, base *testAPI, token string) *testAPI {
	t.Helper()
	actor := &testAPI{t: t, srv: base.srv, app: base.app, http: &http.Client{}, token: token}
	t.Cleanup(func() { actor.token = "" })
	return actor
}

func operatorLogin(t *testing.T, base *testAPI, username, password string) (*testAPI, operatorLoginResponse, []byte) {
	t.Helper()
	actor := operatorActor(t, base, "")
	status, _, body := actor.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: username, Password: password})
	if status != http.StatusOK {
		t.Fatalf("operator login: %d %s", status, body)
	}
	if actor.token == "" {
		t.Fatal("operator login did not establish a session cookie")
	}
	return actor, decodeBody[operatorLoginResponse](t, body), body
}

func TestOperatorRBACLifecycle(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Viewer Secret! 2026"
		adminPassword  = "Named Administrator! 2026"
		updatedSecret  = "Updated View Secret! 2026"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	if root.token == "" {
		t.Fatal("setup did not issue the primary administrator session")
	}
	rootToken := root.token
	status, _, body := root.request(http.MethodGet, "/api/auth/status", nil)
	if status != http.StatusOK {
		t.Fatalf("root auth status: %d %s", status, body)
	}
	if got := decodeBody[operatorAuthStatus](t, body); !got.Initialized || !got.Authenticated || got.Role != operatorRoleAdmin || got.Name != "Primary administrator" {
		t.Fatalf("primary auth status: %+v", got)
	}
	status, _, body = root.request(http.MethodPost, "/api/clients", map[string]any{"name": "Field Phone"})
	if status != http.StatusCreated {
		t.Fatalf("create client: %d %s", status, body)
	}
	client := decodeBody[createdResponse](t, body).Client

	// Named accounts use their own passwords. The primary password is not
	// accepted for a named account, and credentials never return in a DTO.
	status, _, body = root.request(http.MethodPost, "/api/operators", map[string]any{"name": "Read Only", "role": operatorRoleViewer, "password": viewerPassword})
	if status != http.StatusCreated {
		t.Fatalf("create viewer: %d %s", status, body)
	}
	viewerBody := append([]byte(nil), body...)
	viewer := decodeBody[operatorEnvelope](t, body).Operator
	if viewer.ID == "" || viewer.Name != "Read Only" || viewer.Role != operatorRoleViewer || !viewer.Enabled || viewer.CreatedAt.IsZero() {
		t.Fatalf("unexpected viewer DTO: %+v", viewer)
	}
	if strings.Contains(strings.ToLower(string(viewerBody)), "password") || strings.Contains(string(viewerBody), viewerPassword) {
		t.Fatalf("create response exposed credential material: %s", viewerBody)
	}

	status, _, body = root.request(http.MethodPost, "/api/operators", map[string]any{"name": "Site Admin", "role": operatorRoleAdmin, "password": adminPassword})
	if status != http.StatusCreated {
		t.Fatalf("create named admin: %d %s", status, body)
	}
	namedAdmin := decodeBody[operatorEnvelope](t, body).Operator
	if namedAdmin.Role != operatorRoleAdmin {
		t.Fatalf("unexpected named admin DTO: %+v", namedAdmin)
	}
	status, _, body = root.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK {
		t.Fatalf("list operators: %d %s", status, body)
	}
	listedBody := string(body)
	for _, secret := range []string{viewerPassword, adminPassword, rootPassword, "password_hash", "password_salt", "PasswordHash", "PasswordSalt"} {
		if strings.Contains(listedBody, secret) {
			t.Fatalf("operator list exposed %q: %s", secret, body)
		}
	}
	listed := decodeBody[operatorListResponse](t, body).Operators
	if len(listed) != 2 || listed[0].ID != viewer.ID || listed[1].ID != namedAdmin.ID {
		t.Fatalf("unexpected operator list: %+v", listed)
	}

	for _, tc := range []struct {
		name    string
		payload map[string]any
		status  int
	}{
		{"reserved alias", map[string]any{"name": " Admin ", "role": operatorRoleAdmin, "password": "Another Password! 9"}, http.StatusBadRequest},
		{"duplicate case-folded and trimmed", map[string]any{"name": " read only ", "role": operatorRoleViewer, "password": "Another Password! 9"}, http.StatusConflict},
		{"unknown role", map[string]any{"name": "Auditor", "role": "auditor", "password": "Another Password! 9"}, http.StatusBadRequest},
		{"short password", map[string]any{"name": "Auditor", "role": operatorRoleViewer, "password": "short"}, http.StatusBadRequest},
		{"unknown field", map[string]any{"name": "Auditor", "role": operatorRoleViewer, "password": "Another Password! 9", "enabled": false}, http.StatusBadRequest},
	} {
		if status, _, body = root.request(http.MethodPost, "/api/operators", tc.payload); status != tc.status {
			t.Fatalf("%s: status %d, want %d: %s", tc.name, status, tc.status, body)
		}
	}
	if status, _, _ = root.request(http.MethodGet, "/api/operators/missing", nil); status != http.StatusNotFound {
		t.Fatalf("GET operator item status = %d", status)
	}
	if status, _, _ = root.request(http.MethodPatch, "/api/operators/missing", map[string]any{"enabled": false}); status != http.StatusNotFound {
		t.Fatalf("missing update status = %d", status)
	}
	if status, _, _ = root.request(http.MethodDelete, "/api/operators/missing", nil); status != http.StatusNotFound {
		t.Fatalf("missing delete status = %d", status)
	}

	// User enumeration and wrong passwords share one generic error. The typed
	// response also confirms that a named login cannot silently fall back to
	// the primary administrator password.
	var failureBodies []string
	for _, attempt := range []struct{ username, password string }{
		{"Read Only", "wrong password"},
		{"Nobody Here", viewerPassword},
		{"", viewerPassword},
	} {
		anon := operatorActor(t, root, "")
		status, _, body = anon.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: attempt.username, Password: attempt.password})
		if status != http.StatusUnauthorized || anon.token != "" {
			t.Fatalf("bad login %+v: status=%d token=%q body=%s", attempt, status, anon.token, body)
		}
		failureBodies = append(failureBodies, string(body))
	}
	for _, failed := range failureBodies[1:] {
		if failed != failureBodies[0] {
			t.Fatalf("login failure differs by account: %q vs %q", failureBodies[0], failed)
		}
	}
	if !strings.Contains(failureBodies[0], "invalid credentials") || strings.Contains(failureBodies[0], "password") {
		t.Fatalf("unexpected generic login failure: %s", failureBodies[0])
	}

	viewerSession, viewerLogin, loginBody := operatorLogin(t, root, "  read only  ", viewerPassword)
	if !viewerLogin.Authenticated || viewerLogin.Role != operatorRoleViewer || viewerLogin.Name != "Read Only" {
		t.Fatalf("viewer login response: %+v %s", viewerLogin, loginBody)
	}
	if strings.Contains(string(loginBody), viewerPassword) {
		t.Fatal("login response echoed the password")
	}
	status, _, body = viewerSession.request(http.MethodGet, "/api/auth/status", nil)
	if status != http.StatusOK {
		t.Fatalf("viewer auth status: %d %s", status, body)
	}
	if got := decodeBody[operatorAuthStatus](t, body); !got.Initialized || !got.Authenticated || got.Role != operatorRoleViewer || got.Name != "Read Only" {
		t.Fatalf("unexpected viewer auth status: %+v", got)
	}
	if status, _, body = viewerSession.request(http.MethodGet, "/api/overview", nil); status != http.StatusOK {
		t.Fatalf("viewer overview: %d %s", status, body)
	}
	// Put non-zero deployment secrets into the live configuration and compare
	// both projections. Empty values must be actual redaction, not an artifact
	// of a default configuration which happened to contain no settings.
	configured := lc.TransportConfig{
		Mode: lc.TransportQUIC, Path: "/private-rbac-transport", Fingerprint: lc.FingerprintGo,
		PaddingBlocks: 13, IdleCoverMS: 30000, QUICPacketObfuscation: lc.QUICPacketObfuscationSalamander,
		QUICPacketPassword: "rbac-overview-secret-2026",
	}
	if status, _, body = root.request(http.MethodPut, "/api/transport", map[string]any{"transport": configured}); status != http.StatusOK {
		t.Fatalf("configure transport for overview redaction: %d %s", status, body)
	}
	adminStatus, _, adminOverviewBody := root.request(http.MethodGet, "/api/overview", nil)
	if adminStatus != http.StatusOK {
		t.Fatalf("administrator overview: %d %s", adminStatus, adminOverviewBody)
	}
	status, _, viewerOverviewBody := viewerSession.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK {
		t.Fatalf("viewer overview after configuration: %d %s", status, viewerOverviewBody)
	}
	var adminOverview, viewerOverview map[string]any
	if err := json.Unmarshal(adminOverviewBody, &adminOverview); err != nil {
		t.Fatalf("decode administrator overview: %v", err)
	}
	if err := json.Unmarshal(viewerOverviewBody, &viewerOverview); err != nil {
		t.Fatalf("decode viewer overview: %v", err)
	}
	for _, key := range []string{"host", "listen", "stream_path", "server_public_key", "certificate_fingerprint"} {
		if value, _ := adminOverview[key].(string); value == "" {
			t.Fatalf("administrator overview lacks %s; redaction test needs a real value: %s", key, adminOverviewBody)
		}
		if value, ok := viewerOverview[key]; !ok || value != "" {
			t.Fatalf("viewer overview retained %s=%v", key, value)
		}
	}
	adminTransport, ok := adminOverview["transport"].(map[string]any)
	if !ok || adminTransport["path"] != configured.Path || adminTransport["fingerprint"] != configured.Fingerprint ||
		adminTransport["lc_quic_packet_password"] != configured.QUICPacketPassword || adminTransport["lc_quic_packet_obfuscation"] != configured.QUICPacketObfuscation {
		t.Fatalf("administrator transport projection unexpectedly changed: %s", adminOverviewBody)
	}
	viewerTransport, ok := viewerOverview["transport"].(map[string]any)
	if !ok {
		t.Fatalf("viewer overview lacks a mode-only transport projection: %s", viewerOverviewBody)
	}
	if mode, present := viewerTransport["mode"]; !present || mode != configured.Mode {
		t.Fatalf("viewer transport mode = %v (present=%v), want %s", mode, present, configured.Mode)
	}
	for key, value := range viewerTransport {
		wantZero := key == "padding_blocks" || key == "idle_cover_ms"
		if key == "mode" {
			if value != configured.Mode {
				t.Fatalf("viewer transport mode = %v, want %s", value, configured.Mode)
			}
		} else if !wantZero || value != float64(0) {
			t.Fatalf("viewer transport retained %s=%v", key, value)
		}
	}
	for _, secret := range []string{configured.Path, configured.QUICPacketPassword, adminOverview["stream_path"].(string), adminOverview["server_public_key"].(string), adminOverview["certificate_fingerprint"].(string)} {
		if strings.Contains(string(viewerOverviewBody), secret) {
			t.Fatalf("viewer overview body exposed a deployment secret: %s", viewerOverviewBody)
		}
	}
	status, _, body = viewerSession.request(http.MethodGet, "/api/clients", nil)
	if status != http.StatusOK || !strings.Contains(string(body), client.ID) {
		t.Fatalf("viewer clients: %d %s", status, body)
	}
	if strings.Contains(string(body), "private_key_seed") || strings.Contains(string(body), client.ID+"-secret") {
		t.Fatalf("viewer client list exposed private material: %s", body)
	}
	for _, restricted := range []struct {
		method, path string
		payload      any
	}{
		{http.MethodGet, "/api/notifications", nil},
		{http.MethodPut, "/api/notifications", map[string]any{"enabled": true}},
		{http.MethodGet, "/api/operators", nil},
		{http.MethodPost, "/api/operators", map[string]any{"name": "Intruder", "role": operatorRoleViewer, "password": "Intruder Password! 9"}},
		{http.MethodPatch, "/api/operators/" + viewer.ID, map[string]any{"role": operatorRoleAdmin}},
		{http.MethodDelete, "/api/operators/" + namedAdmin.ID, nil},
		{http.MethodGet, "/api/clients/" + client.ID + "/bundle", nil},
		{http.MethodPost, "/api/clients/" + client.ID + "/rotate", nil},
		{http.MethodPost, "/api/clients/" + client.ID + "/reset-traffic", nil},
		{http.MethodPost, "/api/clients", map[string]any{"name": "Not Allowed"}},
		{http.MethodPatch, "/api/clients/" + client.ID, map[string]any{"enabled": false}},
		{http.MethodDelete, "/api/clients/" + client.ID, nil},
		{http.MethodPut, "/api/transport", map[string]any{"tcp_mux": false}},
	} {
		status, _, body = viewerSession.request(restricted.method, restricted.path, restricted.payload)
		if status != http.StatusForbidden {
			t.Fatalf("viewer %s %s: status %d, want 403: %s", restricted.method, restricted.path, status, body)
		}
	}
	if rec, ok := root.app.store.operatorByID(viewer.ID); !ok || rec.Role != operatorRoleViewer || !rec.Enabled {
		t.Fatalf("viewer attempt changed account state: %+v", rec)
	}

	// A server-side role binding is authoritative. Promotion revokes every old
	// session, and fresh authentication is required to obtain admin access.
	if status, _, body = root.request(http.MethodPatch, "/api/operators/"+viewer.ID, map[string]any{"role": operatorRoleAdmin}); status != http.StatusOK {
		t.Fatalf("promote viewer: %d %s", status, body)
	}
	if got := decodeBody[operatorEnvelope](t, body).Operator; got.ID != viewer.ID || got.Role != operatorRoleAdmin || !got.Enabled || !got.CreatedAt.Equal(viewer.CreatedAt) {
		t.Fatalf("unexpected promoted DTO: %+v", got)
	}
	if status, _, _ = viewerSession.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("stale viewer session after promotion = %d", status)
	}
	viewerSession, viewerLogin, _ = operatorLogin(t, root, "Read Only", viewerPassword)
	if viewerLogin.Role != operatorRoleAdmin || viewerLogin.Name != "Read Only" {
		t.Fatalf("promoted login retained viewer role: %+v", viewerLogin)
	}
	for _, allowed := range []string{"/api/overview", "/api/clients", "/api/notifications", "/api/operators"} {
		if status, _, body = viewerSession.request(http.MethodGet, allowed, nil); status != http.StatusOK {
			t.Fatalf("promoted admin GET %s: %d %s", allowed, status, body)
		}
	}

	// Password updates use a fresh random salt and revoke the prior session.
	if status, _, body = root.request(http.MethodPatch, "/api/operators/"+viewer.ID, map[string]any{"password": updatedSecret}); status != http.StatusOK {
		t.Fatalf("change password: %d %s", status, body)
	}
	if strings.Contains(string(body), "password") || strings.Contains(string(body), updatedSecret) {
		t.Fatalf("password update response exposed credentials: %s", body)
	}
	if status, _, _ = viewerSession.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("old session after password change = %d", status)
	}
	for _, password := range []string{viewerPassword, rootPassword} {
		anon := operatorActor(t, root, "")
		if status, _, _ = anon.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Read Only", Password: password}); status != http.StatusUnauthorized {
			t.Fatalf("obsolete password accepted: status %d", status)
		}
	}
	viewerSession, viewerLogin, _ = operatorLogin(t, root, "Read Only", updatedSecret)
	if viewerLogin.Role != operatorRoleAdmin {
		t.Fatalf("password login lost role: %+v", viewerLogin)
	}

	// Disabling and re-enabling keep the same record, never reuse old sessions,
	// and do not reveal through errors whether the account or password existed.
	if status, _, body = root.request(http.MethodPatch, "/api/operators/"+viewer.ID, map[string]any{"enabled": false}); status != http.StatusOK {
		t.Fatalf("disable operator: %d %s", status, body)
	}
	if got := decodeBody[operatorEnvelope](t, body).Operator; got.Enabled || got.ID != viewer.ID {
		t.Fatalf("unexpected disabled DTO: %+v", got)
	}
	if status, _, _ = viewerSession.request(http.MethodGet, "/api/clients", nil); status != http.StatusUnauthorized {
		t.Fatalf("disabled account session status = %d", status)
	}
	anon := operatorActor(t, root, "")
	status, _, disabledBody := anon.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Read Only", Password: updatedSecret})
	if status != http.StatusUnauthorized || string(disabledBody) != failureBodies[0] {
		t.Fatalf("disabled account login: status=%d body=%s", status, disabledBody)
	}
	status, _, body = root.request(http.MethodPatch, "/api/operators/"+viewer.ID, map[string]any{"enabled": true})
	if status != http.StatusOK || !decodeBody[operatorEnvelope](t, body).Operator.Enabled {
		t.Fatalf("re-enable operator: %d %s", status, body)
	}
	if status, _, _ = viewerSession.request(http.MethodGet, "/api/clients", nil); status != http.StatusUnauthorized {
		t.Fatalf("pre-disable session reusable after re-enable: %d", status)
	}
	viewerSession, _, _ = operatorLogin(t, root, "Read Only", updatedSecret)

	// Deletion revokes a live session and removes the record, unlike merely
	// disabling it. The primary administrator remains usable throughout.
	namedSession, namedLogin, _ := operatorLogin(t, root, "Site Admin", adminPassword)
	if namedLogin.Role != operatorRoleAdmin {
		t.Fatalf("named admin login: %+v", namedLogin)
	}
	if status, _, _ = root.request(http.MethodDelete, "/api/operators/"+namedAdmin.ID, nil); status != http.StatusNoContent {
		t.Fatalf("delete named admin status = %d", status)
	}
	if status, _, _ = namedSession.request(http.MethodGet, "/api/notifications", nil); status != http.StatusUnauthorized {
		t.Fatalf("deleted admin session status = %d", status)
	}
	status, _, body = root.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK {
		t.Fatalf("operators after deletion: %d %s", status, body)
	}
	if got := decodeBody[operatorListResponse](t, body).Operators; len(got) != 1 || got[0].ID != viewer.ID {
		t.Fatalf("deleted record still listed: %+v", got)
	}
	status, _, body = root.request(http.MethodPatch, "/api/operators/"+viewer.ID, map[string]any{})
	if status != http.StatusBadRequest {
		t.Fatalf("empty operator update: %d %s", status, body)
	}
	// The built-in root path, its body shape and its session are unchanged.
	root.token = rootToken
	if status, _, _ = root.request(http.MethodGet, "/api/operators", nil); status != http.StatusOK {
		t.Fatalf("primary session lost after operator lifecycle: %d", status)
	}

	// Restart verifies durable accounts, hashed-at-rest credentials, and that
	// the named login remains distinct from the legacy primary login.
	raw, err := os.ReadFile(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatalf("read persisted state: %v", err)
	}
	for _, secret := range []string{rootPassword, viewerPassword, adminPassword, updatedSecret} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("panel.json contains plaintext password")
		}
	}
	restarted := newTestAPI(t, dir)
	_, persistedLogin, _ := operatorLogin(t, restarted, "Read Only", updatedSecret)
	if persistedLogin.Role != operatorRoleAdmin || persistedLogin.Name != "Read Only" {
		t.Fatalf("persisted operator login: %+v", persistedLogin)
	}
	if status, _, body = restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: rootPassword}); status != http.StatusOK {
		t.Fatalf("legacy primary login after restart: %d %s", status, body)
	}
	if got := decodeBody[operatorLoginResponse](t, body); !got.Authenticated || got.Role != operatorRoleAdmin {
		t.Fatalf("legacy primary login response: %+v", got)
	}
}

func TestOperatorValidationAndSessionRoleBinding(t *testing.T) {
	for _, tc := range []struct {
		name, role, password string
		ok                   bool
	}{
		{"Read Only", operatorRoleViewer, "long enough", true},
		{"  trimmed  ", operatorRoleAdmin, "long enough", true},
		{"", operatorRoleViewer, "long enough", false},
		{"bad\nname", operatorRoleViewer, "long enough", false},
		{strings.Repeat("名", operatorNameMax+1), operatorRoleViewer, "long enough", false},
		{"ROOT", operatorRoleAdmin, "long enough", false},
		{"Admin", operatorRoleViewer, "long enough", false},
		{"Operator", "owner", "long enough", false},
		{"Operator", operatorRoleAdmin, "short", false},
	} {
		clean, err := validateNewOperator(tc.name, tc.role, tc.password)
		if (err == nil) != tc.ok {
			t.Fatalf("validateNewOperator(%q, %q): clean=%q err=%v", tc.name, tc.role, clean, err)
		}
		if err == nil && clean != strings.TrimSpace(tc.name) {
			t.Fatalf("name not normalized: %q", clean)
		}
	}
	sessions := newSessionManager()
	rootToken, err := sessions.create()
	if err != nil {
		t.Fatal(err)
	}
	rootPrincipal, ok := sessions.principal(rootToken)
	if !ok || rootPrincipal.Role != operatorRoleAdmin || rootPrincipal.Operator != "" {
		t.Fatalf("primary principal: %+v, %v", rootPrincipal, ok)
	}
	disabled := OperatorRecord{ID: "id-disabled", Name: "Disabled", Role: operatorRoleViewer, Enabled: false}
	if _, err = sessions.createOperator(disabled); err == nil {
		t.Fatal("disabled operator received a session")
	}
	viewer := OperatorRecord{ID: "id-viewer", Name: "Read Only", Role: operatorRoleViewer, Enabled: true, PasswordHash: "verifier-a", PasswordSalt: "salt-a"}
	tokenA, err := sessions.createOperator(viewer)
	if err != nil {
		t.Fatal(err)
	}
	tokenB, err := sessions.createOperator(viewer)
	if err != nil {
		t.Fatal(err)
	}
	principal, ok := sessions.principal(tokenA)
	if !ok || principal.Operator != viewer.ID || principal.Role != operatorRoleViewer || principal.Name != viewer.Name {
		t.Fatalf("operator principal: %+v, %v", principal, ok)
	}
	sessions.revokeOperator(viewer.ID)
	if _, ok = sessions.principal(tokenA); ok {
		t.Fatal("first revoked operator token is still valid")
	}
	if _, ok = sessions.principal(tokenB); ok {
		t.Fatal("second revoked operator token is still valid")
	}
	// Even without an eager revoke, a verifier/role mismatch cannot leave a
	// previously issued session usable against a changed durable record.
	tokenA, err = sessions.createOperator(viewer)
	if err != nil {
		t.Fatal(err)
	}
	changed := viewer
	changed.PasswordHash = "verifier-b"
	app := &App{sessions: sessions, store: &Store{state: State{Operators: map[string]*OperatorRecord{viewer.ID: &changed}}}}
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tokenA})
	if _, _, valid := app.sessionFromRequest(req); valid {
		t.Fatal("session authorized after its stored password verifier changed")
	}
	tokenA, err = sessions.createOperator(viewer)
	if err != nil {
		t.Fatal(err)
	}
	changed = viewer
	changed.Role = operatorRoleAdmin
	app.store = &Store{state: State{Operators: map[string]*OperatorRecord{viewer.ID: &changed}}}
	req = httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tokenA})
	if _, _, valid := app.sessionFromRequest(req); valid {
		t.Fatal("session authorized after its named role changed in storage")
	}
	if _, ok = sessions.principal(rootToken); !ok {
		t.Fatal("revoking a named account affected the primary session")
	}
}
