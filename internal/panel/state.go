package panel

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

const stateVersion = 1

// maxAuditEvents bounds the durable administrator-operation log. The oldest
// records are evicted once the ring is full. Sequence numbers are never reused.
const maxAuditEvents = 256

// AuditEvent records a successful state-changing administrator request. It is
// deliberately metadata-only: request bodies, credentials, session cookies,
// client keys, bundle data and webhook destinations must never be included.
// The log is bounded and persisted with panel state. It is an operational
// trail, not a tamper-evident signature, remote log, or billing ledger.
type AuditEvent struct {
	Sequence  uint64    `json:"sequence"`
	Timestamp time.Time `json:"timestamp"`
	Actor     string    `json:"actor"`
	Operator  string    `json:"operator,omitempty"`
	Role      string    `json:"role"`
	Action    string    `json:"action"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
}

// maxClientDevices bounds the per-identity concurrent-session limit accepted
// by the management API. Zero always means unlimited.
const maxClientDevices = 64

// maxClientTrafficQuotaBytes is the largest configurable cumulative payload
// budget (1 PiB). It remains exactly representable by the browser's Number.
const maxClientTrafficQuotaBytes uint64 = 1 << 50

// maxClientTrafficRateBytesPerSec bounds a configured aggregate payload rate
// (1 TiB/s). Zero means unlimited. Values remain exactly representable in JS.
const maxClientTrafficRateBytesPerSec uint64 = 1 << 40

// ClientRecord is the durable portion of a client identity. The browser-facing
// DTO deliberately omits PrivateKeySeed.
type ClientRecord struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	PublicKey      string    `json:"public_key"`
	PrivateKeySeed string    `json:"private_key_seed"`
	Enabled        bool      `json:"enabled"`
	CreatedAt      time.Time `json:"created_at"`
	// ExpiresAt and MaxDevices apply at authentication time. They are omitted
	// when zero-valued so existing state files remain unchanged until used.
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	MaxDevices int        `json:"max_devices,omitempty"`
	// TrafficQuotaBytes and TrafficUsedBytes track actual application payload
	// carried for this identity. Zero quota means unlimited. Usage is a soft
	// budget with checkpointed persistence, not an accounting or billing ledger.
	TrafficQuotaBytes uint64 `json:"traffic_quota_bytes,omitempty"`
	TrafficUsedBytes  uint64 `json:"traffic_used_bytes,omitempty"`
	// TrafficRateBytesPerSec is an optional aggregate application-payload
	// token-bucket rate shared by all sessions and transports of this identity.
	// Zero is unlimited. It defaults off and does not alter the LC-1 protocol.
	TrafficRateBytesPerSec uint64 `json:"traffic_rate_bytes_per_sec,omitempty"`
}

// NotificationSettings holds the administrator's outbound webhook choice.
// URL is a credential-bearing value: it is persisted with the rest of the
// control-plane secrets but is never returned unmasked by the API.
type NotificationSettings struct {
	Enabled       bool   `json:"enabled"`
	URL           string `json:"url,omitempty"`
	SigningSecret string `json:"signing_secret,omitempty"`
}

// OperatorRecord is an optional, named management account. The primary
// administrator stays in the legacy AdminPassword* fields; these records do
// not replace it, inherit its password, or grant relay identities any new
// capability. Passwords are stored as salted hashes. The optional TOTP secret
// is stored separately for named accounts and is never returned by read APIs;
// it is disclosed once by the enrolment endpoint. One-time recovery codes are
// persisted only as keyed hashes under a per-set random salt; neither the
// plaintext codes nor the salt are exposed by read APIs.
type OperatorRecord struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Role               string    `json:"role"`
	Enabled            bool      `json:"enabled"`
	PasswordHash       string    `json:"password_hash"`
	PasswordSalt       string    `json:"password_salt"`
	TOTPSecret         string    `json:"totp_secret,omitempty"`
	TOTPEnabled        bool      `json:"totp_enabled,omitempty"`
	TOTPLastStep       int64     `json:"totp_last_step,omitempty"`
	TOTPRecoverySalt   string    `json:"totp_recovery_salt,omitempty"`
	TOTPRecoveryHashes []string  `json:"totp_recovery_hashes,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// State is persisted as panel.json with mode 0600 inside the data directory.
type State struct {
	Version               int                        `json:"version"`
	Initialized           bool                       `json:"initialized"`
	AdminPasswordHash     string                     `json:"admin_password_hash,omitempty"`
	AdminPasswordSalt     string                     `json:"admin_password_salt,omitempty"`
	AdminPasswordScheme   string                     `json:"admin_password_scheme,omitempty"`
	AdminIterations       int                        `json:"admin_iterations,omitempty"`
	Host                  string                     `json:"host"`
	Listen                string                     `json:"listen"`
	StreamPath            string                     `json:"stream_path"`
	Transport             lc.TransportConfig         `json:"transport"`
	CertificatePath       string                     `json:"certificate_path"`
	CertificateKeyPath    string                     `json:"certificate_key_path"`
	IdentityPath          string                     `json:"identity_path"`
	Clients               map[string]*ClientRecord   `json:"clients"`
	Operators             map[string]*OperatorRecord `json:"operators,omitempty"`
	Notifications         NotificationSettings       `json:"notifications"`
	Audit                 []AuditEvent               `json:"audit,omitempty"`
	AuditLastSequence     uint64                     `json:"audit_last_sequence,omitempty"`
	AuthAudit             []AuthAuditEvent           `json:"auth_audit,omitempty"`
	AuthAuditLastSequence uint64                     `json:"auth_audit_last_sequence,omitempty"`
	CreatedAt             time.Time                  `json:"created_at"`
}

// Store owns the state lock and atomic persistence. No method returns a map
// or record pointer that callers may mutate without holding the lock.
type Store struct {
	mu    sync.RWMutex
	path  string
	state State
}

func newStore(dataDir string) (*Store, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("panel: data directory is required")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("panel: create data directory: %w", err)
	}
	s := &Store{path: filepath.Join(dataDir, "panel.json")}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("panel: read state: %w", err)
	}
	var st State
	if err = json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("panel: decode state: %w", err)
	}
	if st.Version != stateVersion {
		return nil, fmt.Errorf("panel: unsupported state version %d", st.Version)
	}
	tc, err := lc.NormalizeTransport(st.Transport, st.StreamPath)
	if err != nil {
		return nil, fmt.Errorf("panel: normalize persisted transport: %w", err)
	}
	st.Transport = tc
	st.StreamPath = tc.Path
	if st.Clients == nil {
		st.Clients = make(map[string]*ClientRecord)
	}
	// Older state files simply have no audit history. If a future hand-edit
	// adds records without advancing the high-water mark, never reuse a number.
	for _, event := range st.Audit {
		if event.Sequence > st.AuditLastSequence {
			st.AuditLastSequence = event.Sequence
		}
	}
	for _, event := range st.AuthAudit {
		if event.Sequence > st.AuthAuditLastSequence {
			st.AuthAuditLastSequence = event.Sequence
		}
	}
	s.state = st
	return s, nil
}

