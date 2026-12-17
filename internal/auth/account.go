package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/argon2"
)

// The admin file (/boot/config/admin.hash) holds three lines:
//
//	user=admin
//	password=$argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>
//	recovery=$argon2id$...          (hash of the recovery key)
//
// A file with only an "$argon2id..." line (first login version) means user
// "admin" without a recovery key.

// DefaultUser is suggested on the setup page.
const DefaultUser = "admin"

var (
	ErrBadRecovery = errors.New("wrong recovery key")
	userRE         = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
	// Names that exist on every Debian system or that OpenRAID uses.
	reservedUsers = []string{"root", "nobody", "daemon", "bin", "sys", "sync", "games", "man", "lp", "mail",
		"news", "uucp", "proxy", "www-data", "backup", "list", "irc", "_apt", "messagebus", "sshd", "avahi",
		"users", "sudo", "openraid", "freeraid"}
)

type account struct {
	user, password, recovery string
}

func (s *Store) read() (account, bool) {
	b, err := os.ReadFile(s.HashPath)
	if err != nil {
		return account{}, false
	}
	var a account
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "$argon2id$"):
			a.user, a.password = DefaultUser, line
		case strings.HasPrefix(line, "user="):
			a.user = strings.TrimPrefix(line, "user=")
		case strings.HasPrefix(line, "password="):
			a.password = strings.TrimPrefix(line, "password=")
		case strings.HasPrefix(line, "recovery="):
			a.recovery = strings.TrimPrefix(line, "recovery=")
		}
	}
	if a.user == "" {
		a.user = DefaultUser
	}
	return a, a.password != ""
}

func (s *Store) write(a account) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "user=%s\npassword=%s\n", a.user, a.password)
	if a.recovery != "" {
		fmt.Fprintf(&b, "recovery=%s\n", a.recovery)
	}
	if err := writeSecret(s.HashPath, b.Bytes()); err != nil {
		return fmt.Errorf("save admin account: %w", err)
	}
	return nil
}

// HasPassword reports whether the admin account has been set up.
func (s *Store) HasPassword() bool { _, ok := s.read(); return ok }

// Username is the admin's name ("" before setup).
func (s *Store) Username() string {
	a, ok := s.read()
	if !ok {
		return ""
	}
	return a.user
}

// HasRecoveryKey reports whether a recovery key exists.
func (s *Store) HasRecoveryKey() bool { a, _ := s.read(); return a.recovery != "" }

// CheckUsername enforces the admin name rules. The name becomes a Linux
// account (for SSH), so it must not collide with an existing one.
func CheckUsername(name string) error {
	if !userRE.MatchString(name) {
		return errors.New("아이디는 영문 소문자·숫자·_·- 로 1~32자, 숫자로 시작할 수 없습니다")
	}
	if slices.Contains(reservedUsers, name) || strings.HasPrefix(name, "systemd-") {
		return fmt.Errorf("%s 는 쓸 수 없는 아이디입니다", name)
	}
	if _, err := user.Lookup(name); err == nil {
		return fmt.Errorf("%s 는 이 시스템에서 이미 쓰는 이름입니다 (공유 사용자 이름과도 겹치면 안 됩니다)", name)
	}
	return nil
}

func hashSecret(secret string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(secret), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(sum)), nil
}

