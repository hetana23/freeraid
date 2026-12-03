// Package sshsvc switches the SSH server: off by default, key-only, keys on
// the boot USB — docs/ko/design-auth.md §5.
package sshsvc

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// Key is one authorized public key as the API shows it.
type Key struct {
	Type        string `json:"type"`
	Comment     string `json:"comment"`
	Fingerprint string `json:"fingerprint"` // SHA256:..., as ssh-keygen -l prints it
}

// Status is what GET /system/ssh returns.
type Status struct {
	Enabled        bool   `json:"enabled"`
	Active         bool   `json:"active"`
	PasswordLogin  bool   `json:"passwordLogin"` // admin may log in with the web UI password
	AdminUser      string `json:"adminUser"`     // the admin's system account ("" before setup)
	Keys           []Key  `json:"keys"`
	AuthorizedKeys string `json:"authorizedKeys"` // the file, for editing
}

// RefusedError is shown to the user.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// Manager owns the ssh section of freeraid.yaml and the authorized_keys file.
type Manager struct {
	ConfigPath string
	Writable   bool
	KeysPath   string // /boot/config/ssh/authorized_keys
	ShadowPath string // /boot/config/ssh/admin.shadow: "user:<crypt hash>"
	SshdDropIn string // /etc/ssh/sshd_config.d/20-freeraid-password.conf
	EtcShadow  string // /etc/shadow
	Run        sysexec.Runner
	RunInput   func(ctx context.Context, input []byte, name string, args ...string) (sysexec.Result, error)
	HasUser    func(name string) bool

	mu       sync.Mutex
	enabled  bool
	password bool
}

// New returns a manager for cfg.
func New(cfg config.Config, configPath string, writable bool) *Manager {
	dir := filepath.Join(filepath.Dir(configPath), "ssh")
	return &Manager{ConfigPath: configPath, Writable: writable, Run: sysexec.Run, RunInput: sysexec.RunInput,
		KeysPath: filepath.Join(dir, "authorized_keys"), ShadowPath: filepath.Join(dir, "admin.shadow"),
		SshdDropIn: "/etc/ssh/sshd_config.d/20-freeraid-password.conf", EtcShadow: "/etc/shadow",
		HasUser: func(n string) bool { _, err := user.Lookup(n); return err == nil },
		enabled: cfg.SSH.Enabled, password: cfg.SSH.PasswordLogin}
}

var keyTypes = map[string]bool{
	"ssh-ed25519": true, "ssh-rsa": true, "ecdsa-sha2-nistp256": true, "ecdsa-sha2-nistp384": true,
	"ecdsa-sha2-nistp521": true, "sk-ssh-ed25519@openssh.com": true, "sk-ecdsa-sha2-nistp256@openssh.com": true,
}

