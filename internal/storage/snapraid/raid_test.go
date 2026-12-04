package snapraid

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/sysexec"
)

// synologyEnv adds three disks of a Synology SHR-1: partition 1 is the DSM
// system array (skipped), partition 5 a RAID5 over all three, partition 6 a
// RAID1 over the two larger disks — LVM vg1000 joins them.
func synologyEnv(t *testing.T, disks ...string) *env {
	t.Helper()
	e := newEnv(t)
	addEnv(t, e)
	e.b.readable = func(_ context.Context, _ sysexec.Runner, dev, _, _, _ string, _ func(storage.Progress)) (string, func(), error) {
		return dev, func() {}, nil
	}
	e.mountAll()
	l := e.b.lister.(*fakeLister)
	md := func(uuid, name, level string, n int) sysexec.Result {
		return sysexec.Result{Output: []byte("MD_LEVEL=" + level + "\nMD_DEVICES=" + string(rune('0'+n)) + "\nMD_NAME=" + name + "\nMD_UUID=" + uuid + "\nMD_EVENTS=18\n")}
	}
	for _, d := range disks {
		parts := []storage.Partition{{Name: d + "1", FSType: "linux_raid_member"}, {Name: d + "5", FSType: "linux_raid_member"}}
		e.run.out["--examine --export "+filepath.Join(e.b.byIDDir, "ata-SYNO-"+d+"-part5")] = md("aaaa:5", "DiskStation:2", "raid5", 3)
		if d != "sdh" {
			parts = append(parts, storage.Partition{Name: d + "6", FSType: "linux_raid_member"})
			e.run.out["--examine --export "+filepath.Join(e.b.byIDDir, "ata-SYNO-"+d+"-part6")] = md("bbbb:6", "DiskStation:3", "raid1", 2)
		}
		l.disks = append(l.disks, storage.Disk{Name: d, Device: e.dev(d), ID: "ata-SYNO-" + d, Partitions: parts})
	}
	return e
}

func TestRAIDSourcesGroupsSynologyArrays(t *testing.T) {
	e := synologyEnv(t, "sdh", "sdi", "sdj")
	src, err := e.b.RAIDSources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(src) != 1 || src[0].Host != "DiskStation-aaaa" || len(src[0].Arrays) != 2 || src[0].Problem != "" {
		t.Fatalf("sources = %+v", src)
	}
	a := src[0].Arrays
	if a[0].Level != "raid5" || a[0].Present != 3 || a[1].Level != "raid1" || a[1].Present != 2 {
		t.Errorf("arrays = %+v", a)
	}
	for _, c := range e.run.calls {
		if strings.Contains(c, "-part1") {
			t.Errorf("system partition must not be examined: %s", c)
		}
	}
}

func TestRAIDSourceMissingDisks(t *testing.T) {
	e := synologyEnv(t, "sdi") // RAID5 needs 2 of 3
	src, _ := e.b.RAIDSources(context.Background())
	if len(src) != 1 || !strings.Contains(src[0].Problem, "3개 중 1개") {
		t.Fatalf("sources = %+v", src)
	}
	_, err := e.b.PlanOp(context.Background(), OpCopyIn, []byte(`{"raid":"DiskStation-aaaa"}`))
	var r *storage.RefusedError
	if !errors.As(err, &r) {
		t.Errorf("err = %v", err)
	}
}

