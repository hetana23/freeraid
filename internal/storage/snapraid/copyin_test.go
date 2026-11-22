package snapraid

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// copyEnv adds a Windows disk sdh with an NTFS partition "DATA".
func copyEnv(t *testing.T, fstype string) *env {
	t.Helper()
	e := newEnv(t)
	addEnv(t, e)
	e.mountAll()
	mustWrite(t, e.dev("sdh"), "")
	mustWrite(t, e.dev("sdh1"), "")
	mustLink(t, e.dev("sdh"), filepath.Join(e.b.byIDDir, "ata-WINDOWS"))
	mustLink(t, e.dev("sdh1"), filepath.Join(e.b.byIDDir, "ata-WINDOWS-part1"))
	l := e.b.lister.(*fakeLister)
	l.disks = append(l.disks, storage.Disk{Name: "sdh", Device: e.dev("sdh"), ID: "ata-WINDOWS", Model: "WD40", SizeBytes: 4 << 40,
		Partitions: []storage.Partition{{Name: "sdh1", Path: "/dev/sdh1", FSType: fstype, Label: "DATA", SizeBytes: 4 << 40}}})
	e.mounts["/mnt/import/sdh1"] = mountInfo{FSType: "ntfs3"}
	return e
}

const copyParamsJSON = `{"id":"ata-WINDOWS","partition":"sdh1"}`

func TestCopyInReadOnlyMountAndRsync(t *testing.T) {
	e := copyEnv(t, "ntfs")
	var rsyncArgs []string
	e.b.lineRun = func(_ context.Context, onLine func(string), name string, args ...string) (sysexec.Result, error) {
		rsyncArgs = append([]string{name}, args...)
		onLine("      1,048,576  12%   10.50MB/s    0:00:07 (xfr#1, to-chk=9/10)")
		onLine("      8,388,608 100%   11.00MB/s    0:00:00 (xfr#10, to-chk=0/10)")
		return sysexec.Result{}, nil
	}
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpCopyIn, []byte(copyParamsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 0 || !strings.Contains(p.Title, "/mnt/user/imported-DATA") {
		t.Fatalf("plan = %+v", p)
	}
	p.Params = []byte(copyParamsJSON)
	var reports []storage.Progress
	if err := e.b.ApplyOp(ctx, p, func(r storage.Progress) { reports = append(reports, r) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.b.unitDir, "mnt-import-sdh1.mount")); err == nil {
		t.Error("temporary mount unit must be removed afterwards")
	}
	run := strings.Join(e.run.calls, "\n")
	if !strings.Contains(run, "systemctl start mnt-import-sdh1.mount") || !strings.Contains(run, "systemctl stop mnt-import-sdh1.mount") {
		t.Errorf("mount commands:\n%s", run)
	}
	if rsyncArgs[0] != "rsync" || rsyncArgs[len(rsyncArgs)-2] != "/mnt/import/sdh1/" || rsyncArgs[len(rsyncArgs)-1] != "/mnt/user/imported-DATA/" ||
		!slices.Contains(rsyncArgs, "--exclude=/$RECYCLE.BIN") {
		t.Errorf("rsync args: %q", rsyncArgs)
	}
	var sawPct bool
	for _, r := range reports {
		sawPct = sawPct || (r.Percent == 12 && r.BytesDone == 1048576 && r.BytesPerS == 10_500_000 && r.ETA == 7*time.Second)
	}
	if !sawPct {
		t.Errorf("rsync progress not reported: %+v", reports)
	}
}

// The unit written for the source must mount it read-only without journal replay.
func TestCopyInUnitIsReadOnly(t *testing.T) {
	e := copyEnv(t, "ext4")
	var unit string
	e.b.lineRun = func(_ context.Context, _ func(string), _ string, _ ...string) (sysexec.Result, error) {
		b, _ := os.ReadFile(filepath.Join(e.b.unitDir, "mnt-import-sdh1.mount"))
		unit = string(b)
		return sysexec.Result{}, nil
	}
	p, err := e.b.PlanOp(context.Background(), OpCopyIn, []byte(copyParamsJSON))
	if err != nil {
		t.Fatal(err)
	}
	p.Params = []byte(copyParamsJSON)
	if err := e.b.ApplyOp(context.Background(), p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"What=" + filepath.Join(e.b.byIDDir, "ata-WINDOWS-part1"), "Type=ext4", "Options=ro,noatime,noload"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit misses %q:\n%s", want, unit)
		}
	}
}

func TestCopyInRefusals(t *testing.T) {
	cases := map[string]struct {
		fstype, params string
		setup          func(e *env)
		want           string
	}{
		"synology":      {"linux_raid_member", copyParamsJSON, nil, "Synology"},
		"array member":  {"ntfs", `{"id":"` + testConfig().Data[0].ID + `","partition":"sdc1"}`, nil, "어레이의"},
		"bad folder":    {"ntfs", `{"id":"ata-WINDOWS","partition":"sdh1","folder":"../etc"}`, nil, "폴더 이름"},
		"system folder": {"ntfs", `{"id":"ata-WINDOWS","partition":"sdh1","folder":"system"}`, nil, "폴더 이름"},
		"stopped array": {"ntfs", copyParamsJSON, func(e *env) { delete(e.mounts, "/mnt/user") }, "정지"},
		"mounted": {"ntfs", copyParamsJSON, func(e *env) {
			l := e.b.lister.(*fakeLister)
			l.disks[len(l.disks)-1].Partitions[0].Mountpoints = []string{"/media/x"}
		}, "마운트되어"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := copyEnv(t, tc.fstype)
			if tc.setup != nil {
				tc.setup(e)
			}
			_, err := e.b.PlanOp(context.Background(), OpCopyIn, []byte(tc.params))
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, tc.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, tc.want)
			}
		})
	}
}

func TestCopyInNotEnoughSpace(t *testing.T) {
	e := copyEnv(t, "ntfs")
	e.b.statfs = func(p string) (uint64, uint64, error) {
		if p == "/mnt/import/sdh1" {
			return 4 << 40, 3 << 40, nil // 3 TiB used on the source
		}
		return 2 << 40, 1 << 40, nil // 1 TiB free in the pool
	}
	called := false
	e.b.lineRun = func(context.Context, func(string), string, ...string) (sysexec.Result, error) {
		called = true
		return sysexec.Result{}, nil
	}
	p, _ := e.b.PlanOp(context.Background(), OpCopyIn, []byte(copyParamsJSON))
	p.Params = []byte(copyParamsJSON)
	err := e.b.ApplyOp(context.Background(), p, func(storage.Progress) {})
	if err == nil || !strings.Contains(err.Error(), "여유 공간") || called {
		t.Errorf("err = %v, rsync called = %v", err, called)
	}
}

func TestParseRsyncProgress(t *testing.T) {
	p, ok := parseRsyncProgress("  2,147,483,648  50%  105.20MB/s    0:00:20 (xfr#3, to-chk=1/4)")
	if !ok || p.bytes != 2147483648 || p.percent != 50 || p.speed != 105_200_000 || p.eta != 20*time.Second {
		t.Errorf("got %+v %v", p, ok)
	}
	if _, ok := parseRsyncProgress("sending incremental file list"); ok {
		t.Error("not a progress line")
	}
}
