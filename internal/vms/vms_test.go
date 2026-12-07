package vms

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

	"github.com/freeraid/freeraid/internal/sysexec"
)

type env struct {
	m     *Manager
	p     Paths
	mu    sync.Mutex
	up    map[string]bool
	deaf  bool // ignores the power button
	calls []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{up: map[string]bool{}, p: Paths{Domains: filepath.Join(root, "domains"), ISOs: filepath.Join(root, "isos")}}
	m := New(filepath.Join(root, "vms"), true, func() (Paths, error) { return e.p, nil })
	m.RunDir, m.CPUs, m.StopWait = filepath.Join(root, "run"), 8, 300*time.Millisecond
	m.HasKVM = func() bool { return true }
	m.Free = func() uint64 { return 8 << 30 }
	m.QMP = func(_ context.Context, sock, cmd string) (map[string]any, error) {
		n := filepath.Base(filepath.Dir(sock))
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.up[n] {
			return nil, errors.New("no socket")
		}
		if cmd == "quit" || (cmd == "system_powerdown" && !e.deaf) {
			e.up[n] = false
		}
		return map[string]any{"status": "running"}, nil
	}
	m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		c := name + " " + strings.Join(args, " ")
		e.mu.Lock()
		defer e.mu.Unlock()
		e.calls = append(e.calls, c)
		if name == "systemctl" && args[0] == "stop" {
			e.up[strings.TrimSuffix(strings.TrimPrefix(args[1], "freeraid-vm-"), ".service")] = false
		}
		return sysexec.Result{}, nil
	}
	e.m = m
	return e
}

var linux = VM{Name: "ubuntu", OS: "linux", CPUs: 2, MemoryMB: 2048, DiskGB: 20}

