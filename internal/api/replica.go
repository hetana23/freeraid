package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/freeraid/freeraid/internal/replica"
)

// Backup jobs: copies of pool folders on another NAS — internal/replica.
func (s *Server) routeReplica() {
	with := func(h func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.replica == nil {
				writeError(w, http.StatusNotImplemented, "backup jobs need the boot USB")
				return
			}
			out, err := h(w, r)
			var refused *replica.RefusedError
			switch {
			case errors.As(err, &refused):
				writeError(w, http.StatusConflict, refused.Reason)
			case errors.Is(err, replica.ErrNotFound):
				writeError(w, http.StatusNotFound, "no such backup job")
			case err != nil:
				slog.Error("backup job", "path", r.URL.Path, "err", err)
				writeError(w, http.StatusInternalServerError, err.Error())
			case out != nil:
				writeJSON(w, http.StatusOK, out)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	s.mux.HandleFunc("GET /api/v1/backup-jobs", with(func(http.ResponseWriter, *http.Request) (any, error) {
		return s.replica.List(), nil
	}))
	s.mux.HandleFunc("GET /api/v1/backup-jobs/{name}", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.replica.Get(r.PathValue("name"))
	}))
	save := func(old func(r *http.Request) string) http.HandlerFunc {
		return with(func(w http.ResponseWriter, r *http.Request) (any, error) {
			var b replica.Job
			if !decode(w, r, &b) {
				return nil, nil
			}
			return nil, s.replica.Save(old(r), b)
		})
	}
	s.mux.HandleFunc("POST /api/v1/backup-jobs", save(func(*http.Request) string { return "" }))
	s.mux.HandleFunc("PUT /api/v1/backup-jobs/{name}", save(func(r *http.Request) string { return r.PathValue("name") }))
	s.mux.HandleFunc("DELETE /api/v1/backup-jobs/{name}", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.replica.Delete(r.PathValue("name"))
	}))
	// test: connect to the target and write a file (the job need not be
	// saved yet; ?job= uses that job's saved password when none is given).
	s.mux.HandleFunc("POST /api/v1/backup-jobs-test", with(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var b replica.Job
		if !decode(w, r, &b) {
			return nil, nil
		}
		if err := s.replica.Test(r.Context(), r.URL.Query().Get("job"), b); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	}))
	s.mux.HandleFunc("POST /api/v1/backup-jobs/{name}/run", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.replica.Start(r.PathValue("name"), "사용자")
	}))
	s.mux.HandleFunc("POST /api/v1/backup-jobs/{name}/stop", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.replica.Stop(r.PathValue("name"))
	}))
	s.mux.HandleFunc("GET /api/v1/backup-jobs/{name}/log", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		log, err := s.replica.Log(r.PathValue("name"))
		return map[string]string{"log": log}, err
	}))
}
