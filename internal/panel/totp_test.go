package panel

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type totpBeginResponse struct {
	Operator operatorDTO       `json:"operator"`
	TOTP     operatorTOTPSetup `json:"totp"`
}

type totpConfirmResponse struct {
	Operator      operatorDTO `json:"operator"`
	RecoveryCodes []string    `json:"recovery_codes"`
}

type totpAuthError struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func totpCodeFor(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	code, err := totpCodeAt(secret, uint64(totpStepAt(now)))
	if err != nil {
		t.Fatalf("totpCodeAt: %v", err)
	}
	return code
}

// totpWrongCode returns a six-digit value that matches none of the three
// counters verifyTOTP accepts around now, keeping negative cases deterministic.
func totpWrongCode(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	current := uint64(totpStepAt(now))
	accepted := map[string]bool{}
	for _, step := range []uint64{current - 1, current, current + 1} {
		code, err := totpCodeAt(secret, step)
		if err != nil {
			t.Fatalf("totpCodeAt(%d): %v", step, err)
		}
		accepted[code] = true
	}
	for i := 0; i < 1000000; i++ {
		candidate := fmt.Sprintf("%06d", i)
		if !accepted[candidate] {
			return candidate
		}
	}
	t.Fatal("no wrong TOTP code available")
	return ""
}

func totpLogin(t *testing.T, base *testAPI, username, password, code string) (*testAPI, int, http.Header, []byte) {
	t.Helper()
	actor := operatorActor(t, base, "")
	status, header, body := actor.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: username, Password: password, TOTP: code})
	return actor, status, header, body
}

func totpRecoveryLogin(t *testing.T, base *testAPI, username, password, recoveryCode string) (*testAPI, int, http.Header, []byte) {
	t.Helper()
	actor := operatorActor(t, base, "")
	status, header, body := actor.request(http.MethodPost, "/api/auth/login", passwordRequest{Username: username, Password: password, RecoveryCode: recoveryCode})
	return actor, status, header, body
}

func assertRecoveryCodes(t *testing.T, codes []string, excluded map[string]bool) map[string]bool {
	t.Helper()
	if len(codes) != totpRecoveryCodeCount {
		t.Fatalf("recovery codes = %d, want %d", len(codes), totpRecoveryCodeCount)
	}
	seen := make(map[string]bool, len(codes))
	for _, code := range codes {
		normalized := normalizeTOTPRecoveryCode(code)
		if normalized == "" || formatTOTPRecoveryCode(normalized) != code {
			t.Fatalf("malformed recovery code %q", code)
		}
		if seen[code] {
			t.Fatalf("duplicate recovery code %q", code)
		}
		if excluded[code] {
			t.Fatalf("regenerated recovery code %q repeats an old code", code)
		}
		seen[code] = true
	}
	return seen
}

func totpCreateOperator(t *testing.T, root *testAPI, name, role, password string) operatorDTO {
	t.Helper()
	status, _, body := root.request(http.MethodPost, "/api/operators", operatorCreateRequest{Name: name, Role: role, Password: password})
	if status != http.StatusCreated {
		t.Fatalf("create operator %q: %d %s", name, status, body)
	}
	return decodeBody[operatorEnvelope](t, body).Operator
}

func totpBeginEnrolment(t *testing.T, root *testAPI, id string) totpBeginResponse {
	t.Helper()
	status, _, body := root.request(http.MethodPost, "/api/operators/"+id+"/totp", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("begin TOTP enrolment: %d %s", status, body)
	}
	return decodeBody[totpBeginResponse](t, body)
}

func TestTOTPRFC6238VectorsAndValidation(t *testing.T) {
	const secret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, vector := range []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	} {
		counter := uint64(vector.unix / 30)
		got, err := totpCodeAt(secret, counter)
		if err != nil {
			t.Fatalf("totpCodeAt(%d): %v", counter, err)
		}
		if got != vector.code {
			t.Fatalf("counter %d code = %s, want %s", counter, got, vector.code)
		}
		step, ok := verifyTOTP(secret, vector.code, time.Unix(vector.unix, 0))
		if !ok || step != int64(counter) {
			t.Fatalf("verifyTOTP(%d) = (%d, %v), want (%d, true)", vector.unix, step, ok, counter)
		}
	}
	for _, variant := range []string{
		strings.ToLower(secret),
		secret[:4] + " " + secret[4:],
		secret + "======",
	} {
		got, err := totpCodeAt(variant, 1)
		if err != nil || got != "287082" {
			t.Fatalf("variant %q code = %s, err=%v", variant, got, err)
		}
	}
	if _, err := totpCodeAt("not base32!", 1); err == nil {
		t.Fatal("malformed TOTP secret was accepted")
	}
	if _, err := decodeTOTPSecret("   "); err == nil {
		t.Fatal("empty TOTP secret was accepted")
	}
	first, err := newTOTPSecret()
	if err != nil {
		t.Fatalf("newTOTPSecret: %v", err)
	}
	second, err := newTOTPSecret()
	if err != nil {
		t.Fatalf("second newTOTPSecret: %v", err)
	}
	if len(first) != 32 || first == second {
		t.Fatalf("newTOTPSecret = %q and %q", first, second)
	}
	key, err := decodeTOTPSecret(first)
	if err != nil || len(key) != totpSecretBytes {
		t.Fatalf("new secret decoded to %d bytes, err=%v", len(key), err)
	}
	if totpStepAt(time.Unix(59, 0)) != 1 || totpStepAt(time.Unix(-1, 0)) != 0 {
		t.Fatalf("unexpected step boundaries: %d %d", totpStepAt(time.Unix(59, 0)), totpStepAt(time.Unix(-1, 0)))
	}
	if normalizeTOTPCode("  123 456  ") != "123456" {
		t.Fatalf("normalizeTOTPCode = %q", normalizeTOTPCode("  123 456  "))
	}

	now := time.Unix(1111111111, 0)
	current := totpStepAt(now)
	previousCode, err := totpCodeAt(secret, uint64(current-1))
	if err != nil {
		t.Fatal(err)
	}
	currentCode, err := totpCodeAt(secret, uint64(current))
	if err != nil {
		t.Fatal(err)
	}
	nextCode, err := totpCodeAt(secret, uint64(current+1))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		code string
		step int64
	}{
		{previousCode, current - 1},
		{currentCode, current},
		{nextCode, current + 1},
	} {
		step, ok := verifyTOTP(secret, tc.code, now)
		if !ok || step != tc.step {
			t.Fatalf("skew verify %s = (%d, %v), want (%d, true)", tc.code, step, ok, tc.step)
		}
	}
	twoAhead, err := totpCodeAt(secret, uint64(current+2))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := verifyTOTP(secret, twoAhead, now); ok {
		t.Fatal("code two periods ahead was accepted")
	}
	if _, ok := verifyTOTP(secret, " 287 082 ", time.Unix(59, 0)); !ok {
		t.Fatal("spaced code was rejected")
	}
	for _, bad := range []string{"", "12345", "1234567", "12a456", "12345 6 7"} {
		if _, ok := verifyTOTP(secret, bad, now); ok {
			t.Fatalf("malformed code %q was accepted", bad)
		}
	}
	if _, ok := verifyTOTP("not base32!", currentCode, now); ok {
		t.Fatal("code accepted with a malformed secret")
	}

	uri := totpProvisioningURI("LC Relay", "Read Only", secret)
	if !strings.HasPrefix(uri, "otpauth://totp/LC%20Relay:Read%20Only?") {
		t.Fatalf("unexpected provisioning URI: %s", uri)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatalf("parse provisioning URI: %v", err)
	}
	query := parsed.Query()
	for key, want := range map[string]string{
		"secret": secret, "issuer": "LC Relay", "algorithm": "SHA1", "digits": "6", "period": "30",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("provisioning URI %s = %q, want %q", key, got, want)
		}
	}
}

