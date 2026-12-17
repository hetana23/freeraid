package api

import (
	"errors"
	"net/http"

	"github.com/openraid/openraid/internal/storage"
)

// routeNetImport: the network import's first step (docs/ko/design-migration.md
// §6.1) — log in to the old NAS and list its shares. The copy itself is
// the "net-copy-in" plan, which gets a login token, never the password.
func (s *Server) routeNetImport() {
	s.mux.HandleFunc("POST /api/v1/net-import/shares", func(w http.ResponseWriter, r *http.Request) {
		if s.netShares == nil {
			writeError(w, http.StatusNotImplemented, "어레이가 있어야 가져올 수 있습니다")
			return
		}
		var b struct {
			Host     string `json:"host"`
			User     string `json:"user"`
			Password string `json:"password"`
		}
		if !decode(w, r, &b) {
			return
		}
		list, err := s.netShares(r.Context(), b.Host, b.User, b.Password)
		var refused *storage.RefusedError
		switch {
		case errors.As(err, &refused):
			writeError(w, http.StatusConflict, refused.Reason)
			return
		case err != nil:
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		login := ""
		if b.User != "" {
			login = s.remember(b.User, b.Password)
		}
		writeJSON(w, http.StatusOK, map[string]any{"shares": list, "login": login})
	})
}