// setTransport persists a carrier selection. The caller applies the returned
// normalized value to the running relay. A failed disk write rolls back memory.
func (s *Store) setTransport(in lc.TransportConfig) (lc.TransportConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	normalized, err := lc.NormalizeTransport(in, s.state.StreamPath)
	if err != nil {
		return lc.TransportConfig{}, err
	}
	oldTransport, oldPath := s.state.Transport, s.state.StreamPath
	s.state.Transport, s.state.StreamPath = normalized, normalized.Path
	if err = s.saveLocked(); err != nil {
		s.state.Transport, s.state.StreamPath = oldTransport, oldPath
		return lc.TransportConfig{}, err
	}
	return normalized, nil
}

// setNotifications atomically replaces the durable webhook selection. A failed
// disk write leaves the previous in-memory value untouched.
func (s *Store) setNotifications(in NotificationSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.state.Notifications
	s.state.Notifications = in
	if err := s.saveLocked(); err != nil {
		s.state.Notifications = old
		return err
	}
	return nil
}

// appendAudit assigns the next monotonic sequence number and persists the new
// event in the same atomic file replacement used by other panel state. A
// failed write restores both the ring and its high-water mark. Recording is
// intentionally separate from the business mutation's commit: see audited().
func (s *Store) appendAudit(event AuditEvent) (AuditEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldAudit, oldLast := s.state.Audit, s.state.AuditLastSequence
	event.Sequence = oldLast + 1
	event.Timestamp = event.Timestamp.UTC()
	events := append(oldAudit, event)
	if len(events) > maxAuditEvents {
		events = append([]AuditEvent(nil), events[len(events)-maxAuditEvents:]...)
	}
	s.state.Audit = events
	s.state.AuditLastSequence = event.Sequence
	if err := s.saveLocked(); err != nil {
		s.state.Audit, s.state.AuditLastSequence = oldAudit, oldLast
		return AuditEvent{}, err
	}
	return event, nil
}

