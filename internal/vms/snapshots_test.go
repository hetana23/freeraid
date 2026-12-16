package vms

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/sysexec"
)

func TestSnapshotsAndClone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fake := e.m.Run
	e.m.Run = func(ctx context.Context, name string, args ...string) (sysexec.Result, error) {
		if name == "cp" { // the real copy
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			return sysexec.Result{Output: out}, err
		}
		return fake(ctx, name, args...)
	}
	v := linux
	v.PCI, v.Autostart = nil, true
	if err := e.m.Create(v); err != nil {
		t.Fatal(err)
	}
	vm := filepath.Join(e.p.Domains, "ubuntu")
	os.WriteFile(filepath.Join(vm, "vars.fd"), []byte("before"), 0o644)
	snap, err := e.m.TakeSnapshot(ctx, "ubuntu", "업데이트 전")
	if err != nil || snap.DiskGB != 20 {
		t.Fatal(snap, err)
	}
	// Later: the disk grew and the variables changed; then back.
	up := v
	up.DiskGB = 30
	if err := e.m.Update(ctx, up); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(vm, "vars.fd"), []byte("after"), 0o644)
	list, _ := e.m.Snapshots("ubuntu")
	if len(list) != 1 || list[0].Label != "업데이트 전" || list[0].DiskGB != 20 {
		t.Fatalf("list: %+v", list)
	}
	if err := e.m.RestoreSnapshot(ctx, "ubuntu", snap.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(vm, "vars.fd")); string(b) != "before" {
		t.Errorf("vars %q", b)
	}
	if got, _ := e.m.Get("ubuntu"); got.DiskGB != 20 {
		t.Errorf("disk size back: %d", got.DiskGB)
	}
	// Only stopped VMs.
	e.up["ubuntu"] = true
	if _, err := e.m.TakeSnapshot(ctx, "ubuntu", ""); err == nil || !strings.Contains(err.Error(), "끈 뒤") {
		t.Errorf("running: %v", err)
	}
	e.up["ubuntu"] = false
	// Clone: new name and MAC, not started with the array, no snapshots.
	if err := e.m.Clone(ctx, "ubuntu", "ubuntu-2"); err != nil {
		t.Fatal(err)
	}
	orig, _ := e.m.Get("ubuntu")
	c, err := e.m.Get("ubuntu-2")
	if err != nil || c.MAC == orig.MAC || c.Autostart || c.DiskGB != 20 {
		t.Errorf("clone %+v %v", c, err)
	}
	if _, err := os.Stat(filepath.Join(e.p.Domains, "ubuntu-2/disk.raw")); err != nil {
		t.Error(err)
	}
	if l, _ := e.m.Snapshots("ubuntu-2"); len(l) != 0 {
		t.Error("snapshots cloned")
	}
	if err := e.m.Clone(ctx, "ubuntu", "ubuntu-2"); err == nil {
		t.Error("cloned onto an existing VM")
	}
	if err := e.m.DeleteSnapshot("ubuntu", snap.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.m.DeleteSnapshot("ubuntu", "../../x"); err != ErrNotFound {
		t.Errorf("bad id: %v", err)
	}
}
