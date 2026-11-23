package auth

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d := t.TempDir()
	s, err := New(filepath.Join(d, "admin.hash"), filepath.Join(d, "session.key"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPasswordLifecycle(t *testing.T) {
	s := newStore(t)
	if s.HasPassword() {
		t.Fatal("fresh store has no password")
	}
	if err := s.Verify("anything"); err != ErrNoPassword {
		t.Errorf("verify without password: %v", err)
	}
	if err := s.SetPassword("short"); err == nil {
		t.Error("short password accepted")
	}
	if err := s.SetPassword("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if !s.HasPassword() || s.Verify("correct horse battery") != nil || s.Verify("wrong password!") != ErrBadPassword {
		t.Error("verify")
	}
	b, _ := os.ReadFile(s.HashPath)
	if strings.Contains(string(b), "correct horse") || !strings.HasPrefix(string(b), "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("hash file: %q", b)
	}
	if fi, _ := os.Stat(s.HashPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("hash file mode %v", fi.Mode().Perm())
	}
}

func TestSessions(t *testing.T) {
	s := newStore(t)
	now := time.Now()
	s.Now = func() time.Time { return now }
	tok, exp, err := s.NewSession()
	if err != nil || !s.Valid(tok) || exp.Sub(now) != SessionTTL {
		t.Fatalf("new session: %v %v", err, exp)
	}
	// Survives a daemon restart: a new store reading the same key file.
	s2, _ := New(s.HashPath, s.KeyPath)
	s2.Now = s.Now
	if !s2.Valid(tok) {
		t.Error("session must survive a restart")
	}
	// Tampering, expiry, logout, password change.
	if s.Valid(tok+"x") || s.Valid("x."+strings.Split(tok, ".")[1]) || s.Valid("") {
		t.Error("tampered token accepted")
	}
	s.Now = func() time.Time { return now.Add(SessionTTL + time.Second) }
	if s.Valid(tok) {
		t.Error("expired token accepted")
	}
	s.Now = func() time.Time { return now }
	s.Revoke(tok)
	if s.Valid(tok) {
		t.Error("revoked token accepted")
	}
	tok2, _, _ := s.NewSession()
	if err := s.SetPassword("another long password"); err != nil {
		t.Fatal(err)
	}
	if s.Valid(tok2) {
		t.Error("password change must end every session")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Now()
	l := NewLimiter()
	l.Now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		if l.Wait("1.2.3.4") != 0 {
			t.Fatalf("try %d must be free", i+1)
		}
		l.Fail("1.2.3.4")
	}
	if l.Wait("1.2.3.4") != 30*time.Second {
		t.Errorf("after 5 failures wait %v", l.Wait("1.2.3.4"))
	}
	l.Fail("1.2.3.4")
	if l.Wait("1.2.3.4") != time.Minute {
		t.Errorf("doubling: %v", l.Wait("1.2.3.4"))
	}
	if l.Wait("5.6.7.8") != 0 {
		t.Error("other clients are not affected")
	}
	l.Succeed("1.2.3.4")
	if l.Wait("1.2.3.4") != 0 {
		t.Error("success clears")
	}
	for i := 0; i < 40; i++ {
		l.Fail("9.9.9.9")
	}
	if l.Wait("9.9.9.9") != 15*time.Minute {
		t.Errorf("capped at 15 min: %v", l.Wait("9.9.9.9"))
	}
}
