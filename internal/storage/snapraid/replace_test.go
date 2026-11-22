package snapraid

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

func replaceParams(slot, id string) []byte {
	return []byte(`{"slot":"` + slot + `","id":"` + id + `"}`)
}

func TestSnapraidName(t *testing.T) {
	for in, want := range map[string]string{"disk2": "disk2", "parity1": "parity", "parity2": "2-parity", "parity6": "6-parity"} {
		if got := snapraidName(in); got != want {
			t.Errorf("snapraidName(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestReplaceMissingDataDisk(t *testing.T) {
	disk2 := testConfig().Data[1].ID
	e := newEnv(t, disk2) // disk2 missing; spare sdf 2 GiB
	cfgPath, calls := addEnv(t, e)
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpReplace, replaceParams("disk2", "scsi-spare"))
	if err != nil {
		t.Fatal(err)
	}
	steps := ""
	for _, s := range p.Steps {
		steps += s.Title + "\n"
	}
	if len(p.Destroys) != 1 || p.Destroys[0].Slot != "disk2" || p.Destroys[0].ID != "scsi-spare" ||
		!strings.Contains(steps, "snapraid fix -d disk2") || !strings.Contains(steps, "snapraid check -d disk2") {
		t.Fatalf("plan = %+v", p)
	}
	if len(*calls) != 0 {
		t.Fatal("planning must not format")
	}
	p.Params = replaceParams("disk2", "scsi-spare")
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "\n"); !strings.Contains(got, "mkfs.xfs -f -q -L FR-DISK2 ") {
		t.Errorf("format commands:\n%s", got)
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil {
		t.Fatal(err)
	}
	sc := cfg.Storage.SnapRAID
	if sc.Data[1].Slot != "disk2" || sc.Data[1].ID != "scsi-spare" || !slices.Equal(sc.Rebuild, []string{"disk2"}) {
		t.Errorf("saved layout: %+v", sc)
	}
}

func TestReplaceMissingParityDisk(t *testing.T) {
	parity := testConfig().Parity[0]
	e := newEnv(t, parity)
	cfgPath, calls := addEnv(t, e)
	l := e.b.lister.(*fakeLister)
	l.disks = append(l.disks, storage.Disk{Name: "sdg", Device: e.dev("sdg"), ID: "scsi-big", SizeBytes: 10 << 30})
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpReplace, replaceParams("parity1", "scsi-big"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.Steps[3].Title, "snapraid fix -d parity ") {
		t.Errorf("parity1 is called 'parity' by SnapRAID: %+v", p.Steps)
	}
	p.Params = replaceParams("parity1", "scsi-big")
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(*calls, "\n"); !strings.Contains(got, "mkfs.ext4 -F -q -m 0 -T largefile4 -L FR-PARITY1 ") {
		t.Errorf("format commands:\n%s", got)
	}
	cfg, _ := config.Load(cfgPath, false)
	if sc := cfg.Storage.SnapRAID; sc.Parity[0] != "scsi-big" || !slices.Equal(sc.Rebuild, []string{"parity1"}) {
		t.Errorf("saved layout: %+v", sc)
	}
}

func TestReplaceRefusals(t *testing.T) {
	c := testConfig()
	cases := map[string]struct {
		missing []string
		slot    string
		id      string
		setup   func(e *env)
		want    string
	}{
		"old disk present":   {nil, "disk2", "scsi-spare", nil, "아직 연결"},
		"unknown slot":       {[]string{c.Data[1].ID}, "disk9", "scsi-spare", nil, "슬롯"},
		"two lost, 1 parity": {[]string{c.Data[1].ID, c.Data[2].ID}, "disk2", "scsi-spare", nil, "넘음"},
		"system disk":        {[]string{c.Data[1].ID}, "disk2", "usb-boot", nil, "부팅/시스템"},
		"member disk":        {[]string{c.Data[1].ID}, "disk2", c.Data[0].ID, nil, "이미 어레이"},
		"too small for files": {[]string{c.Data[1].ID}, "disk2", "scsi-spare", func(e *env) {
			e.b.status = &Status{DiskFiles: map[string]int{"disk2": 900}, DiskUsedGB: map[string]uint64{"disk2": 5}}
		}, "작음"},
		"parity too small": {[]string{c.Parity[0]}, "parity1", "scsi-spare", nil, "이상이어야"},
		"no parity":        {[]string{c.Data[1].ID}, "disk2", "scsi-spare", func(e *env) { withoutParity(e) }, "패리티 디스크가 없어"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, tc.missing...)
			addEnv(t, e)
			if tc.setup != nil {
				tc.setup(e)
			}
			_, err := e.b.PlanOp(context.Background(), OpReplace, replaceParams(tc.slot, tc.id))
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, tc.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, tc.want)
			}
		})
	}
}

// rebuildEnv is the state right after the replace restart: disk2 holds the
// new (empty) disk and is marked for rebuild.
func rebuildEnv(t *testing.T) (*env, string) {
	t.Helper()
	e := newEnv(t)
	cfgPath, _ := addEnv(t, e)
	e.b.cfg.Rebuild = []string{"disk2"}
	e.b.rebuild = []string{"disk2"}
	return e, cfgPath
}

func poolBranches(t *testing.T, e *env) string {
	t.Helper()
	unit, err := os.ReadFile(filepath.Join(e.b.unitDir, "mnt-user.mount"))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(unit), "\n") {
		if v, ok := strings.CutPrefix(l, "What="); ok {
			return v
		}
	}
	return ""
}

