package panel

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LegspCpd/lc/internal/lc"
	"golang.org/x/crypto/argon2"
)

const maxJSONBody = 64 << 10

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON request")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("request must contain one JSON object")
	}
	return nil
}

func (a *App) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, principal, ok := a.sessionFromRequest(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if principal.Role != operatorRoleAdmin {
			writeError(w, http.StatusForbidden, "administrator role required")
			return
		}
		next(w, r)
	}
}

// view allows any authenticated operator to read the explicitly selected
// non-secret monitoring endpoints. Credentials, bundles, webhook settings and
// every mutation stay behind auth (the administrator role).
func (a *App) view(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, ok := a.sessionFromRequest(r); !ok {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		next(w, r)
	}
}

func (a *App) version() string {
	if a.opts.Version == "" {
		return "dev"
	}
	return a.opts.Version
}

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"product": "lc",
		"version": a.version(),
		"profile": a.opts.Profile,
	})
}

func (a *App) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	_, principal, authenticated := a.sessionFromRequest(r)
	role, name := "", ""
	if authenticated {
		role, name = principal.Role, principal.Name
	}
	writeJSON(w, http.StatusOK, struct {
		Initialized   bool   `json:"initialized"`
		Authenticated bool   `json:"authenticated"`
		Role          string `json:"role,omitempty"`
		Name          string `json:"name,omitempty"`
	}{
		Initialized:   a.store.snapshot().Initialized,
		Authenticated: authenticated,
		Role:          role,
		Name:          name,
	})
}

type passwordRequest struct {
	Username     string `json:"username,omitempty"`
	Password     string `json:"password"`
	TOTP         string `json:"totp,omitempty"`
	RecoveryCode string `json:"recovery_code,omitempty"`
}

func writeAuthError(w http.ResponseWriter, status int, message, code string) {
	payload := map[string]string{"error": message}
	if code != "" {
		payload["code"] = code
	}
	writeJSON(w, status, payload)
}

type loginResponse struct {
	Authenticated bool   `json:"authenticated"`
	Role          string `json:"role,omitempty"`
	Name          string `json:"name,omitempty"`
}

func validPassword(password string) bool {
	n := utf8.RuneCountInString(password)
	return n >= 10 && n <= 128
}

func (a *App) handleSetup(w http.ResponseWriter, r *http.Request) {
	if a.store.snapshot().Initialized {
		writeError(w, http.StatusConflict, "already initialized")
		return
	}
	var req passwordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validPassword(req.Password) {
		writeError(w, http.StatusBadRequest, "password must be 10-128 characters")
		return
	}
	salt, err := randomBytes(argonSaltLen)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not initialize")
		return
	}
	hash := hashPasswordArgon2id(req.Password, salt)
	if err := a.store.initialize(hash, encodeSalt(salt), passwordSchemeArgon2id, 0); err != nil {
		if errors.Is(err, errAlreadyInitialized) {
			writeError(w, http.StatusConflict, "already initialized")
		} else {
			writeError(w, http.StatusInternalServerError, "could not save initial state")
		}
		return
	}
	token, err := a.sessions.create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	a.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, map[string]bool{"initialized": true, "authenticated": true})
}

