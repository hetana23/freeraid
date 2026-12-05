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
)

// cacheEnv adds two unassigned SSDs (sdg, sdh, 1 TB each) to the test array.
func cacheEnv(t *testing.T) (*env, string, *[]string) {
	t.Helper()
	e := newEnv(t)
	cfgPath, calls := addEnv(t, e)
	l := e.b.lister.(*fakeLister)
	for _, n := range []string{"sdg", "sdh"} {
		mustWrite(t, e.dev(n), "")
		mustLink(t, e.dev(n), filepath.Join(e.b.byIDDir, "nvme-SSD-"+n))
		l.disks = append(l.disks, storage.Disk{Name: n, Device: e.dev(n), ID: "nvme-SSD-" + n, Model: "SSD", SizeBytes: 1e12, Rotational: false})
	}
	return e, cfgPath, calls
}

func cacheParams(fs string, ids ...string) []byte {
	q := make([]string, len(ids))
	for i, id := range ids {
		q[i] = `"` + id + `"`
	}
	return []byte(`{"devices":[` + strings.Join(q, ",") + `],"filesystem":"` + fs + `"}`)
}

func TestCacheCreateSingleAndMirror(t *testing.T) {
	for name, tc := range map[string]struct {
		ids     []string
		fs      string
		wantCmd string
		wantFS  string
	}{
		"one SSD":  {[]string{"nvme-SSD-sdg"}, "", "mkfs.xfs -f -q -L FR-CACHE", "xfs"},
		"mirror":   {[]string{"nvme-SSD-sdg", "nvme-SSD-sdh"}, "", "mkfs.btrfs -f -q -L FR-CACHE -d raid1 -m raid1", "btrfs-raid1"},
		"ext4 one": {[]string{"nvme-SSD-sdh"}, "ext4", "mkfs.ext4 -F -q -L FR-CACHE", "ext4"},
	} {
		t.Run(name, func(t *testing.T) {
			e, cfgPath, calls := cacheEnv(t)
			ctx := context.Background()
			params := cacheParams(tc.fs, tc.ids...)
			p, err := e.b.PlanOp(ctx, OpCacheCreate, params)
			if err != nil {
				t.Fatal(err)
			}
			if len(p.Destroys) != len(tc.ids) || p.Destroys[0].Slot != "cache" {
				t.Fatalf("plan = %+v", p)
			}
			p.Params = params
			if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(*calls, "\n"); !strings.Contains(got, tc.wantCmd) {
				t.Errorf("format commands:\n%s", got)
			}
			cfg, err := config.Load(cfgPath, false)
			if err != nil || cfg.Storage.SnapRAID.Cache == nil || cfg.Storage.SnapRAID.Cache.FS() != tc.wantFS ||
				!slices.Equal(cfg.Storage.SnapRAID.Cache.Devices, tc.ids) {
				t.Errorf("saved cache: %v %+v", err, cfg.Storage.SnapRAID.Cache)
			}
		})
	}
}

func TestCacheCreateRefusals(t *testing.T) {
	c := testConfig()
	cases := map[string]struct {
		params []byte
		setup  func(e *env)
		want   string
	}{
		"array member":  {cacheParams("", c.Data[0].ID), nil, "이미 어레이"},
		"three disks":   {cacheParams("", "nvme-SSD-sdg", "nvme-SSD-sdh", "scsi-spare"), nil, "1개 또는 2개"},
		"system disk":   {cacheParams("", "usb-boot"), nil, "부팅/시스템"},
		"mirror of one": {cacheParams("btrfs-raid1", "nvme-SSD-sdg"), nil, "SSD 2개가 필요"},
		"unknown fs":    {cacheParams("zfs", "nvme-SSD-sdg"), nil, "xfs, ext4, btrfs"},
		"already one": {cacheParams("", "nvme-SSD-sdh"), func(e *env) {
			e.b.layout.Cache = newCacheLayout(&config.CacheConfig{Devices: []string{"nvme-SSD-sdg"}})
		}, "이미 SSD 풀"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e, _, _ := cacheEnv(t)
			if tc.setup != nil {
				tc.setup(e)
			}
			_, err := e.b.PlanOp(context.Background(), OpCacheCreate, tc.params)
			var r *storage.RefusedError
			if !errors.As(err, &r) || !strings.Contains(r.Reason, tc.want) {
				t.Errorf("err = %v, want refusal mentioning %q", err, tc.want)
			}
		})
	}
}

func TestCacheUnitMirror(t *testing.T) {
	u := newCacheLayout(&config.CacheConfig{Devices: []string{"nvme-A", "nvme-B"}}).Unit()
	for _, want := range []string{"Where=/mnt/cache", "Type=btrfs", "What=/dev/disk/by-id/nvme-A-part1",
		"compress=zstd:1", "device=/dev/disk/by-id/nvme-A-part1,device=/dev/disk/by-id/nvme-B-part1"} {
		if !strings.Contains(u.Content, want) {
			t.Errorf("unit misses %q:\n%s", want, u.Content)
		}
	}
	if filepath.Base(u.Path) != "mnt-cache.mount" {
		t.Errorf("unit path %s", u.Path)
	}
}

