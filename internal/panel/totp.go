package panel

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Named operators may opt into RFC 6238 TOTP as a second sign-in factor. The
// built-in primary administrator stays password-only and never uses these
// records or helpers. Parameters are fixed to the widely interoperable
// defaults (HMAC-SHA1, six digits, 30-second steps, one step of clock skew).
const (
	totpIssuer      = "LC Relay"
	totpPeriod      = 30 * time.Second
	totpDigits      = 6
	totpSecretBytes = 20
	totpSkewSteps   = 1
)

var (
	errTOTPAlreadyEnabled = errors.New("two-factor authentication is already enabled")
	errTOTPNotPending     = errors.New("no pending two-factor enrolment")
	errTOTPInvalidCode    = errors.New("invalid verification code")
	errTOTPNotEnabled     = errors.New("two-factor authentication is not enabled")
	errTOTPStepReused     = errors.New("verification code already used")
)

const (
	authErrorCodeTOTPRequired = "totp_required"
	authErrorCodeInvalidTOTP  = "invalid_totp"
)

var totpBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTPSecret() (string, error) {
	b, err := randomBytes(totpSecretBytes)
	if err != nil {
		return "", err
	}
	return totpBase32.EncodeToString(b), nil
}

func decodeTOTPSecret(secret string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	s = strings.TrimRight(s, "=")
	if s == "" {
		return nil, errors.New("panel: empty TOTP secret")
	}
	return totpBase32.DecodeString(s)
}

func totpStepAt(t time.Time) int64 {
	if t.Unix() < 0 {
		return 0
	}
	return t.Unix() / int64(totpPeriod/time.Second)
}

// totpCodeAt returns the six-digit RFC 6238 code for a counter value. The
// counter is the Unix timestamp divided by the 30-second period.
func totpCodeAt(secret string, counter uint64) (string, error) {
	key, err := decodeTOTPSecret(secret)
	if err != nil {
		return "", err
	}
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], counter)
	mac := hmac.New(sha1.New, key)
	mac.Write(message[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, value%1000000), nil
}

// normalizeTOTPCode accepts the six digits as displayed by authenticator apps,
// including a single separator space such as "123 456".
func normalizeTOTPCode(raw string) string {
	return strings.ReplaceAll(strings.TrimSpace(raw), " ", "")
}

// verifyTOTP checks a code against the current step and one step on either
// side. It returns the matched counter so callers can persist replay state.
// Replay policy belongs to the caller because enrolment confirmation and
// sign-in have different acceptance rules.
func verifyTOTP(secret, rawCode string, now time.Time) (int64, bool) {
	code := normalizeTOTPCode(rawCode)
	if len(code) != totpDigits {
		return 0, false
	}
	for i := 0; i < len(code); i++ {
		if code[i] < '0' || code[i] > '9' {
			return 0, false
		}
	}
	if _, err := decodeTOTPSecret(secret); err != nil {
		return 0, false
	}
	current := totpStepAt(now)
	matched := int64(-1)
	for delta := int64(-totpSkewSteps); delta <= totpSkewSteps; delta++ {
		step := current + delta
		if step < 0 {
			continue
		}
		expected, err := totpCodeAt(secret, uint64(step))
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			matched = step
		}
	}
	if matched < 0 {
		return 0, false
	}
	return matched, true
}

func totpProvisioningURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	query := url.Values{}
	query.Set("secret", secret)
	query.Set("issuer", issuer)
	query.Set("algorithm", "SHA1")
	query.Set("digits", fmt.Sprintf("%d", totpDigits))
	query.Set("period", fmt.Sprintf("%d", int(totpPeriod/time.Second)))
	return "otpauth://totp/" + label + "?" + query.Encode()
}

// consumeOperatorTOTPStep atomically records the highest accepted code counter
// for a named account. Persisting the counter before session creation makes a
// code single-use across concurrent sign-ins and across restarts. A failed
// disk write keeps the previous in-memory counter.
func (s *Store) consumeOperatorTOTPStep(id string, step int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return errNotFound
	}
	if !rec.TOTPEnabled || rec.TOTPSecret == "" {
		return errTOTPNotEnabled
	}
	if step <= rec.TOTPLastStep {
		return errTOTPStepReused
	}
	before := rec.TOTPLastStep
	rec.TOTPLastStep = step
	if err := s.saveLocked(); err != nil {
		rec.TOTPLastStep = before
		return err
	}
	return nil
}

// setPendingOperatorTOTP stores a fresh enrolment secret without enabling the
// factor. Repeating begin replaces any abandoned pending secret. Existing
// sessions stay valid until the factor is actually confirmed.
func (s *Store) setPendingOperatorTOTP(id, secret string) (OperatorRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, errNotFound
	}
	if rec.TOTPEnabled {
		return OperatorRecord{}, errTOTPAlreadyEnabled
	}
	before := cloneOperatorRecord(*rec)
	rec.TOTPSecret = secret
	rec.TOTPLastStep = 0
	if err := s.saveLocked(); err != nil {
		*rec = before
		return OperatorRecord{}, err
	}
	return cloneOperatorRecord(*rec), nil
}

// enableOperatorTOTP promotes the exact pending secret that was verified by
// the caller. If another request rotated or confirmed it meanwhile, the
// comparison fails instead of enabling an unverified secret. Confirmation does
// not consume the code: the first sign-in may use the same 30-second window.
func (s *Store) enableOperatorTOTP(id, pendingSecret string) (OperatorRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, errNotFound
	}
	if rec.TOTPEnabled {
		return OperatorRecord{}, errTOTPAlreadyEnabled
	}
	if rec.TOTPSecret == "" || pendingSecret == "" || rec.TOTPSecret != pendingSecret {
		return OperatorRecord{}, errTOTPNotPending
	}
	before := cloneOperatorRecord(*rec)
	rec.TOTPEnabled = true
	rec.TOTPLastStep = 0
	if err := s.saveLocked(); err != nil {
		*rec = before
		return OperatorRecord{}, err
	}
	return cloneOperatorRecord(*rec), nil
}

// disableOperatorTOTP removes an active factor. It deliberately does not
// clear a merely pending enrolment; abandoning that flow leaves an unenforced
// secret which the next begin overwrites.
func (s *Store) disableOperatorTOTP(id string) (OperatorRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Operators[id]
	if !ok {
		return OperatorRecord{}, errNotFound
	}
	if !rec.TOTPEnabled {
		return OperatorRecord{}, errTOTPNotEnabled
	}
	before := cloneOperatorRecord(*rec)
	rec.TOTPEnabled = false
	rec.TOTPSecret = ""
	rec.TOTPLastStep = 0
	if err := s.saveLocked(); err != nil {
		*rec = before
		return OperatorRecord{}, err
	}
	return cloneOperatorRecord(*rec), nil
}

// totpNow returns the clock used for code verification. Tests replace it to
// exercise counter rollover and persistence without waiting for real time.
func (a *App) totpNow() time.Time {
	if a != nil && a.now != nil {
		return a.now()
	}
	return time.Now()
}
