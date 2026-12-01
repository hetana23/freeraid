package snapraid

import (
	"context"
	"github.com/freeraid/freeraid/internal/config"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

type fakeLister struct{ disks []storage.Disk }

func (f *fakeLister) List(context.Context) ([]storage.Disk, error) { return f.disks, nil }

type fakeRun struct {
	mu    sync.Mutex
	calls []string
	out   map[string]sysexec.Result // keyed by "name firstarg..." prefix
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (sysexec.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := strings.TrimSpace(name + " " + strings.Join(args, " "))
	f.calls = append(f.calls, call)
	for k, r := range f.out {
		if strings.HasSuffix(call, k) {
			return r, nil
		}
	}
	return sysexec.Result{}, nil
}

type env struct {
	b      *Backend
	run    *fakeRun
	root   string
	mounts map[string]mountInfo
	dev    func(name string) string
}

// newEnv builds a backend over the test-VM layout with fake devices:
// sda = boot USB (system), sdb..sde = parity1, disk1..disk3, sdf = spare.
// skip lists by-id names to leave out (disk "missing").
func newEnv(t *testing.T, skip ...string) *env {
	t.Helper()
	root := t.TempDir()
	devDir, byID := filepath.Join(root, "dev"), filepath.Join(root, "by-id")
	for _, d := range []string{devDir, byID} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dev := func(n string) string { return filepath.Join(devDir, n) }
	cfg := testConfig()
	ids := append([]string{cfg.Parity[0]}, cfg.Data[0].ID, cfg.Data[1].ID, cfg.Data[2].ID)
	names := []string{"sdb", "sdc", "sdd", "sde"}

	lister := &fakeLister{disks: []storage.Disk{
		{Name: "sda", Device: dev("sda"), ID: "usb-boot", SizeBytes: 1 << 30, System: true},
		{Name: "sdf", Device: dev("sdf"), ID: "scsi-spare", SizeBytes: 2 << 30},
	}}
	for _, n := range []string{"sda", "sdf"} {
		mustWrite(t, dev(n), "")
	}
	for i, id := range ids {
		mustWrite(t, dev(names[i]), "")
		mustWrite(t, dev(names[i]+"1"), "")
		if contains(skip, id) {
			continue // physically absent: no device link, not discovered
		}
		lister.disks = append(lister.disks, storage.Disk{Name: names[i], Device: dev(names[i]), ID: id,
			SizeBytes: uint64(8-i) << 30, State: storage.DiskActive, SMARTKnown: true, SMARTOK: true})
		mustLink(t, dev(names[i]), filepath.Join(byID, id))
		mustLink(t, dev(names[i]+"1"), filepath.Join(byID, id+"-part1"))
	}

	e := &env{run: &fakeRun{out: map[string]sysexec.Result{
		"status": {Output: []byte(sample(t, "status-synced.txt"))},
		"diff":   {Output: []byte(sample(t, "diff-changes.txt")), ExitCode: 2},
	}}, root: root, mounts: map[string]mountInfo{}, dev: dev}

	b := New(testConfig())
	b.lister = lister
	b.run = e.run.run
	b.byIDDir = byID
	b.confPath = filepath.Join(root, "etc", "snapraid.conf")
	b.unitDir = filepath.Join(root, "units")
	b.mounts = func() (map[string]mountInfo, error) { return e.mounts, nil }
	b.statfs = func(string) (uint64, uint64, error) { return 100 << 30, 25 << 30, nil }
	b.root = root
	e.b = b
	return e
}

func mustWrite(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustLink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (e *env) mountAll() {
	for _, d := range e.b.members() {
		e.mounts[d.Dir] = mountInfo{FSType: "xfs"}
	}
	e.mounts["/mnt/user"] = mountInfo{FSType: "fuse.mergerfs"}
}

func TestStartWritesConfigAndStartsUnits(t *testing.T) {
	e := newEnv(t)
	if err := e.b.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	conf, err := os.ReadFile(e.b.confPath)
	if err != nil || !strings.Contains(string(conf), "data disk3 /mnt/disk3/") {
		t.Fatalf("snapraid.conf not written: %v\n%s", err, conf)
	}
	for _, u := range []string{"mnt-parity1.mount", "mnt-disk1.mount", "mnt-disk2.mount", "mnt-disk3.mount", "mnt-user.mount"} {
		if _, err := os.Stat(filepath.Join(e.b.unitDir, u)); err != nil {
			t.Errorf("unit %s not written", u)
		}
	}
	want := []string{
		"systemctl daemon-reload",
		"systemctl start mnt-parity1.mount mnt-disk1.mount mnt-disk2.mount mnt-disk3.mount mnt-user.mount",
	}
	if strings.Join(e.run.calls, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands:\n%s\nwant:\n%s", strings.Join(e.run.calls, "\n"), strings.Join(want, "\n"))
	}
}

func TestStartWithMissingDiskIsDegraded(t *testing.T) {
	missing := testConfig().Data[1].ID // disk2
	e := newEnv(t, missing)
	if err := e.b.start(context.Background()); err != nil {
		t.Fatal(err)
	}
	pool, _ := os.ReadFile(filepath.Join(e.b.unitDir, "mnt-user.mount"))
	if !strings.Contains(string(pool), "What=/mnt/disk1:/mnt/disk3\n") {
		t.Errorf("pool must skip the missing disk:\n%s", pool)
	}
	if strings.Contains(strings.Join(e.run.calls, " "), "mnt-disk2.mount") {
		t.Errorf("missing disk must not be started: %v", e.run.calls)
	}
	// snapraid.conf still lists disk2 so it can be rebuilt later.
	conf, _ := os.ReadFile(e.b.confPath)
	if !strings.Contains(string(conf), "data disk2 /mnt/disk2/") {
		t.Error("snapraid.conf must keep the missing disk")
	}

	e.mountAll()
	delete(e.mounts, "/mnt/disk2")
	a, err := e.b.Array(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if a.State != storage.ArrayDegraded || a.Protected || len(a.Problems) == 0 {
		t.Errorf("want degraded, unprotected, with problems: %+v", a)
	}
}

func TestStartRefusesSystemDisk(t *testing.T) {
	e := newEnv(t)
	// Point disk1's by-id link at the boot USB.
	link := filepath.Join(e.b.byIDDir, testConfig().Data[0].ID)
	os.Remove(link)
	mustLink(t, e.dev("sda"), link)
	err := e.b.start(context.Background())
	if err == nil || !strings.Contains(err.Error(), "boot/system disk") {
		t.Fatalf("err = %v", err)
	}
	if len(e.run.calls) != 0 {
		t.Errorf("nothing may run after refusing: %v", e.run.calls)
	}
}

func TestStartRefusesUnformattedDisk(t *testing.T) {
	e := newEnv(t)
	os.Remove(filepath.Join(e.b.byIDDir, testConfig().Data[2].ID+"-part1"))
	if err := e.b.start(context.Background()); err == nil || !strings.Contains(err.Error(), "no partition 1") {
		t.Fatalf("err = %v", err)
	}
}

func TestDisksOrderAndRoles(t *testing.T) {
	e := newEnv(t, testConfig().Data[2].ID) // disk3 missing
	e.mountAll()
	disks, err := e.b.Disks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range disks {
		got = append(got, d.Name+":"+string(d.Role)+":"+string(d.State))
	}
	want := "parity1:parity:active disk1:data:active disk2:data:active disk3:data:missing sda:unassigned: sdf:unassigned:"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}
	if disks[1].SizeBytes != 100<<30 || disks[1].UsedBytes != 25<<30 {
		t.Errorf("mounted disk should use statfs numbers: %+v", disks[1])
	}
	if !disks[4].System {
		t.Error("boot USB must stay flagged as system")
	}
}

func TestArrayStatesAndSnapshot(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	a, _ := e.b.Array(ctx)
	if a.State != storage.ArrayStopped || a.ParityMode != storage.ParitySnapshot {
		t.Fatalf("not mounted: %+v", a)
	}

	e.mountAll()
	a, _ = e.b.Array(ctx)
	if a.State != storage.ArrayStarted || a.Protected {
		t.Fatalf("started but never synced must not be protected: %+v", a)
	}

	// A content file appears after the first sync.
	mustWrite(t, filepath.Join(e.root, "mnt/disk1/.snapraid.content"), "x")
	if err := e.b.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	a, _ = e.b.Array(ctx)
	s := a.Snapshot
	if s == nil || s.LastSync == nil || s.CheckedAt == nil {
		t.Fatalf("snapshot info missing: %+v", s)
	}
	if a.Protected || s.PendingChanges != 4 || s.NeverScrubbedPct != 100 || len(s.Warnings) != 1 {
		t.Errorf("a SnapRAID warning must clear 'protected': protected=%v snapshot=%+v", a.Protected, s)
	}
	if len(a.Problems) != 1 || !strings.Contains(a.Problems[0], "disk3") {
		t.Errorf("SnapRAID warning should surface as a problem: %v", a.Problems)
	}
	if time.Since(*s.LastSync) > time.Minute {
		t.Errorf("last sync = %v", s.LastSync)
	}
}

func TestProtectedWithPendingChangesButNoWarnings(t *testing.T) {
	e := newEnv(t)
	e.run.out["diff"] = sysexec.Result{Output: []byte(sample(t, "diff-clean.txt"))}
	e.mountAll()
	mustWrite(t, filepath.Join(e.root, "mnt/disk1/.snapraid.content"), "x")
	if err := e.b.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.b.Array(context.Background()); !a.Protected {
		t.Errorf("synced, clean array must be protected: %+v", a)
	}
}

func TestRefreshUsesGeneratedConfig(t *testing.T) {
	e := newEnv(t)
	if err := e.b.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range e.run.calls {
		if !strings.Contains(c, "-c "+e.b.confPath) {
			t.Errorf("snapraid must use the generated config: %s", c)
		}
	}
}

func TestParseMountinfo(t *testing.T) {
	m := parseMountinfo(`25 1 0:23 / / rw,relatime shared:1 - overlay overlay rw
90 25 8:17 / /mnt/disk1 rw,noatime shared:40 - xfs /dev/sdb1 rw
91 25 0:50 / /mnt/my\040pool rw - fuse.mergerfs freeraid-pool rw
`)
	if m["/mnt/disk1"].FSType != "xfs" || m["/mnt/disk1"].Source != "/dev/sdb1" {
		t.Errorf("disk1: %+v", m["/mnt/disk1"])
	}
	if _, ok := m["/mnt/my pool"]; !ok {
		t.Errorf("escaped space not decoded: %v", m)
	}
}

func TestInterruptedSyncIsNotProtected(t *testing.T) {
	e := newEnv(t)
	e.run.out["status"] = sysexec.Result{Output: []byte(sample(t, "status-interrupted.txt"))}
	e.run.out["diff"] = sysexec.Result{Output: []byte(sample(t, "diff-clean.txt"))}
	e.mountAll()
	mustWrite(t, filepath.Join(e.root, "mnt/disk1/.snapraid.content"), "x")
	if err := e.b.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	a, _ := e.b.Array(context.Background())
	// diff says "no changes" (SnapRAID saved the file list when interrupted),
	// yet parity is incomplete: this must not read as protected.
	if a.Protected || !a.Snapshot.SyncInProgress || a.Snapshot.PendingChanges != 0 {
		t.Errorf("protected=%v snapshot=%+v", a.Protected, a.Snapshot)
	}
	if len(a.Problems) != 1 || !strings.Contains(a.Problems[0], "79%") {
		t.Errorf("problems = %q", a.Problems)
	}
}

// With a data disk missing, status still runs (and knows the disk's files);
// diff would fail, so it is skipped and the reason reported.
func TestRefreshWithMissingDisk(t *testing.T) {
	missing := testConfig().Data[2].ID // disk3
	e := newEnv(t, missing)
	e.run.out["status"] = sysexec.Result{Output: []byte(sample(t, "status-missing-disk.txt"))}
	e.mountAll()
	delete(e.mounts, "/mnt/disk3")

	if err := e.b.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range e.run.calls {
		if strings.HasSuffix(c, " diff") {
			t.Errorf("diff must not run with a missing disk: %v", e.run.calls)
		}
	}
	a, _ := e.b.Array(context.Background())
	s := a.Snapshot
	if s.CheckedAt == nil || s.NeverScrubbedPct != 92 || !strings.Contains(s.ChangesUnavailable, "disk3") {
		t.Errorf("snapshot = %+v", s)
	}
	if a.State != storage.ArrayDegraded || a.Protected {
		t.Errorf("state=%s protected=%v", a.State, a.Protected)
	}
	found := false
	for _, p := range a.Problems {
		if strings.Contains(p, "disk3") && strings.Contains(p, "파일 1개") && strings.Contains(p, "복구") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing-disk problem should say what can be rebuilt: %q", a.Problems)
	}
}

// If diff fails for another reason, the status part is still kept.
func TestRefreshKeepsStatusWhenDiffFails(t *testing.T) {
	e := newEnv(t)
	e.run.out["diff"] = sysexec.Result{Output: []byte(sample(t, "diff-missing-disk.txt")), ExitCode: 1}
	e.mountAll()
	err := e.b.Refresh(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Error accessing") {
		t.Fatalf("err = %v", err)
	}
	a, _ := e.b.Array(context.Background())
	if a.Snapshot.CheckedAt == nil || !strings.Contains(a.Snapshot.ChangesUnavailable, "Error accessing") {
		t.Errorf("snapshot = %+v", a.Snapshot)
	}
}

func TestPoolFullProblem(t *testing.T) {
	e := newEnv(t)
	e.mountAll()
	ctx := context.Background()
	// 8 GB disks with 5 GB used: 3 GB free is below the 4G default min_free.
	e.b.statfs = func(string) (uint64, uint64, error) { return 8 << 30, 5 << 30, nil }
	a, _ := e.b.Array(ctx)
	if !slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, "min_free(4G)") }) {
		t.Errorf("full pool must be reported: %v", a.Problems)
	}
	e.b.statfs = func(string) (uint64, uint64, error) { return 8 << 30, 1 << 30, nil }
	a, _ = e.b.Array(ctx)
	if slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, "min_free") }) {
		t.Errorf("pool with space must not be reported: %v", a.Problems)
	}
}

