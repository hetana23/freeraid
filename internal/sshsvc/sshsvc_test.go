package sshsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// A well-formed ed25519 public key line (the key itself is made up).
const testKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIHxE+Wq9m0H8sQf3QZ0b6lC8b5O0ZbMxkqHkQmB7e0vP alice@laptop"

func TestParseKeys(t *testing.T) {
	keys, err := ParseKeys("# my laptop\n" + testKey + "\n\n")
	if err != nil || len(keys) != 1 || keys[0].Type != "ssh-ed25519" || keys[0].Comment != "alice@laptop" ||
		!strings.HasPrefix(keys[0].Fingerprint, "SHA256:") {
		t.Fatalf("keys = %+v, err = %v", keys, err)
	}
	for _, bad := range []string{"hello world", "ssh-ed25519 not-base64!!", `command="rm -rf /" ` + testKey, "-----BEGIN OPENSSH PRIVATE KEY-----"} {
		if _, err := ParseKeys(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

type fakeSys struct {
	calls []string
	stdin []string
	users map[string]bool
}

func newTestManager(t *testing.T) (*Manager, *fakeSys) {
	t.Helper()
	d := t.TempDir()
	cfgPath := filepath.Join(d, "freeraid.yaml")
	if err := config.Save(cfgPath, config.Default()); err != nil {
		t.Fatal(err)
	}
	m := New(config.Default(), cfgPath, true)
	m.SshdDropIn = filepath.Join(d, "etc/ssh/sshd_config.d/20-freeraid-password.conf")
	m.EtcShadow = filepath.Join(d, "etc/shadow")
	f := &fakeSys{users: map[string]bool{}}
	run := func(_ context.Context, in []byte, name string, args ...string) (sysexec.Result, error) {
		f.calls = append(f.calls, name+" "+strings.Join(args, " "))
		f.stdin = append(f.stdin, string(in))
		if name == "useradd" {
			f.users[args[len(args)-1]] = true
		}
		if name == "chpasswd" && len(args) == 0 { // the system hashes the password
			u, _, _ := strings.Cut(string(in), ":")
			os.MkdirAll(filepath.Dir(m.EtcShadow), 0o755)
			os.WriteFile(m.EtcShadow, []byte("root:*:1::::::\n"+u+":$y$j9T$salt$hashhash:1:0:99999:7:::\n"), 0o600)
		}
		return sysexec.Result{}, nil
	}
	m.RunInput = run
	m.Run = func(ctx context.Context, name string, args ...string) (sysexec.Result, error) {
		return run(ctx, nil, name, args...)
	}
	m.HasUser = func(n string) bool { return f.users[n] }
	return m, f
}

func TestSetAndApply(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	var r *RefusedError
	if err := m.Set(ctx, true, false, ""); !errors.As(err, &r) {
		t.Errorf("enabling without a key: %v", err)
	}
	if err := m.Set(ctx, true, true, ""); !errors.As(err, &r) {
		t.Errorf("password login before the admin exists: %v", err)
	}
	if err := m.Set(ctx, true, false, testKey); err != nil {
		t.Fatal(err)
	}
	if f.calls[len(f.calls)-1] != "systemctl restart ssh.service" {
		t.Errorf("calls: %v", f.calls)
	}
	if fi, err := os.Stat(m.KeysPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("keys file: %v %v", err, fi)
	}
	saved, _ := config.Load(m.ConfigPath, false)
	if !saved.SSH.Enabled || saved.SSH.PasswordLogin {
		t.Errorf("saved: %+v", saved.SSH)
	}
	if st := m.Status(ctx); !st.Enabled || len(st.Keys) != 1 {
		t.Errorf("status = %+v", st)
	}
	if err := m.Set(ctx, false, false, testKey); err != nil || f.calls[len(f.calls)-1] != "systemctl stop ssh.service" {
		t.Errorf("disable: %v %v", err, f.calls)
	}
}

func TestAdminPasswordLogin(t *testing.T) {
	m, f := newTestManager(t)
	ctx := context.Background()
	if err := m.SetAdminPassword(ctx, "homeadmin", "web ui password"); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(f.calls, "\n")
	if !strings.Contains(all, "useradd --create-home --shell /bin/bash --groups sudo homeadmin") {
		t.Errorf("calls:\n%s", all)
	}
	if strings.Contains(all, "web ui password") || !slicesContain(f.stdin, "homeadmin:web ui password\n") {
		t.Error("the password goes on stdin only")
	}
	if got := readFile(m.ShadowPath); got != "homeadmin:$y$j9T$salt$hashhash\n" {
		t.Errorf("saved hash: %q", got)
	}
	if _, err := os.Stat(m.SshdDropIn); !os.IsNotExist(err) {
		t.Error("password login is off by default")
	}
	// Key-less SSH with the admin password.
	if err := m.Set(ctx, true, true, ""); err != nil {
		t.Fatal(err)
	}
	conf := readFile(m.SshdDropIn)
	if !strings.Contains(conf, "Match User homeadmin Address 127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16") ||
		!strings.Contains(conf, "PasswordAuthentication yes") {
		t.Errorf("drop-in:\n%s", conf)
	}
	// After a reboot the account comes back from the saved hash.
	f.users = map[string]bool{}
	f.calls, f.stdin = nil, nil
	if err := m.Apply(ctx); err != nil {
		t.Fatal(err)
	}
	if !slicesContain(f.stdin, "homeadmin:$y$j9T$salt$hashhash\n") || !strings.Contains(strings.Join(f.calls, "\n"), "chpasswd --encrypted") {
		t.Errorf("restore: %v %v", f.calls, f.stdin)
	}
	if st := m.Status(ctx); !st.PasswordLogin || st.AdminUser != "homeadmin" {
		t.Errorf("status = %+v", st)
	}
	// Turning it off removes the permission; root never gets password login.
	if err := m.Set(ctx, true, false, testKey); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.SshdDropIn); !os.IsNotExist(err) {
		t.Error("drop-in must be removed")
	}
}

func slicesContain(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
