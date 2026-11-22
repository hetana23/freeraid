package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// formatRunner records commands and plays udev: after "sgdisk --new" it
// creates the partition's by-id link.
type formatRunner struct {
	mu     sync.Mutex
	calls  []string
	byID   string
	failOn string // command name that exits 1
}

func (f *formatRunner) run(_ context.Context, name string, args ...string) (sysexec.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if name == f.failOn {
		return sysexec.Result{ExitCode: 1, Output: []byte("simulated failure")}, nil
	}
	if name == "sgdisk" && strings.HasPrefix(args[0], "--new") {
		dev := args[len(args)-1]
		_ = os.WriteFile(dev+"-part1", nil, 0o644)
	}
	return sysexec.Result{}, nil
}

func createParams(parity []string, data ...string) json.RawMessage {
	b, _ := json.Marshal(CreateParams{Parity: parity, Data: data})
	return b
}

// createEnv reuses the import fixture but removes the partition links of
// the chosen disks, as for brand-new disks.
func createEnv(t *testing.T) (*Backend, string, *formatRunner) {
	t.Helper()
	b, cfgPath, _ := importEnv(t)
	for _, id := range []string{"ata-P", "ata-A", "ata-B"} {
		os.Remove(filepath.Join(b.byIDDir, id+"-part1"))
	}
	fr := &formatRunner{byID: b.byIDDir}
	b.run = fr.run
	return b, cfgPath, fr
}

func TestCreatePlanListsEveryErasedDisk(t *testing.T) {
	b, _, fr := createEnv(t)
	p, err := b.PlanOp(context.Background(), OpCreate, createParams([]string{"ata-P"}, "ata-A", "ata-B"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 3 || p.Destroys[0].Slot != "parity1" || p.Destroys[2].Serial != "B1" {
		t.Fatalf("destroys = %+v", p.Destroys)
	}
	if !p.Steps[0].Destructive || !strings.Contains(p.Steps[0].Title, "ext4") || !strings.Contains(p.Steps[1].Title, "xfs") {
		t.Errorf("steps = %+v", p.Steps)
	}
	if !strings.Contains(strings.Join(p.Warnings, "\n"), "가져오기") {
		t.Errorf("existing filesystems must point to import: %v", p.Warnings)
	}
	if len(fr.calls) != 0 {
		t.Errorf("planning must not run anything: %v", fr.calls)
	}
}

func TestCreateRefusals(t *testing.T) {
	cases := map[string]struct {
		parity []string
		data   []string
		mutate func(*Backend)
		want   string
	}{
		"system disk":      {[]string{"ata-P"}, []string{"usb-boot"}, nil, "부팅/시스템"},
		"mounted":          {[]string{"ata-P"}, []string{"ata-M"}, nil, "/media/usb"},
		"twice":            {[]string{"ata-P"}, []string{"ata-A", "ata-A"}, nil, "두 번"},
		"parity too small": {[]string{"ata-B"}, []string{"ata-A"}, nil, "보다 작음"},
		"usb not writable": {[]string{"ata-P"}, []string{"ata-A"}, func(b *Backend) { b.setup.Writable = false }, "부팅 USB"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, _, _ := createEnv(t)
			if c.mutate != nil {
				c.mutate(b)
			}
			_, err := b.PlanOp(context.Background(), OpCreate, createParams(c.parity, c.data...))
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, c.want)
			}
		})
	}
}

