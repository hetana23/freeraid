// Package sysinfo samples host metrics (CPU, memory, uptime, load) from /proc.
// On non-Linux hosts the readers fail softly and report zeros.
package sysinfo

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Snapshot is a point-in-time view of host metrics.
type Snapshot struct {
	CPUPercent    float64 `json:"cpuPercent"`
	CPUCores      int     `json:"cpuCores"`
	MemTotalBytes uint64  `json:"memTotalBytes"`
	MemUsedBytes  uint64  `json:"memUsedBytes"`
	UptimeSeconds int64   `json:"uptimeSeconds"` // host uptime
	Load1         float64 `json:"load1"`
	CPUTempC      *int    `json:"cpuTempC"` // nil when no sensor is readable
}

// Provider returns the latest host metrics.
type Provider interface {
	Get() Snapshot
}

// Mock returns fixed metrics matching DESIGN_GUIDE.md §4
// (CPU 32%, RAM 19.5 / 32 GB, CPU 48°C, up 12 days 4 hours).
type Mock struct{}

// Get implements Provider.
func (Mock) Get() Snapshot {
	t := 48
	return Snapshot{
		CPUPercent: 32, CPUCores: 8,
		MemTotalBytes: 32_000_000_000, MemUsedBytes: 19_500_000_000,
		UptimeSeconds: 12*86400 + 4*3600, Load1: 2.56, CPUTempC: &t,
	}
}

// Sampler keeps the latest Snapshot. CPU usage needs two readings, so it is
// refreshed in the background by Run.
type Sampler struct {
	procDir string
	sysDir  string

	mu        sync.RWMutex
	last      Snapshot
	prevIdle  uint64
	prevTotal uint64
}

// NewSampler reads from /proc.
func NewSampler() *Sampler { return &Sampler{procDir: "/proc", sysDir: "/sys"} }

// Run samples every interval until ctx is cancelled.
func (s *Sampler) Run(ctx context.Context, interval time.Duration) {
	s.sample()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sample()
		}
	}
}

// Get returns the latest snapshot.
func (s *Sampler) Get() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.last
}

func (s *Sampler) sample() {
	snap := Snapshot{CPUCores: runtime.NumCPU()}

	idle, total, err := s.readCPU()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		if s.prevTotal > 0 && total > s.prevTotal {
			busy := float64((total - s.prevTotal) - (idle - s.prevIdle))
			snap.CPUPercent = 100 * busy / float64(total-s.prevTotal)
		} else {
			snap.CPUPercent = s.last.CPUPercent
		}
		s.prevIdle, s.prevTotal = idle, total
	}
	snap.MemTotalBytes, snap.MemUsedBytes, _ = s.readMem()
	snap.UptimeSeconds, _ = s.readUptime()
	snap.Load1, _ = s.readLoad()
	snap.CPUTempC = s.readTemp()
	s.last = snap
}

// readCPU parses the aggregate "cpu" line of /proc/stat.
func (s *Sampler) readCPU() (idle, total uint64, err error) {
	f, err := os.Open(s.procDir + "/stat")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0, fmt.Errorf("empty /proc/stat")
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected /proc/stat line %q", sc.Text())
	}
	for i, v := range fields[1:] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		total += n
		if i == 3 || i == 4 { // idle, iowait
			idle += n
		}
	}
	return idle, total, nil
}

// readMem uses MemAvailable, which accounts for reclaimable page cache.
func (s *Sampler) readMem() (total, used uint64, err error) {
	f, err := os.Open(s.procDir + "/meminfo")
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	var avail uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "MemTotal":
			total = kb * 1024
		case "MemAvailable":
			avail = kb * 1024
		}
	}
	if total == 0 || avail > total {
		return 0, 0, fmt.Errorf("could not parse meminfo")
	}
	return total, total - avail, nil
}

func (s *Sampler) readUptime() (int64, error) {
	b, err := os.ReadFile(s.procDir + "/uptime")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, fmt.Errorf("empty uptime")
	}
	v, err := strconv.ParseFloat(f[0], 64)
	return int64(v), err
}

// readTemp returns the CPU temperature: the CPU's own sensor (AMD k10temp,
// Intel coretemp), else the first thermal zone. Often missing in VMs and WSL.
func (s *Sampler) readTemp() *int {
	names, _ := filepath.Glob(s.sysDir + "/class/hwmon/hwmon*/name")
	for _, n := range names {
		b, _ := os.ReadFile(n)
		switch strings.TrimSpace(string(b)) {
		case "k10temp", "coretemp":
			if c := milliC(filepath.Join(filepath.Dir(n), "temp1_input")); c != nil {
				return c
			}
		}
	}
	return milliC(s.sysDir + "/class/thermal/thermal_zone0/temp")
}

func milliC(path string) *int {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	milli, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || milli <= 0 {
		return nil
	}
	c := milli / 1000
	return &c
}

func (s *Sampler) readLoad() (float64, error) {
	b, err := os.ReadFile(s.procDir + "/loadavg")
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0, fmt.Errorf("empty loadavg")
	}
	return strconv.ParseFloat(f[0], 64)
}
