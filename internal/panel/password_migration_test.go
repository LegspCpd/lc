package panel

import (
	"net/http"
	"testing"
)

const (
	testAdminPassword = "correct horse battery staple"
)

func TestArgon2idPasswordHashRoundTrip(t *testing.T) {
	salt, err := randomBytes(argonSaltLen)
	if err != nil {
		t.Fatal(err)
	}
	encodedSalt := encodeSalt(salt)
	encodedHash := hashPasswordArgon2id(testAdminPassword, salt)
	if encodedHash == "" || encodedHash == encodedSalt {
		t.Fatal("invalid Argon2id encoding")
	}
	if !passwordMatchesArgon2id(testAdminPassword, encodedHash, encodedSalt) {
		t.Fatal("correct Argon2id password rejected")
	}
	if passwordMatchesArgon2id("wrong password", encodedHash, encodedSalt) {
		t.Fatal("wrong Argon2id password accepted")
	}
	if passwordMatchesArgon2id(testAdminPassword, encodedHash, "%%%") {
		t.Fatal("malformed Argon2id salt accepted")
	}
	shortSalt := encodeSalt(salt[:argonSaltLen-1])
	if passwordMatchesArgon2id(testAdminPassword, encodedHash, shortSalt) {
		t.Fatal("short Argon2id salt accepted")
	}
	if passwordMatchesArgon2id(testAdminPassword, "%%%", encodedSalt) {
		t.Fatal("malformed Argon2id hash accepted")
	}
}

func TestSetupPersistsArgon2id(t *testing.T) {
	api := newTestAPI(t, t.TempDir())
	status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: testAdminPassword})
	if status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	hash, salt, scheme, iterations, initialized := api.app.store.passwordRecord()
	if !initialized || scheme != passwordSchemeArgon2id || iterations != 0 {
		t.Fatalf("unexpected password record metadata: initialized=%v scheme=%q iterations=%d", initialized, scheme, iterations)
	}
	if !passwordMatchesArgon2id(testAdminPassword, hash, salt) {
		t.Fatal("persisted verifier is not Argon2id")
	}
	if passwordMatches(testAdminPassword, hash, salt, passwordIterations) {
		t.Fatal("new password unexpectedly verified through legacy PBKDF2")
	}
}

func TestLegacyPasswordUpgradedAfterLogin(t *testing.T) {
	dir := t.TempDir()
	api := newTestAPI(t, dir)
	const legacyIterations = 1000
	legacySalt, err := randomBytes(argonSaltLen)
	if err != nil {
		t.Fatal(err)
	}
	legacyHash := hashPassword(testAdminPassword, legacyIterations, legacySalt)
	if err := api.app.store.initialize(legacyHash, encodeSalt(legacySalt), "", legacyIterations); err != nil {
		t.Fatalf("seed legacy state: %v", err)
	}

	if status, _, _ := api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "wrong password"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong legacy password status = %d", status)
	}
	hash, salt, scheme, iterations, _ := api.app.store.passwordRecord()
	if scheme != "" || hash != legacyHash || salt != encodeSalt(legacySalt) || iterations != legacyIterations {
		t.Fatal("failed login changed legacy password record")
	}

	if status, _, body := api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: testAdminPassword}); status != http.StatusOK {
		t.Fatalf("legacy login: %d %s", status, body)
	}
	upgradedHash, upgradedSalt, scheme, iterations, _ := api.app.store.passwordRecord()
	if scheme != passwordSchemeArgon2id || iterations != 0 || upgradedHash == legacyHash || upgradedSalt == encodeSalt(legacySalt) {
		t.Fatalf("legacy record was not upgraded: scheme=%q iterations=%d", scheme, iterations)
	}
	if !passwordMatchesArgon2id(testAdminPassword, upgradedHash, upgradedSalt) {
		t.Fatal("upgraded record does not verify the original password")
	}

	api.token = ""
	if status, _, _ := api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: "wrong password"}); status != http.StatusUnauthorized {
		t.Fatalf("wrong upgraded password status = %d", status)
	}
	if status, _, body := api.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: testAdminPassword}); status != http.StatusOK {
		t.Fatalf("upgraded login: %d %s", status, body)
	}

	restarted := newTestAPI(t, dir)
	status, _, body := restarted.request(http.MethodPost, "/api/auth/login", passwordRequest{Password: testAdminPassword})
	if restarted.app.store.snapshot().AdminPasswordScheme != passwordSchemeArgon2id {
		t.Fatal("upgraded scheme was not persisted")
	}
	if status != http.StatusOK {
		t.Fatalf("login after restart with upgraded record: %d %s", status, body)
	}
}
