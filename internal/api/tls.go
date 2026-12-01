package api

import (
	"net"
	"net/http"
	"strings"
)

// RedirectToHTTPS sends browsers on plain HTTP to the HTTPS address
// (tlsAddr like ":443"). This machine itself (CLI, local screen) and the
// health check stay on HTTP.
func RedirectToHTTPS(next http.Handler, tlsAddr string) http.Handler {
	_, port, _ := net.SplitHostPort(tlsAddr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		if r.TLS != nil || (ip != nil && ip.IsLoopback()) || r.URL.Path == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}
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
		http.Redirect(w, r, "https://"+host+r.URL.RequestURI(), http.StatusPermanentRedirect)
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
}
