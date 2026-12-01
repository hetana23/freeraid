package snapraid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
)

// OpParitySwap moves a parity slot to a bigger new disk by copying the
// parity file, so the array stays protected throughout — unlike replacing
// the parity disk and recomputing parity. The old parity disk can then
// become a data disk. This is how a data disk larger than the current
// parity gets into the array: swap parity to the big disk, reuse the old
// parity disk as data (or add the next big disk as data later).
const OpParitySwap = "parity-swap"

// ParitySwapParams selects the parity slot and the new disk.
type ParitySwapParams struct {
	Slot string `json:"slot"` // parity1, parity2, ...
	ID   string `json:"id"`   // by-id name of an unassigned disk, at least as large
	// ReuseOld formats the old parity disk as a new data disk afterwards.
	ReuseOld   bool   `json:"reuseOld"`
	Filesystem string `json:"filesystem"` // for the reused disk: xfs (default), ext4, btrfs
}

// swapMountDir is where the new parity disk is mounted while it is filled.
const swapMountDir = "/mnt/parity-new"

// parityFiles are what a parity disk holds for SnapRAID: the parity file and
// possibly a content copy (when there are few data disks, see NewLayout).
var parityFiles = []string{"snapraid.parity", ".snapraid.content"}

type swap struct {
	old      Disk
	oldDisk  storage.Disk
	disk     storage.Disk
	label    string
	reuse    bool
	dataSlot string // slot for the reused old disk
	dataFS   string
	sc       config.SnapRAIDConfig // parity moved
	scReuse  config.SnapRAIDConfig // parity moved and old disk added as data
}

