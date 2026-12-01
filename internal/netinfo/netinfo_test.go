package netinfo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeIf(t *testing.T, sys, name string, files map[string]string) {
	t.Helper()
	for f, v := range files {
		p := filepath.Join(sys, "class/net", name, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v+"\n"), 0o644)
	}
}

func TestSampler(t *testing.T) {
	sys := t.TempDir()
	writeIf(t, sys, "eth0", map[string]string{"operstate": "up", "speed": "1000", "mtu": "1500", "address": "00:15:5d:01:02:03",
		"statistics/rx_bytes": "1000", "statistics/tx_bytes": "500"})
	writeIf(t, sys, "eth1", map[string]string{"operstate": "down", "speed": "-1", "statistics/rx_bytes": "0", "statistics/tx_bytes": "0"})
	writeIf(t, sys, "lo", map[string]string{"operstate": "unknown"})
	writeIf(t, sys, "veth1234", map[string]string{"operstate": "up"})
	now := time.Unix(1000, 0)
	s := &Sampler{SysDir: sys, Now: func() time.Time { return now }, rates: map[string][2]float64{}}
	s.sample()
	writeIf(t, sys, "eth0", map[string]string{"statistics/rx_bytes": "3001000", "statistics/tx_bytes": "1000500"})
	now = now.Add(2 * time.Second)
	s.sample()
	ifs, _ := s.Interfaces(context.Background())
	if len(ifs) != 2 {
		t.Fatalf("loopback and veth must be hidden: %+v", ifs)
	}
	e := ifs[0]
	if e.Name != "eth0" || !e.Up || e.SpeedMbps != 1000 || e.RxBps != 1.5e6 || e.TxBps != 5e5 || e.MAC != "00:15:5d:01:02:03" || e.MTU != 1500 {
		t.Errorf("eth0 = %+v", e)
	}
	if ifs[1].Up || ifs[1].SpeedMbps != 0 {
		t.Errorf("eth1 = %+v", ifs[1])
	}
}