func encodeSalt(salt []byte) string {
	return base64.RawStdEncoding.EncodeToString(salt)
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	hash, salt, scheme, iterations, initialized := a.store.passwordRecord()
	if !initialized {
		writeError(w, http.StatusConflict, "setup required")
		return
	}
	var req passwordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Username != "" {
		a.handleOperatorLogin(w, r, req)
		return
	}
	if retryAfter, locked := a.loginThrottle.retryAfter(loginThrottleBuiltinKey); locked {
		// A locked-out account is refused before any password hashing or fixed
		// failure delay. The audit row is best effort and never changes the 429.
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    authAuditPrimaryName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusTooManyRequests,
		})
		writeLoginThrottleError(w, retryAfter)
		return
	}
	var valid bool
	if len(req.Password) <= 512 {
		switch scheme {
		case passwordSchemeArgon2id:
			valid = passwordMatchesArgon2id(req.Password, hash, salt)
		case "", "pbkdf2-sha256":
			valid = passwordMatches(req.Password, hash, salt, iterations)
		}
	}
	if !valid {
		time.Sleep(180 * time.Millisecond)
		if retryAfter, locked := a.loginThrottle.recordFailure(loginThrottleBuiltinKey); locked {
			// The attempt that reaches the threshold also answers as throttled.
			_ = a.recordAuthAudit(AuthAuditEvent{
				Outcome: authAuditOutcomeFailure,
				Name:    authAuditPrimaryName,
				Method:  http.MethodPost,
				Path:    authAuditLoginPath,
				Status:  http.StatusTooManyRequests,
			})
			writeLoginThrottleError(w, retryAfter)
			return
		}
		// Failed attempts live in their own bounded ring. A persistence error
		// must not turn a rejected credential into an authenticated session.
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    authAuditPrimaryName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusUnauthorized,
		})
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	// Successful legacy logins are upgraded without changing the password.
	// Best effort: if persistence fails the freshly verified old record stays.
	if scheme != passwordSchemeArgon2id {
		if upgradedSalt, err := randomBytes(argonSaltLen); err == nil {
			_ = a.store.upgradePassword(
				hashPasswordArgon2id(req.Password, upgradedSalt),
				encodeSalt(upgradedSalt), passwordSchemeArgon2id, 0,
			)
		}
	}
	token, err := a.sessions.create()
	if err != nil {
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    authAuditPrimaryName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusInternalServerError,
		})
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	if err := a.recordAuthAudit(AuthAuditEvent{
		Outcome: authAuditOutcomeSuccess,
		Name:    authAuditPrimaryName,
		Role:    operatorRoleAdmin,
		Method:  http.MethodPost,
		Path:    authAuditLoginPath,
		Status:  http.StatusOK,
	}); err != nil {
		a.sessions.revoke(token)
		writeError(w, http.StatusInternalServerError, "sign-in audit record could not be saved")
		return
	}
	a.loginThrottle.reset(loginThrottleBuiltinKey)
	a.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, loginResponse{Authenticated: true, Role: operatorRoleAdmin, Name: "Primary administrator"})
}

