package panel

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type loginThrottleClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *loginThrottleClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *loginThrottleClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newThrottleTestAPI(t *testing.T, dir string, failures, seconds int) *testAPI {
	t.Helper()
	app, err := NewApp(Options{
		DataDir: dir, Host: "relay.example.test", RelayListen: ":443", Version: "test",
		LoginThrottleFailures: failures, LoginThrottleSeconds: seconds,
	})
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	api := &testAPI{t: t, srv: httptest.NewServer(app.PanelHandler()), app: app, http: &http.Client{}}
	t.Cleanup(api.srv.Close)
	t.Cleanup(api.app.Close)
	return api
}

func TestLoginThrottleDisabledAndUnitState(t *testing.T) {
	if newLoginThrottle(0, time.Minute) != nil || newLoginThrottle(3, 0) != nil {
		t.Fatal("disabled throttle should be nil")
	}
	var nilThrottle *loginThrottle
	if _, locked := nilThrottle.retryAfter("x"); locked {
		t.Fatal("nil throttle locked a key")
	}
	if _, locked := nilThrottle.recordFailure("x"); locked {
		t.Fatal("nil throttle recorded a lockout")
	}
	nilThrottle.reset("x")

	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	throttle := newLoginThrottle(3, 30*time.Second)
	throttle.now = func() time.Time { return now }
	key := loginThrottleOperatorKey("  Read Only ")
	if key != "operator:read only" {
		t.Fatalf("operator key = %q", key)
	}
	for i := 1; i <= 2; i++ {
		if _, locked := throttle.recordFailure(key); locked {
			t.Fatalf("failure %d locked early", i)
		}
	}
	if _, locked := throttle.retryAfter(key); locked {
		t.Fatal("below-threshold key reported locked")
	}
	retry, locked := throttle.recordFailure(key)
	if !locked || retry != 30 {
		t.Fatalf("threshold failure = (%d, %v), want (30, true)", retry, locked)
	}
	now = now.Add(10*time.Second + 500*time.Millisecond)
	retry, locked = throttle.retryAfter(key)
	if !locked || retry != 20 {
		t.Fatalf("mid-lockout retryAfter = (%d, %v), want (20, true)", retry, locked)
	}
	// A failure during the lockout must not extend the original deadline.
	if retry, locked = throttle.recordFailure(key); !locked || retry != 20 {
		t.Fatalf("failure during lockout = (%d, %v), want (20, true)", retry, locked)
	}
	now = now.Add(19*time.Second + 500*time.Millisecond)
	if _, locked := throttle.retryAfter(key); locked {
		t.Fatal("expired lockout still reported locked")
	}
	if _, locked := throttle.recordFailure(key); locked {
		t.Fatal("first failure after expiry locked immediately")
	}
	throttle.reset(key)
	if _, locked := throttle.recordFailure(key); locked {
		t.Fatal("reset did not clear the failure streak")
	}
	if _, locked := throttle.recordFailure(key); locked {
		t.Fatal("post-reset second failure locked early")
	}
	if retry, locked = throttle.recordFailure(key); !locked || retry != 30 {
		t.Fatalf("post-reset threshold = (%d, %v), want (30, true)", retry, locked)
	}
}

func TestLoginThrottleTableIsBounded(t *testing.T) {
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	throttle := newLoginThrottle(2, time.Minute)
	throttle.now = func() time.Time { return now }
	throttle.capacity = 3
	for _, key := range []string{"a", "b", "c"} {
		now = now.Add(time.Second)
		throttle.recordFailure(key)
	}
	if len(throttle.entries) != 3 {
		t.Fatalf("entries = %d, want 3", len(throttle.entries))
	}
	now = now.Add(time.Second)
	throttle.recordFailure("d")
	if len(throttle.entries) != 3 {
		t.Fatalf("entries after eviction = %d, want 3", len(throttle.entries))
	}
	if _, ok := throttle.entries["a"]; ok {
		t.Fatal("oldest entry was not evicted")
	}
	for _, key := range []string{"b", "c", "d"} {
		if _, ok := throttle.entries[key]; !ok {
			t.Fatalf("live entry %q was evicted", key)
		}
	}
	// Expired entries are pruned before any live entry is evicted.
	now = now.Add(2 * time.Minute)
	throttle.recordFailure("fresh")
	if len(throttle.entries) != 1 {
		t.Fatalf("entries after stale pruning = %d, want 1", len(throttle.entries))
	}
	if _, ok := throttle.entries["fresh"]; !ok {
		t.Fatal("fresh entry missing after stale pruning")
	}
}

