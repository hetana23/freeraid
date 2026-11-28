package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/auth"
	"github.com/freeraid/freeraid/internal/inventory"
	"github.com/freeraid/freeraid/internal/jobs"
	"github.com/freeraid/freeraid/internal/storage/mock"
)

func authServer(t *testing.T) *Server {
	t.Helper()
	d := t.TempDir()
	st, err := auth.New(filepath.Join(d, "admin.hash"), filepath.Join(d, "session.key"))
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{Storage: mock.New(), Inventory: inventory.NewMock(), Jobs: jobs.NewManager("", nil), Auth: st})
}

// call makes a request from a LAN client (not this machine).
func call(h http.Handler, method, path, body string, cookie *http.Cookie, from string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = from
	r.Host = "nas.local"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

const lan = "192.168.1.20:5000"

func session(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie must be HttpOnly and SameSite=Strict: %+v", c)
			}
			return c
		}
	}
	t.Fatalf("no session cookie (status %d: %s)", rec.Code, rec.Body)
	return nil
}

func TestLoginFlow(t *testing.T) {
	h := authServer(t)
	if rec := call(h, "GET", "/api/v1/disks", "", nil, lan); rec.Code != http.StatusUnauthorized {
		t.Fatalf("API without login: %d", rec.Code)
	}
	if rec := call(h, "GET", "/api/v1/auth/status", "", nil, lan); !strings.Contains(rec.Body.String(), `"setupRequired":true`) {
		t.Errorf("status: %s", rec.Body)
	}
	if rec := call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"short"}`, nil, lan); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("short password: %d", rec.Code)
	}
	c := session(t, call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan))
	if rec := call(h, "POST", "/api/v1/auth/setup", `{"username":"intruder","password":"take over now!"}`, nil, lan); rec.Code != http.StatusConflict {
		t.Errorf("second setup must be refused: %d", rec.Code)
	}
	if rec := call(h, "GET", "/api/v1/disks", "", c, lan); rec.Code != http.StatusOK {
		t.Errorf("with session: %d", rec.Code)
	}
	if rec := call(h, "GET", "/api/v1/system", "", c, lan); !strings.Contains(rec.Body.String(), `"writable":true`) {
		t.Errorf("logged-in client may write: %s", rec.Body)
	}
	if rec := call(h, "POST", "/api/v1/auth/logout", "", c, lan); rec.Code != http.StatusNoContent {
		t.Errorf("logout: %d", rec.Code)
	}
	if rec := call(h, "GET", "/api/v1/disks", "", c, lan); rec.Code != http.StatusUnauthorized {
		t.Errorf("after logout: %d", rec.Code)
	}
	if rec := call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"nope nope nope"}`, nil, lan); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong password: %d", rec.Code)
	}
	c = session(t, call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan))
	if rec := call(h, "GET", "/api/v1/array", "", c, lan); rec.Code != http.StatusOK {
		t.Errorf("after login: %d", rec.Code)
	}
}

func TestSetupOnlyFromLAN(t *testing.T) {
	h := authServer(t)
	if rec := call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, "203.0.113.9:4000"); rec.Code != http.StatusForbidden {
		t.Errorf("setup from the internet: %d", rec.Code)
	}
}

func TestLoginThrottled(t *testing.T) {
	h := authServer(t)
	session(t, call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan))
	for i := 0; i < 5; i++ {
		call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"guess guess guess"}`, nil, "192.168.1.66:1")
	}
	rec := call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"correct horse battery"}`, nil, "192.168.1.66:1")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("after 5 failures even the right password must wait: %d", rec.Code)
	}
	if rec := call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan); rec.Code != http.StatusNoContent {
		t.Errorf("other clients are not affected: %d", rec.Code)
	}
}

func TestCrossSiteWriteRefused(t *testing.T) {
	h := authServer(t)
	c := session(t, call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan))
	r := httptest.NewRequest("POST", "/api/v1/storage/refresh", nil)
	r.RemoteAddr, r.Host = lan, "nas.local"
	r.Header.Set("Origin", "http://evil.example")
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusForbidden {
		t.Errorf("cross-site write: %d", rec.Code)
	}
}

func TestThisMachineNeedsNoLogin(t *testing.T) {
	h := authServer(t)
	if rec := call(h, "GET", "/api/v1/disks", "", nil, "127.0.0.1:9999"); rec.Code != http.StatusOK {
		t.Errorf("loopback (CLI) must work without login: %d", rec.Code)
	}
}

func TestPasswordChangeEndsOtherSessions(t *testing.T) {
	h := authServer(t)
	a := session(t, call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan))
	b := session(t, call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"correct horse battery"}`, nil, "192.168.1.30:1"))
	if rec := call(h, "POST", "/api/v1/auth/password", `{"current":"wrong one!!","new":"new password 123"}`, a, lan); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong current password: %d", rec.Code)
	}
	a2 := session(t, call(h, "POST", "/api/v1/auth/password", `{"current":"correct horse battery","new":"new password 123"}`, a, lan))
	if rec := call(h, "GET", "/api/v1/disks", "", b, "192.168.1.30:1"); rec.Code != http.StatusUnauthorized {
		t.Errorf("other session must end: %d", rec.Code)
	}
	if rec := call(h, "GET", "/api/v1/disks", "", a2, lan); rec.Code != http.StatusOK {
		t.Errorf("the changing session continues: %d", rec.Code)
	}
}

func TestRecoveryKeyFlow(t *testing.T) {
	h := authServer(t)
	rec := call(h, "POST", "/api/v1/auth/setup", `{"username":"nasadmin","password":"correct horse battery"}`, nil, lan)
	var out struct{ RecoveryKey string }
	if err := json.NewDecoder(rec.Body).Decode(&out); err != nil || len(out.RecoveryKey) != 23 {
		t.Fatalf("setup must return the recovery key once: %v %+v", err, out)
	}
	if rec := call(h, "POST", "/api/v1/auth/login", `{"username":"admin","password":"correct horse battery"}`, nil, lan); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong user name must fail: %d", rec.Code)
	}
	if rec := call(h, "POST", "/api/v1/auth/recover", `{"username":"nasadmin","recoveryKey":"AAAAA-AAAAA-AAAAA-AAAAA","newPassword":"brand new password"}`, nil, lan); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong key: %d", rec.Code)
	}
	rec = call(h, "POST", "/api/v1/auth/recover", `{"username":"nasadmin","recoveryKey":"`+out.RecoveryKey+`","newPassword":"brand new password"}`, nil, lan)
	c := session(t, rec)
	var next struct{ RecoveryKey string }
	json.NewDecoder(rec.Body).Decode(&next)
	if next.RecoveryKey == "" || next.RecoveryKey == out.RecoveryKey {
		t.Error("a new recovery key must be issued")
	}
	if rec := call(h, "GET", "/api/v1/disks", "", c, lan); rec.Code != http.StatusOK {
		t.Errorf("recovered session: %d", rec.Code)
	}
	session(t, call(h, "POST", "/api/v1/auth/login", `{"username":"nasadmin","password":"brand new password"}`, nil, lan))
	if rec := call(h, "POST", "/api/v1/auth/recovery-key", `{"password":"brand new password"}`, c, lan); rec.Code != http.StatusOK {
		t.Errorf("renew recovery key: %d %s", rec.Code, rec.Body)
	}
	if rec := call(h, "GET", "/api/v1/auth/status", "", c, lan); !strings.Contains(rec.Body.String(), `"username":"nasadmin"`) {
		t.Errorf("status: %s", rec.Body)
	}
}