func TestTOTPVerifierBinding(t *testing.T) {
	viewer := OperatorRecord{
		ID: "id-viewer", Name: "Read Only", Role: operatorRoleViewer, Enabled: true,
		PasswordHash: "verifier-a", PasswordSalt: "salt-a",
	}
	base := verifierVersion(viewer)
	pending := viewer
	pending.TOTPSecret = "PENDING-SECRET"
	if verifierVersion(pending) != base {
		t.Fatal("a pending TOTP secret changed the session verifier version")
	}
	enabled := viewer
	enabled.TOTPEnabled = true
	enabled.TOTPSecret = "ENABLED-SECRET"
	withFactor := verifierVersion(enabled)
	if withFactor == base {
		t.Fatal("enabling TOTP did not change the session verifier version")
	}
	sessions := newSessionManager()
	if _, err := sessions.createOperator(OperatorRecord{
		ID: "id-broken", Name: "Broken", Role: operatorRoleViewer, Enabled: true,
		PasswordHash: "verifier-a", PasswordSalt: "salt-a", TOTPEnabled: true,
	}); err == nil {
		t.Fatal("TOTP-enabled operator without a secret received a session")
	}
	token, err := sessions.createOperator(enabled)
	if err != nil {
		t.Fatalf("createOperator with TOTP: %v", err)
	}
	changed := enabled
	changed.TOTPEnabled = false
	changed.TOTPSecret = ""
	app := &App{sessions: sessions, store: &Store{state: State{Operators: map[string]*OperatorRecord{enabled.ID: &changed}}}}
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	if _, _, valid := app.sessionFromRequest(req); valid {
		t.Fatal("session authorized after its TOTP state changed in storage")
	}
}

