package panel

import (
	"archive/zip"
	"bytes"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
)

type testAPI struct {
	t      *testing.T
	srv    *httptest.Server
	app    *App
	token  string
	noCSRF bool
	http   *http.Client
}

func newTestAPI(t *testing.T, dir string) *testAPI {
	t.Helper()
	app, err := NewApp(Options{DataDir: dir, Host: "relay.example.test", RelayListen: ":443", Version: "test"})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	api := &testAPI{t: t, srv: httptest.NewServer(app.PanelHandler()), app: app, http: &http.Client{}}
	t.Cleanup(api.srv.Close)
	t.Cleanup(api.app.Close)
	return api
}

func (a *testAPI) request(method, path string, payload any) (int, http.Header, []byte) {
	a.t.Helper()
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			a.t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.srv.URL+path, body)
	if err != nil {
		a.t.Fatal(err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if !a.noCSRF {
		req.Header.Set(csrfHeaderName, csrfHeaderValue)
	}
	if a.token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: a.token})
	}
	resp, err := a.http.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookieName {
			if c.MaxAge < 0 {
				a.token = ""
			} else {
				a.token = c.Value
			}
		}
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatal(err)
	}
	return resp.StatusCode, resp.Header.Clone(), data
}

func decodeBody[T any](t *testing.T, data []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode response %q: %v", string(data), err)
	}
	return out
}

type createdResponse struct {
	Client clientDTO `json:"client"`
	Seed   string    `json:"private_key_seed"`
}

func TestPasswordHashRoundTrip(t *testing.T) {
	salt, err := randomBytes(16)
	if err != nil {
		t.Fatal(err)
	}
	encoded := encodeSalt(salt)
	hash := hashPassword("correct horse battery staple", 1000, salt)
	if !passwordMatches("correct horse battery staple", hash, encoded, 1000) {
		t.Fatal("correct password rejected")
	}
	if passwordMatches("wrong password", hash, encoded, 1000) {
		t.Fatal("wrong password accepted")
	}
	if passwordMatches("correct horse battery staple", hash, "%%%", 1000) {
		t.Fatal("malformed salt accepted")
	}
}

