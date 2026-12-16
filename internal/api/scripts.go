package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/freeraid/freeraid/internal/scripts"
)

// User scripts — internal/scripts.
func (s *Server) routeScripts() {
	with := func(h func(w http.ResponseWriter, r *http.Request) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.scripts == nil {
				writeError(w, http.StatusNotImplemented, "scripts need the boot USB")
				return
			}
			out, err := h(w, r)
			var refused *scripts.RefusedError
			switch {
			case errors.As(err, &refused):
				writeError(w, http.StatusConflict, refused.Reason)
			case errors.Is(err, scripts.ErrNotFound):
				writeError(w, http.StatusNotFound, "no such script")
			case err != nil:
				slog.Error("script", "path", r.URL.Path, "err", err)
				writeError(w, http.StatusInternalServerError, err.Error())
			case out != nil:
				writeJSON(w, http.StatusOK, out)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
		}
	}
	s.mux.HandleFunc("GET /api/v1/scripts", with(func(http.ResponseWriter, *http.Request) (any, error) {
		return s.scripts.List(), nil
	}))
	s.mux.HandleFunc("GET /api/v1/scripts/{name}", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return s.scripts.Get(r.PathValue("name"))
	}))
	save := func(old func(r *http.Request) string) http.HandlerFunc {
		return with(func(w http.ResponseWriter, r *http.Request) (any, error) {
			var b scripts.Script
			if !decode(w, r, &b) {
				return nil, nil
			}
			return nil, s.scripts.Save(old(r), b)
		})
	}
	s.mux.HandleFunc("POST /api/v1/scripts", save(func(*http.Request) string { return "" }))
	s.mux.HandleFunc("PUT /api/v1/scripts/{name}", save(func(r *http.Request) string { return r.PathValue("name") }))
	s.mux.HandleFunc("DELETE /api/v1/scripts/{name}", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.scripts.Delete(r.PathValue("name"))
	}))
	s.mux.HandleFunc("POST /api/v1/scripts/{name}/run", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.scripts.Run(r.PathValue("name"), "사용자")
	}))
	s.mux.HandleFunc("POST /api/v1/scripts/{name}/stop", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.scripts.Stop(r.PathValue("name"))
	}))
	s.mux.HandleFunc("GET /api/v1/scripts/{name}/log", with(func(_ http.ResponseWriter, r *http.Request) (any, error) {
		log, err := s.scripts.Log(r.PathValue("name"))
		return map[string]string{"log": log}, err
	}))
}
