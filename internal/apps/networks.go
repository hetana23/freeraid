package apps

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"

	"github.com/freeraid/freeraid/internal/config"
)

// Networks apps can join besides their own (docs/ko/design-docker.md §4):
//
//   - SharedNetwork: a bridge every app may join, where apps find each other
//     by container name (an app in another app's network, a reverse proxy).
//   - LANNetwork: Unraid's br0. The app takes its own address on the home
//     network (macvlan on one of the NAS's ports), set in the Docker
//     settings. It is reached at that address on every port, without the
//     NAS's firewall, and the NAS itself cannot reach it (macvlan).
const (
	SharedNetwork = "freeraid"
	LANNetwork    = "lan"
)

const managedLabel = "org.freeraid.managed"

// ensureNetworks makes the networks match the settings. A LAN network in
// use is not changed under its apps.
func (m *Manager) ensureNetworks(ctx context.Context) error {
	nets, err := m.Engine.Networks(ctx)
	if err != nil {
		return err
	}
	find := func(name string) *Network {
		for i := range nets {
			if nets[i].Name == name {
				return &nets[i]
			}
		}
		return nil
	}
	if find(SharedNetwork) == nil {
		if err := m.Engine.CreateNetwork(ctx, NetworkSpec{Name: SharedNetwork, Driver: "bridge", Labels: map[string]string{managedLabel: "1"}}); err != nil {
			return err
		}
	}
	m.mu.Lock()
	want := m.cfg.LAN
	m.mu.Unlock()
	have := find(LANNetwork)
	if have != nil && want != nil && sameLAN(*have, *want) {
		return nil
	}
	if have != nil {
		if len(have.Containers) > 0 {
			return fmt.Errorf("LAN 네트워크를 쓰는 앱이 켜져 있어 설정을 바꾸지 않았습니다 — 그 앱들을 멈춘 뒤 다시 저장하세요")
		}
		if err := m.Engine.RemoveNetwork(ctx, LANNetwork); err != nil {
			return err
		}
	}
	if want == nil {
		return nil
	}
	spec := NetworkSpec{Name: LANNetwork, Driver: "macvlan", Options: map[string]string{"parent": want.Parent}, Labels: map[string]string{managedLabel: "1"}}
	spec.IPAM = &struct {
		Config []IPAMConfig `json:"Config"`
	}{Config: []IPAMConfig{{Subnet: want.Subnet, Gateway: want.Gateway, IPRange: want.Range}}}
	return m.Engine.CreateNetwork(ctx, spec)
}

func sameLAN(n Network, l config.AppsLAN) bool {
	return n.Driver == "macvlan" && n.Options["parent"] == l.Parent && len(n.IPAM.Config) == 1 &&
		n.IPAM.Config[0] == (IPAMConfig{Subnet: l.Subnet, Gateway: l.Gateway, IPRange: l.Range})
}

// lanAddresses are the LAN addresses the apps other than app have taken.
func (m *Manager) lanAddresses(except string) map[string]string {
	out := map[string]string{}
	for _, n := range m.Names() {
		if n == except {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(m.appDir(n), "compose.yaml"))
		for _, ip := range analyze(string(data)).LAN {
			out[ip] = n
		}
	}
	return out
}

// LANTaken lists the LAN addresses apps use, for the form's next free one.
func (m *Manager) LANTaken() []string {
	out := []string{}
	for ip := range m.lanAddresses("") {
		out = append(out, ip)
	}
	slices.Sort(out)
	return out
}

// checkNetworks: the LAN network is set up, and its addresses are in its
// range and free.
func (m *Manager) checkNetworks(app string, r *Report) {
	if !r.UsesLAN {
		return
	}
	m.mu.Lock()
	lan := m.cfg.LAN
	m.mu.Unlock()
	if lan == nil {
		r.Errors = append(r.Errors, "LAN 에 직접 연결하려면 먼저 Docker 설정에서 \"LAN 에 직접 연결\" 을 켜세요")
		return
	}
	rng, _ := netip.ParsePrefix(lan.Range)
	taken := m.lanAddresses(app)
	for _, s := range r.LAN {
		ip, err := netip.ParseAddr(s)
		switch {
		case err != nil:
			r.Errors = append(r.Errors, fmt.Sprintf("LAN 주소 %q 를 알 수 없습니다", s))
		case !rng.Contains(ip):
			r.Errors = append(r.Errors, fmt.Sprintf("LAN 주소 %s 는 앱용 범위(%s) 밖입니다", s, lan.Range))
		case taken[s] != "":
			r.Errors = append(r.Errors, fmt.Sprintf("LAN 주소 %s 는 다른 앱(%s)이 씁니다", s, taken[s]))
		}
	}
	r.Warnings = append(r.Warnings, "앱이 공유기에서 자기 주소를 받습니다: 집 안의 모든 기기가 앱의 모든 포트에 바로 접속하고(NAS 방화벽을 거치지 않음), NAS 자신과 NAS 의 다른 앱에서는 그 주소로 접속할 수 없습니다")
}