func (a *App) handleOperatorLogin(w http.ResponseWriter, r *http.Request, req passwordRequest) {
	name, validName := operatorLoginName(req.Username)
	attemptName := authAuditAttemptName(req.Username)
	throttleKey := loginThrottleInvalidKey
	if validName {
		attemptName = name
		throttleKey = loginThrottleOperatorKey(name)
	}
	if retryAfter, locked := a.loginThrottle.retryAfter(throttleKey); locked {
		// Names that fail validation share the invalid bucket, so locking one
		// malformed spelling never blocks a real operator account.
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    attemptName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusTooManyRequests,
		})
		writeLoginThrottleError(w, retryAfter)
		return
	}
	var rec OperatorRecord
	var found bool
	if validName {
		rec, found = a.store.operatorCredentials(name)
	}
	valid := false
	if len(req.Password) <= 512 {
		if found && rec.PasswordHash != "" && rec.PasswordSalt != "" {
			// Verify even a disabled account's password before returning the
			// same generic failure; enabled state is not a credential oracle.
			valid = passwordMatchesArgon2id(req.Password, rec.PasswordHash, rec.PasswordSalt)
		} else {
			// Keep unknown-name and malformed-verifier attempts on the same
			// memory-hard path and similar work profile as a real account.
			var zeroSalt [argonSaltLen]byte
			_ = argon2.IDKey([]byte(req.Password), zeroSalt[:], argonTime, argonMemoryKiB, argonThreads, argonKeyLen)
		}
	}
	valid = valid && found && rec.Enabled
	if !valid {
		time.Sleep(180 * time.Millisecond)
		if retryAfter, locked := a.loginThrottle.recordFailure(throttleKey); locked {
			// The attempt that reaches the threshold also answers as throttled.
			_ = a.recordAuthAudit(AuthAuditEvent{
				Outcome: authAuditOutcomeFailure,
				Name:    attemptName,
				Method:  http.MethodPost,
				Path:    authAuditLoginPath,
				Status:  http.StatusTooManyRequests,
			})
			writeLoginThrottleError(w, retryAfter)
			return
		}
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    attemptName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusUnauthorized,
		})
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if rec.TOTPEnabled {
		if strings.TrimSpace(req.RecoveryCode) != "" {
			// A non-empty recovery_code selects the one-time-code path. The
			// code is matched against salted keyed hashes and consumed on disk
			// before any session is created.
			codeHash, matched := matchTOTPRecoveryCode(rec.TOTPRecoverySalt, rec.TOTPRecoveryHashes, req.RecoveryCode)
			if !matched {
				a.failOperatorLogin(w, throttleKey, attemptName, "invalid recovery code", authErrorCodeInvalidRecovery)
				return
			}
			if err := a.store.consumeOperatorRecoveryCode(rec.ID, codeHash); err != nil {
				switch {
				case errors.Is(err, errTOTPRecoveryReused):
					a.failOperatorLogin(w, throttleKey, attemptName, "invalid recovery code", authErrorCodeInvalidRecovery)
				case errors.Is(err, errNotFound), errors.Is(err, errTOTPNotEnabled):
					a.failOperatorLogin(w, throttleKey, attemptName, "invalid credentials", "")
				default:
					_ = a.recordAuthAudit(AuthAuditEvent{
						Outcome: authAuditOutcomeFailure,
						Name:    rec.Name,
						Method:  http.MethodPost,
						Path:    authAuditLoginPath,
						Status:  http.StatusInternalServerError,
					})
					writeError(w, http.StatusInternalServerError, "could not save two-factor state")
				}
				return
			}
		} else {
			if normalizeTOTPCode(req.TOTP) == "" {
				a.failOperatorLogin(w, throttleKey, attemptName, "verification code required", authErrorCodeTOTPRequired)
				return
			}
			step, validCode := verifyTOTP(rec.TOTPSecret, req.TOTP, a.totpNow())
			if !validCode {
				a.failOperatorLogin(w, throttleKey, attemptName, "invalid verification code", authErrorCodeInvalidTOTP)
				return
			}
			if err := a.store.consumeOperatorTOTPStep(rec.ID, step); err != nil {
				switch {
				case errors.Is(err, errTOTPStepReused):
					a.failOperatorLogin(w, throttleKey, attemptName, "invalid verification code", authErrorCodeInvalidTOTP)
				case errors.Is(err, errNotFound), errors.Is(err, errTOTPNotEnabled):
					a.failOperatorLogin(w, throttleKey, attemptName, "invalid credentials", "")
				default:
					_ = a.recordAuthAudit(AuthAuditEvent{
						Outcome: authAuditOutcomeFailure,
						Name:    rec.Name,
						Method:  http.MethodPost,
						Path:    authAuditLoginPath,
						Status:  http.StatusInternalServerError,
					})
					writeError(w, http.StatusInternalServerError, "could not save two-factor state")
				}
				return
			}
		}
	}
	token, err := a.sessions.createOperator(rec)
	if err != nil {
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    rec.Name,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusInternalServerError,
		})
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	if err := a.recordAuthAudit(AuthAuditEvent{
		Outcome:  authAuditOutcomeSuccess,
		Name:     rec.Name,
		Operator: rec.ID,
		Role:     rec.Role,
		Method:   http.MethodPost,
		Path:     authAuditLoginPath,
		Status:   http.StatusOK,
	}); err != nil {
		a.sessions.revoke(token)
		writeError(w, http.StatusInternalServerError, "sign-in audit record could not be saved")
		return
	}
	a.loginThrottle.reset(throttleKey)
	a.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, loginResponse{Authenticated: true, Role: rec.Role, Name: rec.Name})
}