func TestLoginThrottleDisabledByDefault(t *testing.T) {
	root := newTestAPI(t, t.TempDir())
	if root.app.loginThrottle != nil {
		t.Fatal("default test app has a throttle table")
	}
	const password = "correct horse battery staple"
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: password}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	anonymous := operatorActor(t, root, "")
	for attempt := 1; attempt <= 4; attempt++ {
		status, header, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "Wrong Password! 2027"})
		if status != http.StatusUnauthorized || header.Get("Retry-After") != "" {
			t.Fatalf("disabled throttle attempt %d: status=%d retry=%q body=%s", attempt, status, header.Get("Retry-After"), body)
		}
	}
}

func TestLoginThrottlePrimaryAdministrator(t *testing.T) {
	dir := t.TempDir()
	root := newThrottleTestAPI(t, dir, 2, 60)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	if root.app.loginThrottle == nil {
		t.Fatal("login throttle was not constructed")
	}
	root.app.loginThrottle.now = clock.Now
	const (
		password      = "correct horse battery staple"
		wrongPassword = "Wrong Password! 2027"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: password}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	anonymous := operatorActor(t, root, "")
	status, header, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword})
	if status != http.StatusUnauthorized || header.Get("Retry-After") != "" || anonymous.token != "" {
		t.Fatalf("first failure: status=%d retry=%q token=%q body=%s", status, header.Get("Retry-After"), anonymous.token, body)
	}
	status, header, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" || anonymous.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("threshold failure: status=%d retry=%q token=%q cookies=%q body=%s", status, header.Get("Retry-After"), anonymous.token, header.Values("Set-Cookie"), body)
	}
	if !strings.Contains(string(body), loginThrottleError) {
		t.Fatalf("429 body = %s", body)
	}
	// The correct password is refused while the key is locked, without creating
	// a session or cookie.
	status, header, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: password})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" || anonymous.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("locked correct password: status=%d retry=%q token=%q cookies=%q body=%s", status, header.Get("Retry-After"), anonymous.token, header.Values("Set-Cookie"), body)
	}
	clock.Advance(59 * time.Second)
	status, header, _ = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: password})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "1" {
		t.Fatalf("one second remaining: status=%d retry=%q", status, header.Get("Retry-After"))
	}
	clock.Advance(time.Second)
	status, _, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: password})
	if status != http.StatusOK || anonymous.token == "" {
		t.Fatalf("post-lockout login: status=%d token=%q body=%s", status, anonymous.token, body)
	}
	if got := decodeBody[loginResponse](t, body); !got.Authenticated || got.Role != operatorRoleAdmin || got.Name != "Primary administrator" {
		t.Fatalf("post-lockout login response = %+v", got)
	}
	// A completed success clears the streak: one new failure is a plain 401.
	after := operatorActor(t, root, "")
	status, header, _ = after.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword})
	if status != http.StatusUnauthorized || header.Get("Retry-After") != "" {
		t.Fatalf("first failure after success: status=%d retry=%q", status, header.Get("Retry-After"))
	}
	status, _, body = root.request(http.MethodGet, "/api/auth-audit", nil)
	if status != http.StatusOK {
		t.Fatalf("auth audit: %d %s", status, body)
	}
	history := decodeBody[authAuditHistoryResponse](t, body)
	wantStatuses := []int{401, 200, 429, 429, 429, 401}
	if history.TotalRecorded != uint64(len(wantStatuses)) || len(history.Events) != len(wantStatuses) {
		t.Fatalf("auth audit totals: total=%d retained=%d", history.TotalRecorded, len(history.Events))
	}
	for i, want := range wantStatuses {
		event := history.Events[i]
		if event.Status != want || event.Name != authAuditPrimaryName || event.Method != http.MethodPost || event.Path != authAuditLoginPath {
			t.Fatalf("event %d = %+v, want status %d", i, event, want)
		}
		if want == http.StatusOK {
			if event.Outcome != authAuditOutcomeSuccess || event.Role != operatorRoleAdmin || event.Operator != "" {
				t.Fatalf("success event %d = %+v", i, event)
			}
		} else if event.Outcome != authAuditOutcomeFailure || event.Role != "" || event.Operator != "" {
			t.Fatalf("failure event %d = %+v", i, event)
		}
	}
	for _, secret := range []string{password, wrongPassword} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("auth audit exposed %q", secret)
		}
	}
}

