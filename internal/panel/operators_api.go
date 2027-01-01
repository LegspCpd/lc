package panel

import (
	"encoding/hex"
	"errors"
	"net/http"
	"time"
)

// operatorDTO deliberately has no password hash, salt, verifier or session
// token field. Credentials enter only through the create/update requests.
type operatorDTO struct {
	ID                    string    `json:"id"`
	Name                  string    `json:"name"`
	Role                  string    `json:"role"`
	Enabled               bool      `json:"enabled"`
	TOTPEnabled           bool      `json:"totp_enabled"`
	TOTPRecoveryRemaining int       `json:"totp_recovery_remaining"`
	CreatedAt             time.Time `json:"created_at"`
}

func operatorView(rec OperatorRecord) operatorDTO {
	remaining := 0
	if rec.TOTPEnabled {
		remaining = len(rec.TOTPRecoveryHashes)
	}
	return operatorDTO{ID: rec.ID, Name: rec.Name, Role: rec.Role, Enabled: rec.Enabled, TOTPEnabled: rec.TOTPEnabled, TOTPRecoveryRemaining: remaining, CreatedAt: rec.CreatedAt.UTC()}
}

type operatorTOTPSetup struct {
	Secret        string `json:"secret"`
	URI           string `json:"uri"`
	Issuer        string `json:"issuer"`
	Account       string `json:"account"`
	Algorithm     string `json:"algorithm"`
	Digits        int    `json:"digits"`
	PeriodSeconds int    `json:"period_seconds"`
}

type operatorTOTPCodeRequest struct {
	Code string `json:"code"`
}

func writeOperatorTOTPStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "operator not found")
	case errors.Is(err, errConflict):
		writeError(w, http.StatusConflict, "operator name already exists")
	case errors.Is(err, errTOTPAlreadyEnabled):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errTOTPNotPending):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, errTOTPNotEnabled):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "could not save operator")
	}
}

// handleBeginOperatorTOTP starts enrolment for a named operator. The secret is
// returned exactly once in this response and is stored only in panel.json; it
// is never included in operator lists, the audit trail or sign-in responses.
// Until confirmation the factor is not enforced and existing sessions remain.
func (a *App) handleBeginOperatorTOTP(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok := a.store.operatorByID(id)
	if !ok {
		writeError(w, http.StatusNotFound, "operator not found")
		return
	}
	if rec.TOTPEnabled {
		writeError(w, http.StatusConflict, errTOTPAlreadyEnabled.Error())
		return
	}
	secret, err := newTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not begin two-factor enrolment")
		return
	}
	updated, err := a.store.setPendingOperatorTOTP(id, secret)
	if err != nil {
		writeOperatorTOTPStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"operator": operatorView(updated),
		"totp": operatorTOTPSetup{
			Secret: secret, URI: totpProvisioningURI(totpIssuer, updated.Name, secret),
			Issuer: totpIssuer, Account: updated.Name, Algorithm: "SHA1",
			Digits: totpDigits, PeriodSeconds: int(totpPeriod / time.Second),
		},
	})
}

// handleConfirmOperatorTOTP verifies a code against the pending secret before
// enabling the factor. Any existing session for the account is revoked so the
// newly protected account must sign in with the second factor.
func (a *App) handleConfirmOperatorTOTP(w http.ResponseWriter, r *http.Request) {
	var req operatorTOTPCodeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := r.PathValue("id")
	rec, ok := a.store.operatorByID(id)
	if !ok {
		writeError(w, http.StatusNotFound, "operator not found")
		return
	}
	if rec.TOTPEnabled {
		writeError(w, http.StatusConflict, errTOTPAlreadyEnabled.Error())
		return
	}
	if rec.TOTPSecret == "" {
		writeError(w, http.StatusBadRequest, errTOTPNotPending.Error())
		return
	}
	if _, valid := verifyTOTP(rec.TOTPSecret, req.Code, a.totpNow()); !valid {
		writeError(w, http.StatusBadRequest, errTOTPInvalidCode.Error())
		return
	}
	recoverySalt, recoveryHashes, recoveryCodes, err := newTOTPRecoveryCodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not generate recovery codes")
		return
	}
	updated, err := a.store.enableOperatorTOTP(id, rec.TOTPSecret, recoverySalt, recoveryHashes)
	if err != nil {
		writeOperatorTOTPStoreError(w, err)
		return
	}
	a.sessions.revokeOperator(updated.ID)
	writeJSON(w, http.StatusOK, map[string]any{"operator": operatorView(updated), "recovery_codes": recoveryCodes})
}

