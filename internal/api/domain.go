package api

import (
	"errors"
	"net/http"

	"github.com/freeraid/freeraid/internal/domain"
)

// The NAS's domain name and its Let's Encrypt certificate. The DNS token is
// write-only: it is never sent back.
func (s *Server) routeDomain() {
	with := func(h func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if s.domain == nil {
				writeError(w, http.StatusNotImplemented, "not available on this system")
				return
			}
			err := h(w, r)
			var refused *domain.RefusedError
			switch {
			case err == nil:
			case errors.As(err, &refused):
				writeError(w, http.StatusConflict, refused.Reason)
			default:
				writeError(w, http.StatusInternalServerError, err.Error())
			}
		}
	}
	s.mux.HandleFunc("GET /api/v1/system/domain", with(func(w http.ResponseWriter, _ *http.Request) error {
		writeJSON(w, http.StatusOK, s.domain.Status())
		return nil
	}))
	s.mux.HandleFunc("PUT /api/v1/system/domain", with(func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			domain.Settings
			AcceptTerms bool `json:"acceptTerms"`
		}
		if !decode(w, r, &body) {
			return nil
		}
		if !body.AcceptTerms {
			return &domain.RefusedError{Reason: "Let's Encrypt 이용 약관에 동의해야 합니다"}
		}
		if err := s.domain.Set(body.Settings); err != nil {
			return err
		}
		writeJSON(w, http.StatusAccepted, s.domain.Status())
		return nil
	}))
	// Stop using the domain: back to the self-signed certificate.
	s.mux.HandleFunc("DELETE /api/v1/system/domain", with(func(w http.ResponseWriter, _ *http.Request) error {
		if err := s.domain.Forget(); err != nil {
			return err
		}
		if err := s.tls.RemoveCustom(); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, s.domain.Status())
		return nil
	}))
}

// domainIdle refuses a certificate change while the domain's is being made.
func (s *Server) domainIdle() error {
	if s.domain != nil && s.domain.Status().Busy {
		return errors.New("도메인 인증서를 받는 중입니다 — 끝난 뒤에 하세요")
	}
	return nil
}

// domainForget: the user chose another certificate, so stop renewing.
func (s *Server) domainForget() error {
	if s.domain == nil {
		return nil
	}
	return s.domain.Forget()
}
