// Package tlscert keeps the web UI's self-signed certificate on the boot
// USB — docs/ko/design-auth.md §6. Created on first boot and again when the
// host name or the machine's addresses no longer match it, or when it is
// about to expire.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Validity stays within the 825 days Apple platforms accept for TLS
// server certificates, even locally trusted ones.
const Validity = 825 * 24 * time.Hour

// renewBefore regenerates a certificate this close to expiry.
const renewBefore = 30 * 24 * time.Hour

// Store holds the current certificate and serves it to the TLS server.
type Store struct {
	Dir string // e.g. /boot/config/tls
	Now func() time.Time
	// Managed: the certificate is the domain's and renewed automatically.
	Managed func() bool

	mu     sync.Mutex
	cert   *tls.Certificate
	leaf   *x509.Certificate
	custom bool // the user's own certificate is in use
	host   string
	ips    []net.IP
}

// Info describes the certificate for the UI.
type Info struct {
	Fingerprint string    `json:"fingerprint"` // SHA-256 of the DER, colon-separated
	Names       []string  `json:"names"`
	IPs         []string  `json:"ips"`
	NotAfter    time.Time `json:"notAfter"`
	// Custom: the user's own certificate (not renewed automatically).
	Custom   bool     `json:"custom"`
	Managed  bool     `json:"managed"`
	Issuer   string   `json:"issuer"`
	Warnings []string `json:"warnings,omitempty"`
}

func (s *Store) certPath() string       { return filepath.Join(s.Dir, "cert.pem") }
func (s *Store) keyPath() string        { return filepath.Join(s.Dir, "key.pem") }
func (s *Store) customCertPath() string { return filepath.Join(s.Dir, "custom-cert.pem") }
func (s *Store) customKeyPath() string  { return filepath.Join(s.Dir, "custom-key.pem") }

// loadCustom uses the user's certificate when there is one that loads.
func (s *Store) loadCustom() bool {
	c, err := tls.LoadX509KeyPair(s.customCertPath(), s.customKeyPath())
	if err != nil {
		return false
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return false
	}
	s.set(&c, leaf)
	s.mu.Lock()
	s.custom = true
	s.mu.Unlock()
	return true
}

// Install replaces the certificate with the user's own (PEM: certificate,
// optionally followed by its chain, and the matching private key). It is
// served at once and kept on the boot USB; it is not renewed.
func (s *Store) Install(certPEM, keyPEM []byte) error {
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return fmt.Errorf("인증서와 개인 키가 맞지 않거나 PEM 형식이 아닙니다: %v", err)
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return fmt.Errorf("인증서를 읽을 수 없습니다: %v", err)
	}
	if s.Now == nil {
		s.Now = time.Now
	}
	if now := s.Now(); now.After(leaf.NotAfter) || now.Before(leaf.NotBefore) {
		return fmt.Errorf("인증서 유효 기간이 아닙니다 (%s ~ %s)", leaf.NotBefore.Format("2006-01-02"), leaf.NotAfter.Format("2006-01-02"))
	}
	if len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) {
		return fmt.Errorf("웹 서버용(serverAuth) 인증서가 아닙니다")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	if err := writeFile(s.customKeyPath(), keyPEM, 0o600); err != nil {
		return err
	}
	if err := writeFile(s.customCertPath(), certPEM, 0o644); err != nil {
		return err
	}
	s.set(&c, leaf)
	s.mu.Lock()
	s.custom = true
	s.mu.Unlock()
	return nil
}

// RemoveCustom goes back to the self-signed certificate.
func (s *Store) RemoveCustom() error {
	_ = os.Remove(s.customCertPath())
	_ = os.Remove(s.customKeyPath())
	s.mu.Lock()
	s.custom = false
	host, ips := s.host, s.ips
	s.mu.Unlock()
	_, err := s.Ensure(host, ips)
	return err
}

// Regenerate makes a new self-signed certificate (refused while the
// user's own certificate is in use).
func (s *Store) Regenerate() error {
	s.mu.Lock()
	custom, host, ips := s.custom, s.host, s.ips
	s.mu.Unlock()
	if custom {
		return fmt.Errorf("내 인증서를 쓰는 중입니다 — 먼저 자체 서명으로 돌아가세요")
	}
	_ = os.Remove(s.certPath())
	_ = os.Remove(s.keyPath())
	_, err := s.Ensure(host, ips)
	return err
}