// handleRegenerateOperatorTOTPRecoveryCodes replaces every unused recovery
// code for an already enabled account. The fresh plaintext codes are returned
// exactly once; only keyed hashes are persisted. Existing sessions remain
// valid because neither the password nor the active TOTP secret changes.
func (a *App) handleRegenerateOperatorTOTPRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rec, ok := a.store.operatorByID(id)
	if !ok {
		writeError(w, http.StatusNotFound, "operator not found")
		return
	}
	if !rec.TOTPEnabled || rec.TOTPSecret == "" {
		writeOperatorTOTPStoreError(w, errTOTPNotEnabled)
		return
	}
	recoverySalt, recoveryHashes, recoveryCodes, err := newTOTPRecoveryCodes()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not generate recovery codes")
		return
	}
	updated, err := a.store.replaceOperatorTOTPRecoveryCodes(id, recoverySalt, recoveryHashes)
	if err != nil {
		writeOperatorTOTPStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"operator": operatorView(updated), "recovery_codes": recoveryCodes})
}

// handleDisableOperatorTOTP removes an active factor. The account's sessions
// are revoked, and the next sign-in returns to password-only authentication.
func (a *App) handleDisableOperatorTOTP(w http.ResponseWriter, r *http.Request) {
	updated, err := a.store.disableOperatorTOTP(r.PathValue("id"))
	if err != nil {
		writeOperatorTOTPStoreError(w, err)
		return
	}
	a.sessions.revokeOperator(updated.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handleListOperators(w http.ResponseWriter, r *http.Request) {
	recs := a.store.sortedOperators()
	out := make([]operatorDTO, 0, len(recs))
	for _, rec := range recs {
		out = append(out, operatorView(rec))
	}
	writeJSON(w, http.StatusOK, map[string]any{"operators": out})
}

type operatorCreateRequest struct {
	Name     string `json:"name"`
	Role     string `json:"role"`
	Password string `json:"password"`
}

func (a *App) handleCreateOperator(w http.ResponseWriter, r *http.Request) {
	var req operatorCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name, err := validateNewOperator(req.Name, req.Role, req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	idBytes, err := randomBytes(16)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create operator")
		return
	}
	salt, err := randomBytes(argonSaltLen)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create operator")
		return
	}
	rec := OperatorRecord{
		ID: hex.EncodeToString(idBytes), Name: name, Role: req.Role, Enabled: true,
		PasswordHash: hashPasswordArgon2id(req.Password, salt), PasswordSalt: encodeSalt(salt),
		CreatedAt: time.Now().UTC(),
	}
	if err := a.store.addOperator(rec); err != nil {
		if errors.Is(err, errConflict) {
			writeError(w, http.StatusConflict, "operator name already exists")
		} else {
			writeError(w, http.StatusInternalServerError, "could not save operator")
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"operator": operatorView(rec)})
}

type operatorUpdateRequest struct {
	Name     *string `json:"name,omitempty"`
	Role     *string `json:"role,omitempty"`
	Password *string `json:"password,omitempty"`
	Enabled  *bool   `json:"enabled,omitempty"`
}

func (a *App) handleUpdateOperator(w http.ResponseWriter, r *http.Request) {
	var req operatorUpdateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name == nil && req.Role == nil && req.Password == nil && req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "at least one operator field is required")
		return
	}
	var cleanName string
	if req.Name != nil {
		var err error
		if cleanName, err = validOperatorName(*req.Name); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Role != nil && !validOperatorRole(*req.Role) {
		writeError(w, http.StatusBadRequest, "operator role must be admin or viewer")
		return
	}
	var newHash, newSalt string
	if req.Password != nil {
		if !validPassword(*req.Password) {
			writeError(w, http.StatusBadRequest, "password must be 10-128 characters")
			return
		}
		salt, err := randomBytes(argonSaltLen)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not update operator")
			return
		}
		newHash, newSalt = hashPasswordArgon2id(*req.Password, salt), encodeSalt(salt)
	}
	id := r.PathValue("id")
	updated, err := a.store.updateOperator(id, func(rec *OperatorRecord) error {
		if req.Name != nil {
			rec.Name = cleanName
		}
		if req.Role != nil {
			rec.Role = *req.Role
		}
		if req.Password != nil {
			rec.PasswordHash, rec.PasswordSalt = newHash, newSalt
		}
		if req.Enabled != nil {
			rec.Enabled = *req.Enabled
		}
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errNotFound):
			writeError(w, http.StatusNotFound, "operator not found")
		case errors.Is(err, errConflict):
			writeError(w, http.StatusConflict, "operator name already exists")
		default:
			writeError(w, http.StatusInternalServerError, "could not save operator")
		}
		return
	}
	// Any change, including a rename or enabling an account again, requires
	// fresh authentication. Old role/session material is never reused.
	a.sessions.revokeOperator(updated.ID)
	writeJSON(w, http.StatusOK, map[string]any{"operator": operatorView(updated)})
}

func (a *App) handleDeleteOperator(w http.ResponseWriter, r *http.Request) {
	removed, err := a.store.removeOperator(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, errNotFound) {
			writeError(w, http.StatusNotFound, "operator not found")
		} else {
			writeError(w, http.StatusInternalServerError, "could not remove operator")
		}
		return
	}
	a.sessions.revokeOperator(removed.ID)
	w.WriteHeader(http.StatusNoContent)
}
