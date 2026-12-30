package panel

import (
	"net/http"
	"strings"

	"github.com/LegspCpd/lc/internal/notify"
)

type updateNotificationsRequest struct {
	Enabled            *bool   `json:"enabled"`
	URL                *string `json:"url"`
	SigningSecret      *string `json:"signing_secret"`
	ClearURL           bool    `json:"clear_url"`
	ClearSigningSecret bool    `json:"clear_signing_secret"`
}

type notificationsResponse struct {
	Notifications notify.Status `json:"notifications"`
}

func (a *App) notificationsDTO() notificationsResponse {
	return notificationsResponse{Notifications: a.notify.Status()}
}

func (a *App) handleGetNotifications(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.notificationsDTO())
}

// handleUpdateNotifications persists a webhook destination before applying it
// to the dispatcher. The full URL is write-only: clients can enable, disable,
// replace, or clear it, but subsequent reads expose only a redacted endpoint.
func (a *App) handleUpdateNotifications(w http.ResponseWriter, r *http.Request) {
	var req updateNotificationsRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Enabled == nil && req.URL == nil && req.SigningSecret == nil && !req.ClearURL && !req.ClearSigningSecret {
		writeError(w, http.StatusBadRequest, "nothing to update")
		return
	}
	if req.ClearURL && (req.Enabled != nil || req.URL != nil || req.SigningSecret != nil || req.ClearSigningSecret) {
		writeError(w, http.StatusBadRequest, "clear_url cannot be combined with other changes")
		return
	}
	if req.ClearSigningSecret && (req.Enabled != nil || req.URL != nil || req.SigningSecret != nil) {
		writeError(w, http.StatusBadRequest, "clear_signing_secret cannot be combined with other changes")
		return
	}

	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	next := a.store.snapshot().Notifications
	if req.ClearURL {
		next = NotificationSettings{}
	} else if req.ClearSigningSecret {
		next.SigningSecret = ""
	} else {
		if req.Enabled != nil {
			next.Enabled = *req.Enabled
		}
		if req.URL != nil {
			raw := strings.TrimSpace(*req.URL)
			if raw == "" {
				writeError(w, http.StatusBadRequest, "webhook URL must not be empty")
				return
			}
			normalized, err := notify.ValidateEndpoint(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			next.URL = normalized
		}
		if req.SigningSecret != nil {
			normalized, err := notify.ValidateSigningSecret(*req.SigningSecret)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			next.SigningSecret = normalized
		}
		if next.Enabled && next.URL == "" {
			writeError(w, http.StatusBadRequest, "webhook URL is required before enabling notifications")
			return
		}
	}
	if err := a.store.setNotifications(next); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save notification settings")
		return
	}
	a.notify.Configure(notify.Config{Enabled: next.Enabled, URL: next.URL, SigningSecret: next.SigningSecret})
	writeJSON(w, http.StatusOK, a.notificationsDTO())
}

// handleTestNotification queues a synthetic event through the same bounded,
// non-blocking path as real lifecycle notifications.
func (a *App) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	queued := a.notify.Emit("notifications.test", map[string]string{
		"message": "Test notification from the LC control plane",
		"version": a.version(),
	})
	if !queued {
		status := a.notify.Status()
		if !status.Enabled {
			writeError(w, http.StatusConflict, "notifications are disabled")
		} else {
			writeError(w, http.StatusServiceUnavailable, "notification queue is unavailable")
		}
		return
	}
	writeJSON(w, http.StatusAccepted, a.notificationsDTO())
}
