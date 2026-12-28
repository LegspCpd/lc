package panel

import (
	"fmt"
	"net/http"

	"github.com/LegspCpd/lc/internal/lc"
)

type updateTransportRequest struct {
	Transport lc.TransportConfig `json:"transport"`
}

// handleUpdateTransport validates, persists, and atomically applies a new
// outer carrier. It needs no process restart; clients must fetch a fresh
// bundle and reconnect using the selected carrier.
func (a *App) handleUpdateTransport(w http.ResponseWriter, r *http.Request) {
	var req updateTransportRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	a.transportMu.Lock()
	defer a.transportMu.Unlock()
	current := a.store.snapshot()
	normalized, err := lc.NormalizeTransport(req.Transport, current.StreamPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := a.store.setTransport(normalized)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("save transport: %v", err))
		return
	}
	if _, err = a.relay.ReloadTransport(updated); err != nil {
		// Restore the previous durable choice if the relay rejects the update.
		_, _ = a.store.setTransport(current.Transport)
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("apply transport: %v", err))
		return
	}
	a.notify.Emit("transport.updated", map[string]string{
		"mode":           updated.Mode,
		"fingerprint":    updated.Fingerprint,
		"padding_blocks": fmt.Sprintf("%d", updated.PaddingBlocks),
		"idle_cover_ms":  fmt.Sprintf("%d", updated.IdleCoverMS),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"transport":       updated,
		"transport_usage": a.relay.TransportUsage(),
	})
}
