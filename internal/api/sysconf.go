package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/freeraid/freeraid/internal/sysconf"
)

func (s *Server) routeSysconf() {
	s.mux.HandleFunc("GET /api/v1/system/settings", func(w http.ResponseWriter, r *http.Request) {
		if s.sysconf == nil {
			writeError(w, http.StatusNotImplemented, "system settings are not available")
			return
		}
		writeJSON(w, http.StatusOK, s.sysconf.Status(r.Context()))
	})
	s.mux.HandleFunc("PUT /api/v1/system/settings", func(w http.ResponseWriter, r *http.Request) {
		if s.sysconf == nil {
			writeError(w, http.StatusNotImplemented, "system settings are not available")
			return
		}
		var b sysconf.Settings
		if !decode(w, r, &b) {
			return
		}
		err := s.sysconf.Set(r.Context(), b)
		var refused *sysconf.RefusedError
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, s.sysconf.Status(r.Context()))
		case errors.As(err, &refused):
			writeError(w, http.StatusConflict, refused.Reason)
		default:
			slog.Error("system settings", "err", err)
			writeError(w, http.StatusInternalServerError, err.Error())
		}
	})
}