// failOperatorLogin records a rejected named-account credential or second
// factor. It shares the fixed failure delay, per-account throttle, generic
// audit shape and 401 status of the password path; only the verified-password
// TOTP branch adds a machine-readable code for the login form.
func (a *App) failOperatorLogin(w http.ResponseWriter, throttleKey, attemptName, message, code string) {
	time.Sleep(180 * time.Millisecond)
	if retryAfter, locked := a.loginThrottle.recordFailure(throttleKey); locked {
		_ = a.recordAuthAudit(AuthAuditEvent{
			Outcome: authAuditOutcomeFailure,
			Name:    attemptName,
			Method:  http.MethodPost,
			Path:    authAuditLoginPath,
			Status:  http.StatusTooManyRequests,
		})
		writeLoginThrottleError(w, retryAfter)
		return
	}
	_ = a.recordAuthAudit(AuthAuditEvent{
		Outcome: authAuditOutcomeFailure,
		Name:    attemptName,
		Method:  http.MethodPost,
		Path:    authAuditLoginPath,
		Status:  http.StatusUnauthorized,
	})
	writeAuthError(w, http.StatusUnauthorized, message, code)
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		a.sessions.revoke(c.Value)
	}
	a.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type overviewResponse struct {
	Product                string              `json:"product"`
	Profile                string              `json:"profile"`
	Version                string              `json:"version"`
	Commit                 string              `json:"commit"`
	BuildDate              string              `json:"build_date,omitempty"`
	StartedAt              time.Time           `json:"started_at"`
	UptimeSeconds          int64               `json:"uptime_seconds"`
	Host                   string              `json:"host"`
	Listen                 string              `json:"listen"`
	StreamPath             string              `json:"stream_path"`
	Transport              lc.TransportConfig  `json:"transport"`
	TransportUsage         []lc.TransportUsage `json:"transport_usage"`
	ServerPublicKey        string              `json:"server_public_key"`
	CertificateFingerprint string              `json:"certificate_fingerprint"`
	Traffic                trafficView         `json:"traffic"`
	ClientsTotal           int                 `json:"clients_total"`
	ClientsEnabled         int                 `json:"clients_enabled"`
}

func (a *App) handleOverview(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	pub, err := a.serverPublicKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server identity unavailable")
		return
	}
	cert, _ := os.ReadFile(a.certPath)
	enabled := 0
	for _, rec := range st.Clients {
		if rec.Enabled {
			enabled++
		}
	}
	transportUsage := a.relay.TransportUsage()
	traffic := a.traffic.Totals()
	traffic.PayloadRxBytes, traffic.PayloadTxBytes, traffic.OverheadRxBytes, traffic.OverheadTxBytes = sumTransportUsage(transportUsage)
	overview := overviewResponse{
		Product:                "lc",
		Profile:                a.opts.Profile,
		Version:                a.version(),
		Commit:                 a.opts.Commit,
		BuildDate:              a.opts.BuildDate,
		StartedAt:              a.startedAt,
		UptimeSeconds:          int64(time.Since(a.startedAt).Seconds()),
		Host:                   st.Host,
		Listen:                 st.Listen,
		StreamPath:             st.StreamPath,
		Transport:              st.Transport,
		TransportUsage:         transportUsage,
		ServerPublicKey:        pub,
		CertificateFingerprint: certificateFingerprint(cert),
		Traffic:                traffic,
		ClientsTotal:           len(st.Clients),
		ClientsEnabled:         enabled,
	}
	// Viewers receive health and aggregate telemetry, not deployment secrets or
	// the transport's pre-shared packet-envelope password. The administrator
	// response stays unchanged.
	if _, principal, ok := a.sessionFromRequest(r); !ok || principal.Role != operatorRoleAdmin {
		overview.Host = ""
		overview.Listen = ""
		overview.StreamPath = ""
		overview.ServerPublicKey = ""
		overview.CertificateFingerprint = ""
		overview.Transport = lc.TransportConfig{Mode: st.Transport.Mode}
	}
	writeJSON(w, http.StatusOK, overview)
}

