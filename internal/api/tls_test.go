package api

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRedirectToHTTPS(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	cases := []struct {
		addr, host, from, path string
		tls                    bool
		code                   int
		loc                    string
	}{
		{":443", "nas.local", "192.168.1.5:1", "/storage?x=1", false, 307, "https://nas.local/storage?x=1"},
		{":443", "192.168.1.9:80", "192.168.1.5:1", "/", false, 307, "https://192.168.1.9/"},
		{":8443", "nas", "192.168.1.5:1", "/", false, 307, "https://nas:8443/"},
		{":443", "[fe80::1]:80", "[fe80::2]:1", "/", false, 307, "https://[fe80::1]/"},
		{":443", "nas", "127.0.0.1:1", "/api/v1/disks", false, 204, ""}, // CLI on the NAS
		{":443", "nas", "192.168.1.5:1", "/api/v1/health", false, 204, ""},
		{":443", "nas", "192.168.1.5:1", "/", true, 204, ""},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", c.path, nil)
		r.Host, r.RemoteAddr = c.host, c.from
		if c.tls {
			r.TLS = &tls.ConnectionState{}
		}
		rec := httptest.NewRecorder()
		RedirectToHTTPS(ok, func() string { return c.addr }).ServeHTTP(rec, r)
		if rec.Code != c.code || rec.Header().Get("Location") != c.loc {
			t.Errorf("%+v: got %d %q", c, rec.Code, rec.Header().Get("Location"))
		}
	}
}
