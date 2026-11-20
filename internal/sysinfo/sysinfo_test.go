package sysinfo

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func writeProc(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSampleFromFakeProc(t *testing.T) {
	dir := t.TempDir()
	writeProc(t, dir, "meminfo", "MemTotal:       16000000 kB\nMemFree: 1 kB\nMemAvailable:    4000000 kB\n")
	writeProc(t, dir, "uptime", "1234.56 999.0\n")
	writeProc(t, dir, "loadavg", "0.42 0.30 0.20 1/100 1\n")
	// user nice system idle iowait ...
	writeProc(t, dir, "stat", "cpu  100 0 100 800 0 0 0 0 0 0\ncpu0 1 1 1 1\n")

	if err := os.MkdirAll(filepath.Join(dir, "class/thermal/thermal_zone0"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeProc(t, dir, "class/thermal/thermal_zone0/temp", "48500\n")

	s := &Sampler{procDir: dir, sysDir: dir}
	s.sample()
	// second reading: +100 busy, +100 idle → 50%
	writeProc(t, dir, "stat", "cpu  150 0 150 900 0 0 0 0 0 0\n")
	s.sample()

	got := s.Get()
	if math.Abs(got.CPUPercent-50) > 0.01 {
		t.Errorf("cpu = %.2f, want 50", got.CPUPercent)
	}
	if got.MemTotalBytes != 16000000*1024 || got.MemUsedBytes != 12000000*1024 {
		t.Errorf("mem = %d/%d", got.MemUsedBytes, got.MemTotalBytes)
	}
	if got.CPUTempC == nil || *got.CPUTempC != 48 {
		t.Errorf("cpu temp = %v, want 48", got.CPUTempC)
	}
	if got.UptimeSeconds != 1234 || got.Load1 != 0.42 {
		t.Errorf("uptime/load = %d/%v", got.UptimeSeconds, got.Load1)
	}
}

func TestMissingProcIsSoft(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	s := &Sampler{procDir: missing, sysDir: missing}
	s.sample()
	if got := s.Get(); got.MemTotalBytes != 0 || got.CPUPercent != 0 || got.CPUTempC != nil {
		t.Errorf("expected zeros, got %+v", got)
	}
}