// Ensure loads the certificate, replacing it when it is missing, does not
// cover hostname or ips, or expires soon. It reports whether it made a new one.
func (s *Store) Ensure(hostname string, ips []net.IP) (bool, error) {
	if s.Now == nil {
		s.Now = time.Now
	}
	s.mu.Lock()
	s.host, s.ips = hostname, slices.Clone(ips)
	s.mu.Unlock()
	if s.loadCustom() {
		return false, nil // the user's certificate is used as it is
	}
	s.mu.Lock()
	s.custom = false
	s.mu.Unlock()
	names := wantNames(hostname)
	if c, err := tls.LoadX509KeyPair(s.certPath(), s.keyPath()); err == nil {
		leaf, perr := x509.ParseCertificate(c.Certificate[0])
		if perr == nil && covers(leaf, names, ips) && s.Now().Add(renewBefore).Before(leaf.NotAfter) {
			s.set(&c, leaf)
			return false, nil
		}
	}
	certPEM, keyPEM, err := generate(names, ips, s.Now())
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return false, err
	}
	if err := writeFile(s.keyPath(), keyPEM, 0o600); err != nil {
		return false, err
	}
	if err := writeFile(s.certPath(), certPEM, 0o644); err != nil {
		return false, err
	}
	c, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return false, err
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return false, err
	}
	s.set(&c, leaf)
	return true, nil
}

func (s *Store) set(c *tls.Certificate, leaf *x509.Certificate) {
	s.mu.Lock()
	s.cert, s.leaf = c, leaf
	s.mu.Unlock()
}

// GetCertificate is for tls.Config: the certificate can be replaced while
// the server runs (host name change).
func (s *Store) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cert == nil {
		return nil, fmt.Errorf("no certificate loaded")
	}
	return s.cert, nil
}

// Info returns what the UI shows (zero value before Ensure).
func (s *Store) Info() Info {
	managed := s.Managed != nil && s.Managed()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leaf == nil {
		return Info{}
	}
	sum := sha256.Sum256(s.leaf.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	in := Info{Fingerprint: strings.Join(parts, ":"), Names: slices.Clone(s.leaf.DNSNames), NotAfter: s.leaf.NotAfter,
		Custom: s.custom, Managed: s.custom && managed, Issuer: s.leaf.Issuer.CommonName}
	if in.Issuer == "" && len(s.leaf.Issuer.Organization) > 0 {
		in.Issuer = s.leaf.Issuer.Organization[0]
	}
	for _, ip := range s.leaf.IPAddresses {
		in.IPs = append(in.IPs, ip.String())
	}
	if in.Managed {
		// Renewal starts a month before; a week later something is wrong.
		if time.Until(s.leaf.NotAfter) < 21*24*time.Hour {
			in.Warnings = append(in.Warnings, "인증서가 곧 만료되는데 자동 갱신이 되지 않고 있습니다 — 인터넷 연결과 도메인 토큰을 확인하세요")
		}
	} else if s.custom {
		now := time.Now()
		if s.Now != nil {
			now = s.Now()
		}
		switch {
		case now.After(s.leaf.NotAfter):
			in.Warnings = append(in.Warnings, "인증서가 만료됐습니다 — 새 인증서를 올리세요")
		case now.Add(renewBefore).After(s.leaf.NotAfter):
			in.Warnings = append(in.Warnings, "인증서가 30일 안에 만료됩니다 — 새 인증서를 올리세요 (자동으로 갱신되지 않음)")
		}
		if s.host != "" && s.leaf.VerifyHostname(s.host) != nil && s.leaf.VerifyHostname(s.host+".local") != nil {
			in.Warnings = append(in.Warnings, fmt.Sprintf("인증서에 이 NAS 이름(%s)이 없습니다 — 인증서에 있는 이름(도메인)으로 접속해야 경고가 없습니다", s.host))
		}
	}
	return in
}

func wantNames(hostname string) []string {
	names := []string{"localhost"}
	if hostname != "" && hostname != "localhost" {
		names = append([]string{hostname, hostname + ".local"}, names...)
	}
	return names
}

func covers(c *x509.Certificate, names []string, ips []net.IP) bool {
	for _, n := range names {
		if !slices.Contains(c.DNSNames, n) {
			return false
		}
	}
	for _, ip := range ips {
		if !slices.ContainsFunc(c.IPAddresses, func(x net.IP) bool { return x.Equal(ip) }) {
			return false
		}
	}
	return true
}

func generate(names []string, ips []net.IP, now time.Time) (certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, nil, err
	}
	allIPs := append([]net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}, ips...)
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: names[0], Organization: []string{"freeRaid (self-signed)"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(Validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              names,
		IPAddresses:           allIPs,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kb, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), nil
}

// LocalIPs returns the addresses others reach this machine at. The internal
// networks of containers and VMs do not count: starting the first app must
// not make a new certificate (and a new browser warning).
func LocalIPs() []net.IP {
	var out []net.IP
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if internal(i.Name) {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP)
			}
		}
	}
	return out
}

func internal(name string) bool {
	return slices.ContainsFunc([]string{"docker", "br-", "veth", "vm"}, func(p string) bool { return strings.HasPrefix(name, p) })
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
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
