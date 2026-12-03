package domain

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// dns is DuckDNS and Cloudflare in one; with PEBBLE_DNS set it also puts the
// records into the test DNS server of scripts/test-acme.sh.
type dns struct {
	mu    sync.Mutex
	calls []string
}

func (d *dns) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	d.mu.Lock()
	d.calls = append(d.calls, r.Method+" "+r.URL.String()+" "+string(b))
	d.mu.Unlock()
	if r.URL.Path == "/update" {
		q := r.URL.Query()
		if q.Get("token") != "good" {
			fmt.Fprint(w, "KO")
			return
		}
		if c := os.Getenv("PEBBLE_DNS"); c != "" && q.Get("txt") != "" && q.Get("clear") == "" {
			body := fmt.Sprintf(`{"host":"_acme-challenge.%s.duckdns.org.","value":%q}`, q.Get("domains"), q.Get("txt"))
			if resp, err := http.Post(c+"/set-txt", "application/json", strings.NewReader(body)); err == nil {
				resp.Body.Close()
			}
		}
		fmt.Fprint(w, "OK")
		return
	}
	res := `{}`
	switch {
	case r.Header.Get("Authorization") != "Bearer good":
		fmt.Fprint(w, `{"success":false,"errors":[{"message":"Invalid token"}]}`)
		return
	case r.URL.Path == "/zones":
		res = `[]`
		if r.URL.Query().Get("name") == "example.com" {
			res = `[{"id":"Z"}]`
		}
	case r.Method == http.MethodGet:
		res = `[{"id":"R","type":"A","content":"1.2.3.4"}]`
	case r.Method == http.MethodPost:
		res = `{"id":"T"}`
	}
	fmt.Fprintf(w, `{"success":true,"result":%s}`, res)
}

func (d *dns) all() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.calls, "\n")
}

func newEnv(t *testing.T) (*Manager, *dns) {
	t.Helper()
	d := &dns{}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	m := New(t.TempDir(), true)
	m.DuckDNS, m.Cloudflare, m.Directory = srv.URL, srv.URL, srv.URL+"/none"
	m.Settle = 10 * time.Millisecond
	m.Address = func() net.IP { return net.ParseIP("192.168.0.50") }
	m.Install = func(c, k []byte) error {
		if _, err := tls.X509KeyPair(c, k); err != nil {
			return err
		}
		return os.WriteFile(m.file("custom-cert.pem"), c, 0o600)
	}
	return m, d
}

func wait(t *testing.T, m *Manager) Status {
	t.Helper()
	for range 600 {
		if s := m.Status(); !s.Busy {
			return s
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("still busy")
	return Status{}
}

func TestChecks(t *testing.T) {
	m, _ := newEnv(t)
	for _, s := range []Settings{{"x", "a.b.com", "t"}, {"duckdns", "nas.example.com", "t"}, {"duckdns", "nas", ""}, {"cloudflare", "nas", "t"}, {"cloudflare", "a b.com", "t"}} {
		if m.Set(s) == nil {
			t.Errorf("%+v must be refused", s)
		}
	}
	if err := m.Set(Settings{"duckdns", "nas", "wrong-token"}); err != nil {
		t.Fatal(err)
	}
	s := wait(t, m)
	if s.Error == "" || strings.Contains(s.Error, "wrong-token") || m.Active() {
		t.Errorf("a failure keeps nothing and must not show the token: %+v", s)
	}
}

func TestCloudflare(t *testing.T) {
	m, d := newEnv(t)
	p := m.provider(Settings{Provider: "cloudflare", Token: "good"})
	if err := p.address(t.Context(), "nas.home.example.com", net.ParseIP("192.168.0.50")); err != nil {
		t.Fatal(err)
	}
	clean, err := p.text(t.Context(), "nas.home.example.com", "proof")
	if err != nil {
		t.Fatal(err)
	}
	clean()
	for _, w := range []string{"PUT /zones/Z/dns_records/R", `"content":"192.168.0.50"`, `"name":"_acme-challenge.nas.home.example.com"`, "DELETE /zones/Z/dns_records/T"} {
		if !strings.Contains(d.all(), w) {
			t.Errorf("no %q in\n%s", w, d.all())
		}
	}
	err = m.provider(Settings{Provider: "cloudflare", Token: "bad"}).address(t.Context(), "a.example.com", nil)
	if err == nil || !strings.Contains(err.Error(), "Invalid token") {
		t.Error(err)
	}
}

// TestPebble gets a certificate from Pebble, Let's Encrypt's test server,
// running on this machine. Its certificate is the only one trusted here.
func TestPebble(t *testing.T) {
	dir := os.Getenv("PEBBLE")
	if dir == "" {
		t.Skip("run scripts/test-acme.sh")
	}
	ca, err := os.ReadFile(os.Getenv("PEBBLE_CA"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca)
	m, d := newEnv(t)
	m.Directory = dir
	m.ACME = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}
	if err := m.Set(Settings{"duckdns", "mynas", "good"}); err != nil {
		t.Fatal(err)
	}
	if s := wait(t, m); s.Error != "" || s.Domain != "mynas.duckdns.org" || s.NotAfter.IsZero() {
		t.Fatalf("%+v", s)
	}
	b, _ := os.ReadFile(m.file("custom-cert.pem"))
	p, rest := pem.Decode(b)
	c, err := x509.ParseCertificate(p.Bytes)
	if err != nil || c.VerifyHostname("mynas.duckdns.org") != nil || len(rest) == 0 {
		t.Errorf("certificate with its chain: %v", err)
	}
	if !strings.Contains(d.all(), "ip=192.168.0.50") || !strings.Contains(d.all(), "clear=true") {
		t.Error(d.all())
	}
	if !New(m.Dir, true).Active() {
		t.Error("settings must survive a restart")
	}
	if err := m.Forget(); err != nil || m.Active() || New(m.Dir, true).Active() {
		t.Error("forget", err)
	}
}
