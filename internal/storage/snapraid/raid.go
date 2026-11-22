package snapraid

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/freeraid/freeraid/internal/storage"
)

// Copy-in from foreign RAID disks — docs/ko/design-migration.md §4.
//
// A Synology volume (SHR or Basic) is md RAID on partitions 3/5/6..., often
// with LVM on top, then btrfs or ext4. The whole stack is brought up
// read-only — md arrays with --readonly, LVM with read-only metadata and
// read-only LVs, filesystems with journal replay off — copied with rsync and
// torn down again. The image never assembles md or activates LVM on its own
// (udev rules overridden), so attaching the disks changes nothing either.

// raidMinPartition skips Synology's system (1) and swap (2) arrays.
const raidMinPartition = 3

// synologyExcludes are DSM's own folders: thumbnails, recycle bins,
// snapshots and the top-level @system folders (@database, @appstore, ...).
var synologyExcludes = []string{"@eaDir", "#recycle", "#snapshot", "/@*", ".SynologyWorkingDirectory"}

type mdMember struct {
	part, path string // partition name (sdg5) and by-id device path
	disk       string // disk name (sdg)
	uuid, name string
	level      string
	devices    int
}

// examine reads one md superblock (read-only).
func (b *Backend) examine(ctx context.Context, path string) (map[string]string, error) {
	r, err := b.run(ctx, "mdadm", "--examine", "--export", path)
	if err != nil {
		return nil, err
	}
	if r.ExitCode != 0 {
		return nil, fmt.Errorf("mdadm --examine %s: exit %d: %s", path, r.ExitCode, lastLine(r.Output))
	}
	kv := map[string]string{}
	for _, l := range strings.Split(string(r.Output), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(l), "="); ok {
			kv[k] = v
		}
	}
	return kv, nil
}

func (b *Backend) mdMembers(ctx context.Context) ([]mdMember, error) {
	found, err := b.lister.List(ctx)
	if err != nil {
		return nil, err
	}
	members := map[string]bool{}
	for _, m := range b.members() {
		members[b.resolve(m.ID)] = true
	}
	var out []mdMember
	for _, d := range found {
		if d.System || members[d.Device] {
			continue
		}
		for _, p := range d.Partitions {
			if p.FSType != "linux_raid_member" {
				continue
			}
			num := regexp.MustCompile(`(\d+)$`).FindString(p.Name)
			if n, _ := strconv.Atoi(num); n < raidMinPartition || p.Name == d.Name {
				continue
			}
			devPath := filepath.Join(b.byIDDir, d.ID+"-part"+num)
			kv, err := b.examine(ctx, devPath)
			if err != nil {
				slog.Warn("md superblock", "partition", p.Name, "err", err)
				continue
			}
			n, _ := strconv.Atoi(kv["MD_DEVICES"])
			out = append(out, mdMember{part: p.Name, path: devPath, disk: d.Name,
				uuid: kv["MD_UUID"], name: kv["MD_NAME"], level: kv["MD_LEVEL"], devices: n})
		}
	}
	return out, nil
}

// raidHost groups arrays by the NAS they came from ("DiskStation:2" -> DiskStation).
func raidHost(m mdMember) string {
	if h, _, ok := strings.Cut(m.name, ":"); ok && h != "" {
		return h
	}
	return "raid-" + strings.SplitN(m.uuid, ":", 2)[0]
}

// needed is how many members an md array needs to start (degraded).
func needed(level string, devices int) int {
	switch level {
	case "raid1":
		return 1
	case "raid4", "raid5":
		return devices - 1
	case "raid6":
		return devices - 2
	case "raid10":
		return devices/2 + devices%2
	default: // raid0, linear: every member
		return devices
	}
}

