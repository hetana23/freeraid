package api

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/freeraid/freeraid/internal/sshsvc"
)

func (s *Server) routeSSH() {
	s.mux.HandleFunc("GET /api/v1/system/ssh", s.getSSH)
	s.mux.HandleFunc("PUT /api/v1/system/ssh", s.putSSH)
}

func (s *Server) getSSH(w http.ResponseWriter, r *http.Request) {
	if s.ssh == nil {
		writeError(w, http.StatusNotImplemented, "SSH settings are not available")
		return
	}
	writeJSON(w, http.StatusOK, s.ssh.Status(r.Context()))
}

func (s *Server) putSSH(w http.ResponseWriter, r *http.Request) {
	if s.ssh == nil {
		writeError(w, http.StatusNotImplemented, "SSH settings are not available")
		return
	}
	var b struct {
		Enabled        bool   `json:"enabled"`
		PasswordLogin  bool   `json:"passwordLogin"`
		AuthorizedKeys string `json:"authorizedKeys"`
	}
	if !decode(w, r, &b) {
		return
	}
	err := s.ssh.Set(r.Context(), b.Enabled, b.PasswordLogin, b.AuthorizedKeys)
	var refused *sshsvc.RefusedError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, s.ssh.Status(r.Context()))
	case errors.As(err, &refused):
		writeError(w, http.StatusConflict, refused.Reason)
	default:
		slog.Error("ssh settings", "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
