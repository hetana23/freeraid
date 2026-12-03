// Package domain gives the web UI a real name and a certificate browsers
// trust (Let's Encrypt) — docs/ko/design-settings.md §6.
//
// The name points to the NAS's address at home and the certificate is
// proven through DNS, so nothing has to be opened on the router and the NAS
// stays reachable from the local network only.
package domain

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
	"gopkg.in/yaml.v3"

	"github.com/freeraid/freeraid/internal/config"
)

// Settings name the domain and who runs its DNS.
type Settings struct {
	Provider string `yaml:"provider" json:"provider"` // duckdns | cloudflare
	Domain   string `yaml:"domain" json:"domain"`
	Token    string `yaml:"token" json:"token,omitempty"` // never sent back
}

// Status is GET /system/domain.
type Status struct {
	Provider string    `json:"provider"`
	Domain   string    `json:"domain"` // "" when not set up
	Busy     bool      `json:"busy"`
	Step     string    `json:"step,omitempty"`
	Error    string    `json:"error,omitempty"`
	NotAfter time.Time `json:"notAfter,omitzero"`
}

// RefusedError is a request that cannot be done as asked.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

func refuse(s string) error { return &RefusedError{Reason: s} }

// renewBefore: Let's Encrypt certificates last 90 days.
const renewBefore = 30 * 24 * time.Hour

// Manager keeps the name and the certificate current.
type Manager struct {
	Dir       string // /boot/config/tls
	Writable  bool
	Directory string       // ACME directory of the certificate authority
	ACME      *http.Client // nil: the default client
	// Settle is how long a new DNS record needs to be visible everywhere.
	Settle  time.Duration
	Install func(certPEM, keyPEM []byte) error
	Address func() net.IP // the NAS's address on the LAN
	// Service addresses; tests use their own.
	DuckDNS, Cloudflare string

	mu     sync.Mutex
	set    Settings
	st     Status
	lastIP string
}

// New reads the saved settings.
func New(dir string, writable bool) *Manager {
	m := &Manager{Dir: dir, Writable: writable, Directory: acme.LetsEncryptURL, Settle: 45 * time.Second,
		DuckDNS: "https://www.duckdns.org", Cloudflare: "https://api.cloudflare.com/client/v4"}
	if b, err := os.ReadFile(m.file("domain.yaml")); err == nil {
		if err := yaml.Unmarshal(b, &m.set); err != nil {
			slog.Warn("domain settings unreadable", "err", err)
		}
	}
	return m
}

func (m *Manager) file(n string) string { return filepath.Join(m.Dir, n) }

// Active: the certificate in use is renewed here.
func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.set.Domain != ""
}

// Status reports the domain (without the token).
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.st
	s.Provider, s.Domain, s.NotAfter = m.set.Provider, m.set.Domain, m.expiry()
	return s
}

// expiry of the certificate in use, if it is the domain's.
func (m *Manager) expiry() time.Time {
	b, _ := os.ReadFile(m.file("custom-cert.pem"))
	if p, _ := pem.Decode(b); p != nil && m.set.Domain != "" {
		if c, err := x509.ParseCertificate(p.Bytes); err == nil && c.VerifyHostname(m.set.Domain) == nil {
			return c.NotAfter
		}
	}
	return time.Time{}
}