// RAIDSources implements storage.ImportSourceLister.
func (b *Backend) RAIDSources(ctx context.Context) ([]storage.RAIDSource, error) {
	mm, err := b.mdMembers(ctx)
	if err != nil {
		return nil, err
	}
	byHost := map[string]*storage.RAIDSource{}
	var hosts []string
	for _, m := range mm {
		h := raidHost(m)
		src := byHost[h]
		if src == nil {
			src = &storage.RAIDSource{Host: h}
			byHost[h] = src
			hosts = append(hosts, h)
		}
		if !slices.Contains(src.Disks, m.disk) {
			src.Disks = append(src.Disks, m.disk)
		}
		i := slices.IndexFunc(src.Arrays, func(a storage.RAIDArray) bool { return a.UUID == m.uuid })
		if i < 0 {
			src.Arrays = append(src.Arrays, storage.RAIDArray{UUID: m.uuid, Name: m.name, Level: m.level, Devices: m.devices})
			i = len(src.Arrays) - 1
		}
		src.Arrays[i].Present++
		src.Arrays[i].Members = append(src.Arrays[i].Members, m.part)
	}
	var out []storage.RAIDSource
	for _, h := range hosts {
		src := byHost[h]
		for _, a := range src.Arrays {
			if a.Present < needed(a.Level, a.Devices) {
				src.Problem = fmt.Sprintf("%s(%s): 디스크 %d개 중 %d개만 연결됨 — 나머지 디스크도 연결하세요", a.Name, a.Level, a.Devices, a.Present)
				break
			}
		}
		out = append(out, *src)
	}
	return out, nil
}

func (b *Backend) raidSource(ctx context.Context, host string) (storage.RAIDSource, error) {
	all, err := b.RAIDSources(ctx)
	if err != nil {
		return storage.RAIDSource{}, err
	}
	for _, s := range all {
		if s.Host == host {
			return s, nil
		}
	}
	return storage.RAIDSource{}, &storage.RefusedError{Reason: fmt.Sprintf("가져올 수 없습니다: RAID 디스크 묶음 %q를 찾을 수 없음", host)}
}

