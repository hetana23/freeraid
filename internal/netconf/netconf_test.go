package netconf

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/sysexec"
)

const mac = "00:15:5d:01:02:03"

func TestRender(t *testing.T) {
	f := Render(config.NetworkConfig{Interfaces: []config.InterfaceConfig{
		{MAC: "00:15:5D:01:02:03", Mode: "static", Address: "192.168.0.50/24", Gateway: "192.168.0.1", DNS: []string{"192.168.0.1", "1.1.1.1"}, MTU: 9000},
		{MAC: "00:15:5d:aa:bb:cc", Mode: "dhcp", DNS: []string{"9.9.9.9"}},
	}})
	s := f["10-freeraid-00155d010203.network"]
	for _, want := range []string{"MACAddress=00:15:5d:01:02:03", "MTUBytes=9000", "Address=192.168.0.50/24", "Gateway=192.168.0.1", "DNS=192.168.0.1\nDNS=1.1.1.1"} {
		if !strings.Contains(s, want) {
			t.Errorf("static: missing %q in\n%s", want, s)
		}
	}
	d := f["10-freeraid-00155daabbcc.network"]
	for _, want := range []string{"DHCP=yes", "DNS=9.9.9.9", "ClientIdentifier=mac", "UseDNS=no"} {
		if !strings.Contains(d, want) {
			t.Errorf("dhcp: missing %q in\n%s", want, d)
		}
	}
}

func TestGatewaysAndDNS(t *testing.T) {
	dir := t.TempDir()
	route := "Iface\tDestination\tGateway \tFlags\nenp3s0\t00000000\t0100A8C0\t0003\nenp3s0\t0000A8C0\t00000000\t0001\n"
	os.WriteFile(filepath.Join(dir, "route"), []byte(route), 0o644)
	if g := gateways(filepath.Join(dir, "route")); g["enp3s0"] != "192.168.0.1" {
		t.Errorf("gateways %v", g)
	}
	os.WriteFile(filepath.Join(dir, "resolv"), []byte("# x\nnameserver 192.168.0.1\nnameserver 1.1.1.1\nsearch lan\n"), 0o644)
	if d := nameservers(filepath.Join(dir, "resolv")); strings.Join(d, ",") != "192.168.0.1,1.1.1.1" {
		t.Errorf("dns %v", d)
	}
}

type env struct {
	m     *Manager
	mu    sync.Mutex
	calls []string
	ping  bool // something answers ping
	cfg   string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{cfg: filepath.Join(t.TempDir(), "freeraid.yaml")}
	if err := config.Save(e.cfg, config.Default()); err != nil {
		t.Fatal(err)
	}
	m := New(config.NetworkConfig{}, e.cfg, true)
	m.Dir = filepath.Join(t.TempDir(), "network")
	m.Window = time.Hour
	m.ApplyDelay = 0
	m.Links = func() []Link {
		return []Link{{Name: "enp3s0", MAC: mac, Up: true, Addrs: []string{"192.168.0.23/24"}}}
	}
	m.DNS = func() []string { return []string{"192.168.0.1"} }
	m.Gateways = func() map[string]string { return map[string]string{"enp3s0": "192.168.0.1"} }
	m.Hostname = func() string { return "mynas" }
	m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		e.mu.Lock()
		e.calls = append(e.calls, name+" "+strings.Join(args, " "))
		e.mu.Unlock()
		if name == "ping" && !e.ping {
			return sysexec.Result{ExitCode: 1}, nil
		}
		return sysexec.Result{}, nil
	}
	e.m = m
	return e
}