func TestTOTPStoreTransitionsAndRollback(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	const rootPassword = "correct horse battery staple"
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	viewer := totpCreateOperator(t, root, "Store Viewer", operatorRoleViewer, "Store Viewer Password! 2026")
	store := root.app.store
	if _, err := store.setPendingOperatorTOTP("missing", "SECRET-A"); !errors.Is(err, errNotFound) {
		t.Fatalf("pending for missing operator: %v", err)
	}
	if _, err := store.enableOperatorTOTP("missing", "SECRET-A", "", nil); !errors.Is(err, errNotFound) {
		t.Fatalf("enable for missing operator: %v", err)
	}
	if _, err := store.disableOperatorTOTP("missing"); !errors.Is(err, errNotFound) {
		t.Fatalf("disable for missing operator: %v", err)
	}
	pending, err := store.setPendingOperatorTOTP(viewer.ID, "SECRET-A")
	if err != nil || pending.TOTPEnabled || pending.TOTPSecret != "SECRET-A" || pending.TOTPLastStep != 0 {
		t.Fatalf("pending record = %+v, err=%v", pending, err)
	}
	if _, err := store.enableOperatorTOTP(viewer.ID, "SECRET-B", "", nil); !errors.Is(err, errTOTPNotPending) {
		t.Fatalf("enable with wrong pending secret: %v", err)
	}
	if err := store.consumeOperatorTOTPStep(viewer.ID, 10); !errors.Is(err, errTOTPNotEnabled) {
		t.Fatalf("consume before enable: %v", err)
	}
	if _, err := store.disableOperatorTOTP(viewer.ID); !errors.Is(err, errTOTPNotEnabled) {
		t.Fatalf("disable pending-only account: %v", err)
	}
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPSecret != "SECRET-A" || rec.TOTPEnabled {
		t.Fatalf("disable changed a pending-only account: %+v", rec)
	}
	rotated, err := store.setPendingOperatorTOTP(viewer.ID, "SECRET-C")
	if err != nil || rotated.TOTPSecret != "SECRET-C" || rotated.TOTPEnabled {
		t.Fatalf("rotate pending secret = %+v, err=%v", rotated, err)
	}
	enabled, err := store.enableOperatorTOTP(viewer.ID, "SECRET-C", "", nil)
	if err != nil || !enabled.TOTPEnabled || enabled.TOTPSecret != "SECRET-C" || enabled.TOTPLastStep != 0 {
		t.Fatalf("enable record = %+v, err=%v", enabled, err)
	}
	if _, err := store.setPendingOperatorTOTP(viewer.ID, "SECRET-D"); !errors.Is(err, errTOTPAlreadyEnabled) {
		t.Fatalf("begin while enabled: %v", err)
	}
	if _, err := store.enableOperatorTOTP(viewer.ID, "SECRET-C", "", nil); !errors.Is(err, errTOTPAlreadyEnabled) {
		t.Fatalf("enable twice: %v", err)
	}
	if err := store.consumeOperatorTOTPStep(viewer.ID, 10); err != nil {
		t.Fatalf("consume step 10: %v", err)
	}
	for _, reused := range []int64{10, 9} {
		if err := store.consumeOperatorTOTPStep(viewer.ID, reused); !errors.Is(err, errTOTPStepReused) {
			t.Fatalf("consume reused step %d: %v", reused, err)
		}
	}
	if err := store.consumeOperatorTOTPStep(viewer.ID, 11); err != nil {
		t.Fatalf("consume step 11: %v", err)
	}
	if err := store.consumeOperatorTOTPStep("missing", 12); !errors.Is(err, errNotFound) {
		t.Fatalf("consume for missing operator: %v", err)
	}
	disabled, err := store.disableOperatorTOTP(viewer.ID)
	if err != nil || disabled.TOTPEnabled || disabled.TOTPSecret != "" || disabled.TOTPLastStep != 0 {
		t.Fatalf("disable record = %+v, err=%v", disabled, err)
	}
	if _, err := store.disableOperatorTOTP(viewer.ID); !errors.Is(err, errTOTPNotEnabled) {
		t.Fatalf("disable twice: %v", err)
	}

	// A failed disk write must roll back every in-memory transition.
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	goodPath := store.path
	breakStore := func() {
		store.mu.Lock()
		store.path = filepath.Join(blocker, "panel.json")
		store.mu.Unlock()
	}
	restoreStore := func() {
		store.mu.Lock()
		store.path = goodPath
		store.mu.Unlock()
	}
	breakStore()
	if _, err := store.setPendingOperatorTOTP(viewer.ID, "SECRET-E"); err == nil {
		t.Fatal("pending TOTP succeeded with a failing store")
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPSecret != "" || rec.TOTPEnabled {
		t.Fatalf("failed pending write leaked state: %+v", rec)
	}
	if _, err := store.setPendingOperatorTOTP(viewer.ID, "SECRET-E"); err != nil {
		t.Fatalf("pending after restore: %v", err)
	}
	breakStore()
	if _, err := store.enableOperatorTOTP(viewer.ID, "SECRET-E", "", nil); err == nil {
		t.Fatal("enable TOTP succeeded with a failing store")
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPEnabled || rec.TOTPSecret != "SECRET-E" {
		t.Fatalf("failed enable write leaked state: %+v", rec)
	}
	if _, err := store.enableOperatorTOTP(viewer.ID, "SECRET-E", "", nil); err != nil {
		t.Fatalf("enable after restore: %v", err)
	}
	breakStore()
	if err := store.consumeOperatorTOTPStep(viewer.ID, 5); err == nil {
		t.Fatal("consume TOTP step succeeded with a failing store")
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPLastStep != 0 {
		t.Fatalf("failed consume write leaked state: %+v", rec)
	}
	if err := store.consumeOperatorTOTPStep(viewer.ID, 5); err != nil {
		t.Fatalf("consume after restore: %v", err)
	}
	breakStore()
	if _, err := store.disableOperatorTOTP(viewer.ID); err == nil {
		t.Fatal("disable TOTP succeeded with a failing store")
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); !rec.TOTPEnabled || rec.TOTPSecret != "SECRET-E" || rec.TOTPLastStep != 5 {
		t.Fatalf("failed disable write leaked state: %+v", rec)
	}
	if _, err := store.disableOperatorTOTP(viewer.ID); err != nil {
		t.Fatalf("disable after restore: %v", err)
	}
}

func TestNamedOperatorTOTPLifecycle(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.now = clock.Now
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Viewer TOTP Secret! 2026"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	viewer := totpCreateOperator(t, root, "TOTP Viewer", operatorRoleViewer, viewerPassword)
	if viewer.TOTPEnabled {
		t.Fatalf("new operator already has TOTP enabled: %+v", viewer)
	}
	preSession, _, _ := operatorLogin(t, root, viewer.Name, viewerPassword)

	anonymous := operatorActor(t, root, "")
	if status, _, _ := anonymous.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp", map[string]any{}); status != http.StatusUnauthorized {
		t.Fatalf("anonymous TOTP begin status = %d", status)
	}
	if status, _, _ := preSession.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp", map[string]any{}); status != http.StatusForbidden {
		t.Fatalf("viewer TOTP begin status = %d", status)
	}

	started := totpBeginEnrolment(t, root, viewer.ID)
	secret := started.TOTP.Secret
	if len(secret) != 32 || started.Operator.TOTPEnabled || started.TOTP.Issuer != "LC Relay" ||
		started.TOTP.Account != viewer.Name || started.TOTP.Algorithm != "SHA1" ||
		started.TOTP.Digits != 6 || started.TOTP.PeriodSeconds != 30 {
		t.Fatalf("unexpected TOTP begin response: %+v", started)
	}
	if !strings.HasPrefix(started.TOTP.URI, "otpauth://totp/") || !strings.Contains(started.TOTP.URI, secret) {
		t.Fatalf("unexpected provisioning URI: %s", started.TOTP.URI)
	}
	if status, _, _ := preSession.request(http.MethodGet, "/api/overview", nil); status != http.StatusOK {
		t.Fatalf("pending TOTP enrolment revoked the existing session: %d", status)
	}
	status, _, listBody := root.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK || strings.Contains(string(listBody), secret) || strings.Contains(string(listBody), "totp_secret") {
		t.Fatalf("operator list exposed TOTP material: %d %s", status, listBody)
	}
	if !strings.Contains(string(listBody), `"totp_enabled":false`) {
		t.Fatalf("operator list lacks the TOTP state: %s", listBody)
	}

	code := totpCodeFor(t, secret, clock.Now())
	wrongCode := totpWrongCode(t, secret, clock.Now())
	status, _, body := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: wrongCode})
	if status != http.StatusBadRequest || !strings.Contains(string(body), errTOTPInvalidCode.Error()) {
		t.Fatalf("confirm with wrong code: %d %s", status, body)
	}
	status, _, body = root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: code})
	if status != http.StatusOK {
		t.Fatalf("confirm with valid code: %d %s", status, body)
	}
	confirmBody := decodeBody[totpConfirmResponse](t, body)
	confirmed := confirmBody.Operator
	if !confirmed.TOTPEnabled || confirmed.ID != viewer.ID {
		t.Fatalf("confirmed operator = %+v", confirmed)
	}
	recoveryCodes := confirmBody.RecoveryCodes
	assertRecoveryCodes(t, recoveryCodes, nil)
	if confirmed.TOTPRecoveryRemaining != totpRecoveryCodeCount {
		t.Fatalf("confirmed recovery remaining = %d, want %d", confirmed.TOTPRecoveryRemaining, totpRecoveryCodeCount)
	}
	if strings.Contains(string(body), secret) || strings.Contains(string(body), "totp_secret") {
		t.Fatalf("confirm response exposed the secret: %s", body)
	}
	status, _, listBody = root.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK || strings.Contains(string(listBody), secret) || strings.Contains(string(listBody), "totp_secret") ||
		strings.Contains(string(listBody), "totp_recovery_hashes") || strings.Contains(string(listBody), "totp_recovery_salt") {
		t.Fatalf("operator list after confirm exposed TOTP material: %d %s", status, listBody)
	}
	if !strings.Contains(string(listBody), `"totp_recovery_remaining":10`) {
		t.Fatalf("operator list lacks the recovery remaining count: %s", listBody)
	}
	for _, code := range recoveryCodes {
		if strings.Contains(string(listBody), code) {
			t.Fatalf("operator list exposed recovery code %q", code)
		}
	}
	if status, _, _ := preSession.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("confirm did not revoke the existing session: %d", status)
	}
	if status, _, _ := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp", map[string]any{}); status != http.StatusConflict {
		t.Fatalf("begin while enabled status = %d", status)
	}

	actor, status, header, body := totpLogin(t, root, viewer.Name, viewerPassword, "")
	if status != http.StatusUnauthorized || actor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("login without TOTP: status=%d token=%q cookies=%q body=%s", status, actor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != "totp_required" || got.Error != "verification code required" {
		t.Fatalf("missing TOTP error = %+v", got)
	}
	actor, status, header, body = totpLogin(t, root, viewer.Name, viewerPassword, wrongCode)
	if status != http.StatusUnauthorized || actor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("login with wrong TOTP: status=%d token=%q cookies=%q body=%s", status, actor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != "invalid_totp" || got.Error != "invalid verification code" {
		t.Fatalf("wrong TOTP error = %+v", got)
	}

	// Confirmation does not consume the code, so the first sign-in may use the
	// same 30-second window. A second sign-in with that code is a replay.
	session, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, code)
	if status != http.StatusOK || session.token == "" {
		t.Fatalf("first TOTP login: status=%d token=%q body=%s", status, session.token, body)
	}
	if login := decodeBody[operatorLoginResponse](t, body); !login.Authenticated || login.Role != operatorRoleViewer || login.Name != viewer.Name {
		t.Fatalf("first TOTP login response = %+v", login)
	}
	replayActor, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, code)
	if status != http.StatusUnauthorized || replayActor.token != "" {
		t.Fatalf("TOTP replay: status=%d token=%q body=%s", status, replayActor.token, body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != "invalid_totp" {
		t.Fatalf("replay error = %+v", got)
	}

	clock.Advance(30 * time.Second)
	code2 := totpCodeFor(t, secret, clock.Now())
	for code2 == code {
		clock.Advance(30 * time.Second)
		code2 = totpCodeFor(t, secret, clock.Now())
	}
	session2, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, code2)
	if status != http.StatusOK || session2.token == "" {
		t.Fatalf("next-step TOTP login: status=%d token=%q body=%s", status, session2.token, body)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatalf("read persisted state: %v", err)
	}
	if !strings.Contains(string(raw), secret) {
		t.Fatal("enabled TOTP secret was not persisted")
	}
	if strings.Contains(string(raw), viewerPassword) || strings.Contains(string(raw), rootPassword) {
		t.Fatal("panel.json contains a plaintext password")
	}
	if !strings.Contains(string(raw), "totp_recovery_hashes") || !strings.Contains(string(raw), "totp_recovery_salt") {
		t.Fatal("enabled TOTP recovery state was not persisted")
	}
	for _, code := range recoveryCodes {
		if strings.Contains(string(raw), code) || strings.Contains(string(raw), normalizeTOTPRecoveryCode(code)) {
			t.Fatalf("panel.json contains plaintext recovery code %q", code)
		}
	}

	// Restart keeps the factor enforced and the consumed step remembered.
	restarted := newTestAPI(t, dir)
	restarted.app.now = clock.Now
	_, status, _, body = totpLogin(t, restarted, viewer.Name, viewerPassword, "")
	if status != http.StatusUnauthorized || decodeBody[totpAuthError](t, body).Code != "totp_required" {
		t.Fatalf("login without TOTP after restart: %d %s", status, body)
	}
	_, status, _, body = totpLogin(t, restarted, viewer.Name, viewerPassword, code2)
	if status != http.StatusUnauthorized || decodeBody[totpAuthError](t, body).Code != "invalid_totp" {
		t.Fatalf("replay after restart: %d %s", status, body)
	}
	clock.Advance(30 * time.Second)
	code3 := totpCodeFor(t, secret, clock.Now())
	for code3 == code2 {
		clock.Advance(30 * time.Second)
		code3 = totpCodeFor(t, secret, clock.Now())
	}
	session3, status, _, body := totpLogin(t, restarted, viewer.Name, viewerPassword, code3)
	if status != http.StatusOK || session3.token == "" {
		t.Fatalf("TOTP login after restart: status=%d token=%q body=%s", status, session3.token, body)
	}

	// The built-in primary administrator ignores the TOTP field and keeps its
	// password-only break-glass path.
	status, _, body = restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: rootPassword, TOTP: "ignored"})
	if status != http.StatusOK {
		t.Fatalf("primary login with a TOTP field: %d %s", status, body)
	}
	status, _, body = restarted.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil)
	if status != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("disable TOTP: %d %s", status, body)
	}
	if status, _, _ := session3.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("disable did not revoke the TOTP session: %d", status)
	}
	if _, login, _ := operatorLogin(t, restarted, viewer.Name, viewerPassword); login.Role != operatorRoleViewer || login.Name != viewer.Name {
		t.Fatalf("password-only login after disable = %+v", login)
	}
	status, _, body = restarted.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil)
	if status != http.StatusConflict || !strings.Contains(string(body), errTOTPNotEnabled.Error()) {
		t.Fatalf("disable twice: %d %s", status, body)
	}

	status, _, listBody = restarted.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK || strings.Contains(string(listBody), secret) || strings.Contains(string(listBody), "totp_secret") {
		t.Fatalf("operator list after disable exposed TOTP material: %d %s", status, listBody)
	}
	if !strings.Contains(string(listBody), `"totp_enabled":false`) {
		t.Fatalf("operator list after disable lacks the TOTP state: %s", listBody)
	}
	if !strings.Contains(string(listBody), `"totp_recovery_remaining":0`) {
		t.Fatalf("operator list after disable lacks the cleared recovery count: %s", listBody)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "panel.json")); err != nil || strings.Contains(string(raw), "totp_recovery_salt") || strings.Contains(string(raw), "totp_recovery_hashes") {
		t.Fatalf("disabled TOTP kept recovery state: err=%v", err)
	}
	status, _, auditBody := restarted.request(http.MethodGet, "/api/audit", nil)
	if status != http.StatusOK {
		t.Fatalf("audit history: %d %s", status, auditBody)
	}
	history := decodeBody[auditHistoryResponse](t, auditBody)
	var actions []string
	for _, event := range history.Events {
		if !strings.HasPrefix(event.Action, "operator.totp_") {
			continue
		}
		actions = append(actions, event.Action)
		if event.Actor != "Primary administrator" || event.Role != operatorRoleAdmin || event.Operator != "" {
			t.Fatalf("unexpected TOTP audit actor: %+v", event)
		}
	}
	wantActions := []string{"operator.totp_disable", "operator.totp_confirm", "operator.totp_begin"}
	if len(actions) != len(wantActions) {
		t.Fatalf("TOTP audit actions = %v, want %v", actions, wantActions)
	}
	for i, want := range wantActions {
		if actions[i] != want {
			t.Fatalf("TOTP audit actions = %v, want %v", actions, wantActions)
		}
	}
	for _, secretValue := range []string{secret, viewerPassword, rootPassword, "totp_secret"} {
		if strings.Contains(string(auditBody), secretValue) {
			t.Fatalf("audit trail exposed %q", secretValue)
		}
	}
	for _, code := range recoveryCodes {
		if strings.Contains(string(auditBody), code) || strings.Contains(string(auditBody), normalizeTOTPRecoveryCode(code)) {
			t.Fatalf("audit trail exposed recovery code %q", code)
		}
	}

	status, _, authBody := restarted.request(http.MethodGet, "/api/auth-audit", nil)
	if status != http.StatusOK {
		t.Fatalf("auth audit history: %d %s", status, authBody)
	}
	authHistory := decodeBody[authAuditHistoryResponse](t, authBody)
	var viewerFailures, viewerSuccesses int
	for _, event := range authHistory.Events {
		if event.Name != viewer.Name && event.Operator != viewer.ID {
			continue
		}
		switch event.Outcome {
		case authAuditOutcomeFailure:
			if event.Status != http.StatusUnauthorized || event.Role != "" || event.Operator != "" || event.Name != viewer.Name {
				t.Fatalf("TOTP failure audit row = %+v", event)
			}
			viewerFailures++
		case authAuditOutcomeSuccess:
			if event.Status != http.StatusOK || event.Role != operatorRoleViewer || event.Operator != viewer.ID {
				t.Fatalf("TOTP success audit row = %+v", event)
			}
			viewerSuccesses++
		}
	}
	if viewerFailures != 5 || viewerSuccesses != 5 {
		t.Fatalf("viewer auth audit rows: failures=%d successes=%d, want 5 and 5", viewerFailures, viewerSuccesses)
	}
	for _, secretValue := range []string{secret, viewerPassword, rootPassword} {
		if strings.Contains(string(authBody), secretValue) {
			t.Fatalf("auth audit exposed %q", secretValue)
		}
	}
	for _, code := range recoveryCodes {
		if strings.Contains(string(authBody), code) || strings.Contains(string(authBody), normalizeTOTPRecoveryCode(code)) {
			t.Fatalf("auth audit exposed recovery code %q", code)
		}
	}
}