func (b *Backend) checkParitySwap(ctx context.Context, sp ParitySwapParams) (swap, error) {
	refuse := func(format string, a ...any) (swap, error) {
		return swap{}, &storage.RefusedError{Reason: "패리티를 옮길 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	if b.layoutOpt == nil {
		return swap{}, fmt.Errorf("%w: %s", storage.ErrUnknownOp, OpParitySwap)
	}
	if !b.layoutOpt.Writable {
		return swap{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	old, ok := b.slot(sp.Slot)
	if !ok || !strings.HasPrefix(sp.Slot, "parity") {
		return refuse("패리티 슬롯 %q가 없음", sp.Slot)
	}
	if r := b.RebuildPending(); len(r) > 0 {
		return refuse("%s 복구가 끝난 뒤에 하세요", strings.Join(r, ", "))
	}
	if err := b.RebuildReady(); err != nil { // every disk mounted
		return refuse("%v", err)
	}
	b.mu.Lock()
	st := b.status
	b.mu.Unlock()
	if st != nil && st.SyncInProgress {
		return refuse("중단된 동기화가 있습니다 — 먼저 동기화를 끝내세요")
	}

	found, err := b.lister.List(ctx)
	if err != nil {
		return swap{}, err
	}
	s := swap{old: old, reuse: sp.ReuseOld}
	var newOK, oldOK bool
	for _, x := range found {
		if x.ID == sp.ID {
			s.disk, newOK = x, true
		}
		if x.Device == b.resolve(old.ID) {
			s.oldDisk, oldOK = x, true
		}
	}
	switch {
	case !newOK:
		return refuse("디스크 %s를 찾을 수 없음", sp.ID)
	case !oldOK:
		return refuse("%s 디스크를 찾을 수 없음", old.Name)
	case s.disk.System:
		return refuse("%s는 부팅/시스템 디스크", s.disk.Name)
	case s.disk.SizeBytes < s.oldDisk.SizeBytes:
		return refuse("새 디스크(%s)가 지금 패리티(%s)보다 작음", gbs(s.disk.SizeBytes), gbs(s.oldDisk.SizeBytes))
	}
	for _, p := range s.disk.Partitions {
		if len(p.Mountpoints) > 0 {
			return refuse("%s는 사용 중 (%s에 마운트됨)", s.disk.Name, strings.Join(p.Mountpoints, ", "))
		}
	}
	for _, m := range b.members() {
		if m.ID == sp.ID || b.resolve(m.ID) == s.disk.Device {
			return refuse("%s는 이미 어레이의 %s", s.disk.Name, m.Name)
		}
	}
	s.label = "FR-PARITY" + strings.TrimPrefix(old.Name, "parity")

	sc := b.editable()
	sc.Parity = slices.Clone(sc.Parity)
	sc.Data = slices.Clone(sc.Data)
	i, _ := strconv.Atoi(strings.TrimPrefix(old.Name, "parity"))
	sc.Parity[i-1] = sp.ID
	if err := sc.Validate(); err != nil {
		return refuse("%v", err)
	}
	s.sc = sc

	if s.reuse {
		// The old disk becomes data: it must not exceed any parity disk.
		byDev := map[string]storage.Disk{}
		for _, x := range found {
			byDev[x.Device] = x
		}
		for _, m := range b.layout.Parity {
			size := byDev[b.resolve(m.ID)].SizeBytes
			if m.Name == old.Name {
				size = s.disk.SizeBytes
			}
			if s.oldDisk.SizeBytes > size {
				return refuse("옛 패리티 디스크(%s)를 데이터로 쓰려면 %s(%s)보다 작아야 함", gbs(s.oldDisk.SizeBytes), m.Name, gbs(size))
			}
		}
		next := 1
		for _, d := range sc.Data {
			if n, err := strconv.Atoi(strings.TrimPrefix(d.Slot, "disk")); err == nil && n >= next {
				next = n + 1
			}
		}
		s.dataSlot = fmt.Sprintf("disk%d", next)
		s.dataFS = sp.Filesystem
		if s.dataFS == "" {
			s.dataFS = "xfs"
		}
		r := sc
		r.Data = append(slices.Clone(sc.Data), config.DataSlot{Slot: s.dataSlot, ID: old.ID})
		if err := r.Validate(); err != nil {
			return refuse("%v", err)
		}
		s.scReuse = r
	}
	return s, nil
}

func (b *Backend) planParitySwap(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	var sp ParitySwapParams
	if err := json.Unmarshal(params, &sp); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"slot": "parity1", "id": "...", "reuseOld": true}`}
	}
	s, err := b.checkParitySwap(ctx, sp)
	if err != nil {
		return storage.Plan{}, err
	}
	p := storage.Plan{
		Title: fmt.Sprintf("패리티를 더 큰 디스크로 옮기기: %s", s.old.Name),
		Steps: []storage.Step{
			{Title: fmt.Sprintf("새 디스크 %s (%s, %s): 파티션 테이블 초기화 → GPT 파티션 1개 → ext4 포맷 (라벨 %s)",
				s.disk.Name, s.disk.Model, gbs(s.disk.SizeBytes), s.label), Destructive: true},
			{Title: fmt.Sprintf("%s의 패리티 파일을 새 디스크로 복사 (오래 걸림, 그동안 동기화는 기다림)", s.old.Name)},
			{Title: fmt.Sprintf("부팅 USB의 freeraid.yaml에서 %s를 새 디스크로 바꿈 (이전 파일은 .bak)", s.old.Name)},
		},
		Warnings: []string{fmt.Sprintf("새 디스크 %s(%s)의 모든 데이터가 지워집니다", s.disk.Name, s.disk.Model)},
		Destroys: []storage.DiskRef{{Slot: s.old.Name, ID: s.disk.ID, Device: s.disk.Device, Model: s.disk.Model,
			Serial: s.disk.Serial, SizeBytes: s.disk.SizeBytes}},
	}
	if s.reuse {
		p.Steps = append(p.Steps, storage.Step{Title: fmt.Sprintf("옛 패리티 디스크 %s (%s): %s 포맷 → 새 데이터 디스크 %s", s.oldDisk.Name, gbs(s.oldDisk.SizeBytes), s.dataFS, s.dataSlot), Destructive: true})
		p.Destroys = append(p.Destroys, storage.DiskRef{Slot: s.dataSlot, ID: s.old.ID, Device: s.oldDisk.Device,
			Model: s.oldDisk.Model, Serial: s.oldDisk.Serial, SizeBytes: s.oldDisk.SizeBytes})
		p.Warnings = append(p.Warnings, fmt.Sprintf("복사가 끝난 뒤 옛 패리티 디스크 %s의 패리티 파일이 지워지고 빈 데이터 디스크가 됩니다", s.oldDisk.Name))
	} else {
		p.Warnings = append(p.Warnings, fmt.Sprintf("옛 패리티 디스크 %s는 그대로 두고 어레이에서만 뺍니다 (미할당)", s.oldDisk.Name))
	}
	p.Steps = append(p.Steps, storage.Step{Title: "freeraidd 재시작 → 새 구성으로 마운트"})
	p.Warnings = append(p.Warnings, "복사하는 동안에도 어레이는 계속 보호됩니다 (옛 패리티가 그대로 있음)")
	return p, nil
}

func (b *Backend) applyParitySwap(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var sp ParitySwapParams
	if err := json.Unmarshal(p.Params, &sp); err != nil {
		return err
	}
	s, err := b.checkParitySwap(ctx, sp)
	if err != nil {
		return errors.New("aborted before touching the disk: " + err.Error())
	}
	// No status/diff/sync may change the parity while it is copied.
	b.refreshMu.Lock()
	err = b.copyParity(ctx, s, report)
	b.refreshMu.Unlock()
	if err != nil {
		return err
	}
	// From here the new disk holds a full copy: save it as the parity first,
	// so whatever happens next the saved layout is a working one.
	if err := b.layoutOpt.Save(s.sc, report); err != nil {
		return err
	}
	if s.reuse {
		report(storage.Progress{Indefinite: true, Message: s.dataSlot + " 포맷 중", LogLine: "unmount and format old " + s.old.Name})
		// A failure here still restarts into the saved layout (parity moved,
		// old disk unassigned): the running layout must not differ from it.
		if err := b.systemctl(ctx, "stop", s.old.Unit()); err != nil {
			_ = b.layoutOpt.Commit(s.sc, report)
			return fmt.Errorf("패리티는 옮겼지만 옛 디스크를 해제하지 못해 데이터로 추가하지 못함: %w", err)
		}
		label := "FR-DISK" + strings.TrimPrefix(s.dataSlot, "disk")
		if err := b.prep.Format(ctx, s.old.ID, label, s.dataFS, false); err != nil {
			_ = b.layoutOpt.Commit(s.sc, report)
			return fmt.Errorf("패리티는 옮겼지만 옛 디스크 포맷 실패 (%s): %w", s.old.ID, err)
		}
		return b.layoutOpt.Commit(s.scReuse, report)
	}
	return b.layoutOpt.Commit(s.sc, report)
}

// copyParity formats the new disk, mounts it beside the array and copies the
// parity disk's SnapRAID files with progress.
func (b *Backend) copyParity(ctx context.Context, s swap, report func(storage.Progress)) error {
	report(storage.Progress{Indefinite: true, Message: "새 디스크 포맷 중", LogLine: fmt.Sprintf("format %s (%s)", s.disk.ID, s.label)})
	if err := b.prep.Format(ctx, s.disk.ID, s.label, "ext4", true); err != nil {
		return fmt.Errorf("new disk %s: %w", s.disk.ID, err)
	}
	tmp := Disk{Name: "parity-new", ID: s.disk.ID, Dir: swapMountDir}
	unmount, err := b.tempMount(ctx, DiskUnit(tmp), swapMountDir)
	if err != nil {
		return err
	}
	defer unmount()

	var total uint64
	var files []string
	for _, f := range parityFiles {
		if fi, err := os.Stat(b.root + filepath.Join(s.old.Dir, f)); err == nil && fi.Mode().IsRegular() {
			files = append(files, f)
			total += uint64(fi.Size())
		}
	}
	if !slices.Contains(files, "snapraid.parity") {
		return fmt.Errorf("%s에 패리티 파일이 없습니다 (동기화한 적이 없으면 옮길 필요 없이 교체하세요)", s.old.Dir)
	}
	pr := &copyProgress{total: total, start: b.now(), now: b.now, report: report}
	for _, f := range files {
		src, dst := b.root+filepath.Join(s.old.Dir, f), b.root+filepath.Join(swapMountDir, f)
		pr.LogLine = "copy " + filepath.Join(s.old.Dir, f) + " → " + filepath.Join(swapMountDir, f)
		if err := copyFile(ctx, src, dst, pr); err != nil {
			_ = os.Remove(dst)
			return fmt.Errorf("패리티 복사 실패: %w", err)
		}
	}
	slog.Info("parity copied", "slot", s.old.Name, "to", s.disk.ID, "bytes", total)
	return nil
}

// tempMount starts a transient mount unit and checks the mount is really
// there — never copy into the RAM root because a mount silently failed.
func (b *Backend) tempMount(ctx context.Context, unit File, dir string) (func(), error) {
	path := filepath.Join(b.unitDir, filepath.Base(unit.Path))
	name := filepath.Base(unit.Path)
	if err := writeFileAtomic(path, []byte(unit.Content)); err != nil {
		return nil, err
	}
	cleanup := func() {
		c := context.WithoutCancel(ctx)
		if err := b.systemctl(c, "stop", name); err != nil {
			slog.Warn("temporary unmount", "unit", name, "err", err)
		}
		_ = os.Remove(path)
		_ = b.systemctl(c, "daemon-reload")
	}
	if err := b.systemctl(ctx, "daemon-reload"); err != nil {
		cleanup()
		return nil, err
	}
	if err := b.systemctl(ctx, "start", name); err != nil {
		cleanup()
		return nil, fmt.Errorf("mount %s: %w", dir, err)
	}
	if m, _ := b.mounts(); m == nil || m[dir] == (mountInfo{}) {
		cleanup()
		return nil, fmt.Errorf("%s is not mounted after starting %s", dir, name)
	}
	return cleanup, nil
}

type copyProgress struct {
	total, done uint64
	start, last time.Time
	now         func() time.Time
	report      func(storage.Progress)
	LogLine     string
}

func (c *copyProgress) add(n int, force bool) {
	c.done += uint64(n)
	t := c.now()
	if !force && t.Sub(c.last) < time.Second {
		return
	}
	c.last = t
	p := storage.Progress{BytesDone: c.done, LogLine: c.LogLine}
	c.LogLine = ""
	if c.total > 0 {
		p.Percent = float64(c.done) * 100 / float64(c.total)
	}
	if el := t.Sub(c.start).Seconds(); el > 0 {
		p.BytesPerS = uint64(float64(c.done) / el)
		if p.BytesPerS > 0 && c.total > c.done {
			p.ETA = time.Duration(float64(c.total-c.done)/float64(p.BytesPerS)) * time.Second
		}
	}
	p.Message = fmt.Sprintf("패리티 복사 %s / %s", gbs(c.done), gbs(c.total))
	c.report(p)
}

// copyFile copies src to dst in large chunks, honouring cancellation, and
// syncs dst before returning.
func copyFile(ctx context.Context, src, dst string, pr *copyProgress) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	buf := make([]byte, 8<<20)
	for {
		if err := ctx.Err(); err != nil {
			out.Close()
			return err
		}
		n, rerr := in.Read(buf)
		if n > 0 {
			if _, err := out.Write(buf[:n]); err != nil {
				out.Close()
				return err
			}
			pr.add(n, false)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			return rerr
		}
	}
	pr.add(0, true)
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(dst); err != nil || st.Size() != fi.Size() {
		return fmt.Errorf("copied size mismatch for %s", filepath.Base(dst))
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime()) // lastSync reads content-file times
}
