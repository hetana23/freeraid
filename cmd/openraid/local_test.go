package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openraid/openraid/internal/config"
)

// newMenu has its own settings folder and a openraidd that answers h.
func newMenu(t *testing.T, h http.HandlerFunc) (*menu, *bytes.Buffer, *int) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := config.Default()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	c.Server.Listen, c.Server.TLSListen = ":"+port, ":8443"
	cfg := filepath.Join(t.TempDir(), "config", "openraid.yaml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfg, c); err != nil {
		t.Fatal(err)
	}
	out, shells := &bytes.Buffer{}, new(int)
	return &menu{cfgPath: cfg, out: out, want: make(chan struct{}, 1), lines: make(chan string),
		shell: func() error { *shells++; return nil }, echo: func(bool) {}}, out, shells
}

func TestConsoleMenu(t *testing.T) {
	var calls []string
	busy := false
	m, out, shells := newMenu(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if busy {
			w.WriteHeader(http.StatusConflict)
		}
	})
	// An unknown key redraws; "6" asks before acting; the shell is open
	// until there is an admin account.
	if err := m.loop(strings.NewReader("x\n6\nn\n2\n3\n4\ny\n")); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Cannot open the web UI?", "1  Set a fixed IP", "Are you sure?", "Cancelled.", "No admin account yet", "Restarting..."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if *shells != 1 || strings.Join(calls, ",") != "POST /api/v1/system/reboot" {
		t.Error(*shells, calls)
	}
	busy = true
	if err := m.power("reboot", "reboot"); err != errBusy {
		t.Error(err)
	}
	if err := consoleAction(m.cfgPath, "nope"); err == nil {
		t.Error("unknown action")
	}
}

func TestConsoleShellNeedsPassword(t *testing.T) {
	m, out, shells := newMenu(t, func(http.ResponseWriter, *http.Request) {})
	s, _ := m.store()
	if _, err := s.Setup("admin", "Correct-Horse-9"); err != nil {
		t.Fatal(err)
	}
	if err := m.loop(strings.NewReader("3\nwrong\n3\nCorrect-Horse-9\n2\nshort\n2\nNew-Horse-99\nother\n")); err != nil {
		t.Fatal(err)
	}
	if *shells != 1 || !strings.Contains(out.String(), "Wrong password.") || !strings.Contains(out.String(), "too short") || !strings.Contains(out.String(), "differ") {
		t.Error(*shells, out.String())
	}
	if s.VerifyPassword("Correct-Horse-9") != nil {
		t.Error("the password must not change")
	}
}

func TestScreenFits(t *testing.T) {
	m, out, _ := newMenu(t, func(http.ResponseWriter, *http.Request) {})
	screen(out, m.cfgPath, "message")
	if n := strings.Count(out.String(), "\n"); n > 24+4 { // this machine may have more ports
		t.Error(n, "lines")
	}
}

func TestEraseSettings(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "config")
	write := func(p string) {
		_ = os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "openraid.yaml"))
	write(filepath.Join(dir+".old", "older"))
	eraseSettings(dir) // not asked for: nothing happens
	if _, err := os.Stat(filepath.Join(dir, "openraid.yaml")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(dir, eraseMark))
	eraseSettings(dir)
	if _, err := os.Stat(dir); err == nil {
		t.Error("settings still there")
	}
	old, _ := os.ReadDir(dir + ".old")
	if len(old) != 1 || old[0].Name() != "openraid.yaml" {
		t.Error(old)
	}
}

// A password set at the monitor ends the sessions of the running openraidd.
func TestPasswordEndsSessions(t *testing.T) {
	m, _, _ := newMenu(t, func(http.ResponseWriter, *http.Request) {})
	daemon, _ := m.store()
	if _, err := daemon.Setup("admin", "Correct-Horse-9"); err != nil {
		t.Fatal(err)
	}
	tok, _, _ := daemon.NewSession()
	here, _ := m.store()
	if !daemon.Valid(tok) {
		t.Fatal("session")
	}
	if err := here.SetPassword("New-Horse-99"); err != nil {
		t.Fatal(err)
	}
	if daemon.Valid(tok) || daemon.VerifyPassword("New-Horse-99") != nil {
		t.Error("the old session still works")
	}
}

// status and disks reach openraidd on the port of the boot USB's settings,
// also on a stick from before the rename (freeraid.yaml).
func TestLocalServer(t *testing.T) {
	dir := t.TempDir()
	if got := localServer(filepath.Join(dir, "openraid.yaml")); got != "http://127.0.0.1:8080" {
		t.Errorf("no settings: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "freeraid.yaml"), []byte("server:\n    listen: :80\n    tls_listen: :443\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := localServer(filepath.Join(dir, "openraid.yaml")); got != "http://127.0.0.1:80" {
		t.Errorf("legacy settings: %s", got)
	}
}
