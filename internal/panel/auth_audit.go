package panel

import (
	"net/http"
	"strings"
	"time"
	"unicode"
)

const (
	maxAuthAuditEvents      = 128
	authAuditOutcomeSuccess = "success"
	authAuditOutcomeFailure = "failure"
	authAuditPrimaryName    = "Primary administrator"
	authAuditUnnamedAttempt = "(unnamed account)"
	authAuditLoginPath      = "/api/auth/login"
)

// AuthAuditEvent records the result of an administrator sign-in attempt. It
// is a separate, metadata-only ring from the successful-mutation audit: an
// unauthenticated caller can only grow this bounded history and cannot evict
// the change trail. Attempted account names are control-character stripped and
// truncated; passwords, cookies, request bodies and network addresses are
// never recorded. This is an operational diagnostic, not tamper-evident
// storage, a rate limiter or a centralized intrusion-detection system.
type AuthAuditEvent struct {
	Sequence  uint64    `json:"sequence"`
	Timestamp time.Time `json:"timestamp"`
	Outcome   string    `json:"outcome"`
	Name      string    `json:"name"`
	Operator  string    `json:"operator,omitempty"`
	Role      string    `json:"role,omitempty"`
	Method    string    `json:"method"`
	Path      string    `json:"path"`
	Status    int       `json:"status"`
}

// appendAuthAudit mirrors appendAudit's atomic file replacement and rollback
// semantics while keeping independent capacity and sequence numbers.
func (s *Store) appendAuthAudit(event AuthAuditEvent) (AuthAuditEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	oldEvents, oldLast := s.state.AuthAudit, s.state.AuthAuditLastSequence
	event.Sequence = oldLast + 1
	event.Timestamp = event.Timestamp.UTC()
	events := append(oldEvents, event)
	if len(events) > maxAuthAuditEvents {
		events = append([]AuthAuditEvent(nil), events[len(events)-maxAuthAuditEvents:]...)
	}
	s.state.AuthAudit = events
	s.state.AuthAuditLastSequence = event.Sequence
	if err := s.saveLocked(); err != nil {
		s.state.AuthAudit, s.state.AuthAuditLastSequence = oldEvents, oldLast
		return AuthAuditEvent{}, err
	}
	return event, nil
}

// authAuditHistory returns newest-first records and bounded totals for the
// administrator-only read API.
func (s *Store) authAuditHistory() (events []AuthAuditEvent, capacity int, total uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	events = make([]AuthAuditEvent, 0, len(s.state.AuthAudit))
	for i := len(s.state.AuthAudit) - 1; i >= 0; i-- {
		events = append(events, s.state.AuthAudit[i])
	}
	return events, maxAuthAuditEvents, s.state.AuthAuditLastSequence
}

// authAuditAttemptName bounds an unverified login name before it is persisted
// or displayed. Invalid UTF-8 and control characters are replaced, never
// echoed raw; the empty fallback keeps failure rows attributable to a request.
func authAuditAttemptName(raw string) string {
	raw = strings.ToValidUTF8(raw, "\uFFFD")
	out := make([]rune, 0, operatorNameMax)
	started := false
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || r == 0x85 || r == 0x2028 || r == 0x2029 {
			r = ' '
		}
		// Leading whitespace and replaced control characters do not consume
		// the operatorNameMax budget.
		if !started {
			if unicode.IsSpace(r) {
				continue
			}
			started = true
		}
		if len(out) >= operatorNameMax {
			break
		}
		out = append(out, r)
	}
	for len(out) > 0 && unicode.IsSpace(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	if len(out) == 0 {
		return authAuditUnnamedAttempt
	}
	return string(out)
}

// recordAuthAudit timestamps and persists one sign-in outcome. Successful
// handlers treat an error as fail-closed and revoke the freshly created
// session before releasing a cookie. Failed attempts ignore the error so an
// audit disk fault never converts a rejected credential into a session.
func (a *App) recordAuthAudit(event AuthAuditEvent) error {
	event.Timestamp = time.Now().UTC()
	_, err := a.store.appendAuthAudit(event)
	return err
}

type authAuditHistoryResponse struct {
	Events        []AuthAuditEvent `json:"events"`
	Capacity      int              `json:"capacity"`
	TotalRecorded uint64           `json:"total_recorded"`
}

// handleAuthAuditHistory sits behind the same administrator-only gate as the
// change trail. Viewers and unauthenticated callers cannot read account names.
func (a *App) handleAuthAuditHistory(w http.ResponseWriter, r *http.Request) {
	events, capacity, total := a.store.authAuditHistory()
	writeJSON(w, http.StatusOK, authAuditHistoryResponse{
		Events:        events,
		Capacity:      capacity,
		TotalRecorded: total,
	})
}
