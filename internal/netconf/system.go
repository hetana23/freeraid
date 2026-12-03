package netconf

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SysDir is /sys (tests use a copy).
var SysDir = "/sys"

// SystemLinks lists the physical Ethernet interfaces.
func SystemLinks() []Link {
	entries, _ := os.ReadDir(filepath.Join(SysDir, "class/net"))
	var out []Link
	for _, e := range entries {
		dir := filepath.Join(SysDir, "class/net", e.Name())
		if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
			continue // virtual: lo, docker0, veth, bridges
		}
		if t, _ := os.ReadFile(filepath.Join(dir, "type")); strings.TrimSpace(string(t)) != "1" {
			continue // not Ethernet
		}
		l := Link{Name: e.Name(), Addrs: []string{}}
		mac, _ := os.ReadFile(filepath.Join(dir, "address"))
		if p, err := os.ReadFile(filepath.Join(dir, "bonding_slave/perm_hwaddr")); err == nil {
			mac = p // joined ports share one address; this is the port's own
		}
		l.MAC = strings.TrimSpace(string(mac))
		st, _ := os.ReadFile(filepath.Join(dir, "operstate"))
		l.Up = strings.TrimSpace(string(st)) == "up"
		if sp, err := os.ReadFile(filepath.Join(dir, "speed")); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(string(sp))); err == nil && n > 0 {
				l.Speed = n
			}
		}
		if t, err := os.Readlink(filepath.Join(dir, "master")); err == nil {
			l.Master = filepath.Base(t)
		}
		if ifc, err := net.InterfaceByName(cmp.Or(l.Master, l.Name)); err == nil {
			addrs, _ := ifc.Addrs()
			var v4, v6 []string
			for _, a := range addrs {
				if ipn, ok := a.(*net.IPNet); ok {
					if ipn.IP.To4() != nil {
						v4 = append(v4, ipn.String())
					} else if !ipn.IP.IsLinkLocalUnicast() {
						v6 = append(v6, ipn.String())
					}
				}
			}
			l.Addrs = append(append(l.Addrs, v4...), v6...) // never nil: the UI reads a list
		}
		out = append(out, l)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out
}

// SystemDNS reads the upstream servers systemd-resolved uses.
func SystemDNS() []string {
	return nameservers("/run/systemd/resolve/resolv.conf")
}

func nameservers(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return []string{}
	}
	defer f.Close()
	out := []string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fs := strings.Fields(sc.Text()); len(fs) >= 2 && fs[0] == "nameserver" {
			out = append(out, fs[1])
		}
	}
	return out
}

// SystemGateways reads the IPv4 default route per interface.
func SystemGateways() map[string]string {
	return gateways("/proc/net/route")
}

func gateways(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Scan() // header
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) < 3 || fs[1] != "00000000" {
			continue
		}
		b, err := hex.DecodeString(fs[2])
		if err != nil || len(b) != 4 {
			continue
		}
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, binary.LittleEndian.Uint32(b))
		if _, seen := out[fs[0]]; !seen {
			out[fs[0]] = ip.String()
		}
	}
	return out
}

// LANAddress is the private IPv4 address of the default route's port (nil
// without one). Connecting a UDP socket sends nothing.
func LANAddress() net.IP {
	c, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return nil
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP.IsPrivate() {
		return a.IP
	}
	return nil
}
