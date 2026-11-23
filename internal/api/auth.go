package api

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/auth"
)

// Web UI login — docs/ko/design-auth.md.

const sessionCookie = "freeraid_session"

// publicAPI may be called without a session.
var publicAPI = map[string]bool{
	"GET /api/v1/health":       true,
	"GET /api/v1/auth/status":  true,
	"POST /api/v1/auth/login":  true,
	"POST /api/v1/auth/setup":  true,
	"POST /api/v1/auth/logout": true,
}

func (s *Server) routeAuth() {
	s.mux.HandleFunc("GET /api/v1/auth/status", s.authStatus)
	s.mux.HandleFunc("POST /api/v1/auth/setup", s.authSetup)
	s.mux.HandleFunc("POST /api/v1/auth/login", s.authLogin)
	s.mux.HandleFunc("POST /api/v1/auth/logout", s.authLogout)
	s.mux.HandleFunc("POST /api/v1/auth/password", s.authPassword)
}

func clientIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}

// trusted clients need no session: this machine itself (the CLI, a local
// browser) and, in test VMs only, everyone (server.allow_remote_changes).
func (s *Server) trusted(r *http.Request) bool {
	if s.remote {
		return true
	}
	ip := clientIP(r)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) loggedIn(r *http.Request) bool {
	if s.auth == nil {
		return false
	}
	c, err := r.Cookie(sessionCookie)
	return err == nil && s.auth.Valid(c.Value)
}

// authorized: may this request use the API at all?
func (s *Server) authorized(r *http.Request) bool {
	if s.trusted(r) || s.loggedIn(r) {
		return true
	}
	// Without a login store (unit tests, development backends) reads stay
	// open as before; writes still need a trusted client.
	return s.auth == nil && !isWrite(r)
}

// sameOrigin rejects cross-site writes made with the session cookie
// (CSRF). Browsers send Origin on POST/PUT/DELETE; SameSite=Strict on the
// cookie is the second line.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true // not a browser cross-site request
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// guard runs before every request.
func (s *Server) guard(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/api/") || publicAPI[r.Method+" "+r.URL.Path] {
		return true
	}
	if !s.authorized(r) {
		if s.auth == nil {
			writeError(w, http.StatusForbidden, "changes are only accepted from this machine")
		} else {
			writeError(w, http.StatusUnauthorized, "login required")
		}
		return false
	}
	if isWrite(r) && !s.trusted(r) && !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "cross-site request refused")
		return false
	}
	return true
}

type authState struct {
	Enabled       bool `json:"enabled"`       // login exists (false in development)
	SetupRequired bool `json:"setupRequired"` // no admin password yet
	LoggedIn      bool `json:"loggedIn"`      // has a valid session
	Trusted       bool `json:"trusted"`       // this machine (or a test VM): no login needed
}

func (s *Server) authStatus(w http.ResponseWriter, r *http.Request) {
	st := authState{Trusted: s.trusted(r)}
	if s.auth != nil {
		st.Enabled = true
		st.SetupRequired = !s.auth.HasPassword()
		st.LoggedIn = s.loggedIn(r)
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request) error {
	tok, exp, err := s.auth.NewSession()
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		MaxAge: int(time.Until(exp).Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	return nil
}

// authSetup sets the first admin password. Only while none exists, and
// only from the local network: a NAS reachable from the internet before
// setup must not be claimable from there.
func (s *Server) authSetup(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusNotImplemented, "login is not enabled")
		return
	}
	if s.auth.HasPassword() {
		writeError(w, http.StatusConflict, "관리자 비밀번호가 이미 설정되어 있습니다")
		return
	}
	if ip := clientIP(r); ip == nil || !(ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		writeError(w, http.StatusForbidden, "처음 설정은 같은 내부망에서만 할 수 있습니다")
		return
	}
	var b struct{ Password string }
	if !decode(w, r, &b) {
		return
	}
	if err := s.auth.SetPassword(b.Password); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if err := s.startSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusNotImplemented, "login is not enabled")
		return
	}
	ip := clientIP(r).String()
	if d := s.limiter.Wait(ip); d > 0 {
		w.Header().Set("Retry-After", fmt.Sprint(int(d.Seconds())+1))
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("비밀번호를 여러 번 틀렸습니다 — %d초 뒤에 다시 시도하세요", int(d.Seconds())+1))
		return
	}
	var b struct{ Password string }
	if !decode(w, r, &b) {
		return
	}
	switch err := s.auth.Verify(b.Password); {
	case errors.Is(err, auth.ErrNoPassword):
		writeError(w, http.StatusConflict, "관리자 비밀번호를 먼저 설정하세요")
		return
	case err != nil:
		s.limiter.Fail(ip)
		writeError(w, http.StatusUnauthorized, "비밀번호가 틀렸습니다")
		return
	}
	s.limiter.Succeed(ip)
	if err := s.startSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil && s.auth != nil {
		s.auth.Revoke(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}

// authPassword changes the admin password (current one required, also for
// trusted clients so a walk-up visitor cannot lock the owner out silently).
func (s *Server) authPassword(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		writeError(w, http.StatusNotImplemented, "login is not enabled")
		return
	}
	var b struct{ Current, New string }
	if !decode(w, r, &b) {
		return
	}
	ip := clientIP(r).String()
	if d := s.limiter.Wait(ip); d > 0 {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("%d초 뒤에 다시 시도하세요", int(d.Seconds())+1))
		return
	}
	if err := s.auth.Verify(b.Current); err != nil {
		s.limiter.Fail(ip)
		writeError(w, http.StatusUnauthorized, "현재 비밀번호가 틀렸습니다")
		return
	}
	if err := s.auth.SetPassword(b.New); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Every session ended with the key rotation; keep this one logged in.
	if err := s.startSession(w, r); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
