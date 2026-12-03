package api

import (
	"errors"
	"net/http"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/power"
)

func (s *Server) routePowerSchedule() {
	s.mux.HandleFunc("GET /api/v1/system/power-schedule", func(w http.ResponseWriter, _ *http.Request) {
		if s.powerSchedule == nil {
			writeError(w, http.StatusNotImplemented, "not available on this system")
			return
		}
		writeJSON(w, http.StatusOK, s.powerSchedule.Status())
	})
	s.mux.HandleFunc("PUT /api/v1/system/power-schedule", func(w http.ResponseWriter, r *http.Request) {
		if s.powerSchedule == nil {
			writeError(w, http.StatusNotImplemented, "not available on this system")
			return
		}
		var body config.PowerSchedule
		if !decode(w, r, &body) {
			return
		}
		var refused *power.RefusedError
		switch err := s.powerSchedule.Save(body); {
		case err == nil:
			writeJSON(w, http.StatusOK, s.powerSchedule.Status())
		case errors.As(err, &refused):
			writeError(w, http.StatusConflict, refused.Reason)
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
	})
}
