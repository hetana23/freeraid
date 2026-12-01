package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/freeraid/freeraid/internal/notify"
)

func (s *Server) routeNotify() {
	s.mux.HandleFunc("GET /api/v1/notifications", s.listNotifications)
	s.mux.HandleFunc("GET /api/v1/notifications/settings", s.withNotify(func(w http.ResponseWriter, _ *http.Request) {
		st, last := s.notify.Settings()
		if last == nil {
			last = []notify.Delivery{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"settings": st, "deliveries": last})
	}))
	s.mux.HandleFunc("PUT /api/v1/notifications/settings", s.withNotify(func(w http.ResponseWriter, r *http.Request) {
		var b notify.Settings
		if decode(w, r, &b) {
			notifyError(w, s.notify.SetSettings(b))
		}
	}))
	s.mux.HandleFunc("POST /api/v1/notifications/test", s.withNotify(func(w http.ResponseWriter, r *http.Request) {
		var c notify.Channel
		if decode(w, r, &c) {
			notifyError(w, s.notify.Test(c))
		}
	}))
}

func (s *Server) withNotify(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.notify == nil {
			writeError(w, http.StatusNotImplemented, "notifications are not available")
			return
		}
		h(w, r)
	}
}

func notifyError(w http.ResponseWriter, err error) {
	var refused *notify.RefusedError
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Reason)
	default:
		slog.Warn("notifications", "err", err)
		writeError(w, http.StatusBadGateway, err.Error()) // the remote service failed
	}
}

// uiLevel maps event levels to the dashboard's status words.
var uiLevel = map[notify.Level]string{notify.LevelInfo: "ok", notify.LevelWarning: "warn", notify.LevelError: "danger"}

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	if s.notify == nil {
		list(s.inv.Notifications)(w, r)
		return
	}
	type item struct {
		ID      string `json:"id"`
		Level   string `json:"level"`
		Title   string `json:"title"`
		Message string `json:"message"`
		Time    string `json:"time"`
	}
	out := []item{}
	for _, e := range s.notify.Events() {
		out = append(out, item{e.ID, uiLevel[e.Level], e.Title, e.Message, e.Time.Format("2006-01-02T15:04:05Z07:00")})
	}
	writeJSON(w, http.StatusOK, out)
}
