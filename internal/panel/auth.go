package panel

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	passwordIterations = 210000
	// New passwords use Argon2id with the OWASP minimum memory-hard profile:
	// 19 MiB, two passes and one lane. The legacy PBKDF2 path stays readable
	// so an upgrade never locks an existing administrator out.
	passwordSchemeArgon2id = "argon2id"
	argonTime              = 2
	argonMemoryKiB         = 19 * 1024
	argonThreads           = 1
	argonKeyLen            = 32
	argonSaltLen           = 16
	sessionCookieName      = "lc_admin_session"
	sessionTTL             = 12 * time.Hour
	csrfHeaderName         = "X-LC-Request"
	csrfHeaderValue        = "dashboard"
)

// pbkdf2SHA256 is a small RFC 8018 PBKDF2-HMAC-SHA256 implementation retained
// only to verify and migrate legacy password records.
func pbkdf2SHA256(password, salt []byte, iterations, keyLen int) []byte {
	hashLen := sha256.Size
	blocks := (keyLen + hashLen - 1) / hashLen
	ret := make([]byte, 0, blocks*hashLen)
	u := make([]byte, hashLen)
	var counter [4]byte
	for block := 1; block <= blocks; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		binary.BigEndian.PutUint32(counter[:], uint32(block))
		mac.Write(counter[:])
		t := mac.Sum(nil)
		copy(u, t)
		for i := 1; i < iterations; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		ret = append(ret, t...)
	}
	return ret[:keyLen]
}

type session struct {
	expiresAt  time.Time
	role       string
	operator   string
	name       string
	credential string
}

type sessionPrincipal struct {
	Role                  string
	Operator              string
	Name                  string
	credentialHashVersion string
}

type sessionManager struct {
	mu       sync.Mutex
	sessions map[string]session
}

func newSessionManager() *sessionManager {
	return &sessionManager{sessions: make(map[string]session)}
}

// create issues the built-in primary administrator session. Named accounts
// use createOperator and carry their role and record ID in the server-side
// session, never in a client-controlled cookie.
func (m *sessionManager) create() (string, error) {
	return m.createPrincipal(operatorRoleAdmin, "", "Primary administrator", "")
}

func (m *sessionManager) createOperator(rec OperatorRecord) (string, error) {
	if rec.ID == "" || !rec.Enabled || !validOperatorRole(rec.Role) || rec.PasswordHash == "" || rec.PasswordSalt == "" || (rec.TOTPEnabled && rec.TOTPSecret == "") {
		return "", errors.New("panel: operator cannot receive a session")
	}
	return m.createPrincipal(rec.Role, rec.ID, rec.Name, verifierVersion(rec))
}

func verifierVersion(rec OperatorRecord) string {
	version := rec.PasswordHash + "\x00" + rec.PasswordSalt
	if rec.TOTPEnabled {
		version += "\x00totp\x00" + rec.TOTPSecret
	}
	return version
}

func (m *sessionManager) createPrincipal(role, operator, name, credential string) (string, error) {
	token, err := randomToken(32)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for key, sess := range m.sessions {
		if !now.Before(sess.expiresAt) {
			delete(m.sessions, key)
		}
	}
	m.sessions[hashToken(token)] = session{expiresAt: now.Add(sessionTTL), role: role, operator: operator, name: name, credential: credential}
	return token, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (m *sessionManager) valid(token string) bool {
	_, ok := m.principal(token)
	return ok
}

func (m *sessionManager) principal(token string) (sessionPrincipal, bool) {
	if token == "" {
		return sessionPrincipal{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := hashToken(token)
	sess, ok := m.sessions[key]
	if !ok {
		return sessionPrincipal{}, false
	}
	if !time.Now().Before(sess.expiresAt) {
		delete(m.sessions, key)
		return sessionPrincipal{}, false
	}
	if !validOperatorRole(sess.role) || (sess.operator == "" && (sess.role != operatorRoleAdmin || sess.credential != "")) || (sess.operator != "" && sess.credential == "") {
		delete(m.sessions, key)
		return sessionPrincipal{}, false
	}
	return sessionPrincipal{Role: sess.role, Operator: sess.operator, Name: sess.name, credentialHashVersion: sess.credential}, true
}

func (m *sessionManager) revoke(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	delete(m.sessions, hashToken(token))
	m.mu.Unlock()
}

// revokeOperator invalidates every live session for a changed, disabled or
// removed named account. The primary administrator has no operator ID and is
// intentionally unaffected.
func (m *sessionManager) revokeOperator(id string) {
	if id == "" {
		return
	}
	m.mu.Lock()
	for token, sess := range m.sessions {
		if sess.operator == id {
			delete(m.sessions, token)
		}
	}
	m.mu.Unlock()
}

func hashPassword(password string, iterations int, salt []byte) string {
	return base64.RawStdEncoding.EncodeToString(pbkdf2SHA256([]byte(password), salt, iterations, 32))
}

func passwordMatches(password, expectedB64, saltB64 string, iterations int) bool {
	salt, err := base64.RawStdEncoding.DecodeString(saltB64)
	if err != nil || iterations < 1 || iterations > 1000000 {
		return false
	}
	actual := pbkdf2SHA256([]byte(password), salt, iterations, 32)
	expected, err := base64.RawStdEncoding.DecodeString(expectedB64)
	if err != nil || len(expected) != len(actual) {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func hashPasswordArgon2id(password string, salt []byte) string {
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	return base64.RawStdEncoding.EncodeToString(key)
}

func passwordMatchesArgon2id(password, expectedB64, saltB64 string) bool {
	salt, err := base64.RawStdEncoding.DecodeString(saltB64)
	if err != nil || len(salt) != argonSaltLen {
		return false
	}
	actual := argon2.IDKey([]byte(password), salt, argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
	expected, err := base64.RawStdEncoding.DecodeString(expectedB64)
	if err != nil || len(expected) != len(actual) {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (a *App) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionTTL / time.Second),
	})
}

func (a *App) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (a *App) sessionFromRequest(r *http.Request) (string, sessionPrincipal, bool) {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return "", sessionPrincipal{}, false
	}
	principal, ok := a.sessions.principal(c.Value)
	if !ok {
		return "", sessionPrincipal{}, false
	}
	if principal.Operator != "" {
		// Re-check the account state held by this store on every request so
		// that a missed eager revocation cannot preserve stale authority.
		// Sessions are also revoked eagerly on every saved account change.
		rec, exists := a.store.operatorByID(principal.Operator)
		if !exists || !rec.Enabled || rec.Role != principal.Role || verifierVersion(rec) != principal.credentialHashVersion {
			a.sessions.revoke(c.Value)
			return "", sessionPrincipal{}, false
		}
		principal.Name = rec.Name
	}
	return c.Value, principal, true
}