// auditHistory returns newest-first records and bounded totals for the
// administrator-only read API.
func (s *Store) auditHistory() (events []AuditEvent, capacity int, total uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	events = make([]AuditEvent, 0, len(s.state.Audit))
	for i := len(s.state.Audit) - 1; i >= 0; i-- {
		events = append(events, s.state.Audit[i])
	}
	return events, maxAuditEvents, s.state.AuditLastSequence
}

func randomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, nil
}

func randomToken(n int) (string, error) {
	b, err := randomBytes(n)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func newStreamPath() (string, error) {
	b, err := randomBytes(12)
	if err != nil {
		return "", err
	}
	return "/" + hex.EncodeToString(b), nil
}

func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".panel-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmpName, s.path)
}

func (s *Store) snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.state
	out.Audit = append([]AuditEvent(nil), s.state.Audit...)
	out.AuthAudit = append([]AuthAuditEvent(nil), s.state.AuthAudit...)
	out.Clients = make(map[string]*ClientRecord, len(s.state.Clients))
	for id, rec := range s.state.Clients {
		copyRec := cloneClientRecord(*rec)
		out.Clients[id] = &copyRec
	}
	if s.state.Operators != nil {
		out.Operators = make(map[string]*OperatorRecord, len(s.state.Operators))
		for id, rec := range s.state.Operators {
			copyRec := cloneOperatorRecord(*rec)
			out.Operators[id] = &copyRec
		}
	}
	return out
}

func cloneOperatorRecord(rec OperatorRecord) OperatorRecord {
	copyRec := rec
	if len(rec.TOTPRecoveryHashes) > 0 {
		copyRec.TOTPRecoveryHashes = append([]string(nil), rec.TOTPRecoveryHashes...)
	} else {
		copyRec.TOTPRecoveryHashes = nil
	}
	if !rec.CreatedAt.IsZero() {
		copyRec.CreatedAt = rec.CreatedAt.UTC()
	}
	return copyRec
}

// cloneClientRecord gives snapshots and persistence their own deadline value.
// Callers can therefore never mutate the live record through a time pointer.
func cloneClientRecord(rec ClientRecord) ClientRecord {
	copyRec := rec
	if rec.ExpiresAt != nil {
		expires := rec.ExpiresAt.UTC()
		copyRec.ExpiresAt = &expires
	}
	return copyRec
}

func (s *Store) passwordRecord() (hash, salt, scheme string, iterations int, initialized bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.AdminPasswordHash, s.state.AdminPasswordSalt, s.state.AdminPasswordScheme, s.state.AdminIterations, s.state.Initialized
}

func (s *Store) initialize(passwordHash, passwordSalt, scheme string, iterations int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Initialized {
		return errAlreadyInitialized
	}
	s.state.Initialized = true
	s.state.AdminPasswordHash = passwordHash
	s.state.AdminPasswordSalt = passwordSalt
	s.state.AdminPasswordScheme = scheme
	s.state.AdminIterations = iterations
	if err := s.saveLocked(); err != nil {
		s.state.Initialized = false
		s.state.AdminPasswordHash = ""
		s.state.AdminPasswordSalt = ""
		s.state.AdminPasswordScheme = ""
		s.state.AdminIterations = 0
		return err
	}
	return nil
}