func (e *env) waitCall(t *testing.T, want string) {
	t.Helper()
	for i := 0; i < 200; i++ {
		e.mu.Lock()
		got := strings.Join(e.calls, "\n")
		e.mu.Unlock()
		if strings.Contains(got, want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no call %q in %v", want, e.calls)
}

var static = config.InterfaceConfig{MAC: mac, Mode: "static", Address: "192.168.0.50/24", Gateway: "192.168.0.1", DNS: []string{"192.168.0.1"}}

func TestApplyRevertsWithoutConfirmation(t *testing.T) {
	e := newEnv(t)
	e.m.Window = 50 * time.Millisecond
	reverted := make(chan string, 1)
	e.m.Notify = func(_, msg string) { reverted <- msg }
	p, err := e.m.Apply(context.Background(), static)
	if err != nil {
		t.Fatal(err)
	}
	if p.URLs[0] != "https://192.168.0.50/confirm?token="+p.Token || !strings.HasSuffix(p.URLs[1], "mynas.local/confirm?token="+p.Token) {
		t.Errorf("urls %v", p.URLs)
	}
	e.waitCall(t, "networkctl reconfigure enp3s0")
	if _, err := os.Stat(filepath.Join(e.m.Dir, FileName(mac))); err != nil {
		t.Error("the new file must be in place while waiting")
	}
	select {
	case <-reverted:
	case <-time.After(2 * time.Second):
		t.Fatal("no revert")
	}
	if _, err := os.Stat(filepath.Join(e.m.Dir, FileName(mac))); !os.IsNotExist(err) {
		t.Error("revert must remove the file (back to DHCP)")
	}
	saved, _ := config.Load(e.cfg, false)
	if len(saved.System.Network.Interfaces) != 0 {
		t.Error("nothing may be saved without a confirmation")
	}
	if err := e.m.Confirm(p.Token); !errors.Is(err, ErrBadToken) {
		t.Errorf("confirm after revert: %v", err)
	}
	if o, ok := e.m.OutcomeOf(p.Token); !ok || o.State != "reverted" || o.Why == "" {
		t.Errorf("outcome after the window: %+v %v", o, ok)
	}
}

func TestApplyConfirmSaves(t *testing.T) {
	e := newEnv(t)
	p, err := e.m.Apply(context.Background(), static)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Apply(context.Background(), static); err == nil {
		t.Error("a second change while one waits must be refused")
	}
	if st := e.m.Status(); st.Pending == nil || st.Links[0].Config.Mode != "static" {
		t.Errorf("status %+v", st)
	}
	// after a reload the settings page confirms with what Status gives
	if c := e.m.Status().Change; c == nil || c.Token != p.Token || c.MAC != mac || len(c.URLs) == 0 {
		t.Errorf("status change %+v", c)
	}
	if _, ok := e.m.OutcomeOf(p.Token); ok {
		t.Error("no outcome while it waits")
	}
	if err := e.m.Confirm("wrong"); !errors.Is(err, ErrBadToken) {
		t.Error("wrong token")
	}
	if err := e.m.Confirm(p.Token); err != nil {
		t.Fatal(err)
	}
	saved, _ := config.Load(e.cfg, false)
	if n := saved.System.Network.Interfaces; len(n) != 1 || n[0].Address != "192.168.0.50/24" {
		t.Errorf("saved %+v", saved.System.Network)
	}
	if st := e.m.Status(); st.Pending != nil || st.Change != nil || st.Links[0].Config.Address != "192.168.0.50/24" {
		t.Errorf("status after confirm %+v", st)
	}
	// a tab still polling with the token learns it was confirmed, not reverted
	if o, ok := e.m.OutcomeOf(p.Token); !ok || o.State != "confirmed" {
		t.Errorf("outcome after confirm: %+v %v", o, ok)
	}
	// Back to DHCP: the entry goes away entirely.
	p, _ = e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac, Mode: "dhcp"})
	if p.URLs[0] != "https://192.168.0.23/confirm?token="+p.Token {
		t.Errorf("dhcp urls %v", p.URLs)
	}
	e.m.Confirm(p.Token)
	saved, _ = config.Load(e.cfg, false)
	if len(saved.System.Network.Interfaces) != 0 {
		t.Errorf("dhcp without changes is not stored: %+v", saved.System.Network)
	}
}

