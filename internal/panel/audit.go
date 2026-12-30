package panel

import (
	"bytes"
	"net/http"
	"time"
)

const maxAuditPathBytes = 512

// bufferedResponse lets a successful mutation be held until its audit event
// has been persisted. Only small JSON or empty responses use this wrapper; it
// deliberately does not implement streaming interfaces such as Flusher.
type bufferedResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if b.status == 0 {
		b.status = status
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return b.body.Write(p)
}

// audited wraps an administrator mutation with the existing admin-role gate.
// Validation errors, denied requests and failed mutations do not create audit
// records. A successful response is released only after appendAudit has saved
// its metadata. This commits the business mutation and its audit entry in
// separate atomic file replacements; audit disk failure is reported as 500,
// but cannot roll back a mutation that already succeeded. Consequently a 500
// on such a request is ambiguous and a retry may not be idempotent.
func (a *App) audited(action string, next http.HandlerFunc) http.HandlerFunc {
	return a.auth(func(w http.ResponseWriter, r *http.Request) {
		_, principal, ok := a.sessionFromRequest(r)
		if !ok || principal.Role != operatorRoleAdmin {
			writeError(w, http.StatusUnauthorized, "authentication required")
			return
		}
		buffered := &bufferedResponse{header: make(http.Header)}
		next(buffered, r)
		status := buffered.status
		if status == 0 {
			status = http.StatusOK
		}
		if status < http.StatusOK || status >= http.StatusMultipleChoices {
			flushBufferedResponse(w, buffered, status)
			return
		}
		path := r.URL.Path
		if len(path) > maxAuditPathBytes {
			path = path[:maxAuditPathBytes]
		}
		_, err := a.store.appendAudit(AuditEvent{
			Timestamp: time.Now().UTC(),
			Actor:     principal.Name,
			Operator:  principal.Operator,
			Role:      principal.Role,
			Action:    action,
			Method:    r.Method,
			Path:      path,
			Status:    status,
		})
		if err != nil {
			writeError(w, http.StatusInternalServerError, "operation applied but audit record could not be saved")
			return
		}
		flushBufferedResponse(w, buffered, status)
	})
}

func flushBufferedResponse(w http.ResponseWriter, buffered *bufferedResponse, status int) {
	for name, values := range buffered.header {
		w.Header()[name] = append([]string(nil), values...)
	}
	w.WriteHeader(status)
	_, _ = w.Write(buffered.body.Bytes())
}

type auditHistoryResponse struct {
	Events        []AuditEvent `json:"events"`
	Capacity      int          `json:"capacity"`
	TotalRecorded uint64       `json:"total_recorded"`
}

// handleAuditHistory is deliberately behind auth, not view: viewers see
// aggregate monitoring, while only administrators can inspect operator IDs
// and the targets of control-plane changes. There is no clear/delete route.
func (a *App) handleAuditHistory(w http.ResponseWriter, r *http.Request) {
	events, capacity, total := a.store.auditHistory()
	writeJSON(w, http.StatusOK, auditHistoryResponse{
		Events:        events,
		Capacity:      capacity,
		TotalRecorded: total,
	})
}
