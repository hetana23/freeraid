package api

import (
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/freeraid/freeraid/internal/access"
)

// Firewall and web UI ports — docs/ko/design-settings.md §6. A new HTTPS
// port is confirmed with its one-time token through that port (cookies do
// not depend on the port, but the browser may have to accept the
// certificate again, so no session is required).

func (s *Server) routeSecurity() {
	with := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.access == nil {
				writeError(w, http.StatusNotImplemented, "firewall and port settings are only available on the installed OS")
				return
			}
			h(w, r)
		}
	}
	s.mux.HandleFunc("GET /api/v1/system/security", with(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.access.Status(clientIP(r)))
	}))
	s.mux.HandleFunc("PUT /api/v1/system/security", with(func(w http.ResponseWriter, r *http.Request) {
		var body access.Settings
		if !decode(w, r, &body) {
			return
		}
		p, err := s.access.Apply(clientIP(r), body)
		if accessError(w, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"pending": p}) // null: saved
	}))
	s.mux.HandleFunc("GET /api/v1/system/security/pending", with(func(w http.ResponseWriter, r *http.Request) {
		d, err := s.access.Deadline(r.URL.Query().Get("token"))
		if !accessError(w, err) {
			writeJSON(w, http.StatusOK, map[string]any{"deadline": d, "secondsLeft": int(time.Until(d).Seconds())})
		}
	}))
	s.mux.HandleFunc("POST /api/v1/system/security/confirm", with(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token string }
		if !decode(w, r, &body) {
			return
		}
		via := 0
		if a, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok {
			via = a.Port
		}
		if !accessError(w, s.access.Confirm(body.Token, via)) {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	s.mux.HandleFunc("POST /api/v1/system/security/cancel", with(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Token string }
		if decode(w, r, &body) && !accessError(w, s.access.Cancel(body.Token)) {
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func accessError(w http.ResponseWriter, err error) bool {
	var refused *access.RefusedError
	switch {
	case err == nil:
		return false
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Reason)
	case errors.Is(err, access.ErrBadToken):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
	return true
}
