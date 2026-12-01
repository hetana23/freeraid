package tlscert

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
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