type clientDTO struct {
	ID                     string              `json:"id"`
	Name                   string              `json:"name"`
	PublicKey              string              `json:"public_key"`
	Enabled                bool                `json:"enabled"`
	CreatedAt              time.Time           `json:"created_at"`
	ExpiresAt              *time.Time          `json:"expires_at,omitempty"`
	MaxDevices             int                 `json:"max_devices"`
	Expired                bool                `json:"expired"`
	Online                 int                 `json:"online"`
	RxBytes                uint64              `json:"rx_bytes"`
	TxBytes                uint64              `json:"tx_bytes"`
	PayloadRxBytes         uint64              `json:"payload_rx_bytes"`
	PayloadTxBytes         uint64              `json:"payload_tx_bytes"`
	OverheadRxBytes        uint64              `json:"overhead_rx_bytes"`
	OverheadTxBytes        uint64              `json:"overhead_tx_bytes"`
	TrafficQuotaBytes      uint64              `json:"traffic_quota_bytes"`
	TrafficUsedBytes       uint64              `json:"traffic_used_bytes"`
	TrafficQuotaExhausted  bool                `json:"traffic_quota_exhausted"`
	TrafficRateBytesPerSec uint64              `json:"traffic_rate_bytes_per_sec"`
	TransportTraffic       []lc.TransportUsage `json:"transport_traffic"`
	LastSeen               *time.Time          `json:"last_seen,omitempty"`
}

func (a *App) dto(rec ClientRecord) clientDTO {
	tv := a.traffic.ForClient(rec.ID)
	transportTraffic := a.relay.ClientTransportUsage(rec.ID)
	payloadRx, payloadTx, overheadRx, overheadTx := sumTransportUsage(transportTraffic)
	payloadUsed := a.traffic.UsageForClient(rec.ID, rec.TrafficUsedBytes)
	out := clientDTO{
		ID:                     rec.ID,
		Name:                   rec.Name,
		PublicKey:              rec.PublicKey,
		Enabled:                rec.Enabled,
		CreatedAt:              rec.CreatedAt,
		MaxDevices:             rec.MaxDevices,
		Online:                 tv.Online,
		RxBytes:                tv.RxBytes,
		TxBytes:                tv.TxBytes,
		PayloadRxBytes:         payloadRx,
		PayloadTxBytes:         payloadTx,
		OverheadRxBytes:        overheadRx,
		OverheadTxBytes:        overheadTx,
		TrafficQuotaBytes:      rec.TrafficQuotaBytes,
		TrafficUsedBytes:       payloadUsed,
		TrafficQuotaExhausted:  rec.TrafficQuotaBytes > 0 && payloadUsed >= rec.TrafficQuotaBytes,
		TrafficRateBytesPerSec: rec.TrafficRateBytesPerSec,
		TransportTraffic:       transportTraffic,
		LastSeen:               tv.LastSeen,
	}
	if rec.ExpiresAt != nil {
		expires := rec.ExpiresAt.UTC()
		out.ExpiresAt = &expires
		out.Expired = !time.Now().Before(expires)
	}
	return out
}

func sumTransportUsage(rows []lc.TransportUsage) (payloadRx, payloadTx, overheadRx, overheadTx uint64) {
	for _, row := range rows {
		payloadRx += row.PayloadRxBytes
		payloadTx += row.PayloadTxBytes
		overheadRx += row.OverheadRxBytes
		overheadTx += row.OverheadTxBytes
	}
	return
}

