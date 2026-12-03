package api

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
)

// RedirectToHTTPS sends browsers on plain HTTP to the HTTPS address
// (tlsAddr returns e.g. ":443"). This machine itself (CLI, local screen)
// and the health check stay on HTTP. The redirect is temporary: browsers
// remember permanent ones and would keep going to an old port.
func RedirectToHTTPS(next http.Handler, tlsAddr func() string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if r.TLS != nil || (ip != nil && ip.IsLoopback()) || r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
		_, port, _ := net.SplitHostPort(tlsAddr())
		host := r.Host
		if h, _, err := net.SplitHostPort(r.Host); err == nil {
			host = h
		}
		if strings.Contains(host, ":") { // IPv6 literal
			host = "[" + host + "]"
		}
		if port != "" && port != "443" {
			host += ":" + port
		}
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	})
}

func (s *Server) routeTLS() {
	s.mux.HandleFunc("GET /api/v1/system/tls", func(w http.ResponseWriter, r *http.Request) {
		if s.tls == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "certificate": s.tls.Info()})
	})
	// The user's own certificate (PEM certificate [+ chain] and key). The
	// key is written to the boot USB and never sent back.
	s.mux.HandleFunc("PUT /api/v1/system/tls", s.withTLS(func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Cert string `json:"cert"`
			Key  string `json:"key"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 256*1024)).Decode(&body); err != nil {
			return errBadRequest
		}
		if err := s.domainIdle(); err != nil {
			return err
		}
		if err := s.tls.Install([]byte(body.Cert), []byte(body.Key)); err != nil {
			return err
		}
		return s.domainForget()
	}))
	s.mux.HandleFunc("DELETE /api/v1/system/tls", s.withTLS(func(http.ResponseWriter, *http.Request) error {
		if err := s.domainForget(); err != nil {
			return err
		}
		return s.tls.RemoveCustom()
	}))
	s.mux.HandleFunc("POST /api/v1/system/tls/regenerate", s.withTLS(func(http.ResponseWriter, *http.Request) error {
		return s.tls.Regenerate()
	}))
}

var errBadRequest = errors.New("invalid JSON body")

// withTLS runs a certificate change and answers with the new certificate.
func (s *Server) withTLS(h func(http.ResponseWriter, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.tls == nil {
			writeError(w, http.StatusNotImplemented, "HTTPS is not enabled")
			return
		}
		if err := h(w, r); err != nil {
			code := http.StatusConflict
			if errors.Is(err, errBadRequest) {
				code = http.StatusBadRequest
			}
			writeError(w, code, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "certificate": s.tls.Info()})
	}
}