func TestDashboardLifecycle(t *testing.T) {
	dir := t.TempDir()
	api := newTestAPI(t, dir)

	status, _, body := api.request(http.MethodGet, "/api/health", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("health: %d %s", status, body)
	}
	if !strings.Contains(string(body), `"profile":"root"`) {
		t.Fatalf("health did not report the default profile: %s", body)
	}
	if status, _, _ = api.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated overview status = %d", status)
	}

	api.noCSRF = true
	status, _, _ = api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"})
	api.noCSRF = false
	if status != http.StatusForbidden {
		t.Fatalf("setup without request marker = %d", status)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "short"}); status != http.StatusBadRequest {
		t.Fatalf("short password status = %d", status)
	}
	if status, _, body = api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	if api.token == "" {
		t.Fatal("setup did not establish a session")
	}
	status, _, body = api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "another long password"})
	if status != http.StatusConflict {
		t.Fatalf("second setup: %d %s", status, body)
	}

	status, _, body = api.request(http.MethodGet, "/api/auth/status", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"authenticated":true`) {
		t.Fatalf("auth status: %d %s", status, body)
	}
	status, _, body = api.request(http.MethodGet, "/api/overview", nil)
	if status != http.StatusOK {
		t.Fatalf("overview: %d %s", status, body)
	}
	overview := decodeBody[overviewResponse](t, body)
	if overview.Product != "lc" || overview.Profile != "root" || overview.Host != "relay.example.test" || len(overview.StreamPath) != 25 || overview.ServerPublicKey == "" {
		t.Fatalf("unexpected overview: %+v", overview)
	}
	if strings.Contains(string(body), "admin_password") || strings.Contains(string(body), "private_key") {
		t.Fatalf("overview leaked state: %s", body)
	}

	if status, _, _ = api.request(http.MethodPost, "/api/clients", map[string]any{"name": ""}); status != http.StatusBadRequest {
		t.Fatalf("empty name status = %d", status)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/clients", map[string]any{"name": "Alice", "surprise": true}); status != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d", status)
	}
	status, _, body = api.request(http.MethodPost, "/api/clients", map[string]any{"name": "Alice"})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, body)
	}
	created := decodeBody[createdResponse](t, body)
	if created.Client.ID == "" || created.Client.Name != "Alice" || !created.Client.Enabled || created.Seed == "" {
		t.Fatalf("unexpected create response: %+v", created)
	}
	pub, err := lc.PublicKeyFromPrivateSeed(created.Seed)
	if err != nil || pub != created.Client.PublicKey {
		t.Fatalf("generated seed does not match public key: %v", err)
	}
	if status, _, body = api.request(http.MethodGet, "/api/clients", nil); status != http.StatusOK {
		t.Fatalf("list: %d %s", status, body)
	}
	if strings.Contains(string(body), created.Seed) || strings.Contains(string(body), "private_key_seed") {
		t.Fatalf("list leaked private material: %s", body)
	}
	listed := decodeBody[struct {
		Clients []clientDTO `json:"clients"`
	}](t, body)
	if len(listed.Clients) != 1 || listed.Clients[0].ID != created.Client.ID {
		t.Fatalf("unexpected list: %+v", listed)
	}

	status, header, bundle := api.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK || header.Get("Content-Type") != "application/zip" || !strings.HasPrefix(header.Get("Content-Disposition"), "attachment;") {
		t.Fatalf("bundle: %d %v", status, header)
	}
	zr, err := zip.NewReader(bytes.NewReader(bundle), int64(len(bundle)))
	if err != nil {
		t.Fatalf("open bundle: %v", err)
	}
	files := make(map[string][]byte)
	for _, f := range zr.File {
		rc, openErr := f.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		raw, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		files[f.Name] = raw
	}
	var clientCfg lc.ClientConfig
	if err = json.Unmarshal(files["client.json"], &clientCfg); err != nil {
		t.Fatalf("invalid bundled config: %v", err)
	}
	if clientCfg.ServerURL != "https://relay.example.test"+overview.StreamPath || clientCfg.ClientID != created.Client.ID || clientCfg.ServerPublicKey != overview.ServerPublicKey {
		t.Fatalf("unexpected bundled config: %+v", clientCfg)
	}
	if strings.TrimSpace(string(files["client.key"])) != created.Seed {
		t.Fatal("bundled private key differs from generated key")
	}
	block, _ := pem.Decode(files["ca.pem"])
	if block == nil {
		t.Fatal("bundle CA is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err = cert.VerifyHostname("relay.example.test"); err != nil {
		t.Fatalf("certificate does not cover configured host: %v", err)
	}
	if _, ok := files["README.txt"]; !ok {
		t.Fatal("bundle README missing")
	}

	status, _, body = api.request(http.MethodPatch, "/api/clients/"+created.Client.ID, map[string]any{"name": "Alice Phone", "enabled": false})
	if status != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) || !strings.Contains(string(body), "Alice Phone") {
		t.Fatalf("update: %d %s", status, body)
	}
	if status, _, _ = api.request(http.MethodPatch, "/api/clients/"+created.Client.ID, map[string]any{}); status != http.StatusBadRequest {
		t.Fatalf("empty update status = %d", status)
	}
	if status, _, _ = api.request(http.MethodPatch, "/api/clients/missing", map[string]any{"enabled": true}); status != http.StatusNotFound {
		t.Fatalf("missing update status = %d", status)
	}

	status, _, body = api.request(http.MethodPost, "/api/clients/"+created.Client.ID+"/rotate", nil)
	if status != http.StatusOK {
		t.Fatalf("rotate: %d %s", status, body)
	}
	rotated := decodeBody[createdResponse](t, body)
	if rotated.Client.ID == created.Client.ID || rotated.Seed == created.Seed || rotated.Client.Enabled {
		t.Fatalf("rotation did not replace identity: %+v", rotated)
	}
	if status, _, _ = api.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil); status != http.StatusNotFound {
		t.Fatalf("old identity still available: %d", status)
	}
	if status, _, _ = api.request(http.MethodGet, "/api/clients/"+rotated.Client.ID+"/bundle", nil); status != http.StatusOK {
		t.Fatalf("new identity bundle status = %d", status)
	}

	if status, _, _ = api.request(http.MethodDelete, "/api/clients/"+rotated.Client.ID, nil); status != http.StatusNoContent {
		t.Fatalf("delete status = %d", status)
	}
	if status, _, _ = api.request(http.MethodDelete, "/api/clients/"+rotated.Client.ID, nil); status != http.StatusNotFound {
		t.Fatalf("second delete status = %d", status)
	}
	if status, _, _ = api.request(http.MethodGet, "/api/overview", nil); status != http.StatusOK {
		t.Fatalf("overview after delete = %d", status)
	}
	status, _, _ = api.request(http.MethodPost, "/api/auth/logout", nil)
	if status != http.StatusNoContent || api.token != "" {
		t.Fatalf("logout: %d, token present=%v", status, api.token != "")
	}
	if status, _, _ = api.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("overview after logout = %d", status)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "wrong password"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", status)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login status = %d", status)
	}
	if status, _, _ = api.request(http.MethodGet, "/api/clients", nil); status != http.StatusOK {
		t.Fatalf("list after login = %d", status)
	}

	restarted := newTestAPI(t, dir)
	status, _, body = restarted.request(http.MethodGet, "/api/auth/status", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"initialized":true`) {
		t.Fatalf("persisted initialized state missing: %s", body)
	}
	if status, _, _ = restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusOK {
		t.Fatalf("login after restart = %d", status)
	}
}

func TestProfileReportingAndValidation(t *testing.T) {
	dir := t.TempDir()
	app, err := NewApp(Options{DataDir: dir, Host: "relay.example.test", RelayListen: ":8443", Version: "test", Profile: "rootless"})
	if err != nil {
		t.Fatalf("rootless NewApp: %v", err)
	}
	srv := httptest.NewServer(app.PanelHandler())
	t.Cleanup(srv.Close)
	t.Cleanup(app.Close)
	resp, err := http.Get(srv.URL + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"profile":"rootless"`) {
		t.Fatalf("rootless health: %d %s", resp.StatusCode, body)
	}
	if _, err = NewApp(Options{DataDir: t.TempDir(), Profile: "administrator"}); err == nil {
		t.Fatal("unknown profile accepted")
	}
}