func (a *App) handleListClients(w http.ResponseWriter, r *http.Request) {
	records := a.store.sortedClients()
	clients := make([]clientDTO, 0, len(records))
	for _, rec := range records {
		clients = append(clients, a.dto(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": clients})
}

type createClientRequest struct {
	Name string `json:"name"`
}

func (a *App) reloadOrRevert(undo func()) bool {
	if err := a.relay.ReloadClients(a.store.enabledKeys()); err != nil {
		if undo != nil {
			undo()
			_ = a.relay.ReloadClients(a.store.enabledKeys())
		}
		return false
	}
	return true
}

func (a *App) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	var req createClientRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := validClientName(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	creds, err := lc.NewClientCredentials()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create identity")
		return
	}
	rec := ClientRecord{
		ID: creds.ID, Name: name, PublicKey: creds.PublicKey, PrivateKeySeed: creds.PrivateKeySeed,
		Enabled: true, CreatedAt: time.Now().UTC(),
	}
	if err = a.store.addClient(&rec); err != nil {
		if errors.Is(err, errConflict) {
			writeError(w, http.StatusConflict, "identity collision; retry")
		} else {
			writeError(w, http.StatusInternalServerError, "could not save client")
		}
		return
	}
	if !a.reloadOrRevert(func() { _, _ = a.store.removeClient(rec.ID) }) {
		writeError(w, http.StatusInternalServerError, "could not activate client")
		return
	}
	a.notify.Emit("client.created", map[string]string{"id": rec.ID, "name": rec.Name})
	writeJSON(w, http.StatusCreated, map[string]any{
		"client":           a.dto(rec),
		"private_key_seed": rec.PrivateKeySeed,
	})
}

type updateClientRequest struct {
	Name                   *string         `json:"name"`
	Enabled                *bool           `json:"enabled"`
	ExpiresAt              json.RawMessage `json:"expires_at"`
	MaxDevices             *int            `json:"max_devices"`
	TrafficQuotaBytes      *uint64         `json:"traffic_quota_bytes"`
	TrafficRateBytesPerSec *uint64         `json:"traffic_rate_bytes_per_sec"`
}

func (a *App) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req updateClientRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	expiryChanged := len(req.ExpiresAt) > 0
	if req.Name == nil && req.Enabled == nil && !expiryChanged && req.MaxDevices == nil && req.TrafficQuotaBytes == nil && req.TrafficRateBytesPerSec == nil {
		writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}
	var newName string
	if req.Name != nil {
		var err error
		if newName, err = validClientName(*req.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var newExpiry *time.Time
	if expiryChanged && !bytes.Equal(bytes.TrimSpace(req.ExpiresAt), []byte("null")) {
		var raw string
		if err := json.Unmarshal(req.ExpiresAt, &raw); err != nil {
			writeError(w, http.StatusBadRequest, "expires_at must be an RFC 3339 timestamp or null")
			return
		}
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "expires_at must be an RFC 3339 timestamp or null")
			return
		}
		if parsed.After(time.Now().Add(100 * 365 * 24 * time.Hour)) {
			writeError(w, http.StatusBadRequest, "expires_at must be within 100 years")
			return
		}
		expires := parsed.UTC()
		newExpiry = &expires
	}
	if req.MaxDevices != nil && (*req.MaxDevices < 0 || *req.MaxDevices > maxClientDevices) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("max_devices must be between 0 and %d", maxClientDevices))
		return
	}
	if req.TrafficQuotaBytes != nil && *req.TrafficQuotaBytes > maxClientTrafficQuotaBytes {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("traffic_quota_bytes must be between 0 and %d", maxClientTrafficQuotaBytes))
		return
	}
	if req.TrafficRateBytesPerSec != nil && *req.TrafficRateBytesPerSec > maxClientTrafficRateBytesPerSec {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("traffic_rate_bytes_per_sec must be between 0 and %d", maxClientTrafficRateBytesPerSec))
		return
	}
	var before ClientRecord
	updated, err := a.store.updateClient(id, func(rec *ClientRecord) error {
		before = cloneClientRecord(*rec)
		if req.Name != nil {
			rec.Name = newName
		}
		if req.Enabled != nil {
			rec.Enabled = *req.Enabled
		}
		if expiryChanged {
			if newExpiry == nil {
				rec.ExpiresAt = nil
			} else {
				expires := *newExpiry
				rec.ExpiresAt = &expires
			}
		}
		if req.MaxDevices != nil {
			rec.MaxDevices = *req.MaxDevices
		}
		if req.TrafficQuotaBytes != nil {
			rec.TrafficQuotaBytes = *req.TrafficQuotaBytes
		}
		if req.TrafficRateBytesPerSec != nil {
			rec.TrafficRateBytesPerSec = *req.TrafficRateBytesPerSec
		}
		return nil
	})
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not update client")
		return
	}
	if !a.reloadOrRevert(func() {
		_, _ = a.store.updateClient(id, func(rec *ClientRecord) error {
			*rec = before
			return nil
		})
	}) {
		writeError(w, http.StatusInternalServerError, "could not apply client update")
		return
	}
	if expiryChanged || req.MaxDevices != nil || req.TrafficQuotaBytes != nil || req.TrafficRateBytesPerSec != nil {
		limits := clientAccessLimits{
			Enabled: updated.Enabled, MaxDevices: updated.MaxDevices,
			TrafficQuotaBytes: updated.TrafficQuotaBytes, TrafficUsedBytes: updated.TrafficUsedBytes,
			TrafficRateBytesPerSec: updated.TrafficRateBytesPerSec,
		}
		if updated.ExpiresAt != nil {
			expires := updated.ExpiresAt.UTC()
			limits.ExpiresAt = &expires
		}
		a.traffic.ApplyClientLimits(updated.ID, limits)
	}
	changed := ""
	if before.Name != updated.Name {
		changed = "name"
	}
	if before.Enabled != updated.Enabled {
		if changed != "" {
			changed += ","
		}
		changed += "enabled"
	}
	// Pointer equality is not semantic here: compare instants in UTC.
	sameExpiry := before.ExpiresAt == nil && updated.ExpiresAt == nil
	if before.ExpiresAt != nil && updated.ExpiresAt != nil {
		sameExpiry = before.ExpiresAt.Equal(*updated.ExpiresAt)
	}
	if !sameExpiry {
		if changed != "" {
			changed += ","
		}
		changed += "expires_at"
	}
	if before.MaxDevices != updated.MaxDevices {
		if changed != "" {
			changed += ","
		}
		changed += "max_devices"
	}
	if before.TrafficQuotaBytes != updated.TrafficQuotaBytes {
		if changed != "" {
			changed += ","
		}
		changed += "traffic_quota_bytes"
	}
	if before.TrafficRateBytesPerSec != updated.TrafficRateBytesPerSec {
		if changed != "" {
			changed += ","
		}
		changed += "traffic_rate_bytes_per_sec"
	}
	if changed != "" {
		a.notify.Emit("client.updated", map[string]string{
			"id": updated.ID, "name": updated.Name,
			"enabled": fmt.Sprintf("%t", updated.Enabled), "changed": changed,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"client": a.dto(updated)})
}

