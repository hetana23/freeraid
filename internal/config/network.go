package config

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// NetworkConfig: per-interface addressing (docs/ko/design-settings.md §5).
// An interface not listed uses DHCP (the image's default network file).
type NetworkConfig struct {
	Interfaces []InterfaceConfig `yaml:"interfaces,omitempty"`
}

// InterfaceConfig addresses one interface, matched by MAC so a renamed
// interface (kernel or firmware update) keeps its settings.
type InterfaceConfig struct {
	MAC     string   `yaml:"mac" json:"mac"`
	Mode    string   `yaml:"mode" json:"mode"`                 // dhcp | static
	Address string   `yaml:"address,omitempty" json:"address"` // static: 192.168.1.50/24
	Gateway string   `yaml:"gateway,omitempty" json:"gateway"`
	DNS     []string `yaml:"dns,omitempty" json:"dns"` // static: required; dhcp: replaces the router's
	MTU     int      `yaml:"mtu,omitempty" json:"mtu"`
	// Bridge lets VMs use this port like a switch: each gets its own address
	// from the router. The NAS's address moves to the bridge.
	Bridge bool `yaml:"bridge,omitempty" json:"bridge"`
	// Bond is the MAC of the port this one backs up: both act as one port
	// with that port's settings, and either cable may be unplugged.
	Bond string `yaml:"bond,omitempty" json:"bond"`
}

var macRE = regexp.MustCompile(`^([0-9a-f]{2}:){5}[0-9a-f]{2}$`)

// Validate checks the section; every value ends up in a networkd file.
func (n NetworkConfig) Validate() error {
	seen := map[string]bool{}
	var nets []*net.IPNet
	gateways := 0
	for _, i := range n.Interfaces {
		mac := strings.ToLower(i.MAC)
		if !macRE.MatchString(mac) {
			return fmt.Errorf("network: MAC %q is not like 00:11:22:33:44:55", i.MAC)
		}
		if seen[mac] {
			return fmt.Errorf("network: %s is listed twice", mac)
		}
		seen[mac] = true
		if i.MTU != 0 && (i.MTU < 576 || i.MTU > 9216) {
			return fmt.Errorf("network: MTU must be 576–9216, got %d", i.MTU)
		}
		for _, d := range i.DNS {
			if net.ParseIP(d) == nil {
				return fmt.Errorf("network: DNS %q is not an IP address", d)
			}
		}
		switch i.Mode {
		case "dhcp":
			if i.Address != "" || i.Gateway != "" {
				return fmt.Errorf("network: %s uses DHCP, address and gateway come from the router", mac)
			}
		case "static":
			ip, subnet, err := net.ParseCIDR(i.Address)
			if err != nil || ip.To4() == nil {
				return fmt.Errorf("network: address %q is not like 192.168.1.50/24", i.Address)
			}
			if ones, _ := subnet.Mask.Size(); ones < 8 || ones > 30 {
				return fmt.Errorf("network: subnet /%d is not usable for a NAS (8–30)", ones)
			}
			if ip.Equal(subnet.IP) || ip.Equal(broadcast(subnet)) {
				return fmt.Errorf("network: %s is the network or broadcast address of %s", ip, subnet)
			}
			if i.Gateway != "" {
				gw := net.ParseIP(i.Gateway)
				if gw == nil || !subnet.Contains(gw) {
					return fmt.Errorf("network: gateway %q is not in %s", i.Gateway, subnet)
				}
				if gw.Equal(ip) {
					return fmt.Errorf("network: the gateway cannot be the NAS's own address")
				}
			}
			if len(i.DNS) == 0 {
				return fmt.Errorf("network: a static address needs at least one DNS server")
			}
			// Two ports in one subnet: replies leave by either port and
			// connections break (ARP flux).
			for _, o := range nets {
				if o.Contains(subnet.IP) || subnet.Contains(o.IP) {
					return fmt.Errorf("network: two ports in the same subnet (%s, %s) — use one, or different subnets", o, subnet)
				}
			}
			nets = append(nets, subnet)
			if i.Gateway != "" {
				gateways++
			}
		default:
			return fmt.Errorf("network: mode %q is not dhcp or static", i.Mode)
		}
	}
	for _, i := range n.Interfaces {
		if i.Bond == "" {
			continue
		}
		main := strings.ToLower(i.Bond)
		if !macRE.MatchString(main) || main == strings.ToLower(i.MAC) {
			return fmt.Errorf("network: bond %q is not another port's MAC", i.Bond)
		}
		if i.Bridge || i.Mode != "dhcp" || len(i.DNS) > 0 || i.MTU != 0 {
			return fmt.Errorf("network: %s is joined to another port and has no settings of its own", i.MAC)
		}
		for _, o := range n.Interfaces {
			if strings.ToLower(o.MAC) == main && (o.Bond != "" || o.Bridge) {
				return fmt.Errorf("network: 묶을 포트가 이미 다른 포트와 묶였거나 가상 머신에 직접 연결돼 있습니다 — 먼저 끄세요")
			}
		}
	}
	if gateways > 1 {
		return fmt.Errorf("network: only one port can have the default gateway (the internet goes out one way)")
	}
	return nil
}

func broadcast(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	out := make(net.IP, 4)
	for i := range out {
		out[i] = ip[i] | ^n.Mask[i]
	}
	return out
}