func TestCopyInFromSynologyIsReadOnlyAndTornDown(t *testing.T) {
	e := synologyEnv(t, "sdh", "sdi", "sdj")
	e.run.out["-s TYPE /dev/md/frimport0"] = sysexec.Result{Output: []byte("LVM2_member\n")}
	e.run.out["-s TYPE /dev/md/frimport1"] = sysexec.Result{Output: []byte("LVM2_member\n")}
	e.run.out["-o vg_name --config "+lvmConfig(nil)+" /dev/md/frimport0"] = sysexec.Result{Output: []byte("  vg1000\n")}
	e.run.out["-o vg_name --config "+lvmConfig(nil)+" /dev/md/frimport1"] = sysexec.Result{Output: []byte("  vg1000\n")}
	e.run.out["vg_name,lv_name,lv_path --config "+lvmConfig([]string{"vg1000"})+" vg1000"] = sysexec.Result{Output: []byte("  vg1000|volume_1|/dev/vg1000/volume_1\n")}
	e.run.out["-s TYPE /dev/vg1000/volume_1"] = sysexec.Result{Output: []byte("btrfs\n")}
	e.mounts["/mnt/import/DiskStation-aaaa-volume_1"] = mountInfo{FSType: "btrfs"}
	var rsync []string
	e.b.lineRun = func(_ context.Context, _ func(string), name string, args ...string) (sysexec.Result, error) {
		e.run.mu.Lock()
		e.run.calls = append(e.run.calls, "RSYNC")
		e.run.mu.Unlock()
		rsync = args
		return sysexec.Result{}, nil
	}
	ctx := context.Background()
	p, err := e.b.PlanOp(ctx, OpCopyIn, []byte(`{"raid":"DiskStation-aaaa"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Destroys) != 0 || !strings.Contains(p.Title, "/mnt/user/imported-DiskStation-aaaa") {
		t.Fatalf("plan = %+v", p)
	}
	p.Params = []byte(`{"raid":"DiskStation-aaaa"}`)
	if err := e.b.ApplyOp(ctx, p, func(storage.Progress) {}); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(e.run.calls, "\n")
	calls = calls[strings.Index(calls, "mdadm --assemble"):] // after cleaning up older copies
	idx := func(s string) int {
		i := strings.Index(calls, s)
		if i < 0 {
			t.Errorf("missing %q in:\n%s", s, calls)
		}
		return i
	}
	asm := idx("mdadm --assemble --readonly --run /dev/md/frimport0 --uuid=aaaa:5")
	act := idx(`vgchange -ay --config ` + lvmConfig([]string{"vg1000"}))
	cp := idx("RSYNC")
	umount := idx("systemctl stop mnt-import-DiskStation\\x2daaaa\\x2dvolume_1.mount")
	deact := idx("vgchange -an")
	stop := idx("mdadm --stop /dev/md/frimport0")
	if !(asm < act && act < cp && cp < umount && umount < deact && deact < stop) {
		t.Errorf("order wrong:\n%s", calls)
	}
	if !strings.Contains(lvmConfig([]string{"vg1000"}), `metadata_read_only = 1`) || !strings.Contains(lvmConfig([]string{"vg1000"}), `read_only_volume_list = [ "vg1000" ]`) {
		t.Error("LVM must be read-only")
	}
	if rsync[len(rsync)-1] != "/mnt/user/imported-DiskStation-aaaa/volume_1/" || !strings.Contains(strings.Join(rsync, " "), "--exclude=@eaDir") {
		t.Errorf("rsync args %q", rsync)
	}
}

// A failure halfway still tears everything down.
func TestCopyInFromSynologyTearsDownOnFailure(t *testing.T) {
	e := synologyEnv(t, "sdh", "sdi", "sdj")
	e.run.out["-s TYPE /dev/md/frimport0"] = sysexec.Result{Output: []byte("ext4\n")}
	e.run.out["-s TYPE /dev/md/frimport1"] = sysexec.Result{Output: []byte("ext4\n")}
	// no mount appears for md0 -> tempMount fails
	p, _ := e.b.PlanOp(context.Background(), OpCopyIn, []byte(`{"raid":"DiskStation-aaaa"}`))
	p.Params = []byte(`{"raid":"DiskStation-aaaa"}`)
	if err := e.b.ApplyOp(context.Background(), p, func(storage.Progress) {}); err == nil {
		t.Fatal("expected failure")
	}
	calls := strings.Join(e.run.calls, "\n")
	for _, want := range []string{"mdadm --stop /dev/md/frimport0", "mdadm --stop /dev/md/frimport1"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing teardown %q:\n%s", want, calls)
		}
	}
}