func TestTOTPRecoveryCodeLifecycle(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.now = clock.Now
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Recovery Code Secret! 2026"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	viewer := totpCreateOperator(t, root, "Recovery Viewer", operatorRoleViewer, viewerPassword)
	started := totpBeginEnrolment(t, root, viewer.ID)
	secret := started.TOTP.Secret
	code := totpCodeFor(t, secret, clock.Now())
	status, _, body := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: code})
	if status != http.StatusOK {
		t.Fatalf("confirm TOTP: %d %s", status, body)
	}
	oldCodes := decodeBody[totpConfirmResponse](t, body).RecoveryCodes
	assertRecoveryCodes(t, oldCodes, nil)

	// A hyphen-free lowercase spelling is accepted and consumes exactly one code.
	firstLogin, status, header, body := totpRecoveryLogin(t, root, viewer.Name, viewerPassword, strings.ToLower(strings.ReplaceAll(oldCodes[0], "-", "")))
	if status != http.StatusOK || firstLogin.token == "" || len(header.Values("Set-Cookie")) == 0 {
		t.Fatalf("recovery login: status=%d token=%q body=%s", status, firstLogin.token, body)
	}
	if login := decodeBody[operatorLoginResponse](t, body); !login.Authenticated || login.Role != operatorRoleViewer || login.Name != viewer.Name {
		t.Fatalf("recovery login response = %+v", login)
	}
	reuseActor, status, header, body := totpRecoveryLogin(t, root, viewer.Name, viewerPassword, oldCodes[0])
	if status != http.StatusUnauthorized || reuseActor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("recovery reuse: status=%d token=%q cookies=%q body=%s", status, reuseActor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != authErrorCodeInvalidRecovery || got.Error != "invalid recovery code" {
		t.Fatalf("recovery reuse error = %+v", got)
	}
	malformedActor, status, header, body := totpRecoveryLogin(t, root, viewer.Name, viewerPassword, "not-a-code")
	if status != http.StatusUnauthorized || malformedActor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("malformed recovery code: status=%d token=%q cookies=%q body=%s", status, malformedActor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != authErrorCodeInvalidRecovery {
		t.Fatalf("malformed recovery error = %+v", got)
	}
	status, _, listBody := root.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK || !strings.Contains(string(listBody), `"totp_recovery_remaining":9`) {
		t.Fatalf("operator list after one recovery login: %d %s", status, listBody)
	}
	for _, code := range oldCodes {
		if strings.Contains(string(listBody), code) || strings.Contains(string(listBody), normalizeTOTPRecoveryCode(code)) {
			t.Fatalf("operator list exposed recovery code %q", code)
		}
	}

	if status, _, _ := operatorActor(t, root, "").request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/recovery-codes", map[string]any{}); status != http.StatusUnauthorized {
		t.Fatalf("anonymous recovery regenerate status = %d", status)
	}
	if status, _, _ := firstLogin.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/recovery-codes", map[string]any{}); status != http.StatusForbidden {
		t.Fatalf("viewer recovery regenerate status = %d", status)
	}

	// A recovery sign-in leaves the authenticator path untouched.
	clock.Advance(30 * time.Second)
	nextCode := totpCodeFor(t, secret, clock.Now())
	for nextCode == code {
		clock.Advance(30 * time.Second)
		nextCode = totpCodeFor(t, secret, clock.Now())
	}
	totpSession, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, nextCode)
	if status != http.StatusOK || totpSession.token == "" {
		t.Fatalf("TOTP login after recovery login: status=%d token=%q body=%s", status, totpSession.token, body)
	}

	status, _, body = root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/recovery-codes", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("regenerate recovery codes: %d %s", status, body)
	}
	regenerated := decodeBody[totpConfirmResponse](t, body)
	newCodes := regenerated.RecoveryCodes
	assertRecoveryCodes(t, newCodes, assertRecoveryCodes(t, oldCodes, nil))
	if regenerated.Operator.TOTPRecoveryRemaining != totpRecoveryCodeCount {
		t.Fatalf("regenerated recovery remaining = %d", regenerated.Operator.TOTPRecoveryRemaining)
	}
	if status, _, _ := firstLogin.request(http.MethodGet, "/api/overview", nil); status != http.StatusOK {
		t.Fatalf("regenerate revoked the viewer session: %d", status)
	}
	staleActor, status, header, body := totpRecoveryLogin(t, root, viewer.Name, viewerPassword, oldCodes[1])
	if status != http.StatusUnauthorized || staleActor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("old recovery code after regenerate: status=%d token=%q cookies=%q body=%s", status, staleActor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != authErrorCodeInvalidRecovery {
		t.Fatalf("old recovery code error = %+v", got)
	}
	sessionA, status, _, body := totpRecoveryLogin(t, root, viewer.Name, viewerPassword, newCodes[0])
	if status != http.StatusOK || sessionA.token == "" {
		t.Fatalf("new recovery login: status=%d token=%q body=%s", status, sessionA.token, body)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatalf("read persisted state: %v", err)
	}
	for _, persisted := range append(append([]string{}, oldCodes...), newCodes...) {
		if strings.Contains(string(raw), persisted) || strings.Contains(string(raw), normalizeTOTPRecoveryCode(persisted)) {
			t.Fatalf("panel.json contains plaintext recovery code %q", persisted)
		}
	}

	restarted := newTestAPI(t, dir)
	restarted.app.now = clock.Now
	if status, _, body := restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: rootPassword}); status != http.StatusOK {
		t.Fatalf("primary login after restart: %d %s", status, body)
	}
	replayActor, status, header, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[0])
	if status != http.StatusUnauthorized || replayActor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("recovery replay after restart: status=%d token=%q cookies=%q body=%s", status, replayActor.token, header.Values("Set-Cookie"), body)
	}
	if got := decodeBody[totpAuthError](t, body); got.Code != authErrorCodeInvalidRecovery {
		t.Fatalf("recovery replay after restart error = %+v", got)
	}
	if session, status, _, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[1]); status != http.StatusOK || session.token == "" {
		t.Fatalf("recovery login after restart: status=%d token=%q body=%s", status, session.token, body)
	}

	store := restarted.app.store
	goodPath := store.path
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	breakStore := func() {
		store.mu.Lock()
		store.path = filepath.Join(blocker, "panel.json")
		store.mu.Unlock()
	}
	restoreStore := func() {
		store.mu.Lock()
		store.path = goodPath
		store.mu.Unlock()
	}

	breakStore()
	failedActor, status, header, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[2])
	if status != http.StatusInternalServerError || failedActor.token != "" || len(header.Values("Set-Cookie")) != 0 || !strings.Contains(string(body), "could not save two-factor state") {
		t.Fatalf("recovery login with failing store: status=%d token=%q cookies=%q body=%s", status, failedActor.token, header.Values("Set-Cookie"), body)
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); len(rec.TOTPRecoveryHashes) != 8 {
		t.Fatalf("failed recovery consume changed hashes: %d", len(rec.TOTPRecoveryHashes))
	}
	if session, status, _, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[2]); status != http.StatusOK || session.token == "" {
		t.Fatalf("recovery login after store restore: status=%d token=%q body=%s", status, session.token, body)
	}

	breakStore()
	status, _, body = restarted.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/recovery-codes", map[string]any{})
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "could not save operator") {
		t.Fatalf("regenerate with failing store: %d %s", status, body)
	}
	restoreStore()
	status, _, listBody = restarted.request(http.MethodGet, "/api/operators", nil)
	if status != http.StatusOK || !strings.Contains(string(listBody), `"totp_recovery_remaining":7`) {
		t.Fatalf("operator list after failed regenerate: %d %s", status, listBody)
	}

	breakStore()
	status, _, body = restarted.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil)
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "could not save operator") {
		t.Fatalf("disable with failing store: %d %s", status, body)
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); !rec.TOTPEnabled || len(rec.TOTPRecoveryHashes) != 7 || rec.TOTPRecoverySalt == "" {
		t.Fatalf("failed disable leaked recovery state: enabled=%v hashes=%d", rec.TOTPEnabled, len(rec.TOTPRecoveryHashes))
	}
	sessionB, status, _, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[3])
	if status != http.StatusOK || sessionB.token == "" {
		t.Fatalf("recovery login after failed disable: status=%d token=%q body=%s", status, sessionB.token, body)
	}

	status, _, body = restarted.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil)
	if status != http.StatusNoContent || len(body) != 0 {
		t.Fatalf("disable TOTP: %d %s", status, body)
	}
	if status, _, _ := sessionB.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("disable did not revoke the recovery session: %d", status)
	}
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPEnabled || rec.TOTPRecoverySalt != "" || len(rec.TOTPRecoveryHashes) != 0 {
		t.Fatalf("disabled operator kept recovery state: %+v", rec)
	}
	raw, err = os.ReadFile(filepath.Join(dir, "panel.json"))
	if err != nil {
		t.Fatalf("read persisted state after disable: %v", err)
	}
	if strings.Contains(string(raw), "totp_recovery_salt") || strings.Contains(string(raw), "totp_recovery_hashes") {
		t.Fatal("panel.json kept recovery state after disable")
	}
	if sessionC, status, _, body := totpRecoveryLogin(t, restarted, viewer.Name, viewerPassword, newCodes[4]); status != http.StatusOK || sessionC.token == "" {
		t.Fatalf("password-only login after disable: status=%d token=%q body=%s", status, sessionC.token, body)
	}
	if status, _, body := restarted.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/recovery-codes", map[string]any{}); status != http.StatusConflict {
		t.Fatalf("regenerate while disabled: %d %s", status, body)
	}

	status, _, auditBody := restarted.request(http.MethodGet, "/api/audit", nil)
	if status != http.StatusOK {
		t.Fatalf("audit history: %d %s", status, auditBody)
	}
	history := decodeBody[auditHistoryResponse](t, auditBody)
	var actions []string
	for _, event := range history.Events {
		if strings.HasPrefix(event.Action, "operator.totp_") {
			actions = append(actions, event.Action)
		}
	}
	wantActions := []string{"operator.totp_disable", "operator.totp_recovery_regenerate", "operator.totp_confirm", "operator.totp_begin"}
	if len(actions) != len(wantActions) {
		t.Fatalf("TOTP audit actions = %v, want %v", actions, wantActions)
	}
	for i, want := range wantActions {
		if actions[i] != want {
			t.Fatalf("TOTP audit actions = %v, want %v", actions, wantActions)
		}
	}
	status, _, authBody := restarted.request(http.MethodGet, "/api/auth-audit", nil)
	if status != http.StatusOK {
		t.Fatalf("auth audit history: %d %s", status, authBody)
	}
	for _, exposed := range append(append([]string{secret, viewerPassword, rootPassword, "totp_secret", "totp_recovery_salt", "totp_recovery_hashes"}, oldCodes...), newCodes...) {
		if strings.Contains(string(auditBody), exposed) || strings.Contains(string(authBody), exposed) {
			t.Fatalf("audit history exposed %q", exposed)
		}
	}
}

