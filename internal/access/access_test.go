package access

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/firewall"
)

type web struct {
	mu    sync.Mutex
	open  []string
	taken string
}

func (w *web) Open(s bool, a string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if a == w.taken {
		return errors.New("address already in use")
	}
	w.open = append(w.open, key(s, a))
	return nil
}

func (w *web) Close(s bool, a string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.open = slices.DeleteFunc(w.open, func(x string) bool { return x == key(s, a) })
}

func (w *web) list() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	o := slices.Clone(w.open)
	slices.Sort(o)
	return strings.Join(o, ",")
}

type env struct {
	m       *Manager
	w       *web
	ports   firewall.Ports
	loads   int
	present bool
	svcs    []Service
	path    string
}

var lan = net.ParseIP("192.168.0.12")

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{w: &web{open: []string{"http :80", "https :443"}}, present: true, path: filepath.Join(t.TempDir(), "freeraid.yaml")}
	cfg := config.Default()
	cfg.Server.Listen, cfg.Server.TLSListen = ":80", ":443"
	if err := config.Save(e.path, cfg); err != nil {
		t.Fatal(err)
	}
	m, err := New(cfg.Server, e.path, true, e.w)
	if err != nil {
		t.Fatal(err)
	}
	e.svcs = []Service{{Name: "SMB", TCP: []int{445}, UDP: []int{5353}, Open: true}, {Name: "SSH", TCP: []int{22}}, {Name: "Jellyfin", TCP: []int{8096}, Open: true, Forwarded: true}}
	m.Services = func() []Service { return e.svcs }
	m.LoadRules = func(_ bool, _ []string, p firewall.Ports) error { e.ports = p; e.loads++; return nil }
	m.RulesPresent = func() bool { return e.present }
	e.m = m
	return e
}

func (e *env) saved(t *testing.T) config.ServerConfig {
	t.Helper()
	c, err := config.Load(e.path, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.Server
}

func TestRulesFollowServices(t *testing.T) {
	e := newEnv(t)
	e.m.Reconcile()
	// container ports are open to Docker's bridges only, not to the LAN
	if fmt.Sprint(e.ports) != "{[80 443 445] [5353] [8096] []}" {
		t.Errorf("closed SSH must not be listed, container ports only as forwarded: %v", e.ports)
	}
	e.m.Reconcile()
	if e.loads != 1 {
		t.Error("unchanged: no reload")
	}
	e.svcs[1].Open = true
	e.m.Reconcile()
	if !slices.Contains(e.ports.TCP, 22) {
		t.Error("SSH on: port 22 opens")
	}
	// Switched off at the console: a service change does not bring it back.
	e.present, e.svcs[1].Open = false, false
	e.m.Reconcile()
	if e.loads != 2 {
		t.Error("the console's choice must hold")
	}
}

func TestHTTPSPortNeedsConfirmationThroughIt(t *testing.T) {
	e := newEnv(t)
	s := e.m.saved
	s.HTTPSPort = 8443
	p, err := e.m.Apply(lan, s)
	if err != nil || p == nil {
		t.Fatal(p, err)
	}
	if e.w.list() != "http :80,https :443,https :8443" || !slices.Contains(e.ports.TCP, 8443) || !slices.Contains(e.ports.TCP, 443) {
		t.Errorf("both ports while waiting: %s %v", e.w.list(), e.ports)
	}
	if e.saved(t).TLSListen != ":443" || e.m.HTTPSAddr() != ":443" {
		t.Error("nothing changes before the confirmation")
	}
	var r *RefusedError
	if err := e.m.Confirm(p.Token, 443); !errors.As(err, &r) {
		t.Errorf("confirming through the old port proves nothing: %v", err)
	}
	if err := e.m.Confirm("x", 8443); !errors.Is(err, ErrBadToken) {
		t.Error("wrong token")
	}
	if err := e.m.Confirm(p.Token, 8443); err != nil {
		t.Fatal(err)
	}
	if e.saved(t).TLSListen != ":8443" || e.w.list() != "http :80,https :8443" || e.m.HTTPSAddr() != ":8443" {
		t.Errorf("after: %s %s", e.saved(t).TLSListen, e.w.list())
	}
}

func TestHTTPSPortReverts(t *testing.T) {
	e := newEnv(t)
	e.m.Window = 20 * time.Millisecond
	said := make(chan string, 1)
	e.m.Notify = func(_, m string) { said <- m }
	s := e.m.saved
	s.HTTPSPort = 8443
	if _, err := e.m.Apply(lan, s); err != nil {
		t.Fatal(err)
	}
	select {
	case <-said:
	case <-time.After(2 * time.Second):
		t.Fatal("no revert")
	}
	if e.w.list() != "http :80,https :443" || e.saved(t).TLSListen != ":443" {
		t.Errorf("revert: %s", e.w.list())
	}
}

func TestDirectChangesAndRefusals(t *testing.T) {
	e := newEnv(t)
	s := e.m.saved
	s.HTTPPort = 8080
	s.Allow = []string{"192.168.0.0/24"}
	if p, err := e.m.Apply(lan, s); err != nil || p != nil {
		t.Fatal(p, err)
	}
	if c := e.saved(t); c.Listen != ":8080" || c.FirewallAllow[0] != "192.168.0.0/24" || e.w.list() != "http :8080,https :443" {
		t.Errorf("%+v %s", c, e.w.list())
	}
	e.w.taken = ":9999"
	for name, f := range map[string]func(*Settings){
		"client outside": func(s *Settings) { s.Allow = []string{"10.0.0.0/8"} },
		"bad network":    func(s *Settings) { s.Allow = []string{"lan"} },
		"same port":      func(s *Settings) { s.HTTPPort = s.HTTPSPort },
		"SMB's port":     func(s *Settings) { s.HTTPSPort = 445 },
		"an app's port":  func(s *Settings) { s.HTTPSPort = 8096 },
		"taken":          func(s *Settings) { s.HTTPSPort = 9999 },
		"range":          func(s *Settings) { s.HTTPSPort = 70000 },
		"swap":           func(s *Settings) { s.HTTPPort, s.HTTPSPort = s.HTTPSPort, s.HTTPPort },
	} {
		x := e.m.saved
		f(&x)
		var r *RefusedError
		if _, err := e.m.Apply(lan, x); !errors.As(err, &r) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if e.w.list() != "http :8080,https :443" {
		t.Errorf("a refused change leaves no port open: %s", e.w.list())
	}
	// Off needs no client check; it is stored, and the default range is not.
	off := e.m.saved
	off.Firewall, off.Allow = false, nil
	if _, err := e.m.Apply(net.ParseIP("8.8.8.8"), off); err != nil || e.saved(t).Firewall != "off" || e.saved(t).FirewallAllow != nil {
		t.Errorf("off: %v %+v", err, e.saved(t))
	}
}

func TestListeners(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	l := &Listeners{Plain: h, Secure: h, GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("none") }}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	if err := l.Open(false, addr); err == nil {
		t.Fatal("a taken port must be reported")
	}
	ln.Close()
	if err := l.Open(false, addr); err != nil {
		t.Fatal(err)
	}
	if r, err := http.Get("http://" + addr); err != nil || r.StatusCode != 204 {
		t.Fatal(err)
	}
	l.Close(false, addr)
	for i := 0; ; i++ {
		c, err := net.Dial("tcp", addr)
		if err != nil {
			break
		}
		c.Close()
		if i > 200 {
			t.Fatal("still open")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
