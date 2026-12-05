// Package firewall keeps the NAS reachable from the local network only —
// docs/ko/design-auth.md §6. freeraidd loads one nftables table at start
// and after changes; the services also limit themselves (Samba hosts allow,
// sshd Match Address), so this is the second line.
package firewall

import (
	"context"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/freeraid/freeraid/internal/sysexec"
)

// DefaultLAN are the private address ranges allowed by default.
var DefaultLAN = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16",
	"fc00::/7", "fe80::/10",
}

// Ports are open to the allowed networks: those of the services that run.
type Ports struct {
	TCP, UDP []int
	// Forwarded are the ports Docker publishes for containers. The LAN
	// reaches them through the forward chain (DNAT); a container that uses
	// this machine's address instead reaches docker-proxy, which listens
	// here, so the input chain opens them to Docker's bridges.
	ForwardedTCP, ForwardedUDP []int
}

// dockerBridges matches the interfaces of Docker's networks.
const dockerBridges = `iifname { "docker0", "br-*" } `

// Table is the nftables table freeRaid owns.
const Table = "freeraid"

// Validate checks allow-list entries (CIDR networks).
func Validate(allow []string) error {
	for _, a := range allow {
		if _, _, err := net.ParseCIDR(a); err != nil {
			return fmt.Errorf("firewall: %q is not a network like 192.168.0.0/16", a)
		}
	}
	return nil
}

// Render returns the nft script that replaces the freeraid table.
func Render(allow []string, ports Ports) (string, error) {
	if len(allow) == 0 {
		allow = DefaultLAN
	}
	if err := Validate(allow); err != nil {
		return "", err
	}
	var v4, v6 []string
	for _, a := range allow {
		_, n, _ := net.ParseCIDR(a)
		if n.IP.To4() != nil {
			v4 = append(v4, n.String())
		} else {
			v6 = append(v6, n.String())
		}
	}
	// accept is the rule for a port list ("" when empty: nft rejects {}).
	accept := func(prefix, proto string, p []int) string {
		p = slices.Compact(slices.Sorted(slices.Values(p)))
		if len(p) == 0 {
			return ""
		}
		s := make([]string, len(p))
		for i, x := range p {
			s[i] = fmt.Sprint(x)
		}
		return fmt.Sprintf("\t\t%s%s dport { %s } accept\n", prefix, proto, strings.Join(s, ", "))
	}
	var b strings.Builder
	// "add + delete + define" replaces the table in one transaction, so the
	// machine is never without rules and a rerun never fails.
	fmt.Fprintf(&b, "add table inet %s\ndelete table inet %s\ntable inet %s {\n", Table, Table, Table)
	if len(v4) > 0 {
		fmt.Fprintf(&b, "\tset lan4 {\n\t\ttype ipv4_addr\n\t\tflags interval\n\t\telements = { %s }\n\t}\n", strings.Join(v4, ", "))
	}
	if len(v6) > 0 {
		fmt.Fprintf(&b, "\tset lan6 {\n\t\ttype ipv6_addr\n\t\tflags interval\n\t\telements = { %s }\n\t}\n", strings.Join(v6, ", "))
	}
	b.WriteString(`	chain input {
		type filter hook input priority filter; policy drop;
		iif "lo" accept
		ct state established,related accept
		ct state invalid drop
		# IPv6 needs these to work at all (neighbour discovery, path MTU)
		icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-solicit, nd-router-advert, packet-too-big, destination-unreachable, time-exceeded, parameter-problem } accept
		icmp type { destination-unreachable, time-exceeded, parameter-problem } accept
		# DHCP replies (v4 broadcast, v6 link-local)
		udp dport 68 accept
		ip6 saddr fe80::/10 udp dport 546 accept
		# VMs ask this machine for their address
		iifname "vmbr0" udp dport 67 accept
`)
	if len(v4) > 0 {
		b.WriteString("\t\tip saddr @lan4 jump lan\n")
	}
	if len(v6) > 0 {
		b.WriteString("\t\tip6 saddr @lan6 jump lan\n")
	}
	// Docker apps: published ports are DNAT'd to the containers, so their
	// traffic passes the forward hook, not input. Only the LAN may open new
	// connections to them (a router port-forward still reaches nothing);
	// the containers' own outgoing traffic is not DNAT'd and passes.
	b.WriteString(`	}
	chain forward {
		type filter hook forward priority filter; policy accept;
		ct state established,related accept
`)
	if len(v4) > 0 {
		b.WriteString("\t\tct status dnat ip saddr @lan4 accept\n")
	}
	if len(v6) > 0 {
		b.WriteString("\t\tct status dnat ip6 saddr @lan6 accept\n")
	}
	// This machine forwards for containers and VMs, not between its network
	// ports: nobody on the LAN may reach an unpublished port behind it.
	b.WriteString("\t\tct status dnat drop\n\t\tct state new iifname \"en*\" drop\n\t\tct state new iifname \"eth*\" drop\n\t\tct state new iifname \"bond*\" drop\n")
	// VMs attached to a port talk to the LAN through its bridge; that is not forwarding.
	b.WriteString("\t\tct state new iifname \"lan*\" oifname != \"lan*\" drop\n")
	fmt.Fprintf(&b, `	}
	chain lan {
		icmp type echo-request accept
		icmpv6 type echo-request accept
%s%s%s%s	}
}
`, accept("", "tcp", ports.TCP), accept("", "udp", ports.UDP),
		accept(dockerBridges, "tcp", ports.ForwardedTCP), accept(dockerBridges, "udp", ports.ForwardedUDP))
	return b.String(), nil
}

// Apply loads the rules (enabled) or removes the table (disabled).
func Apply(ctx context.Context, runInput func(ctx context.Context, in []byte, name string, args ...string) (sysexec.Result, error), enabled bool, allow []string, ports Ports) error {
	script := fmt.Sprintf("add table inet %s\ndelete table inet %s\n", Table, Table)
	if enabled {
		var err error
		if script, err = Render(allow, ports); err != nil {
			return err
		}
	}
	r, err := runInput(ctx, []byte(script), "nft", "-f", "-")
	if err != nil {
		return err
	}
	if r.ExitCode != 0 {
		return fmt.Errorf("nft: exit %d: %s", r.ExitCode, strings.TrimSpace(string(r.Output)))
	}
	return nil
}