// handleResetClientTraffic clears only the cumulative quota counter. It does
// not rotate credentials, change the configured quota, or discard the relay's
// lifetime telemetry. Offline-only reset avoids racing with active charges.
func (a *App) handleResetClientTraffic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := a.store.snapshot().Clients[id]; !ok {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	if err := a.traffic.ResetUsage(id); err != nil {
		switch {
		case errors.Is(err, errTrafficResetOnline):
			writeError(w, http.StatusConflict, err.Error())
		case errors.Is(err, errTrafficResetPersist):
			writeError(w, http.StatusInternalServerError, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, "could not reset payload usage")
		}
		return
	}
	rec, ok := a.store.snapshot().Clients[id]
	if !ok {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	a.notify.Emit("client.updated", map[string]string{
		"id": rec.ID, "name": rec.Name,
		"enabled": fmt.Sprintf("%t", rec.Enabled), "changed": "traffic_quota_bytes",
	})
	writeJSON(w, http.StatusOK, map[string]any{"client": a.dto(*rec)})
}

func (a *App) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	removed, err := a.store.removeClient(id)
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete client")
		return
	}
	if !a.reloadOrRevert(func() {
		copyRec := removed
		_ = a.store.addClient(&copyRec)
	}) {
		writeError(w, http.StatusInternalServerError, "could not apply revocation")
		return
	}
	a.notify.Emit("client.deleted", map[string]string{"id": removed.ID, "name": removed.Name})
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleRotateClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st := a.store.snapshot()
	old, ok := st.Clients[id]
	if !ok {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	creds, err := lc.NewClientCredentials()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create identity")
		return
	}
	updated := *old
	updated.ID = creds.ID
	updated.PublicKey = creds.PublicKey
	updated.PrivateKeySeed = creds.PrivateKeySeed
	updated.CreatedAt = time.Now().UTC()
	if err = a.store.replaceClient(id, updated); err != nil {
		writeError(w, http.StatusInternalServerError, "could not rotate identity")
		return
	}
	if !a.reloadOrRevert(func() {
		before := *old
		_ = a.store.replaceClient(updated.ID, before)
	}) {
		writeError(w, http.StatusInternalServerError, "could not apply rotation")
		return
	}
	a.notify.Emit("client.rotated", map[string]string{
		"id": updated.ID, "previous_id": id, "name": updated.Name,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"client":           a.dto(updated),
		"private_key_seed": updated.PrivateKeySeed,
	})
}

