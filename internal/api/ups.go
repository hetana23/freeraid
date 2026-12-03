package api

import (
	"errors"
	"net/http"

	"github.com/freeraid/freeraid/internal/ups"
)

func (s *Server) routeUPS() {
	s.mux.HandleFunc("GET /api/v1/system/ups", func(w http.ResponseWriter, _ *http.Request) {
		if s.ups == nil {
			writeError(w, http.StatusNotImplemented, "not available on this system")
			return
		}
		writeJSON(w, http.StatusOK, s.ups.Status())
	})
	s.mux.HandleFunc("PUT /api/v1/system/ups", func(w http.ResponseWriter, r *http.Request) {
		if s.ups == nil {
			writeError(w, http.StatusNotImplemented, "not available on this system")
			return
		}
		var body struct{ Minutes int }
		if !decode(w, r, &body) {
			return
		}
		var refused *ups.RefusedError
		switch err := s.ups.Save(body.Minutes); {
		case err == nil:
			writeJSON(w, http.StatusOK, s.ups.Status())
		case errors.As(err, &refused):
			writeError(w, http.StatusConflict, refused.Reason)
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
	})
}
