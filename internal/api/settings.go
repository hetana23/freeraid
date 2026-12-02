package api

import (
	"errors"
	"net/http"

	"github.com/freeraid/freeraid/internal/storage"
)

// Array behaviour on the settings page — docs/ko/design-settings.md §7.

func (s *Server) routeStorageSettings() {
	s.mux.HandleFunc("GET /api/v1/storage/settings", s.withSettings(func(w http.ResponseWriter, _ *http.Request, st storage.SettingsStore) {
		writeJSON(w, http.StatusOK, st.Settings())
	}))
	s.mux.HandleFunc("PUT /api/v1/storage/settings", s.withSettings(func(w http.ResponseWriter, r *http.Request, st storage.SettingsStore) {
		var body storage.Settings
		if !decode(w, r, &body) {
			return
		}
		err := st.SaveSettings(body)
		var refused *storage.RefusedError
		switch {
		case errors.As(err, &refused):
			writeError(w, http.StatusConflict, refused.Reason)
		case err != nil:
			writeError(w, http.StatusInternalServerError, err.Error())
		default:
			// Applied at once (schedules, pool, spin down); no restart.
			writeJSON(w, http.StatusOK, st.Settings())
		}
	}))
}

func (s *Server) withSettings(h func(http.ResponseWriter, *http.Request, storage.SettingsStore)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st, ok := s.store.(storage.SettingsStore)
		if !ok {
			writeError(w, http.StatusNotImplemented, "settings need a real storage array (snapraid backend)")
			return
		}
		h(w, r, st)
	}
}
