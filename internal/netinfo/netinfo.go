// Package netinfo reports the real network interfaces: link state, speed,
// addresses and throughput (sampled from /sys/class/net counters).
package netinfo

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/inventory"
)

// Interface is a physical (or bridge) interface as the API shows it. The
// first five fields match the dashboard's existing shape.
type Interface struct {
	inventory.NetInterface
	MAC   string   `json:"mac"`
	Addrs []string `json:"addrs"` // CIDR, IPv4 first
	MTU   int      `json:"mtu"`
}

// Sampler keeps the last throughput per interface.
type Sampler struct {
	SysDir string // /sys
	Now    func() time.Time

	mu    sync.Mutex
	prev  map[string]counters
	prevT time.Time
	rates map[string][2]float64
}

type counters struct{ rx, tx uint64 }

// New returns a sampler over /sys.
func New() *Sampler { return &Sampler{SysDir: "/sys", Now: time.Now, rates: map[string][2]float64{}} }

// Run samples every interval until ctx ends.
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

// skip leaves out loopback and virtual interfaces nobody plugs a cable into
// (Docker/VM bridges come later with those features).
func skip(name string) bool {
	for _, p := range []string{"lo", "docker", "veth", "virbr", "vnet", "tap", "tun", "br-", "vm", "lan"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func (s *Sampler) names() []string {
	entries, _ := os.ReadDir(filepath.Join(s.SysDir, "class/net"))
	var out []string
	for _, e := range entries {
		if !skip(e.Name()) {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

func (s *Sampler) read(name, file string) string {
	b, _ := os.ReadFile(filepath.Join(s.SysDir, "class/net", name, file))
	return strings.TrimSpace(string(b))
}

func (s *Sampler) num(name, file string) uint64 {
	n, _ := strconv.ParseUint(s.read(name, file), 10, 64)
	return n
}

func (s *Sampler) sample() {
	now := s.Now()
	cur := map[string]counters{}
	for _, n := range s.names() {
		cur[n] = counters{s.num(n, "statistics/rx_bytes"), s.num(n, "statistics/tx_bytes")}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prev != nil {
		dt := now.Sub(s.prevT).Seconds()
		if dt > 0 {
			for n, c := range cur {
				p, ok := s.prev[n]
				if !ok || c.rx < p.rx || c.tx < p.tx { // new interface or counter reset
					continue
				}
				s.rates[n] = [2]float64{float64(c.rx-p.rx) / dt, float64(c.tx-p.tx) / dt}
			}
		}
	}
	s.prev, s.prevT = cur, now
}

// Interfaces implements the inventory's network list.
func (s *Sampler) Interfaces(context.Context) ([]Interface, error) {
	s.mu.Lock()
	rates := s.rates
	s.mu.Unlock()
	out := []Interface{}
	for _, n := range s.names() {
		speed, _ := strconv.Atoi(s.read(n, "speed")) // -1 or empty when down/unknown
		if speed < 0 {
			speed = 0
		}
		mtu, _ := strconv.Atoi(s.read(n, "mtu"))
		it := Interface{
			NetInterface: inventory.NetInterface{Name: n, Up: s.read(n, "operstate") == "up", SpeedMbps: speed,
				RxBps: rates[n][0], TxBps: rates[n][1]},
			MAC: s.read(n, "address"), MTU: mtu, Addrs: []string{},
		}
		dev := n
		if t, err := os.Readlink(filepath.Join(s.SysDir, "class/net", n, "master")); err == nil {
			dev = filepath.Base(t) // a bridged port's addresses are on the bridge
		}
		if ifc, err := net.InterfaceByName(dev); err == nil {
			addrs, _ := ifc.Addrs()
			var v4, v6 []string
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok {
					if ipn.IP.To4() != nil {
						v4 = append(v4, ipn.String())
					} else {
						v6 = append(v6, ipn.String())
					}
				}
			}
			it.Addrs = append(v4, v6...)
		}
		out = append(out, it)
	}
	return out, nil
}
