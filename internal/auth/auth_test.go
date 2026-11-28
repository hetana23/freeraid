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

func TestAccountLifecycle(t *testing.T) {
	s := newStore(t)
	if s.HasPassword() || s.Username() != "" {
		t.Fatal("fresh store has no account")
	}
	if err := s.Verify("admin", "anything"); err != ErrNoPassword {
		t.Errorf("verify without account: %v", err)
	}
	if _, err := s.Setup("admin", "short"); err == nil {
		t.Error("short password accepted")
	}
	if _, err := s.Setup("root", "correct horse battery"); err == nil {
		t.Error("reserved name accepted")
	}
	key, err := s.Setup("homeadmin", "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 23 || strings.Count(key, "-") != 3 {
		t.Errorf("recovery key %q", key)
	}
	if _, err := s.Setup("other", "another password"); err == nil {
		t.Error("second setup accepted")
	}
	if s.Username() != "homeadmin" || !s.HasRecoveryKey() {
		t.Errorf("user=%q recovery=%v", s.Username(), s.HasRecoveryKey())
	}
	if s.Verify("homeadmin", "correct horse battery") != nil {
		t.Error("right name + password refused")
	}
	if s.Verify("admin", "correct horse battery") != ErrBadPassword || s.Verify("homeadmin", "wrong password!") != ErrBadPassword {
		t.Error("wrong name or password accepted")
	}
	b, _ := os.ReadFile(s.HashPath)
	if strings.Contains(string(b), "correct horse") || strings.Contains(string(b), key) ||
		!strings.Contains(string(b), "user=homeadmin\npassword=$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("account file: %q", b)
	}
	if fi, _ := os.Stat(s.HashPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("account file mode %v", fi.Mode().Perm())
	}
}

func TestRecovery(t *testing.T) {
	s := newStore(t)
	key, _ := s.Setup("admin", "forgotten password")
	tok, _, _ := s.NewSession()
	if _, err := s.Recover("admin", "AAAAA-AAAAA-AAAAA-AAAAA", "brand new password"); err != ErrBadRecovery {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := s.Recover("someone", key, "brand new password"); err != ErrBadRecovery {
		t.Errorf("wrong name: %v", err)
	}
	// Typed sloppily: lowercase, spaces instead of dashes.
	sloppy := strings.ToLower(strings.ReplaceAll(key, "-", " "))
	next, err := s.Recover("admin", sloppy, "brand new password")
	if err != nil {
		t.Fatal(err)
	}
	if next == key || s.Verify("admin", "brand new password") != nil {
		t.Error("recovery must set the password and issue a new key")
	}
	if _, err := s.Recover("admin", key, "third password!!"); err != ErrBadRecovery {
		t.Error("a used recovery key must not work again")
	}
	if s.Valid(tok) {
		t.Error("recovery must end every session")
	}
	renewed, err := s.NewRecoveryKey()
	if err != nil || renewed == next {
		t.Fatal("renewal")
	}
	if _, err := s.Recover("admin", next, "fourth password!"); err != ErrBadRecovery {
		t.Error("a replaced key must not work")
	}
}

func TestLegacyFileIsAdmin(t *testing.T) {
	s := newStore(t)
	h, _ := hashSecret("old style password")
	os.WriteFile(s.HashPath, []byte(h+"\n"), 0o600)
	if s.Username() != "admin" || s.Verify("admin", "old style password") != nil || s.HasRecoveryKey() {
		t.Error("a hash-only file means user admin without a recovery key")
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
	if _, err := s.Setup("admin", "first long password"); err != nil {
		t.Fatal(err)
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
