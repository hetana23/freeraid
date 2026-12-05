package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/netconf"
)

// Network addressing — docs/ko/design-settings.md §4–5. Confirming,
// cancelling and reading a pending change need only its one-time token
// (the session cookie does not follow the browser to the new address).

func (s *Server) routeNetconf() {
	s.mux.HandleFunc("GET /api/v1/system/network", s.withNetconf(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.netconf.Status())
	}))
	s.mux.HandleFunc("PUT /api/v1/system/network", s.withNetconf(func(w http.ResponseWriter, r *http.Request) {
		var body config.InterfaceConfig
		if !decode(w, r, &body) {
			return
		}
		p, err := s.netconf.Apply(r.Context(), body)
		if !netError(w, err) {
			writeJSON(w, http.StatusAccepted, p)
		}
	}))
	s.mux.HandleFunc("GET /api/v1/system/wake", s.withNetconf(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, s.netconf.Wake())
	}))
	s.mux.HandleFunc("PUT /api/v1/system/wake", s.withNetconf(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Enabled bool }
		if decode(w, r, &body) && !netError(w, s.netconf.SaveWake(body.Enabled)) {
			writeJSON(w, http.StatusOK, s.netconf.Wake())
		}
	}))
	s.mux.HandleFunc("GET /api/v1/system/network/pending", s.withNetconf(func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		d, err := s.netconf.PendingDeadline(token)
		if err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"state": "waiting", "deadline": d, "secondsLeft": int(time.Until(d).Seconds())})
			return
		}
		// no longer waiting: say what became of it (confirmed in another
		// tab, cancelled, or reverted) instead of a bare "not found"
		if o, ok := s.netconf.OutcomeOf(token); ok {
			writeJSON(w, http.StatusOK, o)
			return
		}
		netError(w, err)
	}))
	s.mux.HandleFunc("POST /api/v1/system/network/confirm", s.withNetconf(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token string }
		if decode(w, r, &body) && !netError(w, s.netconf.Confirm(body.Token)) {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	s.mux.HandleFunc("POST /api/v1/system/network/cancel", s.withNetconf(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token string }
		if decode(w, r, &body) && !netError(w, s.netconf.Cancel(body.Token)) {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func (s *Server) withNetconf(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.netconf == nil {
			writeError(w, http.StatusNotImplemented, "network settings are only available on the installed OS")
			return
		}
		h(w, r)
	}
}

// netError writes err (true) or nothing (false).
func netError(w http.ResponseWriter, err error) bool {
	var refused *netconf.RefusedError
	switch {
	case err == nil:
		return false
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Reason)
	case errors.Is(err, netconf.ErrBadToken):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
	return true
}
