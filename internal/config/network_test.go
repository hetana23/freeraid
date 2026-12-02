package config

import (
	"strings"
	"testing"
)

func TestNetworkValidate(t *testing.T) {
	ok := InterfaceConfig{MAC: "00:15:5D:01:02:03", Mode: "static", Address: "192.168.0.50/24", Gateway: "192.168.0.1", DNS: []string{"192.168.0.1"}}
	if err := (NetworkConfig{Interfaces: []InterfaceConfig{ok}}).Validate(); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		mod  func(*InterfaceConfig)
		want string
	}{
		"bad mac":      {func(i *InterfaceConfig) { i.MAC = "xx" }, "MAC"},
		"no cidr":      {func(i *InterfaceConfig) { i.Address = "192.168.0.50" }, "address"},
		"gw outside":   {func(i *InterfaceConfig) { i.Gateway = "10.0.0.1" }, "not in"},
		"broadcast":    {func(i *InterfaceConfig) { i.Address = "192.168.0.255/24" }, "broadcast"},
		"no dns":       {func(i *InterfaceConfig) { i.DNS = nil }, "DNS"},
		"bad dns":      {func(i *InterfaceConfig) { i.DNS = []string{"one.one"} }, "DNS"},
		"dhcp with ip": {func(i *InterfaceConfig) { i.Mode = "dhcp" }, "DHCP"},
		"mtu":          {func(i *InterfaceConfig) { i.MTU = 100 }, "MTU"},
		"gw is self":   {func(i *InterfaceConfig) { i.Gateway = "192.168.0.50" }, "own"},
		"tiny subnet":  {func(i *InterfaceConfig) { i.Address = "192.168.0.50/31" }, "subnet"},
		"unknown mode": {func(i *InterfaceConfig) { i.Mode = "auto" }, "mode"},
	} {
		i := ok
		tc.mod(&i)
		err := (NetworkConfig{Interfaces: []InterfaceConfig{i}}).Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	dup := NetworkConfig{Interfaces: []InterfaceConfig{ok, ok}}
	if err := dup.Validate(); err == nil {
		t.Error("duplicate MAC")
	}
	dhcpDNS := InterfaceConfig{MAC: "00:15:5d:01:02:03", Mode: "dhcp", DNS: []string{"1.1.1.1"}}
	if err := (NetworkConfig{Interfaces: []InterfaceConfig{dhcpDNS}}).Validate(); err != nil {
		t.Error(err)
	}
}

func TestNetworkTwoPorts(t *testing.T) {
	a := InterfaceConfig{MAC: "00:15:5d:01:02:03", Mode: "static", Address: "192.168.0.50/24", Gateway: "192.168.0.1", DNS: []string{"192.168.0.1"}}
	b := InterfaceConfig{MAC: "00:15:5d:01:02:04", Mode: "static", Address: "10.10.0.5/24", DNS: []string{"192.168.0.1"}}
	if err := (NetworkConfig{Interfaces: []InterfaceConfig{a, b}}).Validate(); err != nil {
		t.Fatal(err)
	}
	same := b
	same.Address = "192.168.0.60/24"
	if err := (NetworkConfig{Interfaces: []InterfaceConfig{a, same}}).Validate(); err == nil || !strings.Contains(err.Error(), "same subnet") {
		t.Errorf("same subnet: %v", err)
	}
	gw := b
	gw.Gateway = "10.10.0.1"
	if err := (NetworkConfig{Interfaces: []InterfaceConfig{a, gw}}).Validate(); err == nil || !strings.Contains(err.Error(), "one port") {
		t.Errorf("two gateways: %v", err)
	}
}
