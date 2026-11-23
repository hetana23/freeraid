// Package auth is the web UI login: one admin password (argon2id hash on
// the boot USB) and signed session cookies — docs/ko/design-auth.md.
//
// Sessions are stateless HMAC tokens signed with a key that also lives on
// the USB, so they survive the daemon restarts that layout changes cause.
// Changing the password rotates the key, which ends every session.
package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// SessionTTL is how long a login lasts.
const SessionTTL = 7 * 24 * time.Hour

// MinPasswordLen is the shortest admin password accepted.
const MinPasswordLen = 8

// argon2id parameters (RFC 9106 "second recommended", lighter memory for
// small NAS boards): 64 MiB, 3 passes, 2 lanes.
const (
	argonMemory  = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
)

var (
	ErrNoPassword  = errors.New("admin password not set")
	ErrBadPassword = errors.New("wrong password")
)

// Store holds the admin password hash and the session key.
type Store struct {
	HashPath string // e.g. /boot/config/admin.hash
	KeyPath  string // e.g. /boot/config/session.key
	Now      func() time.Time

	mu      sync.Mutex
	key     []byte
	revoked map[string]time.Time // logged-out session nonces until their expiry
}

// New opens the store, creating the session key if needed. When the key
// cannot be written (no boot USB) it lives in memory: logins then end at
// the next restart, but they still work.
func New(hashPath, keyPath string) (*Store, error) {
	s := &Store{HashPath: hashPath, KeyPath: keyPath, Now: time.Now, revoked: map[string]time.Time{}}
	key, err := os.ReadFile(keyPath)
	if err != nil || len(key) != 32 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := writeSecret(keyPath, key); err != nil {
			fmt.Fprintf(os.Stderr, "auth: session key kept in memory only: %v\n", err)
		}
	}
	s.key = key
	return s, nil
}

// HasPassword reports whether the admin password has been set.
func (s *Store) HasPassword() bool {
	b, err := os.ReadFile(s.HashPath)
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

// SetPassword stores a new admin password and ends every session.
func (s *Store) SetPassword(pw string) error {
	if err := CheckPassword(pw); err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	sum := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	line := fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s\n", argon2.Version, argonMemory, argonTime, argonThreads,
		enc.EncodeToString(salt), enc.EncodeToString(sum))
	if err := writeSecret(s.HashPath, []byte(line)); err != nil {
		return fmt.Errorf("save admin password: %w", err)
	}
	return s.rotateKey()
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

// Verify checks pw against the stored hash.
func (s *Store) Verify(pw string) error {
	b, err := os.ReadFile(s.HashPath)
	if err != nil {
		return ErrNoPassword
	}
	var v, m, t uint32
	var p uint8
	f := strings.Split(strings.TrimSpace(string(b)), "$")
	// "", "argon2id", "v=19", "m=..,t=..,p=..", salt, hash
	if len(f) != 6 || f[1] != "argon2id" {
		return errors.New("admin password file is damaged")
	}
	if _, err := fmt.Sscanf(f[2], "v=%d", &v); err != nil {
		return errors.New("admin password file is damaged")
	}
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return errors.New("admin password file is damaged")
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(f[4])
	want, err2 := base64.RawStdEncoding.DecodeString(f[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return errors.New("admin password file is damaged")
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	if subtle.ConstantTimeCompare(got, want) != 1 {
		return ErrBadPassword
	}
	return nil
}

func (s *Store) rotateKey() error {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	s.mu.Lock()
	s.key = key
	s.revoked = map[string]time.Time{}
	s.mu.Unlock()
	if err := writeSecret(s.KeyPath, key); err != nil {
		fmt.Fprintf(os.Stderr, "auth: session key kept in memory only: %v\n", err)
	}
	return nil
}

// NewSession returns a signed session token and its expiry.
func (s *Store) NewSession() (string, time.Time, error) {
	exp := s.Now().Add(SessionTTL)
	payload := make([]byte, 8+16)
	binary.BigEndian.PutUint64(payload, uint64(exp.Unix()))
	if _, err := rand.Read(payload[8:]); err != nil {
		return "", time.Time{}, err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(s.sign(payload)), exp, nil
}

func (s *Store) sign(payload []byte) []byte {
	s.mu.Lock()
	key := s.key
	s.mu.Unlock()
	h := hmac.New(sha256.New, key)
	h.Write(payload)
	return h.Sum(nil)
}

// parse returns the payload of a correctly signed, unexpired token.
func (s *Store) parse(token string) ([]byte, bool) {
	p, sig, ok := strings.Cut(token, ".")
	if !ok {
		return nil, false
	}
	enc := base64.RawURLEncoding
	payload, err1 := enc.DecodeString(p)
	mac, err2 := enc.DecodeString(sig)
	if err1 != nil || err2 != nil || len(payload) != 24 || !hmac.Equal(mac, s.sign(payload)) {
		return nil, false
	}
	exp := time.Unix(int64(binary.BigEndian.Uint64(payload)), 0)
	if !s.Now().Before(exp) {
		return nil, false
	}
	return payload, true
}

// Valid reports whether token is a live session.
func (s *Store) Valid(token string) bool {
	payload, ok := s.parse(token)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, out := s.revoked[string(payload[8:])]
	return !out
}

// Revoke ends one session (logout).
func (s *Store) Revoke(token string) {
	payload, ok := s.parse(token)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	for n, exp := range s.revoked {
		if !now.Before(exp) {
			delete(s.revoked, n)
		}
	}
	s.revoked[string(payload[8:])] = time.Unix(int64(binary.BigEndian.Uint64(payload)), 0)
}

// writeSecret writes a root-only file safely (new file, fsync, rename).
func writeSecret(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
