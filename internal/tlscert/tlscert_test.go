package tlscert

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureCreatesReusesAndRenews(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	s := &Store{Dir: dir, Now: func() time.Time { return now }}
	ip := net.ParseIP("192.168.1.50")
	made, err := s.Ensure("mynas", []net.IP{ip})
	if err != nil || !made {
		t.Fatalf("first boot: made=%v err=%v", made, err)
	}
	in := s.Info()
	if len(in.Fingerprint) != 95 || in.NotAfter.Sub(now) != Validity {
		t.Errorf("info = %+v", in)
	}
	c, _ := s.GetCertificate(nil)
	leaf, _ := x509.ParseCertificate(c.Certificate[0])
	if leaf.VerifyHostname("mynas.local") != nil || leaf.VerifyHostname("192.168.1.50") != nil {
		t.Error("certificate must cover the host name, .local and the address")
	}
	if fi, _ := os.Stat(filepath.Join(dir, "key.pem")); fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode %v", fi.Mode().Perm())
	}
	// Restart: same certificate.
	s2 := &Store{Dir: dir, Now: s.Now}
	if made, _ := s2.Ensure("mynas", []net.IP{ip}); made || s2.Info().Fingerprint != in.Fingerprint {
		t.Error("an existing matching certificate must be reused")
	}
	// New host name, new address, near expiry: new certificate each time.
	for name, tc := range map[string]struct {
		host string
		ip   string
		now  time.Time
	}{
		"renamed":  {"othernas", "192.168.1.50", now},
		"new IP":   {"mynas", "192.168.1.77", now},
		"expiring": {"mynas", "192.168.1.50", now.Add(Validity - 10*24*time.Hour)},
	} {
		t.Run(name, func(t *testing.T) {
			d := filepath.Join(t.TempDir(), "tls")
			a := &Store{Dir: d, Now: func() time.Time { return now }}
			a.Ensure("mynas", []net.IP{ip})
			b := &Store{Dir: d, Now: func() time.Time { return tc.now }}
			if made, err := b.Ensure(tc.host, []net.IP{net.ParseIP(tc.ip)}); err != nil || !made {
				t.Errorf("made=%v err=%v", made, err)
			}
		})
	}
	if _, err := tls.LoadX509KeyPair(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")); err != nil {
		t.Error(err)
	}
}

func TestCustomCertificate(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	if _, err := s.Ensure("mynas", nil); err != nil {
		t.Fatal(err)
	}
	selfFP := s.Info().Fingerprint
	// "The user's own" certificate: one for nas.example.com.
	certPEM, keyPEM, err := generate([]string{"nas.example.com"}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, _ := generate([]string{"x"}, nil, time.Now())
	if err := s.Install(certPEM, otherKey); err == nil {
		t.Error("a key that does not match must be refused")
	}
	if err := s.Install([]byte("junk"), keyPEM); err == nil {
		t.Error("junk must be refused")
	}
	old, oldKey, _ := generate([]string{"old"}, nil, time.Now().Add(-2*Validity))
	if err := s.Install(old, oldKey); err == nil || !strings.Contains(err.Error(), "유효 기간") {
		t.Errorf("expired: %v", err)
	}
	if err := s.Install(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	in := s.Info()
	if !in.Custom || in.Fingerprint == selfFP || len(in.Warnings) != 1 || !strings.Contains(in.Warnings[0], "mynas") {
		t.Errorf("info %+v", in)
	}
	c, _ := s.GetCertificate(nil)
	if leaf, _ := x509.ParseCertificate(c.Certificate[0]); leaf.DNSNames[0] != "nas.example.com" {
		t.Error("the new certificate must be served at once")
	}
	// A restart keeps it although it does not name the host.
	s2 := &Store{Dir: s.Dir}
	if made, err := s2.Ensure("mynas", nil); err != nil || made || !s2.Info().Custom {
		t.Errorf("restart: made=%v err=%v custom=%v", made, err, s2.Info().Custom)
	}
	if err := s2.Regenerate(); err == nil {
		t.Error("regenerate must be refused while the own certificate is used")
	}
	if err := s2.RemoveCustom(); err != nil || s2.Info().Custom || s2.Info().Fingerprint != selfFP {
		t.Errorf("back to self-signed: %v %+v", err, s2.Info())
	}
	if err := s2.Regenerate(); err != nil || s2.Info().Fingerprint == selfFP {
		t.Errorf("regenerate: %v", err)
	}
}