func TestCacheStartFoldersSystemDirAndStatus(t *testing.T) {
	e, _, _ := cacheEnv(t)
	ctx := context.Background()
	mustLink(t, e.dev("sdg"), filepath.Join(e.b.byIDDir, "nvme-SSD-sdg-part1"))
	sc := testConfig()
	sc.Cache = &config.CacheConfig{Devices: []string{"nvme-SSD-sdg"}}
	e.b.layout = NewLayout(sc)
	// Job history from before the cache existed.
	mustWrite(t, filepath.Join(e.root, "mnt/user/system/jobs.json"), `[{"id":"old"}]`)
	if err := e.b.start(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.run.calls, "systemctl start mnt-cache.mount") {
		t.Errorf("cache not mounted: %v", e.run.calls)
	}
	for _, f := range CacheFolders {
		if _, err := os.Stat(filepath.Join(e.root, "mnt/cache", f)); err != nil {
			t.Errorf("folder %s not made", f)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "mnt/cache/system/jobs.json")); !strings.Contains(string(b), "old") {
		t.Error("job history must move to the cache")
	}
	if e.b.SystemDir() != filepath.Join(e.root, "mnt/cache/system") {
		t.Errorf("SystemDir = %s", e.b.SystemDir())
	}
	e.mountAll()
	e.mounts["/mnt/cache"] = mountInfo{FSType: "xfs"}
	a, _ := e.b.Array(ctx)
	if a.Cache == nil || !a.Cache.Mounted || a.Cache.Filesystem != "xfs" {
		t.Errorf("cache status = %+v", a.Cache)
	}
	disks, _ := e.b.Disks(ctx)
	if !slices.ContainsFunc(disks, func(d storage.Disk) bool { return d.Name == "cache" && d.Role == storage.RoleCache }) {
		t.Errorf("cache disk not listed with role cache")
	}
	// The cache SSD is in use: it cannot join the array.
	if _, err := e.b.PlanOp(ctx, OpAddDisk, addParams("nvme-SSD-sdg", "data")); err == nil {
		t.Error("a cache SSD must not be added to the array")
	}
}

func TestCacheMissingIsAProblemNotAFailure(t *testing.T) {
	e, _, _ := cacheEnv(t)
	sc := testConfig()
	sc.Cache = &config.CacheConfig{Devices: []string{"nvme-SSD-gone"}}
	e.b.layout = NewLayout(sc)
	e.mountAll() // before Start: it reads the mounts in the background
	if err := e.b.Start(context.Background()); err != nil {
		t.Fatalf("a missing cache must not stop the array: %v", err)
	}
	a, _ := e.b.Array(context.Background())
	if !slices.ContainsFunc(a.Problems, func(p string) bool { return strings.Contains(p, "SSD 풀의 디스크를 찾을 수 없습니다") }) {
		t.Errorf("problems = %v", a.Problems)
	}
	if a.State != storage.ArrayStarted {
		t.Errorf("a missing cache SSD must not mark the array degraded: %s", a.State)
	}
	if err := e.b.stopCache(context.Background()); err != nil {
		t.Errorf("stopping a cache that never mounted must succeed: %v", err)
	}
}

func TestWearProblems(t *testing.T) {
	disks := []storage.Disk{
		{Name: "cache", Model: "SSD A", Wear: &storage.SSDWear{UsedPercent: 85}},
		{Name: "cache2", Model: "SSD B", Wear: &storage.SSDWear{UsedPercent: 93}},
		{Name: "disk1", Wear: &storage.SSDWear{UsedPercent: 10}},
	}
	p := wearProblems(disks)
	if len(p) != 2 || !strings.Contains(p[0], "85%") || !strings.Contains(p[1], "교체를 준비") {
		t.Errorf("problems = %v", p)
	}
}

func TestCacheRemoveRefusedWithCacheShares(t *testing.T) {
	e, cfgPath, _ := cacheEnv(t)
	sc := testConfig()
	sc.Cache = &config.CacheConfig{Devices: []string{"nvme-SSD-sdg"}}
	e.b.layout = NewLayout(sc)
	cfg := config.Default()
	cfg.Storage = config.StorageConfig{Backend: "snapraid", SnapRAID: &sc}
	cfg.ShareUsers = []config.ShareUser{{Name: "alice"}}
	cfg.Shares = []config.Share{{Name: "appdata", Access: config.AccessPrivate, Users: []string{"alice"}, Storage: "cache"}}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	_, err := e.b.PlanOp(context.Background(), OpCacheRemove, nil)
	var r *storage.RefusedError
	if !errors.As(err, &r) || !strings.Contains(r.Reason, "appdata") {
		t.Errorf("err = %v", err)
	}
}

func TestAppPaths(t *testing.T) {
	e, _, _ := cacheEnv(t)
	if _, _, err := e.b.AppPaths(); err == nil {
		t.Error("stopped array: apps must wait")
	}
	e.mountAll()
	dr, ad, err := e.b.AppPaths()
	if err != nil || !strings.HasSuffix(dr, "/mnt/disk1/system/docker") || !strings.HasSuffix(ad, "/mnt/disk1/system/appdata") {
		t.Errorf("no cache: %q %q %v", dr, ad, err)
	}
	sc := testConfig()
	sc.Cache = &config.CacheConfig{Devices: []string{"nvme-SSD-sdg"}}
	e.b.layout = NewLayout(sc)
	if _, _, err := e.b.AppPaths(); err == nil || !strings.Contains(err.Error(), "SSD 풀") {
		t.Errorf("cache not mounted: %v", err)
	}
}