func (b *Backend) checkCopyInRAID(ctx context.Context, cp CopyInParams) (storage.RAIDSource, string, error) {
	refuse := func(format string, a ...any) (storage.RAIDSource, string, error) {
		return storage.RAIDSource{}, "", &storage.RefusedError{Reason: "가져올 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	mounts, err := b.mounts()
	if err != nil {
		return storage.RAIDSource{}, "", err
	}
	if _, up := mounts[b.layout.Pool.Mount]; !up {
		return refuse("어레이가 정지되어 있습니다 — 먼저 시작하세요")
	}
	if r := b.RebuildPending(); len(r) > 0 {
		return refuse("%s 복구가 끝난 뒤에 하세요", strings.Join(r, ", "))
	}
	src, err := b.raidSource(ctx, cp.RAID)
	if err != nil {
		return storage.RAIDSource{}, "", err
	}
	if src.Problem != "" {
		return refuse("%s", src.Problem)
	}
	folder := cp.Folder
	if folder == "" {
		folder = "imported-" + src.Host
	}
	if !folderRE.MatchString(folder) || folder == "." || folder == ".." || folder == "system" {
		return refuse("폴더 이름 %q는 쓸 수 없음 (글자·숫자·공백·_.-() 만, 'system' 제외)", folder)
	}
	return src, folder, nil
}

func (b *Backend) planCopyInRAID(ctx context.Context, cp CopyInParams) (storage.Plan, error) {
	src, folder, err := b.checkCopyInRAID(ctx, cp)
	if err != nil {
		return storage.Plan{}, err
	}
	dest := path.Join(b.layout.Pool.Mount, folder)
	var arrays []string
	for _, a := range src.Arrays {
		arrays = append(arrays, fmt.Sprintf("%s (%s, 디스크 %d/%d: %s)", a.Name, a.Level, a.Present, a.Devices, strings.Join(a.Members, " ")))
	}
	p := storage.Plan{
		Title: fmt.Sprintf("Synology/RAID 디스크에서 가져오기: %s → %s", src.Host, dest),
		Steps: []storage.Step{
			{Title: "RAID 읽기 전용 조립: " + strings.Join(arrays, ", ")},
			{Title: "LVM 이 있으면 읽기 전용으로 활성화 (메타데이터도 쓰지 않음)"},
			{Title: "찾은 볼륨(btrfs/ext4)을 읽기 전용으로 마운트 — 원본은 바뀌지 않음"},
			{Title: "원본 사용량과 풀 여유 공간 비교 (모자라면 복사하지 않음)"},
			{Title: fmt.Sprintf("볼륨마다 %s/<볼륨 이름> 으로 복사 (중단해도 다시 실행하면 이어서 진행)", dest)},
			{Title: "마운트 해제 → LVM 비활성화 → RAID 해제"},
		},
		Warnings: []string{
			"복사한 파일은 다음 동기화부터 패리티로 보호됩니다",
			"Synology 의 시스템 폴더(@로 시작), 썸네일(@eaDir), 휴지통(#recycle)은 건너뜁니다",
			"복사가 끝날 때까지 디스크를 빼지 마세요. 원본 디스크는 Synology 에 다시 꽂아도 그대로입니다",
		},
	}
	for _, a := range src.Arrays {
		if a.Present < a.Devices {
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s 는 디스크 %d개 중 %d개로 조립합니다 (성능 저하 모드, 남은 디스크에 문제가 있으면 일부 파일을 읽지 못할 수 있음)", a.Name, a.Devices, a.Present))
		}
	}
	return p, nil
}

// lvmConfig limits LVM to the assembled md devices and keeps it read-only.
func lvmConfig(vgs []string) string {
	c := `devices { filter = [ "a|^/dev/md|", "r|.*|" ] } global { metadata_read_only = 1 }`
	if len(vgs) > 0 {
		q := make([]string, len(vgs))
		for i, v := range vgs {
			q[i] = strconv.Quote(v)
		}
		c += ` activation { read_only_volume_list = [ ` + strings.Join(q, ", ") + ` ] }`
	}
	return c
}

var vgNameRE = regexp.MustCompile(`^[A-Za-z0-9+_.-]+$`)

func (b *Backend) cmd(ctx context.Context, name string, args ...string) (string, error) {
	r, err := b.run(ctx, name, args...)
	if err != nil {
		return "", err
	}
	if r.ExitCode != 0 {
		return "", fmt.Errorf("%s %s: exit %d: %s", name, args[0], r.ExitCode, lastLine(r.Output))
	}
	return strings.TrimSpace(string(r.Output)), nil
}

type importVolume struct {
	name, dev, fstype, mount string
}

func (b *Backend) applyCopyInRAID(ctx context.Context, cp CopyInParams, report func(storage.Progress)) (err error) {
	src, folder, err := b.checkCopyInRAID(ctx, cp)
	if err != nil {
		return err
	}
	var undo []func()
	defer func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}()
	quiet := context.WithoutCancel(ctx)

	// 1. md arrays, read-only.
	mm, err := b.mdMembers(ctx)
	if err != nil {
		return err
	}
	var mds []string
	for i, a := range src.Arrays {
		md := fmt.Sprintf("/dev/md/frimport%d", i)
		args := []string{"--assemble", "--readonly", "--run", md, "--uuid=" + a.UUID}
		for _, m := range mm {
			if m.uuid == a.UUID {
				args = append(args, m.path)
			}
		}
		report(storage.Progress{Indefinite: true, Message: a.Name + " 읽기 전용 조립", LogLine: "mdadm " + strings.Join(args, " ")})
		if _, err := b.cmd(ctx, "mdadm", args...); err != nil {
			return err
		}
		undo = append(undo, func() {
			if _, err := b.cmd(quiet, "mdadm", "--stop", md); err != nil {
				slog.Warn("stop imported md", "md", md, "err", err)
			}
		})
		mds = append(mds, md)
	}

	// 2. What sits on each array: LVM or a filesystem.
	var vols []importVolume
	var vgs []string
	for i, md := range mds {
		t, _ := b.cmd(ctx, "blkid", "-o", "value", "-s", "TYPE", md)
		switch {
		case t == "LVM2_member":
			vg, err := b.cmd(ctx, "pvs", "--noheadings", "-o", "vg_name", "--config", lvmConfig(nil), md)
			if err != nil {
				return err
			}
			if vg = strings.TrimSpace(vg); vgNameRE.MatchString(vg) && !slices.Contains(vgs, vg) {
				vgs = append(vgs, vg)
			}
		case readOnlyMounts[t].typ != "":
			vols = append(vols, importVolume{name: fmt.Sprintf("md%d", i), dev: md, fstype: t})
		default:
			report(storage.Progress{Indefinite: true, LogLine: fmt.Sprintf("skip %s: %q is not a filesystem or LVM", md, t)})
		}
	}
	if len(vgs) > 0 {
		cfg := lvmConfig(vgs)
		report(storage.Progress{Indefinite: true, Message: "LVM 읽기 전용 활성화", LogLine: "vgchange -ay (read-only) " + strings.Join(vgs, " ")})
		if _, err := b.cmd(ctx, "vgchange", append([]string{"-ay", "--config", cfg}, vgs...)...); err != nil {
			return err
		}
		undo = append(undo, func() {
			if _, err := b.cmd(quiet, "vgchange", append([]string{"-an", "--config", cfg}, vgs...)...); err != nil {
				slog.Warn("deactivate imported LVM", "vgs", vgs, "err", err)
			}
		})
		out, err := b.cmd(ctx, "lvs", append([]string{"--noheadings", "--separator", "|", "-o", "vg_name,lv_name,lv_path", "--config", cfg}, vgs...)...)
		if err != nil {
			return err
		}
		for _, l := range strings.Split(out, "\n") {
			f := strings.Split(strings.TrimSpace(l), "|")
			if len(f) != 3 || !vgNameRE.MatchString(f[1]) || !strings.HasPrefix(f[2], "/dev/") {
				continue
			}
			t, _ := b.cmd(ctx, "blkid", "-o", "value", "-s", "TYPE", f[2])
			if readOnlyMounts[t].typ == "" {
				report(storage.Progress{Indefinite: true, LogLine: fmt.Sprintf("skip %s: %q is not a supported filesystem", f[2], t)})
				continue
			}
			vols = append(vols, importVolume{name: f[1], dev: f[2], fstype: t})
		}
	}
	if len(vols) == 0 {
		return fmt.Errorf("읽을 수 있는 볼륨(btrfs/ext4)을 찾지 못했습니다")
	}

	// 3. Mount every volume read-only, then check space for all of them.
	var srcUsed uint64
	for i := range vols {
		v := &vols[i]
		v.mount = path.Join(importMountRoot, src.Host+"-"+v.name)
		ro := readOnlyMounts[v.fstype]
		unit := File{Path: path.Join(UnitDir, MountUnitName(v.mount)), Content: header + fmt.Sprintf(`[Unit]
Description=freeRaid import source %s/%s (read-only)
DefaultDependencies=no

[Mount]
What=%s
Where=%s
Type=%s
Options=%s
`, src.Host, v.name, v.dev, v.mount, ro.typ, ro.opts)}
		report(storage.Progress{Indefinite: true, Message: v.name + " 읽기 전용 마운트", LogLine: fmt.Sprintf("mount %s (%s, %s) on %s", v.dev, ro.typ, ro.opts, v.mount)})
		unmount, err := b.tempMount(ctx, unit, v.mount)
		if err != nil {
			return err
		}
		undo = append(undo, unmount)
		_, used, err := b.statfs(v.mount)
		if err != nil {
			return err
		}
		srcUsed += used
	}
	poolSize, poolUsed, err := b.statfs(b.layout.Pool.Mount)
	if err != nil {
		return err
	}
	if free := poolSize - poolUsed; srcUsed > free {
		return fmt.Errorf("풀 여유 공간(%s)이 원본 사용량(%s)보다 적습니다 — 디스크를 추가한 뒤 다시 하세요", gbs(free), gbs(srcUsed))
	}

	// 4. Copy each volume into its own folder.
	for _, v := range vols {
		dest := path.Join(b.layout.Pool.Mount, folder, v.name)
		if err := os.MkdirAll(b.root+dest, 0o755); err != nil {
			return err
		}
		if err := b.rsyncInto(ctx, v.mount, dest, synologyExcludes, report); err != nil {
			return fmt.Errorf("%s: %w", v.name, err)
		}
	}
	report(storage.Progress{Percent: 100, Message: "복사 완료 — 동기화하면 보호됩니다", LogLine: "copied to " + path.Join(b.layout.Pool.Mount, folder)})
	return nil
}