// ParseKeys checks an authorized_keys text. Options before the key type
// (from=, command=, ...) are not accepted: they are easy to get wrong and a
// home NAS does not need them.
func ParseKeys(text string) ([]Key, error) {
	var keys []Key
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || !keyTypes[f[0]] {
			return nil, fmt.Errorf("%d번째 줄: 공개키가 아닙니다 (ssh-ed25519 AAAA… 형식, 보통 ~/.ssh/id_ed25519.pub 내용)", i+1)
		}
		blob, err := base64.StdEncoding.DecodeString(f[1])
		if err != nil || len(blob) < 20 {
			return nil, fmt.Errorf("%d번째 줄: 키 데이터가 손상되었습니다", i+1)
		}
		sum := sha256.Sum256(blob)
		keys = append(keys, Key{Type: f[0], Comment: strings.Join(f[2:], " "),
			Fingerprint: "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])})
	}
	return keys, nil
}

// Status reports the configuration and whether sshd runs.
func (m *Manager) Status(ctx context.Context) Status {
	m.mu.Lock()
	enabled, password := m.enabled, m.password
	m.mu.Unlock()
	text, _ := os.ReadFile(m.KeysPath)
	keys, _ := ParseKeys(string(text))
	if keys == nil {
		keys = []Key{}
	}
	r, err := m.Run(ctx, "systemctl", "is-active", "--quiet", "ssh.service")
	admin, _ := m.savedAdmin()
	return Status{Enabled: enabled, Active: err == nil && r.ExitCode == 0, PasswordLogin: password, AdminUser: admin,
		Keys: keys, AuthorizedKeys: string(text)}
}

// Listening reports whether sshd is meant to run (Apply starts it only
// with a way to log in).
func (m *Manager) Listening() bool {
	m.mu.Lock()
	enabled, password := m.enabled, m.password
	m.mu.Unlock()
	if !enabled {
		return false
	}
	keys, _ := ParseKeys(readFile(m.KeysPath))
	admin, _ := m.savedAdmin()
	return len(keys) > 0 || (password && admin != "")
}

// Apply starts or stops sshd to match the config (at boot and after changes).
// The image keeps ssh.service disabled, so "start" lasts until the next boot,
// when Apply runs again.
func (m *Manager) Apply(ctx context.Context) error {
	m.mu.Lock()
	enabled, password := m.enabled, m.password
	m.mu.Unlock()
	admin, err := m.restoreAdmin(ctx)
	if err != nil {
		return err
	}
	if err := m.writeDropIn(admin, password && admin != ""); err != nil {
		return err
	}
	keys, _ := ParseKeys(readFile(m.KeysPath))
	action := "stop"
	if enabled && (len(keys) > 0 || (password && admin != "")) {
		action = "restart" // also picks up a changed password setting
	}
	r, err := m.Run(ctx, "systemctl", action, "ssh.service")
	if err != nil {
		return err
	}
	if r.ExitCode != 0 {
		return fmt.Errorf("systemctl %s ssh.service: exit %d: %s", action, r.ExitCode, strings.TrimSpace(string(r.Output)))
	}
	return nil
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

// lanOnly matches the private address ranges (as the SMB shares use).
const lanOnly = "127.0.0.0/8,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,::1,fe80::/10,fc00::/7"

// writeDropIn allows password login for the admin from the LAN only, or
// removes the permission. Root stays key-only either way.
func (m *Manager) writeDropIn(admin string, on bool) error {
	if !on {
		if err := os.Remove(m.SshdDropIn); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	conf := fmt.Sprintf(`# Generated by freeraidd: the admin may log in with the web UI password,
# from the local network only (system page > SSH).
Match User %s Address %s
	PasswordAuthentication yes
`, admin, lanOnly)
	if err := os.MkdirAll(filepath.Dir(m.SshdDropIn), 0o755); err != nil {
		return err
	}
	return os.WriteFile(m.SshdDropIn, []byte(conf), 0o644)
}

// savedAdmin reads "user:hash" from the USB.
func (m *Manager) savedAdmin() (user, hash string) {
	u, h, ok := strings.Cut(strings.TrimSpace(readFile(m.ShadowPath)), ":")
	if !ok || !validName(u) || h == "" {
		return "", ""
	}
	return u, h
}

func validName(n string) bool {
	if n == "" || len(n) > 32 {
		return false
	}
	for i, r := range n {
		if !(r >= 'a' && r <= 'z' || r == '_' || (i > 0 && (r >= '0' && r <= '9' || r == '-'))) {
			return false
		}
	}
	return true
}

// ensureAdmin creates the admin's system account: a normal user with a
// shell, in the sudo group (the OS runs from RAM, so this happens at every
// boot; the home directory is in RAM too).
func (m *Manager) ensureAdmin(ctx context.Context, name string) error {
	if m.HasUser(name) {
		return nil
	}
	return m.cmd(ctx, nil, "useradd", "--create-home", "--shell", "/bin/bash", "--groups", "sudo", name)
}

// restoreAdmin recreates the admin account with its saved password hash.
func (m *Manager) restoreAdmin(ctx context.Context) (string, error) {
	name, hash := m.savedAdmin()
	if name == "" {
		return "", nil
	}
	if err := m.ensureAdmin(ctx, name); err != nil {
		return "", err
	}
	return name, m.cmd(ctx, []byte(name+":"+hash+"\n"), "chpasswd", "--encrypted")
}

// SetAdminPassword gives the admin's system account the web UI password
// (called on setup, password change and recovery). The system hashes it;
// only that hash is kept on the USB, to restore the account at boot.
func (m *Manager) SetAdminPassword(ctx context.Context, name, password string) error {
	if !validName(name) {
		return fmt.Errorf("invalid admin name %q", name)
	}
	if err := m.ensureAdmin(ctx, name); err != nil {
		return err
	}
	if err := m.cmd(ctx, []byte(name+":"+password+"\n"), "chpasswd"); err != nil {
		return err
	}
	hash := ""
	for _, line := range strings.Split(readFile(m.EtcShadow), "\n") {
		if f := strings.Split(line, ":"); len(f) > 2 && f[0] == name {
			hash = f[1]
		}
	}
	if hash == "" || strings.HasPrefix(hash, "!") || hash == "*" {
		return fmt.Errorf("no password hash for %s in %s", name, m.EtcShadow)
	}
	if err := writeSecret(m.ShadowPath, []byte(name+":"+hash+"\n")); err != nil {
		return err
	}
	m.mu.Lock()
	on := m.password
	m.mu.Unlock()
	return m.writeDropIn(name, on)
}

func (m *Manager) cmd(ctx context.Context, stdin []byte, name string, args ...string) error {
	r, err := m.RunInput(ctx, stdin, name, args...)
	if err != nil {
		return err
	}
	if r.ExitCode != 0 {
		// Never echo stdin: it may hold a password.
		return fmt.Errorf("%s: exit %d: %s", name, r.ExitCode, strings.TrimSpace(string(r.Output)))
	}
	return nil
}

// Set saves the keys and switches, then applies them.
func (m *Manager) Set(ctx context.Context, enabled, passwordLogin bool, authorizedKeys string) error {
	if !m.Writable {
		return &RefusedError{Reason: "부팅 USB의 설정을 쓸 수 없어 변경을 저장할 수 없습니다 (내장 설정으로 동작 중)"}
	}
	keys, err := ParseKeys(authorizedKeys)
	if err != nil {
		return &RefusedError{Reason: err.Error()}
	}
	admin, _ := m.savedAdmin()
	if passwordLogin && admin == "" {
		return &RefusedError{Reason: "관리자 계정을 먼저 만드세요"}
	}
	if enabled && len(keys) == 0 && !passwordLogin {
		return &RefusedError{Reason: "SSH 를 켜려면 공개키를 넣거나 '관리자 비밀번호로 SSH 허용' 을 켜세요"}
	}
	if err := writeSecret(m.KeysPath, []byte(strings.TrimSpace(authorizedKeys)+"\n")); err != nil {
		return fmt.Errorf("save authorized keys: %w", err)
	}
	cfg, err := config.Load(m.ConfigPath, false)
	if err != nil {
		return fmt.Errorf("read %s: %w", m.ConfigPath, err)
	}
	cfg.SSH.Enabled, cfg.SSH.PasswordLogin = enabled, passwordLogin
	if err := config.Save(m.ConfigPath, cfg); err != nil {
		return err
	}
	m.mu.Lock()
	m.enabled, m.password = enabled, passwordLogin
	m.mu.Unlock()
	return m.Apply(ctx)
}

func writeSecret(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	config.SyncFS(path)
	return nil
}
