package firewall

import (
	"context"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/sysexec"
)

func TestRenderDefault(t *testing.T) {
	s, err := Render(nil, Ports{TCP: []int{443, 80, 445, 80}, UDP: []int{5353}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"add table inet freeraid\ndelete table inet freeraid\ntable inet freeraid {",
		"policy drop;",
		"elements = { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 }",
		"elements = { fc00::/7, fe80::/10 }",
		"ip saddr @lan4 jump lan",
		"tcp dport { 80, 443, 445 } accept",
		"udp dport { 5353 } accept",
		// Docker-published ports: LAN only.
		"ct status dnat ip saddr @lan4 accept\n\t\tct status dnat ip6 saddr @lan6 accept\n\t\tct status dnat drop",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	// Services are only reachable through the lan chain.
	input := s[strings.Index(s, "chain input"):strings.Index(s, "chain forward")]
	if strings.Contains(input, "dport { 22") || strings.Contains(input, "445") {
		t.Errorf("service ports must not be open to everyone:\n%s", input)
	}
}

func TestRenderCustomAndInvalid(t *testing.T) {
	s, err := Render([]string{"10.20.0.0/16"}, Ports{TCP: []int{443}})
	if err != nil || !strings.Contains(s, "elements = { 10.20.0.0/16 }") || strings.Contains(s, "lan6") {
		t.Errorf("custom v4 only: %v\n%s", err, s)
	}
	if _, err := Render([]string{"192.168.1.1"}, Ports{TCP: []int{443}}); err == nil {
		t.Error("an address without a prefix length must be refused")
	}
}

func TestApply(t *testing.T) {
	var got string
	run := func(_ context.Context, in []byte, name string, args ...string) (sysexec.Result, error) {
		got = name + " " + strings.Join(args, " ") + "\n" + string(in)
		return sysexec.Result{}, nil
	}
	if err := Apply(context.Background(), run, true, nil, Ports{TCP: []int{443}}); err != nil || !strings.HasPrefix(got, "nft -f -\nadd table") || !strings.Contains(got, "policy drop") {
		t.Errorf("enable: %v %q", err, got)
	}
	if err := Apply(context.Background(), run, false, nil, Ports{TCP: []int{443}}); err != nil || strings.Contains(got, "policy drop") || !strings.Contains(got, "delete table inet freeraid") {
		t.Errorf("disable: %v %q", err, got)
	}
}