func TestTOTPFailuresShareLoginThrottle(t *testing.T) {
	dir := t.TempDir()
	root := newThrottleTestAPI(t, dir, 2, 30)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.now = clock.Now
	root.app.loginThrottle.now = clock.Now
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Throttle TOTP Secret! 2026"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	viewer := totpCreateOperator(t, root, "Throttle TOTP", operatorRoleViewer, viewerPassword)
	started := totpBeginEnrolment(t, root, viewer.ID)
	secret := started.TOTP.Secret
	code := totpCodeFor(t, secret, clock.Now())
	if status, _, body := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: code}); status != http.StatusOK {
		t.Fatalf("confirm TOTP: %d %s", status, body)
	}

	actor, status, header, body := totpLogin(t, root, viewer.Name, viewerPassword, "")
	if status != http.StatusUnauthorized || header.Get("Retry-After") != "" || actor.token != "" {
		t.Fatalf("first TOTP failure: status=%d retry=%q token=%q body=%s", status, header.Get("Retry-After"), actor.token, body)
	}
	wrongCode := totpWrongCode(t, secret, clock.Now())
	actor, status, header, body = totpLogin(t, root, viewer.Name, viewerPassword, wrongCode)
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" || actor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("threshold TOTP failure: status=%d retry=%q token=%q cookies=%q body=%s", status, header.Get("Retry-After"), actor.token, header.Values("Set-Cookie"), body)
	}
	if !strings.Contains(string(body), loginThrottleError) {
		t.Fatalf("throttled body = %s", body)
	}
	// While the account key is locked, even a valid code is refused and is not
	// consumed.
	actor, status, header, body = totpLogin(t, root, viewer.Name, viewerPassword, code)
	if status != http.StatusTooManyRequests || header.Get("Retry-After") != "30" || actor.token != "" || len(header.Values("Set-Cookie")) != 0 {
		t.Fatalf("locked valid TOTP: status=%d retry=%q token=%q cookies=%q body=%s", status, header.Get("Retry-After"), actor.token, header.Values("Set-Cookie"), body)
	}
	clock.Advance(30 * time.Second)
	nextCode := totpCodeFor(t, secret, clock.Now())
	for nextCode == code {
		clock.Advance(30 * time.Second)
		nextCode = totpCodeFor(t, secret, clock.Now())
	}
	session, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, nextCode)
	if status != http.StatusOK || session.token == "" {
		t.Fatalf("post-lockout TOTP login: status=%d token=%q body=%s", status, session.token, body)
	}
	status, _, authBody := root.request(http.MethodGet, "/api/auth-audit", nil)
	if status != http.StatusOK {
		t.Fatalf("auth audit: %d %s", status, authBody)
	}
	history := decodeBody[authAuditHistoryResponse](t, authBody)
	var saw401, saw429 bool
	for _, event := range history.Events {
		if event.Name != viewer.Name {
			continue
		}
		if event.Status == http.StatusUnauthorized && event.Outcome == authAuditOutcomeFailure && event.Role == "" && event.Operator == "" {
			saw401 = true
		}
		if event.Status == http.StatusTooManyRequests && event.Outcome == authAuditOutcomeFailure && event.Role == "" && event.Operator == "" {
			saw429 = true
		}
	}
	if !saw401 || !saw429 {
		t.Fatalf("throttle audit rows: 401=%v 429=%v", saw401, saw429)
	}
}