func TestRebuildPendingState(t *testing.T) {
	e, _ := rebuildEnv(t)
	ctx := context.Background()
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	if got := poolBranches(t, e); got != "/mnt/disk1:/mnt/disk3" {
		t.Errorf("disk being rebuilt must stay out of the pool: %s", got)
	}
	e.mountAll()
	a, _ := e.b.Array(ctx)
	if a.State != storage.ArrayDegraded || a.Protected || !slices.Equal(a.RebuildPending, []string{"disk2"}) ||
		!slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, "disk2 디스크를 교체함") }) {
		t.Errorf("array = %+v", a)
	}
	if err := e.b.Sync(ctx, storage.SyncOptions{Force: true}, func(storage.Progress) {}); err == nil || !strings.Contains(err.Error(), "복구가 끝나기 전") {
		t.Errorf("even a forced sync must wait for the rebuild: %v", err)
	}
	if _, err := e.b.PlanOp(ctx, OpAddDisk, addParams("scsi-spare", "data")); err == nil {
		t.Error("adding disks during a rebuild must be refused")
	}
}

func TestRebuildRunsFixCheckAndClears(t *testing.T) {
	e, cfgPath := rebuildEnv(t)
	ctx := context.Background()
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	e.mountAll()
	calls := e.streamFake(t, 0)
	if _, err := e.b.PlanOp(ctx, OpRebuild, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.b.Rebuild(ctx, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	conf := e.b.confPath
	want := []string{"snapraid -c " + conf + " -d disk2 fix", "snapraid -c " + conf + " -d disk2 check"}
	if !slices.Equal(*calls, want) {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(*calls, "\n"), strings.Join(want, "\n"))
	}
	if len(e.b.RebuildPending()) != 0 {
		t.Error("rebuild mark must be cleared")
	}
	cfg, err := config.Load(cfgPath, false)
	if err != nil || len(cfg.Storage.SnapRAID.Rebuild) != 0 {
		t.Errorf("saved config still marks a rebuild: %v %+v", err, cfg.Storage.SnapRAID)
	}
	if got := poolBranches(t, e); got != "/mnt/disk1:/mnt/disk2:/mnt/disk3" {
		t.Errorf("rebuilt disk must rejoin the pool: %s", got)
	}
	if !slices.Contains(e.run.calls, "systemctl restart mnt-user.mount") {
		t.Errorf("pool must be remounted: %v", e.run.calls)
	}
}

func TestRebuildFailureKeepsMark(t *testing.T) {
	e, cfgPath := rebuildEnv(t)
	ctx := context.Background()
	e.mountAll()
	calls := e.streamFake(t, 1)
	err := e.b.Rebuild(ctx, func(storage.Progress) {})
	if err == nil || !strings.Contains(err.Error(), "다시 실행하면 이어서") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 1 || !slices.Equal(e.b.RebuildPending(), []string{"disk2"}) {
		t.Errorf("failed fix must stop and keep the mark: calls=%v pending=%v", *calls, e.b.RebuildPending())
	}
	if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
		t.Error("config must not be rewritten on failure")
	}
}

func TestRebuildMarkValidated(t *testing.T) {
	c := testConfig()
	c.Rebuild = []string{"disk9"}
	if err := c.Validate(); err == nil {
		t.Error("unknown rebuild slot must be rejected")
	}
	c.Rebuild = []string{"parity1", "disk3"}
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	c.Parity = nil
	if err := c.Validate(); err == nil {
		t.Error("rebuild without parity must be rejected")
	}
}

// Real VM case: fix restored everything but one file whose parity was stale.
func TestRebuildWithLostFilesFinishes(t *testing.T) {
	e, cfgPath := rebuildEnv(t)
	ctx := context.Background()
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	e.mountAll()
	var calls []string
	e.b.lineRun = func(_ context.Context, onLine func(string), name string, args ...string) (sysexec.Result, error) {
		calls = append(calls, strings.Join(args, " "))
		for _, l := range []string{"recovered docs/d50.txt", "unrecoverable movies/big.bin", "1251 errors",
			"1249 recovered errors", "1 UNRECOVERABLE errors", "DANGER! Unrecoverable errors detected!"} {
			onLine(l)
		}
		return sysexec.Result{ExitCode: 1}, nil
	}
	err := e.b.Rebuild(ctx, func(storage.Progress) {})
	var lost *LostFilesError
	if !errors.As(err, &lost) || !slices.Equal(lost.Files, []string{"disk2/movies/big.bin"}) {
		t.Fatalf("err = %v", err)
	}
	if len(calls) != 1 {
		t.Errorf("check must be skipped after unrecoverable files: %v", calls)
	}
	cfg, _ := config.Load(cfgPath, false)
	if len(e.b.RebuildPending()) != 0 || len(cfg.Storage.SnapRAID.Rebuild) != 0 {
		t.Error("a rerun cannot help: the mark must be cleared")
	}
	if got := poolBranches(t, e); !strings.Contains(got, "/mnt/disk2") {
		t.Errorf("disk must rejoin the pool: %s", got)
	}
}

func TestSystemDirExcludedFromParity(t *testing.T) {
	conf := NewLayout(testConfig()).SnapRAIDConf().Content
	if !strings.Contains(conf, "exclude /system/\n") {
		t.Errorf("system dir must be excluded:\n%s", conf)
	}
	c := testConfig()
	c.Exclude = []string{"/system/"}
	if n := strings.Count(NewLayout(c).SnapRAIDConf().Content, "exclude /system/"); n != 1 {
		t.Errorf("listed %d times", n)
	}
}