var domainRE = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$`)

// Set checks new settings and gets the certificate in the background. The
// settings are kept only when that worked.
func (m *Manager) Set(s Settings) error {
	s.Domain = strings.ToLower(strings.TrimSpace(s.Domain))
	s.Token = strings.TrimSpace(s.Token)
	if s.Provider == "duckdns" && s.Domain != "" && !strings.Contains(s.Domain, ".") {
		s.Domain += ".duckdns.org"
	}
	switch {
	case !m.Writable:
		return refuse("설정이 부팅 USB에 저장되지 않는 상태라 바꿀 수 없습니다")
	case s.Provider != "duckdns" && s.Provider != "cloudflare":
		return refuse("도메인 서비스를 고르세요")
	case !domainRE.MatchString(s.Domain) || (s.Provider == "duckdns" && !strings.HasSuffix(s.Domain, ".duckdns.org")):
		return refuse("도메인은 mynas.duckdns.org 같은 형식이어야 합니다")
	case s.Token == "" || strings.ContainsAny(s.Token, " \r\n"):
		return refuse("토큰을 입력하세요")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Busy {
		return refuse("이미 인증서를 받는 중입니다")
	}
	m.st = Status{Busy: true}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		m.finish(s, m.obtain(ctx, s))
	}()
	return nil
}

func (m *Manager) finish(s Settings, err error) {
	if err == nil {
		var b []byte
		if b, err = yaml.Marshal(s); err == nil {
			err = m.write("domain.yaml", b)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st = Status{}
	if err != nil {
		slog.Error("domain certificate", "domain", s.Domain, "err", err)
		m.st.Error = err.Error()
		return
	}
	m.set = s
	slog.Info("domain certificate installed", "domain", s.Domain)
}

// Forget stops renewing (the user went back to another certificate).
func (m *Manager) Forget() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.st.Busy {
		return refuse("인증서를 받는 중입니다 — 끝난 뒤에 하세요")
	}
	m.set, m.st, m.lastIP = Settings{}, Status{}, ""
	if err := os.Remove(m.file("domain.yaml")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	config.SyncFS(m.Dir)
	return nil
}

func (m *Manager) write(name string, b []byte) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(m.file(name)+".new", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(m.file(name)+".new", m.file(name)); err != nil {
		return err
	}
	config.SyncFS(m.Dir)
	return nil
}

func (m *Manager) step(s string) {
	m.mu.Lock()
	m.st.Step = s
	m.mu.Unlock()
}

// Run keeps the name on the NAS's current address and renews in time.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	var lastTry time.Time
	for {
		m.mu.Lock()
		s, busy, exp := m.set, m.st.Busy, m.expiry()
		m.mu.Unlock()
		if s.Domain != "" && !busy {
			if err := m.point(ctx, s); err != nil {
				slog.Warn("domain address", "domain", s.Domain, "err", err)
			}
			// Twice a day at most: a failing renewal has a month to recover.
			if time.Until(exp) < renewBefore && time.Since(lastTry) > 12*time.Hour {
				lastTry = time.Now()
				if err := m.Set(s); err != nil {
					slog.Warn("domain certificate renewal", "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// point sets the name's address when it changed.
func (m *Manager) point(ctx context.Context, s Settings) error {
	ip := m.Address()
	if ip == nil {
		return errors.New("no address yet")
	}
	m.mu.Lock()
	same := m.lastIP == s.Domain+ip.String()
	m.mu.Unlock()
	if same {
		return nil
	}
	if err := m.provider(s).address(ctx, s.Domain, ip); err != nil {
		return err
	}
	m.mu.Lock()
	m.lastIP = s.Domain + ip.String()
	m.mu.Unlock()
	return nil
}

func newKey() (*ecdsa.PrivateKey, []byte, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	return k, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), err
}

// account is the key Let's Encrypt knows this NAS by.
func (m *Manager) account() (crypto.Signer, error) {
	if b, err := os.ReadFile(m.file("acme-account.pem")); err == nil {
		if p, _ := pem.Decode(b); p != nil {
			if k, err := x509.ParsePKCS8PrivateKey(p.Bytes); err == nil {
				if s, ok := k.(crypto.Signer); ok {
					return s, nil
				}
			}
		}
	}
	k, b, err := newKey()
	if err != nil {
		return nil, err
	}
	return k, m.write("acme-account.pem", b)
}

// obtain proves the domain through DNS and installs the certificate.
func (m *Manager) obtain(ctx context.Context, s Settings) error {
	m.step("도메인을 이 NAS 로 연결하는 중")
	if err := m.point(ctx, s); err != nil {
		return fmt.Errorf("도메인을 연결할 수 없습니다: %w", err)
	}
	key, err := m.account()
	if err != nil {
		return err
	}
	c := &acme.Client{Key: key, DirectoryURL: m.Directory, UserAgent: "freeraid", HTTPClient: m.ACME}
	if _, err := c.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return fmt.Errorf("Let's Encrypt 에 연결할 수 없습니다: %w", err)
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(s.Domain))
	if err != nil {
		return err
	}
	for _, u := range order.AuthzURLs {
		if err := m.prove(ctx, c, s, u); err != nil {
			return err
		}
	}
	m.step("인증서를 받는 중")
	if order, err = c.WaitOrder(ctx, order.URI); err != nil {
		return err
	}
	ck, keyPEM, err := newKey()
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{s.Domain}}, ck)
	if err != nil {
		return err
	}
	der, _, err := c.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return err
	}
	var chain []byte
	for _, d := range der {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	return m.Install(chain, keyPEM)
}

// prove answers one authorization with a DNS record.
func (m *Manager) prove(ctx context.Context, c *acme.Client, s Settings, authz string) error {
	z, err := c.GetAuthorization(ctx, authz)
	if err != nil || z.Status == acme.StatusValid {
		return err
	}
	var ch *acme.Challenge
	for _, x := range z.Challenges {
		if x.Type == "dns-01" {
			ch = x
		}
	}
	if ch == nil {
		return errors.New("DNS 확인을 쓸 수 없습니다")
	}
	txt, err := c.DNS01ChallengeRecord(ch.Token)
	if err != nil {
		return err
	}
	m.step("도메인 소유를 확인하는 중 (1~2분)")
	clean, err := m.provider(s).text(ctx, s.Domain, txt)
	if err != nil {
		return fmt.Errorf("확인용 기록을 만들 수 없습니다: %w", err)
	}
	defer clean()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(m.Settle):
	}
	if _, err := c.Accept(ctx, ch); err != nil {
		return err
	}
	if _, err := c.WaitAuthorization(ctx, z.URI); err != nil {
		return fmt.Errorf("도메인 소유 확인에 실패했습니다. 몇 분 뒤 다시 하세요: %w", err)
	}
	return nil
}