func TestCreateApplyFormatsByIDAndSaves(t *testing.T) {
	b, cfgPath, fr := createEnv(t)
	ctx := context.Background()
	p, err := b.PlanOp(ctx, OpCreate, createParams([]string{"ata-P"}, "ata-A", "ata-B"))
	if err != nil {
		t.Fatal(err)
	}
	p.Params = createParams([]string{"ata-P"}, "ata-A", "ata-B")
	if err := b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	dev := func(id string) string { return filepath.Join(b.byIDDir, id) }
	want := []string{
		"wipefs --all " + dev("ata-P"),
		"sgdisk --zap-all " + dev("ata-P"),
		"sgdisk --new=1:0:0 --typecode=1:8300 --change-name=1:FR-PARITY1 " + dev("ata-P"),
		"udevadm settle",
		"mkfs.ext4 -F -q -m 0 -T largefile4 -L FR-PARITY1 " + dev("ata-P") + "-part1",
	}
	got := strings.Join(fr.calls, "\n")
	if !strings.HasPrefix(got, strings.Join(want, "\n")) {
		t.Errorf("commands:\n%s\nwant prefix:\n%s", got, strings.Join(want, "\n"))
	}
	if !strings.Contains(got, "mkfs.xfs -f -q -L FR-DISK2 "+dev("ata-B")+"-part1") {
		t.Errorf("disk2 not formatted as xfs:\n%s", got)
	}
	if strings.Contains(got, "/dev/sd") {
		t.Errorf("commands must use by-id paths, never sdX:\n%s", got)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil || cfg.Storage.Backend != "snapraid" || cfg.Storage.SnapRAID.Data[1].ID != "ata-B" {
		t.Errorf("config: %v %+v", err, cfg.Storage)
	}
}

func TestCreateAbortsIfDiskBecameBusy(t *testing.T) {
	b, cfgPath, fr := createEnv(t)
	ctx := context.Background()
	p, _ := b.PlanOp(ctx, OpCreate, createParams([]string{"ata-P"}, "ata-A", "ata-B"))
	p.Params = createParams([]string{"ata-P"}, "ata-A", "ata-B")
	// Someone mounts disk2's filesystem between preview and apply.
	l := b.lister.(*staticLister)
	for i := range l.disks {
		if l.disks[i].ID == "ata-B" {
			l.disks[i].Partitions[0].Mountpoints = []string{"/mnt/manual"}
		}
	}
	err := b.ApplyOp(ctx, p, func(storage.Progress) {})
	if err == nil || !strings.Contains(err.Error(), "before touching any disk") {
		t.Fatalf("err = %v", err)
	}
	if len(fr.calls) != 0 {
		t.Errorf("no disk may be touched: %v", fr.calls)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Error("config must not be written")
	}
}

func TestCreateFormatFailureSavesNothing(t *testing.T) {
	b, cfgPath, fr := createEnv(t)
	fr.failOn = "mkfs.xfs"
	ctx := context.Background()
	p, _ := b.PlanOp(ctx, OpCreate, createParams([]string{"ata-P"}, "ata-A"))
	p.Params = createParams([]string{"ata-P"}, "ata-A")
	err := b.ApplyOp(ctx, p, func(storage.Progress) {})
	if err == nil || !strings.Contains(err.Error(), "disk1") || !strings.Contains(err.Error(), "simulated failure") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Error("a half-formatted array must not be saved")
	}
}

// Start small: one data disk, no parity (parity can be added later).
func TestCreateSingleDiskWithoutParity(t *testing.T) {
	b, cfgPath, fr := createEnv(t)
	ctx := context.Background()
	p, err := b.PlanOp(ctx, OpCreate, createParams(nil, "ata-A"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 1 || !strings.Contains(strings.Join(p.Warnings, " "), "패리티 디스크 없이") {
		t.Errorf("plan = %+v", p)
	}
	p.Params = createParams(nil, "ata-A")
	if err := b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(fr.calls, " "), "mkfs.ext4") {
		t.Errorf("no parity disk to format: %v", fr.calls)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil || len(cfg.Storage.SnapRAID.Parity) != 0 || len(cfg.Storage.SnapRAID.Data) != 1 {
		t.Errorf("saved: %v %+v", err, cfg.Storage.SnapRAID)
	}
}

func TestImportSingleDiskWithoutParity(t *testing.T) {
	b, _, _ := importEnv(t)
	p, err := b.PlanOp(context.Background(), OpImport, params(nil, "ata-A"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Warnings[0], "패리티 디스크 없이") || !strings.Contains(p.Steps[3].Title, "패리티 디스크를 추가") {
		t.Errorf("plan = %+v", p)
	}
}
