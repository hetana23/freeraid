package snapraid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

// OpCopyIn copies the files of a disk that is not part of the array (a
// Windows NTFS disk, an external exFAT drive, an old Linux disk) into a pool
// folder — docs/ko/design-migration.md §3. The source is mounted read-only
// with journal replay disabled, so it is never written.
const OpCopyIn = "copy-in"

// CopyInParams selects the source partition and the destination folder.
type CopyInParams struct {
	ID        string `json:"id"`        // by-id name of the source disk
	Partition string `json:"partition"` // partition name from discovery, e.g. sdb1
	Folder    string `json:"folder"`    // folder in the pool; default imported-<label|partition>
	// RAID selects a foreign RAID disk set (Synology) by host name instead
	// of a single partition; see raid.go.
	RAID string `json:"raid,omitempty"`
}

// importMountRoot holds read-only source mounts during a copy.
const importMountRoot = "/mnt/import"

// readOnlyMounts maps lsblk fstypes to the kernel type and options that
// mount them without writing anything, journal replay included.
var readOnlyMounts = map[string]struct{ typ, opts string }{
	"ntfs":  {"ntfs3", "ro,noatime"},
	"exfat": {"exfat", "ro,noatime"},
	"vfat":  {"vfat", "ro,noatime,utf8"},
	"ext2":  {"ext2", "ro,noatime"},
	"ext3":  {"ext3", "ro,noatime,noload"},
	"ext4":  {"ext4", "ro,noatime,noload"},
	"xfs":   {"xfs", "ro,noatime,norecovery"},
	"btrfs": {"btrfs", "ro,noatime,rescue=nologreplay"},
}

// copyExcludes are OS housekeeping files not worth importing.
var copyExcludes = []string{
	"System Volume Information", "$RECYCLE.BIN", "$Recycle.Bin", "RECYCLER",
	"pagefile.sys", "hiberfil.sys", "swapfile.sys", "DumpStack.log.tmp",
	".Trashes", ".Spotlight-V100", ".fseventsd", ".TemporaryItems", "lost+found",
}

// folderRE allows readable folder names (Korean included) but no paths.
var folderRE = regexp.MustCompile(`^[\p{L}\p{N} _.()\-]{1,100}$`)

// SourceSupport tells the UI what can be done with a partition's filesystem
// ("" = can be copied).
func SourceSupport(fstype string) string {
	switch {
	case readOnlyMounts[fstype].typ != "":
		return ""
	case fstype == "linux_raid_member":
		return "Synology/RAID 디스크 — 파티션이 아니라 RAID 묶음으로 가져오세요"
	case fstype == "LVM2_member":
		return "LVM 디스크 — 아직 지원하지 않음"
	case fstype == "apfs" || fstype == "hfsplus":
		return "macOS 디스크 — 아직 지원하지 않음"
	case fstype == "":
		return "파일시스템 없음"
	default:
		return "지원하지 않는 파일시스템 (" + fstype + ")"
	}
}

type copyIn struct {
	disk   storage.Disk
	part   storage.Partition
	src    string // device path of the partition (by-id)
	mount  string
	dest   string // folder in the pool
	folder string
}

