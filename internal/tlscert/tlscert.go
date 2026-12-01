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

	mu   sync.Mutex
	cert *tls.Certificate
	leaf *x509.Certificate
}

// Info describes the certificate for the UI.
type Info struct {
	Fingerprint string    `json:"fingerprint"` // SHA-256 of the DER, colon-separated
	Names       []string  `json:"names"`
	IPs         []string  `json:"ips"`
	NotAfter    time.Time `json:"notAfter"`
}

func (s *Store) certPath() string { return filepath.Join(s.Dir, "cert.pem") }
func (s *Store) keyPath() string  { return filepath.Join(s.Dir, "key.pem") }

// Ensure loads the certificate, replacing it when it is missing, does not
// cover hostname or ips, or expires soon. It reports whether it made a new one.
func (s *Store) Ensure(hostname string, ips []net.IP) (bool, error) {
	if s.Now == nil {
		s.Now = time.Now
	}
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
	in := Info{Fingerprint: strings.Join(parts, ":"), Names: slices.Clone(s.leaf.DNSNames), NotAfter: s.leaf.NotAfter}
	for _, ip := range s.leaf.IPAddresses {
		in.IPs = append(in.IPs, ip.String())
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

// LocalIPs returns this machine's non-loopback unicast addresses.
func LocalIPs() []net.IP {
	var out []net.IP
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP)
		}
	}
	return out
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