func TestTOTPPersistenceFailuresDoNotIssueSessions(t *testing.T) {
	dir := t.TempDir()
	root := newTestAPI(t, dir)
	clock := &loginThrottleClock{now: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
	root.app.now = clock.Now
	const (
		rootPassword   = "correct horse battery staple"
		viewerPassword = "Durable TOTP Secret! 2026"
	)
	if status, _, body := root.request(http.MethodPost, "/api/setup", passwordRequest{Password: rootPassword}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	viewer := totpCreateOperator(t, root, "Durable TOTP", operatorRoleViewer, viewerPassword)
	store := root.app.store
	goodPath := store.path
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	breakStore := func() {
		store.mu.Lock()
		store.path = filepath.Join(blocker, "panel.json")
		store.mu.Unlock()
	}
	restoreStore := func() {
		store.mu.Lock()
		store.path = goodPath
		store.mu.Unlock()
	}

	breakStore()
	status, _, body := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp", map[string]any{})
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "could not save operator") {
		t.Fatalf("begin with failing store: %d %s", status, body)
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPSecret != "" || rec.TOTPEnabled {
		t.Fatalf("failed begin leaked state: %+v", rec)
	}
	started := totpBeginEnrolment(t, root, viewer.ID)
	secret := started.TOTP.Secret
	code := totpCodeFor(t, secret, clock.Now())

	breakStore()
	status, _, body = root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: code})
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "could not save operator") {
		t.Fatalf("confirm with failing store: %d %s", status, body)
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPEnabled {
		t.Fatalf("failed confirm leaked state: %+v", rec)
	}
	if status, _, body := root.request(http.MethodPost, "/api/operators/"+viewer.ID+"/totp/confirm", operatorTOTPCodeRequest{Code: code}); status != http.StatusOK {
		t.Fatalf("confirm after restore: %d %s", status, body)
	}

	// The consumed step is persisted before session creation. A failed write
	// must not issue a session, and the rollback leaves the code unconsumed.
	breakStore()
	actor, status, header, body := totpLogin(t, root, viewer.Name, viewerPassword, code)
	if status != http.StatusInternalServerError || actor.token != "" || len(header.Values("Set-Cookie")) != 0 || !strings.Contains(string(body), "could not save two-factor state") {
		t.Fatalf("login with failing TOTP state store: status=%d token=%q cookies=%q body=%s", status, actor.token, header.Values("Set-Cookie"), body)
	}
	restoreStore()
	if rec, _ := store.operatorByID(viewer.ID); rec.TOTPLastStep != 0 {
		t.Fatalf("failed consume leaked step: %+v", rec)
	}
	session, status, _, body := totpLogin(t, root, viewer.Name, viewerPassword, code)
	if status != http.StatusOK || session.token == "" {
		t.Fatalf("login after TOTP state restore: status=%d token=%q body=%s", status, session.token, body)
	}

	breakStore()
	status, _, body = root.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil)
	if status != http.StatusInternalServerError || !strings.Contains(string(body), "could not save operator") {
		t.Fatalf("disable with failing store: %d %s", status, body)
	}
	restoreStore()
	if status, _, _ := session.request(http.MethodGet, "/api/overview", nil); status != http.StatusOK {
		t.Fatalf("failed disable revoked the session: %d", status)
	}
	if rec, _ := store.operatorByID(viewer.ID); !rec.TOTPEnabled || rec.TOTPSecret != secret {
		t.Fatalf("failed disable leaked state: %+v", rec)
	}
	if status, _, body := root.request(http.MethodDelete, "/api/operators/"+viewer.ID+"/totp", nil); status != http.StatusNoContent {
		t.Fatalf("disable after restore: %d %s", status, body)
	}
	if status, _, _ := session.request(http.MethodGet, "/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("disable after restore did not revoke the session: %d", status)
	}
}
