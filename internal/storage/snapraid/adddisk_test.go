package snapraid

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
	"github.com/freeraid/freeraid/internal/storage/diskprep"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// withoutParity turns the env into an array started with data disks only.
func withoutParity(e *env) {
	c := testConfig()
	c.Parity = nil
	e.b.layout = NewLayout(c)
	e.b.cfg = c.WithDefaults()
}

func TestNoParityArray(t *testing.T) {
	e := newEnv(t)
	withoutParity(e)
	ctx := context.Background()
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.b.confPath); !os.IsNotExist(err) {
		t.Error("no snapraid.conf without parity")
	}
	if strings.Contains(strings.Join(e.run.calls, " "), "parity") {
		t.Errorf("no parity unit expected: %v", e.run.calls)
	}
	e.run.calls = nil
	if err := e.b.Refresh(ctx); err != nil || len(e.run.calls) != 0 {
		t.Errorf("refresh must not call snapraid: err=%v calls=%v", err, e.run.calls)
	}
	e.mountAll()
	a, _ := e.b.Array(ctx)
	if a.ParityMode != storage.ParityNone || a.Protected || a.Snapshot != nil || len(a.Problems) != 1 ||
		!strings.Contains(a.Problems[0], "보호되지 않습니다") {
		t.Errorf("array = %+v", a)
	}
	if err := e.b.Sync(ctx, storage.SyncOptions{}, func(storage.Progress) {}); err == nil || !strings.Contains(err.Error(), "패리티") {
		t.Errorf("sync without parity: %v", err)
	}
}

// addEnv enables layout changes with a recording formatter.
func addEnv(t *testing.T, e *env) (string, *[]string) {
	t.Helper()
	cfgPath := filepath.Join(e.root, "freeraid.yaml")
	var calls []string
	run := func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "sgdisk" && strings.HasPrefix(args[0], "--new") {
			_ = os.WriteFile(args[len(args)-1]+"-part1", nil, 0o644)
		}
		return sysexec.Result{}, nil
	}
	e.b.prep = diskprep.Preparer{Run: run, ByIDDir: e.b.byIDDir}
	e.b.EnableChanges(arrayconf.Options{ConfigPath: cfgPath, Writable: true, Base: config.Default(), RestartDelay: time.Millisecond})
	return cfgPath, &calls
}

func addParams(id, role string) []byte { return []byte(`{"id":"` + id + `","role":"` + role + `"}`) }

func TestAddDataDisk(t *testing.T) {
	e := newEnv(t) // parity 8 GiB; data 7, 6, 5 GiB; spare sdf 2 GiB
	cfgPath, calls := addEnv(t, e)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpAddDisk, addParams("scsi-spare", "data"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 1 || p.Destroys[0].Slot != "disk4" || !p.Steps[0].Destructive {
		t.Fatalf("plan = %+v", p)
	}
	if len(*calls) != 0 {
		t.Fatal("planning must not format")
	}
	p.Params = addParams("scsi-spare", "data")
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "\n"); !strings.Contains(got, "mkfs.xfs -f -q -L FR-DISK4 "+filepath.Join(e.b.byIDDir, "scsi-spare")+"-part1") {
		t.Errorf("format commands:\n%s", got)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil || len(cfg.Storage.SnapRAID.Data) != 4 || cfg.Storage.SnapRAID.Data[3].ID != "scsi-spare" {
		t.Errorf("saved layout: %v %+v", err, cfg.Storage.SnapRAID)
	}
}

func TestAddDiskRefusals(t *testing.T) {
	cases := map[string]struct{ id, role, want string }{
		"small parity": {"scsi-spare", "parity", "이상이어야"},
		"system disk":  {"usb-boot", "data", "부팅/시스템"},
		"already in":   {testConfig().Data[0].ID, "data", "이미 어레이"},
		"unknown disk": {"ata-nope", "data", "찾을 수 없음"},
		"bad role":     {"scsi-spare", "cache", "role"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			addEnv(t, e)
			_, err := e.b.PlanOp(context.Background(), OpAddDisk, addParams(c.id, c.role))
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, c.want)
			}
		})
	}
}

// A data disk larger than the parity disk cannot be protected by it.
func TestAddDataDiskLargerThanParityRefused(t *testing.T) {
	e := newEnv(t)
	addEnv(t, e)
	l := e.b.lister.(*fakeLister)
	l.disks = append(l.disks, storage.Disk{Name: "sdg", Device: e.dev("sdg"), ID: "scsi-huge", SizeBytes: 20 << 30})
	_, err := e.b.PlanOp(context.Background(), OpAddDisk, addParams("scsi-huge", "data"))
	var r *storage.RefusedError
	if !errors.As(err, &r) || !strings.Contains(r.Reason, "패리티 옮기기") {
		t.Errorf("err = %v", err)
	}
}

// The single-disk start: add the first parity disk later.
func TestAddFirstParityToSingleDiskArray(t *testing.T) {
	e := newEnv(t)
	withoutParity(e)
	cfgPath, _ := addEnv(t, e)
	ctx := context.Background()
	// The former parity disk (8 GiB) is now unassigned and big enough.
	id := testConfig().Parity[0]
	p, err := e.b.PlanOp(ctx, OpAddDisk, addParams(id, "parity"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Destroys[0].Slot != "parity1" || !strings.Contains(strings.Join(p.Warnings, " "), "동기화가 끝나기 전") {
		t.Errorf("plan = %+v", p)
	}
	p.Params = addParams(id, "parity")
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := config.Load(cfgPath, false)
	if len(cfg.Storage.SnapRAID.Parity) != 1 || cfg.Storage.SnapRAID.Parity[0] != id {
		t.Errorf("saved parity: %+v", cfg.Storage.SnapRAID.Parity)
	}
}

// Seen in the VM: saving WithDefaults() froze the default pool policy into
// every config, so a better default never reached existing installs.
func TestSavedLayoutHasNoFilledInDefaults(t *testing.T) {
	e := newEnv(t)
	cfgPath, _ := addEnv(t, e)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpAddDisk, addParams("scsi-spare", "data"))
	if err != nil {
		t.Fatal(err)
	}
	p.Params = addParams("scsi-spare", "data")
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfgPath)
	for _, d := range []string{"create_policy", "min_free", "max_deleted_before_sync", "scrub_percent", "*.tmp"} {
		if strings.Contains(string(raw), d) {
			t.Errorf("default %q written into the config:\n%s", d, raw)
		}
	}
}
