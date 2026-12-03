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
	for _, w := range []string{"hv_stimer", "secboot", "tpm-crb", "ide-hd", "e1000e", "win.iso"} {
		if !strings.Contains(s, w) {
			t.Errorf("windows: no %q", w)
		}
	}
	os.WriteFile(filepath.Join(e.p.ISOs, "virtio-win-0.1.iso"), nil, 0o644)
	win.Virtio = true
	if s := strings.Join(e.m.args(win, e.p), " "); !strings.Contains(s, "virtio-win-0.1.iso") || !strings.Contains(s, "virtio-blk") {
		t.Error("windows with drivers")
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