func TestLoginThrottleNamedAccountsAreIndependent(t *testing.T) {
	dir := t.TempDir()
	root := newThrottleTestAPI(t, dir, 2, 30)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.loginThrottle.now = clock.Now
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Viewer Secret! 2026"
		otherPassword  = "Other Secret! 2026"
		wrongPassword  = "Definitely Wrong Password! 2027"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	for _, account := range []struct{ name, role, password string }{
		{"Throttle Viewer", operatorRoleViewer, viewerPassword},
		{"Bystander", operatorRoleViewer, otherPassword},
	} {
		status, _, body := root.request(http.MethodPost, "/api/operators", map[string]any{"name": account.name, "role": account.role, "password": account.password})
		if status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", account.name, status, body)
		}
	}
	anonymous := operatorActor(t, root, "")
	// Two case/whitespace spellings of one named account share a counter.
	status, _, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Throttle Viewer", Password: wrongPassword})
	if status != http.StatusUnauthorized {
		t.Fatalf("viewer first failure: %d %s", status, body)
	}
	status, header, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "  throttle viewer ", Password: wrongPassword})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" || anonymous.token != "" {
		t.Fatalf("viewer threshold: status=%d retry=%q token=%q body=%s", status, header.Get("Retry-After"), anonymous.token, body)
	}
	status, header, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "THROTTLE VIEWER", Password: viewerPassword})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" || anonymous.token != "" {
		t.Fatalf("locked viewer correct password: status=%d retry=%q token=%q body=%s", status, header.Get("Retry-After"), anonymous.token, body)
	}
	// The built-in primary administrator and another named account keep working.
	primary, primaryResp, _ := operatorLogin(t, root, "", rootPassword)
	if primaryResp.Role != operatorRoleAdmin || primary.token == "" {
		t.Fatalf("primary login while viewer locked = %+v", primaryResp)
	}
	bystander, bystanderResp, _ := operatorLogin(t, root, "Bystander", otherPassword)
	if bystanderResp.Role != operatorRoleViewer || bystanderResp.Name != "Bystander" || bystander.token == "" {
		t.Fatalf("bystander login while viewer locked = %+v", bystanderResp)
	}
	// Unknown valid names get their own bucket and do not affect a real account.
	for i, want := range []int{http.StatusUnauthorized, http.StatusTooManyRequests} {
		status, _, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Ghost Account", Password: wrongPassword})
		if status != want {
			t.Fatalf("unknown attempt %d: status=%d want=%d body=%s", i+1, status, want, body)
		}
	}
	status, _, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Another Ghost", Password: wrongPassword})
	if status != http.StatusUnauthorized {
		t.Fatalf("different unknown name affected by lockout: %d %s", status, body)
	}
	// Invalid names (overlong, control characters) share one bucket.
	status, _, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: strings.Repeat("x", operatorNameMax+1), Password: wrongPassword})
	if status != http.StatusUnauthorized {
		t.Fatalf("first invalid name: status=%d body=%s", status, body)
	}
	status, header, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "Bad\nName", Password: wrongPassword})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" {
		t.Fatalf("shared invalid bucket: status=%d retry=%q body=%s", status, header.Get("Retry-After"), body)
	}
	// A successful login after the lockout clears the named account's streak.
	clock.Advance(30 * time.Second)
	viewer, viewerResp, _ := operatorLogin(t, root, "Throttle Viewer", viewerPassword)
	if viewerResp.Role != operatorRoleViewer || viewerResp.Name != "Throttle Viewer" || viewer.token == "" {
		t.Fatalf("viewer login after lockout = %+v", viewerResp)
	}
	after := operatorActor(t, root, "")
	status, header, body = after.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: "throttle viewer", Password: wrongPassword})
	if status != http.StatusUnauthorized || header.Get("Retry-After") != "" {
		t.Fatalf("viewer failure after success reset: status=%d retry=%q body=%s", status, header.Get("Retry-After"), body)
	}
	status, _, body = root.request(http.MethodGet, "/api/auth-audit", nil)
	if status != http.StatusOK {
		t.Fatalf("auth audit: %d %s", status, body)
	}
	history := decodeBody[authAuditHistoryResponse](t, body)
	var sawViewer429, sawInvalid429 bool
	for _, event := range history.Events {
		if event.Status != http.StatusTooManyRequests {
			continue
		}
		if event.Outcome != authAuditOutcomeFailure || event.Role != "" || event.Operator != "" {
			t.Fatalf("throttled event = %+v", event)
		}
		switch event.Name {
		case "throttle viewer", "THROTTLE VIEWER":
			sawViewer429 = true
		case "Bad Name":
			sawInvalid429 = true
		}
	}
	if !sawViewer429 || !sawInvalid429 {
		t.Fatalf("named 429 audit rows missing: viewer=%v invalid=%v", sawViewer429, sawInvalid429)
	}
}

