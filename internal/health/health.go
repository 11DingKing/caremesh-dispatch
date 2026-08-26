package health

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/11DingKing/caremesh-dispatch/internal/storage"
)

type Handler struct {
	store   *storage.Store
	started time.Time
}

func New(store *storage.Store) *Handler { return &Handler{store: store, started: time.Now().UTC()} }

func (h *Handler) Live(w http.ResponseWriter, _ *http.Request) {
	write(w, http.StatusOK, map[string]any{"status": "alive", "started_at": h.started})
}

func (h *Handler) Ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.store.Ready(ctx); err != nil {
		write(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready", "reason": err.Error()})
		return
	}
	write(w, http.StatusOK, map[string]any{"status": "ready"})
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