// matches checks secret against an argon2id hash line.
func matches(hash, secret string) (bool, error) {
	var v, m, t uint32
	var p uint8
	f := strings.Split(hash, "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash
	if len(f) != 6 || f[1] != "argon2id" {
		return false, errors.New("admin account file is damaged")
	}
	if _, err := fmt.Sscanf(f[2], "v=%d", &v); err != nil {
		return false, errors.New("admin account file is damaged")
	}
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, errors.New("admin account file is damaged")
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(f[4])
	want, err2 := base64.RawStdEncoding.DecodeString(f[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false, errors.New("admin account file is damaged")
	}
	got := argon2.IDKey([]byte(secret), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// recoveryAlphabet has no look-alike characters (no 0/O, 1/I/L).
const recoveryAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// newRecoveryKey returns 20 random characters (~99 bits) as XXXXX-XXXXX-XXXXX-XXXXX.
func newRecoveryKey() (string, error) {
	var b strings.Builder
	n := big.NewInt(int64(len(recoveryAlphabet)))
	for i := 0; i < 20; i++ {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		x, err := rand.Int(rand.Reader, n)
		if err != nil {
			return "", err
		}
		b.WriteByte(recoveryAlphabet[x.Int64()])
	}
	return b.String(), nil
}

// normalizeKey accepts lowercase, spaces and missing dashes.
func normalizeKey(k string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(k) {
		if strings.ContainsRune(recoveryAlphabet, r) {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) != 20 {
		return s
	}
	return s[0:5] + "-" + s[5:10] + "-" + s[10:15] + "-" + s[15:20]
}

// Setup creates the admin account and returns its recovery key (shown once).
func (s *Store) Setup(name, pw string) (string, error) {
	if s.HasPassword() {
		return "", errors.New("관리자 계정이 이미 있습니다")
	}
	if err := CheckUsername(name); err != nil {
		return "", err
	}
	if err := CheckPassword(pw); err != nil {
		return "", err
	}
	ph, err := hashSecret(pw)
	if err != nil {
		return "", err
	}
	key, err := newRecoveryKey()
	if err != nil {
		return "", err
	}
	rh, err := hashSecret(key)
	if err != nil {
		return "", err
	}
	if err := s.write(account{user: name, password: ph, recovery: rh}); err != nil {
		return "", err
	}
	return key, s.rotateKey()
}

// Verify checks a login. A wrong name and a wrong password look the same.
func (s *Store) Verify(name, pw string) error {
	a, ok := s.read()
	if !ok {
		return ErrNoPassword
	}
	good, err := matches(a.password, pw) // always hash, whatever the name
	if err != nil {
		return err
	}
	if !good || subtle.ConstantTimeCompare([]byte(name), []byte(a.user)) != 1 {
		return ErrBadPassword
	}
	return nil
}

// VerifyPassword checks only the password (password change, key renewal).
func (s *Store) VerifyPassword(pw string) error {
	a, ok := s.read()
	if !ok {
		return ErrNoPassword
	}
	good, err := matches(a.password, pw)
	if err != nil {
		return err
	}
	if !good {
		return ErrBadPassword
	}
	return nil
}

// SetPassword stores a new admin password and ends every session.
func (s *Store) SetPassword(pw string) error {
	if err := CheckPassword(pw); err != nil {
		return err
	}
	a, ok := s.read()
	if !ok {
		return ErrNoPassword
	}
	ph, err := hashSecret(pw)
	if err != nil {
		return err
	}
	a.password = ph
	if err := s.write(a); err != nil {
		return err
	}
	return s.rotateKey()
}

// NewRecoveryKey replaces the recovery key and returns the new one.
func (s *Store) NewRecoveryKey() (string, error) {
	a, ok := s.read()
	if !ok {
		return "", ErrNoPassword
	}
	key, err := newRecoveryKey()
	if err != nil {
		return "", err
	}
	if a.recovery, err = hashSecret(key); err != nil {
		return "", err
	}
	return key, s.write(a)
}

// Recover sets a new password with the recovery key. The key is used up:
// a new one is returned (shown once). Every session ends.
func (s *Store) Recover(name, key, newPw string) (string, error) {
	a, ok := s.read()
	if !ok {
		return "", ErrNoPassword
	}
	if a.recovery == "" {
		return "", ErrBadRecovery
	}
	good, err := matches(a.recovery, normalizeKey(key))
	if err != nil {
		return "", err
	}
	if !good || subtle.ConstantTimeCompare([]byte(name), []byte(a.user)) != 1 {
		return "", ErrBadRecovery
	}
	if err := CheckPassword(newPw); err != nil {
		return "", err
	}
	if a.password, err = hashSecret(newPw); err != nil {
		return "", err
	}
	next, err := newRecoveryKey()
	if err != nil {
		return "", err
	}
	if a.recovery, err = hashSecret(next); err != nil {
		return "", err
	}
	if err := s.write(a); err != nil {
		return "", err
	}
	return next, s.rotateKey()
}

// CheckPassword enforces the password rules.
func CheckPassword(pw string) error {
	switch {
	case len(pw) < MinPasswordLen:
		return fmt.Errorf("비밀번호는 %d자 이상이어야 합니다", MinPasswordLen)
	case len(pw) > 256 || strings.ContainsAny(pw, "\n\r\x00"):
		return errors.New("비밀번호는 256자 이하의 한 줄이어야 합니다")
	}
	return nil
}