func TestStartRemountsChangedPool(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	e.mountAll()
	e.mounts[e.b.layout.Pool.Mount] = mountInfo{FSType: "fuse.mergerfs"}

	// Same layout again: nothing to remount.
	e.run.calls = nil
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(e.run.calls, func(c string) bool { return strings.Contains(c, "restart") }) {
		t.Errorf("unchanged units must not be restarted: %v", e.run.calls)
	}

	// The pool definition changed (as after add-disk): remount it.
	c := testConfig()
	c.Pool.MinFree = "8G"
	e.b.layout = NewLayout(c)
	e.run.calls = nil
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.run.calls, "systemctl restart mnt-user.mount") {
		t.Errorf("changed mounted pool must be restarted: %v", e.run.calls)
	}
}

func TestSyncAgeProblems(t *testing.T) {
	e := newEnv(t)
	e.mountAll()
	ctx := context.Background()
	content := filepath.Join(e.root, "mnt/disk1/.snapraid.content")
	mustWrite(t, content, "x")
	has := func(a storage.ArrayStatus, s string) bool {
		return slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, s) })
	}
	a, _ := e.b.Array(ctx)
	if has(a, "마지막 동기화가") || has(a, "자동 동기화가 꺼져") {
		t.Errorf("fresh sync with schedule on: %v", a.Problems)
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(content, old, old); err != nil {
		t.Fatal(err)
	}
	e.b.cfg.Schedule.Sync = config.ScheduleOff
	a, _ = e.b.Array(ctx)
	if !has(a, "마지막 동기화가 10일 전") || !has(a, "자동 동기화가 꺼져") {
		t.Errorf("problems = %v", a.Problems)
	}
}

func TestContentDiskNearlyFull(t *testing.T) {
	e := newEnv(t)
	e.mountAll()
	mustWrite(t, filepath.Join(e.root, "mnt/disk1/.snapraid.content"), strings.Repeat("x", 1000))
	ctx := context.Background()
	has := func() bool {
		a, _ := e.b.Array(ctx)
		return slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, "SnapRAID 기록 파일") })
	}
	if has() {
		t.Error("plenty of space: no warning")
	}
	e.b.statfs = func(p string) (uint64, uint64, error) {
		if p == "/mnt/disk1" {
			return 8 << 30, 8<<30 - 100<<20, nil // 100 MiB free
		}
		return 8 << 30, 1 << 30, nil
	}
	if !has() {
		t.Error("100 MiB free next to a content file must be reported")
	}
}
