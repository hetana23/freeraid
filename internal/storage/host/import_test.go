package host

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

type staticLister struct{ disks []storage.Disk }

func (s *staticLister) List(context.Context) ([]storage.Disk, error) { return s.disks, nil }

func part(name, fs string, size uint64, mounts ...string) storage.Partition {
	return storage.Partition{Name: name, Path: "/dev/" + name, FSType: fs, SizeBytes: size, Mountpoints: mounts}
}

// importEnv: boot USB (sda), parity candidate P (8 GB ext4), data A (8 GB xfs),
// B (4 GB xfs), plus troublemakers: N (ntfs), M (mounted), R (no partition), S (small ext4).
func importEnv(t *testing.T) (*Backend, string, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	byID := filepath.Join(dir, "by-id")
	if err := os.Mkdir(byID, 0o755); err != nil {
		t.Fatal(err)
	}
	disks := []storage.Disk{
		{ID: "usb-boot", Name: "sda", System: true, Partitions: []storage.Partition{part("sda1", "vfat", 1e9)}},
		{ID: "ata-P", Name: "sdb", Serial: "P1", SizeBytes: 8e9, Partitions: []storage.Partition{part("sdb1", "ext4", 8e9)}},
		{ID: "ata-A", Name: "sdc", Serial: "A1", SizeBytes: 8e9, Partitions: []storage.Partition{part("sdc1", "xfs", 8e9)}},
		{ID: "ata-B", Name: "sdd", Serial: "B1", SizeBytes: 4e9, Partitions: []storage.Partition{part("sdd1", "xfs", 4e9)}},
		{ID: "ata-N", Name: "sde", Partitions: []storage.Partition{part("sde1", "ntfs", 4e9)}},
		{ID: "ata-M", Name: "sdf", Partitions: []storage.Partition{part("sdf1", "xfs", 4e9, "/media/usb")}},
		{ID: "ata-R", Name: "sdg"},
		{ID: "ata-S", Name: "sdh", Partitions: []storage.Partition{part("sdh1", "ext4", 2e9)}},
	}
	for _, d := range disks {
		if d.ID == "ata-R" {
			continue
		}
		if err := os.WriteFile(filepath.Join(byID, d.ID+"-part1"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b := NewWithLister(&staticLister{disks: disks}, time.Minute)
	b.byIDDir = byID
	cfgPath := filepath.Join(dir, "freeraid.yaml")
	restarts := new(atomic.Int32)
	base := config.Default()
	base.Storage.Backend = "host"
	b.EnableSetup(SetupOptions{ConfigPath: cfgPath, Writable: true, Base: base,
		Restart: func() { restarts.Add(1) }, RestartDelay: time.Millisecond})
	return b, cfgPath, restarts
}

func params(parity []string, data ...string) json.RawMessage {
	b, _ := json.Marshal(ImportParams{Parity: parity, Data: data})
	return b
}

func TestImportPlanAndApply(t *testing.T) {
	b, cfgPath, restarts := importEnv(t)
	ctx := context.Background()
	p, err := b.PlanOp(ctx, OpImport, params([]string{"ata-P"}, "ata-A", "ata-B"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Op != OpImport || len(p.Destroys) != 0 || p.Fingerprint == "" || !strings.Contains(p.Steps[2].Title, "disk2=sdd(xfs") {
		t.Fatalf("plan = %+v", p)
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Fatal("planning must not write anything")
	}

	p.Params = params([]string{"ata-P"}, "ata-A", "ata-B")
	_, report := func() (*[]storage.Progress, func(storage.Progress)) {
		var got []storage.Progress
		return &got, func(p storage.Progress) { got = append(got, p) }
	}()
	if err := b.ApplyOp(ctx, p, report); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil {
		t.Fatal(err)
	}
	sc := cfg.Storage.SnapRAID
	if cfg.Storage.Backend != "snapraid" || sc.Parity[0] != "ata-P" || sc.Data[1].Slot != "disk2" || sc.Data[1].ID != "ata-B" {
		t.Errorf("saved storage = %+v", cfg.Storage)
	}
	time.Sleep(50 * time.Millisecond)
	if restarts.Load() != 1 {
		t.Errorf("restart requested %d times, want 1", restarts.Load())
	}
}

func TestImportRefusals(t *testing.T) {
	cases := map[string]struct {
		parity []string
		data   []string
		want   string
	}{
		"system disk":      {[]string{"ata-P"}, []string{"usb-boot"}, "부팅/시스템"},
		"no partition":     {[]string{"ata-P"}, []string{"ata-R"}, "파티션 1이 없음"},
		"ntfs":             {[]string{"ata-P"}, []string{"ata-N"}, "ntfs"},
		"mounted":          {[]string{"ata-P"}, []string{"ata-M"}, "/media/usb"},
		"parity too small": {[]string{"ata-S"}, []string{"ata-A"}, "보다 작음"},
		"unknown disk":     {[]string{"ata-P"}, []string{"ata-X"}, "찾을 수 없음"},
		"no data":          {[]string{"ata-P"}, nil, "data disk is required"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			b, _, _ := importEnv(t)
			_, err := b.PlanOp(context.Background(), OpImport, params(c.parity, c.data...))
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, c.want)
			}
		})
	}
}

func TestImportNeedsWritableUSB(t *testing.T) {
	b, _, _ := importEnv(t)
	b.setup.Writable = false
	var r *storage.RefusedError
	if _, err := b.PlanOp(context.Background(), OpImport, params([]string{"ata-P"}, "ata-A")); !errors.As(err, &r) {
		t.Errorf("err = %v", err)
	}
}

func TestImportDisabledIsUnknownOp(t *testing.T) {
	b := NewWithLister(&staticLister{}, time.Minute)
	if _, err := b.PlanOp(context.Background(), OpImport, nil); !errors.Is(err, storage.ErrUnknownOp) {
		t.Errorf("err = %v", err)
	}
}