// relayAuthority is the externally reachable HTTPS authority for a downloaded
// client bundle. Non-default relay ports must be present in the URL, while
// the bare hostname (or IP literal) stays the TLS ServerName and certificate
// identity. Default-port URLs remain unchanged for existing installations.
func relayAuthority(host, listen string) (authority, serverName string) {
	serverName = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "["), "]")
	authority = serverName
	if strings.Contains(serverName, ":") {
		authority = "[" + serverName + "]"
	}
	if _, port, err := net.SplitHostPort(listen); err == nil && port != "" && port != "443" {
		authority = net.JoinHostPort(serverName, port)
	}
	return authority, serverName
}

func (a *App) handleBundle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	st := a.store.snapshot()
	rec, ok := st.Clients[id]
	if !ok {
		writeError(w, http.StatusNotFound, "client not found")
		return
	}
	serverPub, err := a.serverPublicKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server identity unavailable")
		return
	}
	caPEM, err := os.ReadFile(a.certPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server certificate unavailable")
		return
	}
	authority, serverName := relayAuthority(st.Host, st.Listen)
	cfg := lc.ClientConfig{
		Listen:               "127.0.0.1:1080",
		ServerURL:            "https://" + authority + st.StreamPath,
		ServerName:           serverName,
		ServerPublicKey:      serverPub,
		ClientID:             rec.ID,
		ClientPrivateKeyFile: "client.key",
		CAFile:               "ca.pem",
		Transport:            st.Transport,
	}
	cfgJSON, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not build config")
		return
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	files := []struct {
		name string
		data []byte
	}{
		{"client.json", append(cfgJSON, '\n')},
		{"client.key", []byte(rec.PrivateKeySeed + "\n")},
		{"ca.pem", caPEM},
		{"README.txt", []byte("lc client bundle\n================\n1. Keep client.key private.\n2. Start the local SOCKS5 listener with: lc client --config client.json\n3. Default listener: 127.0.0.1:1080 (change listen in client.json).\n4. ca.pem is this server's TLS trust anchor. If the server uses a public certificate, you may remove ca_file.\n5. To rotate or revoke, use the LC Relay dashboard; generate a new bundle after rotation.\n")},
	}
	for _, f := range files {
		header := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		header.SetMode(0o600)
		writer, createErr := zw.CreateHeader(header)
		if createErr != nil {
			writeError(w, http.StatusInternalServerError, "could not build bundle")
			return
		}
		if _, err = writer.Write(f.data); err != nil {
			writeError(w, http.StatusInternalServerError, "could not build bundle")
			return
		}
	}
	if err = zw.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, "could not build bundle")
		return
	}
	filename := fmt.Sprintf("lc-%s.zip", rec.ID[:12])
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", buf.Len()))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}