func TestCreateUpdateDelete(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.m.Create(linux); err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(e.p.Domains, "ubuntu/disk.raw")
	if fi, err := os.Stat(disk); err != nil || fi.Size() != 20<<30 {
		t.Fatalf("disk %v", err)
	}
	v, err := e.m.Get("ubuntu")
	if err != nil || !strings.HasPrefix(v.MAC, "52:54:00:") || !v.Virtio {
		t.Errorf("%+v %v", v, err)
	}
	up := linux
	up.DiskGB, up.CPUs, up.OS = 30, 4, "windows"
	if err := e.m.Update(ctx, up); err != nil {
		t.Fatal(err)
	}
	if w, _ := e.m.Get("ubuntu"); w.MAC != v.MAC || w.CPUs != 4 || w.OS != "linux" {
		t.Errorf("MAC and OS stay: %+v", w)
	}
	if fi, _ := os.Stat(disk); fi.Size() != 30<<30 {
		t.Error("grow")
	}
	var r *RefusedError
	if err := e.m.Update(ctx, linux); !errors.As(err, &r) {
		t.Errorf("shrink: %v", err)
	}
	e.up["ubuntu"] = true
	if e.m.Delete(ctx, "ubuntu", true) == nil || e.m.Update(ctx, up) == nil {
		t.Error("a running VM cannot be changed or deleted")
	}
	e.up["ubuntu"] = false
	if err := e.m.Delete(ctx, "ubuntu", false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(disk); err != nil {
		t.Error("the disk stays unless asked")
	}
	if err := e.m.Create(linux); !errors.As(err, &r) {
		t.Errorf("an old disk must not be overwritten: %v", err)
	}
}

func TestRefusals(t *testing.T) {
	e := newEnv(t)
	for n, f := range map[string]func(*VM){
		"name": func(v *VM) { v.Name = "../x" }, "comma": func(v *VM) { v.Name = "a,b" }, "cpus": func(v *VM) { v.CPUs = 9 },
		"iso": func(v *VM) { v.ISO = "none.iso" }, "iso path": func(v *VM) { v.ISO = "../a.iso" }, "os": func(v *VM) { v.OS = "" },
	} {
		v := linux
		f(&v)
		var r *RefusedError
		if err := e.m.Create(v); !errors.As(err, &r) {
			t.Errorf("%s: %v", n, err)
		}
	}
	if _, err := e.m.ISOPath("x,readonly=off.iso"); err == nil {
		t.Error("a comma in a file name would add QEMU options")
	}
	e.m.Create(linux)
	e.m.Free = func() uint64 { return 2 << 30 }
	if err := e.m.Start(context.Background(), "ubuntu"); err == nil || !strings.Contains(err.Error(), "메모리") {
		t.Errorf("memory: %v", err)
	}
	if e.m.List(context.Background())[0].Error == "" {
		t.Error("the list shows why it did not start")
	}
}

func TestArgs(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(e.p.ISOs, 0o755)
	os.WriteFile(filepath.Join(e.p.ISOs, "win.iso"), nil, 0o644)
	l := strings.Join(e.m.args(VM{Name: "u", OS: "linux", CPUs: 2, MemoryMB: 512, Virtio: true, MAC: "m"}, e.p), " ")
	for _, w := range []string{"-cpu host ", "virtio-blk-pci,drive=disk0,iothread=io0,bootindex=1", "vhost=on", "cache.direct=on", "OVMF_CODE_4M.fd"} {
		if !strings.Contains(l, w) {
			t.Errorf("linux: no %q", w)
		}
	}
	win := VM{Name: "w", OS: "windows", CPUs: 2, MemoryMB: 4096, ISO: "win.iso"}
	s := strings.Join(e.m.args(win, e.p), " ")
	for _, w := range []string{"hv_stimer", "secboot", "tpm-crb", "ide-hd,drive=disk0,bus=ide.0", "e1000e", "win.iso", "drive=cd0,bus=ide.1"} {
		if !strings.Contains(s, w) {
			t.Errorf("windows: no %q", w)
		}
	}
	os.WriteFile(filepath.Join(e.p.ISOs, "virtio-win-0.1.iso"), nil, 0o644)
	win.Virtio = true
	if s := strings.Join(e.m.args(win, e.p), " "); !strings.Contains(s, "virtio-win-0.1.iso") || !strings.Contains(s, "virtio-blk") ||
		!strings.Contains(s, "drive=cd0,bus=ide.0") || !strings.Contains(s, "drive=cd1,bus=ide.1") {
		t.Error("windows with drivers: each CD on its own port")
	}
}

func TestStopAll(t *testing.T) {
	e := newEnv(t)
	a, b := linux, linux
	b.Name = "stuck"
	e.m.Create(a)
	e.m.Create(b)
	e.up["ubuntu"], e.up["stuck"] = true, true
	e.deaf = true
	if err := e.m.StopAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.up["ubuntu"] || e.up["stuck"] || !slices.ContainsFunc(e.calls, func(c string) bool { return c == "systemctl stop freeraid-vm-stuck.service" }) {
		t.Errorf("a VM that ignores the button is cut off: %v %v", e.up, e.calls)
	}
}

func TestPick(t *testing.T) {
	if c := parseList("0-1,8"); len(c) != 3 || c[2] != 8 {
		t.Error(c)
	}
	all := [][]int{{0, 4}, {1, 5}, {2, 6}, {3, 7}}
	cpus, host, err := pick(all, nil, 4)
	if err != nil || !slices.Equal(cpus, []int{3, 7, 2, 6}) || !slices.Equal(host, []int{0, 4, 1, 5}) {
		t.Errorf("%v %v %v", cpus, host, err)
	}
	cpus, host, err = pick(all, map[int]bool{3: true, 7: true}, 3)
	if err != nil || !slices.Equal(cpus, []int{2, 6, 1}) || !slices.Equal(host, []int{0, 4}) {
		t.Errorf("next VM (the sibling thread of its core stays idle): %v %v %v", cpus, host, err)
	}
	if _, _, err := pick(all, nil, 7); err == nil {
		t.Error("the first core stays with the NAS")
	}
}

// sysfs builds a small PC: a GPU with its audio function in one group, a
// USB controller with the boot stick, an idle and a used network port.
func sysfs(t *testing.T, m *Manager) {
	t.Helper()
	m.Sys = t.TempDir()
	w := func(p, c string) {
		p = filepath.Join(m.Sys, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(c+"\n"), 0o644)
	}
	ln := func(to, from string) {
		p := filepath.Join(m.Sys, from)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(filepath.Join(m.Sys, to), p); err != nil {
			t.Fatal(err)
		}
	}
	for id, x := range map[string][2]string{"0000:01:00.0": {"0x030000", "1"}, "0000:01:00.1": {"0x040300", "1"}, "0000:00:14.0": {"0x0c0330", "2"},
		"0000:02:00.0": {"0x020000", "3"}, "0000:03:00.0": {"0x020000", "4"}, "0000:00:01.0": {"0x060400", "1"}} {
		w("devices/pci/"+id+"/class", x[0])
		ln("devices/pci/"+id, "bus/pci/devices/"+id)
		ln("devices/pci/"+id, "groups/"+x[1]+"/devices/"+id)
		ln("groups/"+x[1], "devices/pci/"+id+"/iommu_group")
	}
	w("devices/pci/0000:00:14.0/usb1/1-1/block/sda/size", "1")
	ln("devices/pci/0000:00:14.0/usb1/1-1/block/sda", "block/sda")
	for n, d := range map[string]string{"1-1": "0781", "1-2": "046d"} {
		w("devices/pci/0000:00:14.0/usb1/"+n+"/idVendor", d)
		w("devices/pci/0000:00:14.0/usb1/"+n+"/idProduct", "c52b")
		ln("devices/pci/0000:00:14.0/usb1/"+n, "bus/usb/devices/"+n)
	}
	for n, x := range map[string][2]string{"eth0": {"0000:02:00.0", "up"}, "eth1": {"0000:03:00.0", "down"}} {
		w("devices/pci/"+x[0]+"/net/"+n+"/operstate", x[1])
		ln("devices/pci/"+x[0]+"/net/"+n, "class/net/"+n)
	}
	m.DiskInUse = func(string) bool { return true }
}

func TestDevices(t *testing.T) {
	e := newEnv(t)
	sysfs(t, e.m)
	got := map[string]Device{}
	d := e.m.Devices()
	for _, x := range slices.Concat(d.PCI, d.USB) {
		got[x.ID] = x
	}
	if len(d.PCI) != 5 || !d.IOMMU {
		t.Errorf("no bridges: %+v", d.PCI)
	}
	for id, free := range map[string]bool{"0000:01:00.0": true, "0000:03:00.0": true, "046d:c52b": true,
		"0000:00:14.0": false, "0000:02:00.0": false, "0781:c52b": false} {
		if (got[id].Blocked == "") != free {
			t.Errorf("%s: %q", id, got[id].Blocked)
		}
	}
	v := linux
	v.PCI = []string{"0000:01:00.0"}
	v.USB = []string{"046d:c52b"}
	if err := e.m.Create(v); err != nil {
		t.Fatal(err)
	}
	s, _ := e.m.Get("ubuntu")
	if !slices.Equal(s.PCI, []string{"0000:01:00.0", "0000:01:00.1"}) {
		t.Errorf("the whole group goes along: %v", s.PCI)
	}
	if a := strings.Join(e.m.args(s, e.p), " "); !strings.Contains(a, "vfio-pci,host=0000:01:00.1,bus=rp1") || !strings.Contains(a, "usb-host,vendorid=0x046d,productid=0xc52b") {
		t.Error(a)
	}
	for _, x := range []VM{{PCI: []string{"0000:00:14.0"}}, {PCI: []string{"0000:02:00.0"}}, {PCI: []string{"0000:01:00.1"}}, {USB: []string{"0781:c52b"}}, {USB: []string{"1111:2222"}}, {PCI: []string{"0000:01:00.0,x=y"}}} {
		o := linux
		o.Name, o.PCI, o.USB = "two", x.PCI, x.USB
		var r *RefusedError
		if err := e.m.Create(o); !errors.As(err, &r) {
			t.Errorf("%v %v: %v", x.PCI, x.USB, err)
		}
	}
}