func TestApplyRefusals(t *testing.T) {
	e := newEnv(t)
	e.ping = true
	var r *RefusedError
	if _, err := e.m.Apply(context.Background(), static); !errors.As(err, &r) || !strings.Contains(r.Reason, "다른 기기") {
		t.Errorf("address in use: %v", err)
	}
	e.ping = false
	bad := static
	bad.Gateway = "10.0.0.1"
	if _, err := e.m.Apply(context.Background(), bad); !errors.As(err, &r) {
		t.Errorf("bad gateway: %v", err)
	}
	unknown := static
	unknown.MAC = "00:00:00:00:00:01"
	if _, err := e.m.Apply(context.Background(), unknown); !errors.As(err, &r) {
		t.Errorf("unknown interface: %v", err)
	}
	e.m.Writable = false
	if _, err := e.m.Apply(context.Background(), static); !errors.As(err, &r) {
		t.Errorf("not writable: %v", err)
	}
}

func TestCancelRevertsNow(t *testing.T) {
	e := newEnv(t)
	p, _ := e.m.Apply(context.Background(), static)
	e.waitCall(t, "networkctl reconfigure")
	if err := e.m.Cancel(p.Token); err != nil {
		t.Fatal(err)
	}
	if e.m.Status().Pending != nil {
		t.Error("still pending")
	}
}

func TestTwoPorts(t *testing.T) {
	e := newEnv(t)
	e.m.Links = func() []Link {
		return []Link{
			{Name: "enp3s0", MAC: mac, Up: true, Addrs: []string{"192.168.0.23/24"}},
			{Name: "enp4s0", MAC: "00:15:5d:01:02:04", Up: true, Addrs: []string{"192.168.0.24/24"}},
		}
	}
	if w := e.m.Status().Warnings; len(w) != 1 || !strings.Contains(w[0], "같은 대역") {
		t.Errorf("warnings %v", w)
	}
	// Port 2 into port 1's subnet: refused.
	var r *RefusedError
	same := config.InterfaceConfig{MAC: "00:15:5d:01:02:04", Mode: "static", Address: "192.168.0.60/24", DNS: []string{"192.168.0.1"}}
	if _, err := e.m.Apply(context.Background(), same); !errors.As(err, &r) || !strings.Contains(r.Reason, "enp3s0") {
		t.Errorf("same subnet: %v", err)
	}
	// Another subnet: fine; port 1's address is offered for confirming.
	other := config.InterfaceConfig{MAC: "00:15:5d:01:02:04", Mode: "static", Address: "10.10.0.5/24", DNS: []string{"192.168.0.1"}}
	p, err := e.m.Apply(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.URLs) < 2 || !strings.HasPrefix(p.URLs[0], "https://10.10.0.5/") || !strings.HasPrefix(p.URLs[1], "https://192.168.0.23/") {
		t.Errorf("urls %v", p.URLs)
	}
	e.waitCall(t, "networkctl reconfigure enp4s0")
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.Contains(strings.Join(e.calls, "\n"), "reconfigure enp3s0") {
		t.Errorf("port 1 must not be touched when port 2 changes: %v", e.calls)
	}
}

func TestBridge(t *testing.T) {
	e := newEnv(t)
	br := BridgeName(mac)
	c := static
	c.Bridge = true
	f := Render(config.NetworkConfig{Interfaces: []config.InterfaceConfig{c}})
	if len(f) != 3 || !strings.Contains(f[FileName(mac)], "Bridge="+br) || !strings.Contains(f[FileName(mac)], "Type=ether") {
		t.Fatalf("%v", f)
	}
	b := f["10-freeraid-00155d010203-bridge.network"]
	if !strings.Contains(b, "Name="+br) || !strings.Contains(b, "Address=192.168.0.50/24") || strings.Contains(f[FileName(mac)], "192.168") {
		t.Errorf("the address moves to the bridge: %v", f)
	}
	p, err := e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac, Mode: "dhcp", Bridge: true})
	if err != nil {
		t.Fatal(err)
	}
	e.waitCall(t, "networkctl reconfigure enp3s0 "+br)
	if err := e.m.Confirm(p.Token); err != nil {
		t.Fatal(err)
	}
	// Off again: the files and the device go.
	e.m.Links = func() []Link { return []Link{{Name: "enp3s0", MAC: mac, Master: br}} }
	if _, err := e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac, Mode: "dhcp"}); err != nil {
		t.Fatal(err)
	}
	e.waitCall(t, "networkctl delete "+br)
	if l, _ := filepath.Glob(filepath.Join(e.m.Dir, "*")); len(l) != 0 {
		t.Errorf("left over: %v", l)
	}
}