// upgradePassword atomically replaces a legacy password record after a
// successful login. A failed write rolls back memory and leaves the old
// verifier usable, so an unwritable data directory never blocks sign-in.
func (s *Store) upgradePassword(passwordHash, passwordSalt, scheme string, iterations int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.state.Initialized {
		return errNotFound
	}
	oldHash, oldSalt := s.state.AdminPasswordHash, s.state.AdminPasswordSalt
	oldScheme, oldIterations := s.state.AdminPasswordScheme, s.state.AdminIterations
	s.state.AdminPasswordHash = passwordHash
	s.state.AdminPasswordSalt = passwordSalt
	s.state.AdminPasswordScheme = scheme
	s.state.AdminIterations = iterations
	if err := s.saveLocked(); err != nil {
		s.state.AdminPasswordHash, s.state.AdminPasswordSalt = oldHash, oldSalt
		s.state.AdminPasswordScheme, s.state.AdminIterations = oldScheme, oldIterations
		return err
	}
	return nil
}

var errAlreadyInitialized = errors.New("already initialized")
var errNotFound = errors.New("not found")
var errConflict = errors.New("conflict")

func validClientName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) < 1 || len([]rune(name)) > 48 {
		return "", errors.New("name must be 1-48 characters")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("name contains a control character")
		}
	}
	return name, nil
}

func (s *Store) addClient(rec *ClientRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Clients[rec.ID]; exists {
		return errConflict
	}
	copyRec := cloneClientRecord(*rec)
	s.state.Clients[rec.ID] = &copyRec
	if err := s.saveLocked(); err != nil {
		delete(s.state.Clients, rec.ID)
		return err
	}
	return nil
}

func (s *Store) updateClient(id string, mutate func(*ClientRecord) error) (ClientRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Clients[id]
	if !ok {
		return ClientRecord{}, errNotFound
	}
	before := cloneClientRecord(*rec)
	if err := mutate(rec); err != nil {
		*rec = before
		return ClientRecord{}, err
	}
	if err := s.saveLocked(); err != nil {
		*rec = before
		return ClientRecord{}, err
	}
	return *rec, nil
}

// syncTrafficUsage persists an absolute payload counter snapshot. Only the
// traffic tracker calls it. The regular update transaction rolls memory back
// if the durable write fails, allowing a later checkpoint to retry the gap.
func (s *Store) syncTrafficUsage(id string, used uint64) error {
	_, err := s.updateClient(id, func(rec *ClientRecord) error {
		rec.TrafficUsedBytes = used
		return nil
	})
	return err
}

func (s *Store) removeClient(id string) (ClientRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Clients[id]
	if !ok {
		return ClientRecord{}, errNotFound
	}
	before := cloneClientRecord(*rec)
	delete(s.state.Clients, id)
	if err := s.saveLocked(); err != nil {
		s.state.Clients[id] = &before
		return ClientRecord{}, err
	}
	return before, nil
}

func (s *Store) replaceClient(oldID string, rec ClientRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before, ok := s.state.Clients[oldID]
	if !ok {
		return errNotFound
	}
	if _, exists := s.state.Clients[rec.ID]; exists {
		return errConflict
	}
	saved := cloneClientRecord(*before)
	delete(s.state.Clients, oldID)
	copyRec := cloneClientRecord(rec)
	s.state.Clients[rec.ID] = &copyRec
	if err := s.saveLocked(); err != nil {
		delete(s.state.Clients, rec.ID)
		s.state.Clients[oldID] = &saved
		return err
	}
	return nil
}

func (s *Store) enabledKeys() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make(map[string]string)
	for id, rec := range s.state.Clients {
		if rec.Enabled {
			keys[id] = rec.PublicKey
		}
	}
	return keys
}

// clientAccessLimits reads the live policy used at session authentication.
// Disabled identities are rejected for new sessions; the policy deliberately
// does not revoke sessions that were already admitted.
func (s *Store) clientAccessLimits(id string) (clientAccessLimits, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.state.Clients[id]
	if !ok {
		return clientAccessLimits{}, false
	}
	limits := clientAccessLimits{
		Enabled: rec.Enabled, MaxDevices: rec.MaxDevices,
		TrafficQuotaBytes: rec.TrafficQuotaBytes, TrafficUsedBytes: rec.TrafficUsedBytes,
		TrafficRateBytesPerSec: rec.TrafficRateBytesPerSec,
	}
	if rec.ExpiresAt != nil {
		expires := rec.ExpiresAt.UTC()
		limits.ExpiresAt = &expires
	}
	return limits, true
}

func (s *Store) sortedClients() []ClientRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ClientRecord, 0, len(s.state.Clients))
	for _, rec := range s.state.Clients {
		out = append(out, cloneClientRecord(*rec))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}