func TestLoginThrottleNotResetWhenSuccessAuditFails(t *testing.T) {
	dir := t.TempDir()
	root := newThrottleTestAPI(t, dir, 2, 60)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.loginThrottle.now = clock.Now
	const (
		password      = "correct horse battery staple"
		wrongPassword = "Wrong Password! 2027"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: password}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	anonymous := operatorActor(t, root, "")
	if status, _, _ := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword}); status != http.StatusUnauthorized {
		t.Fatalf("first failure status = %d", status)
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
	status, header, body := anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: password})
	if status != http.StatusInternalServerError || anonymous.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("login with failing audit store: status=%d token=%q cookies=%q body=%s", status, anonymous.token, header.Values("Set-Cookie"), body)
	}
	store.mu.Lock()
	store.path = goodPath
	store.mu.Unlock()
	// The failed-audit success must not have cleared the earlier failure count:
	// one more wrong credential reaches the threshold and answers 429.
	status, header, body = anonymous.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: wrongPassword})
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "60" {
		t.Fatalf("failure after failed-audit success: status=%d retry=%q body=%s", status, header.Get("Retry-After"), body)
	}
}

func TestNewAppValidatesLoginThrottleOptions(t *testing.T) {
	for _, opts := range []Options{
		{LoginThrottleFailures: -1},
		{LoginThrottleFailures: maxLoginThrottleFailures + 1},
		{LoginThrottleFailures: 1, LoginThrottleSeconds: 0},
		{LoginThrottleFailures: 1, LoginThrottleSeconds: -1},
		{LoginThrottleFailures: 0, LoginThrottleSeconds: maxLoginThrottleSeconds + 1},
	} {
		opts.DataDir = t.TempDir()
		opts.Host = "relay.example.test"
		opts.RelayListen = ":443"
		if app, err := NewApp(opts); err == nil {
			app.Close()
			t.Fatalf("NewApp accepted invalid throttle options %+v", opts)
		}
	}
	disabled, err := NewApp(Options{DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":443"})
	if err != nil {
		t.Fatalf("default NewApp: %v", err)
	}
	if disabled.loginThrottle != nil {
		t.Fatal("default options enabled login throttling")
	}
	disabled.Close()
	enabled, err := NewApp(Options{DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":443", LoginThrottleFailures: 3, LoginThrottleSeconds: 45})
	if err != nil {
		t.Fatalf("enabled NewApp: %v", err)
	}
	if enabled.loginThrottle == nil || enabled.loginThrottle.failures != 3 || enabled.loginThrottle.lockout != 45*time.Second {
		t.Fatalf("enabled throttle = %+v", enabled.loginThrottle)
	}
	enabled.Close()
}