func TestWake(t *testing.T) {
	e := newEnv(t)
	on := map[string]bool{}
	e.m.WakeSupported = func(i string) bool { return i == "enp3s0" }
	e.m.SetWake = func(i string, v bool) error { on[i] = v; return nil }
	if err := e.m.SaveWake(true); err != nil {
		t.Fatal(err)
	}
	c, _ := config.Load(e.cfg, false)
	if w := e.m.Wake(); !w.Enabled || len(w.MACs) != 1 || !on["enp3s0"] || !c.System.WakeOnLAN {
		t.Errorf("%+v %v %v", w, on, c.System.WakeOnLAN)
	}
	if err := wol("no-such-port", &wolInfo{cmd: ethtoolGWOL}); err == nil {
		t.Error("the ioctl must report a missing port")
	}
}

func TestBond(t *testing.T) {
	e := newEnv(t)
	const mac2 = "00:15:5d:01:02:04"
	b := BondName(mac)
	joined := false
	e.m.Links = func() []Link {
		a, c := Link{Name: "enp3s0", MAC: mac, Addrs: []string{"192.168.0.23/24"}}, Link{Name: "enp4s0", MAC: mac2, Addrs: []string{"192.168.0.24/24"}}
		if joined {
			c.Addrs = a.Addrs // the bond has the main port's address
		}
		if joined {
			a.Master, c.Master = b, b
		}
		return []Link{a, c}
	}
	p, err := e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac2, Mode: "dhcp", Bond: mac})
	if err != nil {
		t.Fatal(err)
	}
	// the joining port's own address goes away: only the main port's is offered
	if p.URLs[0] != "https://192.168.0.23/confirm?token="+p.Token || slices.ContainsFunc(p.URLs, func(u string) bool { return strings.Contains(u, "192.168.0.24") }) {
		t.Errorf("bond confirm urls %v", p.URLs)
	}
	e.waitCall(t, "networkctl reconfigure enp3s0 "+b+" enp4s0")
	if err := e.m.Confirm(p.Token); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"10-freeraid-00155d010203-bond.netdev":  "MACAddress=" + mac,
		"10-freeraid-00155d010203-bond.network": "DHCP=yes",
		"10-freeraid-00155d010203.network":      "PrimarySlave=yes",
		"10-freeraid-00155d010204.network":      "PermanentMACAddress=" + mac2,
	} {
		if s, _ := os.ReadFile(filepath.Join(e.m.Dir, file)); !strings.Contains(string(s), want) {
			t.Errorf("%s: no %q in\n%s", file, want, s)
		}
	}
	joined = true
	if w := e.m.Status().Warnings; len(w) != 0 {
		t.Errorf("joined ports share a subnet on purpose: %v", w)
	}
	// The main port cannot also be given to VMs.
	var r *RefusedError
	if _, err := e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac, Mode: "dhcp", Bridge: true}); !errors.As(err, &r) {
		t.Errorf("bridge on a bond: %v", err)
	}
	// Apart again: the bond goes before the ports are set up.
	if _, err := e.m.Apply(context.Background(), config.InterfaceConfig{MAC: mac2, Mode: "dhcp"}); err != nil {
		t.Fatal(err)
	}
	e.waitCall(t, "networkctl delete "+b)
	e.waitCall(t, "networkctl reconfigure enp3s0 enp4s0")
	if l, _ := filepath.Glob(filepath.Join(e.m.Dir, "*")); len(l) != 0 {
		t.Errorf("left over: %v", l)
	}
}