func (b *Backend) checkCopyIn(ctx context.Context, cp CopyInParams) (copyIn, error) {
	refuse := func(format string, a ...any) (copyIn, error) {
		return copyIn{}, &storage.RefusedError{Reason: "가져올 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	mounts, err := b.mounts()
	if err != nil {
		return copyIn{}, err
	}
	if _, up := mounts[b.layout.Pool.Mount]; !up {
		return refuse("어레이가 정지되어 있습니다 — 먼저 시작하세요")
	}
	if r := b.RebuildPending(); len(r) > 0 {
		return refuse("%s 복구가 끝난 뒤에 하세요", strings.Join(r, ", "))
	}
	found, err := b.lister.List(ctx)
	if err != nil {
		return copyIn{}, err
	}
	var c copyIn
	ok := false
	for _, d := range found {
		if d.ID == cp.ID {
			c.disk, ok = d, true
		}
	}
	switch {
	case !ok:
		return refuse("디스크 %s를 찾을 수 없음", cp.ID)
	case c.disk.System:
		return refuse("%s는 부팅/시스템 디스크", c.disk.Name)
	}
	for _, m := range b.inUse() {
		if m.ID == cp.ID || b.resolve(m.ID) == c.disk.Device {
			return refuse("%s는 어레이의 %s — 어레이 디스크의 파일은 이미 풀에 있습니다", c.disk.Name, m.Name)
		}
	}
	idx := -1
	for i, p := range c.disk.Partitions {
		if p.Name == cp.Partition {
			c.part, idx = p, i
		}
	}
	if idx < 0 {
		return refuse("%s에 파티션 %s가 없음", c.disk.Name, cp.Partition)
	}
	if why := SourceSupport(c.part.FSType); why != "" {
		return refuse("%s: %s", c.part.Name, why)
	}
	if len(c.part.Mountpoints) > 0 {
		return refuse("%s는 이미 %s에 마운트되어 있음", c.part.Name, strings.Join(c.part.Mountpoints, ", "))
	}
	// Partition numbers come from the kernel name (sdb1, nvme0n1p2).
	num := regexp.MustCompile(`(\d+)$`).FindString(c.part.Name)
	if num == "" || c.disk.Name == c.part.Name {
		return refuse("파티션 번호를 알 수 없음 (%s)", c.part.Name)
	}
	c.src = filepath.Join(b.byIDDir, cp.ID+"-part"+num)
	if b.resolve(cp.ID+"-part"+num) == "" {
		return refuse("%s 장치를 찾을 수 없음", c.src)
	}
	c.folder = cp.Folder
	if c.folder == "" {
		name := c.part.Label
		if name == "" {
			name = c.part.Name
		}
		c.folder = "imported-" + name
	}
	if !folderRE.MatchString(c.folder) || c.folder == "." || c.folder == ".." || c.folder == "system" {
		return refuse("폴더 이름 %q는 쓸 수 없음 (글자·숫자·공백·_.-() 만, 'system' 제외)", c.folder)
	}
	c.mount = path.Join(importMountRoot, c.part.Name)
	c.dest = path.Join(b.layout.Pool.Mount, c.folder)
	return c, nil
}

func (b *Backend) planCopyIn(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	var cp CopyInParams
	if err := json.Unmarshal(params, &cp); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"id": "...", "partition": "sdb1", "folder": "..."}`}
	}
	if cp.RAID != "" {
		return b.planCopyInRAID(ctx, cp)
	}
	c, err := b.checkCopyIn(ctx, cp)
	if err != nil {
		return storage.Plan{}, err
	}
	label := ""
	if c.part.Label != "" {
		label = fmt.Sprintf(" '%s'", c.part.Label)
	}
	p := storage.Plan{
		Title: fmt.Sprintf("파일 가져오기: %s → %s", c.part.Name, c.dest),
		Steps: []storage.Step{
			{Title: fmt.Sprintf("%s (%s %s%s, %s) 을 읽기 전용으로 마운트 — 원본은 바뀌지 않음", c.part.Name, c.disk.Model, c.part.FSType, label, gbs(c.part.SizeBytes))},
			{Title: "원본 사용량과 풀 여유 공간 비교 (모자라면 복사하지 않음)"},
			{Title: fmt.Sprintf("모든 파일을 %s 로 복사 (중단해도 다시 실행하면 이어서 진행)", c.dest)},
			{Title: "마운트 해제"},
		},
		Warnings: []string{
			"복사한 파일은 다음 동기화부터 패리티로 보호됩니다",
			"Windows/macOS 의 시스템 파일(휴지통, 페이지 파일 등)은 건너뜁니다",
		},
	}
	if _, err := os.Stat(b.root + c.dest); err == nil {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s 폴더가 이미 있습니다 — 같은 파일은 건너뜁니다. 이름이 같고 내용이 다른 파일은 지우지 않고 이름 뒤에 .이전-날짜 를 붙여 남깁니다", c.dest))
	}
	return p, nil
}

func (b *Backend) applyCopyIn(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var cp CopyInParams
	if err := json.Unmarshal(p.Params, &cp); err != nil {
		return err
	}
	if cp.RAID != "" {
		return b.applyCopyInRAID(ctx, cp, report)
	}
	c, err := b.checkCopyIn(ctx, cp)
	if err != nil {
		return err
	}
	ro := readOnlyMounts[c.part.FSType]
	unit := File{Path: path.Join(UnitDir, MountUnitName(c.mount)), Content: header + fmt.Sprintf(`[Unit]
Description=freeRaid import source %s (read-only)
DefaultDependencies=no

[Mount]
What=%s
Where=%s
Type=%s
Options=%s
`, c.part.Name, c.src, c.mount, ro.typ, ro.opts)}
	report(storage.Progress{Indefinite: true, Message: c.part.Name + " 읽기 전용 마운트", LogLine: fmt.Sprintf("mount %s (%s, %s) on %s", c.src, ro.typ, ro.opts, c.mount)})
	unmount, err := b.tempMount(ctx, unit, c.mount)
	if err != nil {
		return err
	}
	defer unmount()

	_, srcUsed, err := b.statfs(c.mount)
	if err != nil {
		return err
	}
	poolSize, poolUsed, err := b.statfs(b.layout.Pool.Mount)
	if err != nil {
		return err
	}
	if free := poolSize - poolUsed; srcUsed > free {
		return fmt.Errorf("풀 여유 공간(%s)이 원본 사용량(%s)보다 적습니다 — 디스크를 추가한 뒤 다시 하세요", gbs(free), gbs(srcUsed))
	}
	if err := os.MkdirAll(b.root+c.dest, 0o755); err != nil {
		return err
	}

	if err := b.rsyncInto(ctx, []string{c.src}, c.mount, c.dest, nil, report); err != nil {
		return err
	}
	report(storage.Progress{Percent: 100, Message: "복사 완료 — 동기화하면 보호됩니다", LogLine: "copied to " + c.dest})
	return nil
}

// rsyncInto copies the tree under src into dest (which must exist),
// skipping OS housekeeping files, with progress.
// A file that is already there with other contents is kept under a new name,
// and a second look makes sure that nothing is missing. disks are the device
// nodes src is read from.
func (b *Backend) rsyncInto(ctx context.Context, disks []string, src, dest string, rules []string, report func(storage.Progress)) error {
	// Files are given to nobody:users like everything written through SMB
	// (docs/ko/design-shares.md), so shares can change them right away.
	args := []string{"-rltS", "-8", "--partial-dir=" + partialDir, "--info=progress2", "--no-inc-recursive",
		"--backup", "--suffix=.이전-" + b.now().Format("20060102-150405"),
		"--chown=nobody:users", "--chmod=D775,F664"}
	for _, x := range copyExcludes {
		args = append(args, "--exclude=/"+x)
	}
	args = append(args, rules...)
	args = append(args, src+"/", dest+"/")
	report(storage.Progress{Indefinite: true, Message: "파일 목록 만드는 중", LogLine: "rsync " + strings.Join(args, " ")})
	b.clearTemp(src, dest)
	unplugged := watch(disks)
	start, errs := b.now(), b.btrfsErrors(ctx, src)
	var last string
	damaged := map[string]bool{}
	res, err := b.lineRun(ctx, func(line string) {
		if pr, ok := parseRsyncProgress(line); ok {
			report(storage.Progress{Percent: pr.percent, BytesDone: pr.bytes, BytesPerS: pr.speed, ETA: pr.eta,
				Message: fmt.Sprintf("복사 %s · %d%%", gbs(pr.bytes), int(pr.percent))})
			return
		}
		if t := strings.TrimSpace(line); t != "" {
			last = t
			if m := reReadError.FindStringSubmatch(t); m != nil {
				if rel, err := filepath.Rel(src, m[1]); err == nil && filepath.IsLocal(rel) {
					damaged[rel] = true
				}
			}
			report(storage.Progress{Indefinite: true, Message: t, LogLine: t})
		}
	}, "rsync", args...)
	if err != nil {
		return err
	}
	if unplugged() {
		return errors.New("복사하는 동안 원본 디스크의 연결이 끊겼습니다. 케이블을 확인하고 다시 실행하면 이어서 복사합니다")
	}
	// 24: some source files vanished during the copy — impossible on a
	// read-only mount, but harmless if it happens. 23: some files could not be
	// copied; the second look tells which.
	if res.ExitCode != 0 && res.ExitCode != 24 && res.ExitCode != 23 {
		return fmt.Errorf("rsync: exit %d: %s (다시 실행하면 이어서 복사)", res.ExitCode, last)
	}
	report(storage.Progress{Indefinite: true, Message: "빠진 파일이 없는지 확인하는 중"})
	hidden := b.btrfsErrors(ctx, src) > errs
	if hidden {
		for _, f := range b.btrfsDamaged(ctx, src, start) {
			if !damaged[f] {
				b.setAside(src, dest, f)
				damaged[f] = true
			}
		}
	}
	first, missing := res.ExitCode, 0
	var names []string
	res, err = b.lineRun(ctx, func(line string) {
		if f, ok := strings.CutPrefix(line, "missing "); ok && !strings.HasSuffix(f, "/") {
			if missing++; missing <= 3 {
				names = append(names, f)
			}
			if missing <= 10 {
				report(storage.Progress{Indefinite: true, LogLine: line})
			}
		}
	}, "rsync", append([]string{"--dry-run", "--out-format=missing %n"}, args...)...)
	if err != nil {
		return err
	}
	list := strings.Join(names, ", ")
	if missing > len(names) {
		list += " 등"
	}
	switch {
	case missing > 0 && missing <= len(damaged) && res.ExitCode == 0:
		for f := range damaged {
			b.salvage(dest, f)
		}
		return fmt.Errorf("원본 디스크에서 손상된 파일 %d개를 온전히 읽지 못했습니다: %s. 나머지는 모두 복사했습니다. 읽은 부분은 이름에 '.손상' 을 붙여 두었습니다", missing, list)
	case missing > 0:
		return fmt.Errorf("파일 %d개가 복사되지 않았습니다: %s (다시 실행하면 이어서 복사)", missing, list)
	case res.ExitCode != 0 || first == 23:
		return fmt.Errorf("복사가 끝까지 되지 않았습니다: %s (다시 실행하면 이어서 복사)", last)
	case hidden && len(damaged) == 0:
		return errors.New("원본 디스크에 손상된 부분이 있지만 어느 파일인지 알 수 없습니다. 복사한 파일을 확인하기 전에는 원본 디스크를 지우지 마세요")
	}
	report(storage.Progress{Indefinite: true, LogLine: "확인: 빠진 파일 없음"})
	slog.Info("copy-in finished", "from", src, "to", dest, "took", b.now().Sub(start).Round(time.Second))
	return nil
}

const partialDir = ".freeraid-partial"

var reReadError = regexp.MustCompile(`read errors mapping "(.+)": `)

type rsyncProgress struct {
	bytes   uint64
	percent float64
	speed   uint64
	eta     time.Duration
}

// "  1234567890  45%   12.34MB/s    0:01:23 (xfr#12, to-chk=3/20)"
// (rsync prints byte counts with thousands separators.)
var reRsync = regexp.MustCompile(`^\s*([\d,]+)\s+(\d+)%\s+([\d.]+)([kMGT]?B)/s\s+(\d+):(\d+):(\d+)`)

func parseRsyncProgress(line string) (rsyncProgress, bool) {
	m := reRsync.FindStringSubmatch(line)
	if m == nil {
		return rsyncProgress{}, false
	}
	var p rsyncProgress
	p.bytes, _ = strconv.ParseUint(strings.ReplaceAll(m[1], ",", ""), 10, 64)
	p.percent, _ = strconv.ParseFloat(m[2], 64)
	v, _ := strconv.ParseFloat(m[3], 64)
	mult := map[string]float64{"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12}[m[4]]
	p.speed = uint64(v * mult)
	h, _ := strconv.Atoi(m[5])
	mi, _ := strconv.Atoi(m[6])
	s, _ := strconv.Atoi(m[7])
	p.eta = time.Duration(h)*time.Hour + time.Duration(mi)*time.Minute + time.Duration(s)*time.Second
	return p, true
}
