package snapraid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
)

// Disk replacement (design §7.2) happens in two parts:
//
//  1. OpReplace formats the new disk, binds it to the failed disk's slot,
//     marks the slot for rebuild in freeraid.yaml and restarts the daemon.
//  2. The rebuild job (OpRebuild, started automatically after the restart)
//     runs `snapraid fix -d SLOT` and, for data disks, `snapraid check -d
//     SLOT`, then clears the mark and puts the disk back into the pool.
//
// The mark lives on the boot USB so an interrupted rebuild (cancel, crash,
// power loss) resumes instead of leaving a half-empty disk that a later sync
// would write into parity. While a slot is marked, sync and scrub are refused
// and a data disk stays out of the pool.
const (
	OpReplace = "replace"
	OpRebuild = "rebuild"
)

// ReplaceParams selects the slot and the new disk.
type ReplaceParams struct {
	Slot       string `json:"slot"`       // disk2, parity1, ...
	ID         string `json:"id"`         // by-id name of an unassigned disk
	Filesystem string `json:"filesystem"` // data disks: xfs (default), ext4, btrfs
}

// replacement is a checked replace request.
type replacement struct {
	slot    Disk
	parity  bool
	disk    storage.Disk
	label   string
	fs      string
	files   int    // what SnapRAID will restore (data disks, from status)
	usedGB  uint64 // space those files need
	warning []string
	sc      config.SnapRAIDConfig
}

// snapraidName is the name SnapRAID uses for a slot in -d filters: data
// disks keep their slot name, parity levels are "parity", "2-parity", ...
func snapraidName(slot string) string {
	n, ok := strings.CutPrefix(slot, "parity")
	if !ok {
		return slot
	}
	if n == "1" {
		return "parity"
	}
	return n + "-parity"
}

// RebuildPending returns the slots still to be rebuilt.
func (b *Backend) RebuildPending() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.rebuild)
}

func (b *Backend) rebuilding(slot string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Contains(b.rebuild, slot)
}

func (b *Backend) slot(name string) (Disk, bool) {
	for _, m := range b.members() {
		if m.Name == name {
			return m, true
		}
	}
	return Disk{}, false
}

func (b *Backend) checkReplace(ctx context.Context, rp ReplaceParams) (replacement, error) {
	refuse := func(format string, a ...any) (replacement, error) {
		return replacement{}, &storage.RefusedError{Reason: "교체할 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	if b.layoutOpt == nil {
		return replacement{}, fmt.Errorf("%w: %s", storage.ErrUnknownOp, OpReplace)
	}
	if !b.layoutOpt.Writable {
		return replacement{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	if !b.Protected() {
		return refuse("패리티 디스크가 없어 패리티로 복구할 수 없습니다")
	}
	old, ok := b.slot(rp.Slot)
	if !ok {
		return refuse("슬롯 %q가 없음", rp.Slot)
	}
	r := replacement{slot: old, parity: strings.HasPrefix(old.Name, "parity")}
	if b.resolve(old.ID) != "" && !b.rebuilding(old.Name) {
		// Rebuilding from parity while the old disk is still readable is
		// slower and riskier than copying; that upgrade path comes later.
		return refuse("%s의 디스크가 아직 연결되어 있음 — 전원을 끄고 고장 난 디스크를 뺀 다음 새 디스크를 연결하세요", old.Name)
	}

	// SnapRAID rebuilds at most as many disks as there are parity levels.
	lost := 0
	for _, m := range b.members() {
		if m.Name == old.Name || b.resolve(m.ID) == "" || b.rebuilding(m.Name) {
			lost++
		}
	}
	if lost > len(b.layout.Parity) {
		return refuse("없거나 복구 중인 디스크가 %d개로, 패리티 %d개로 복구할 수 있는 수를 넘음", lost, len(b.layout.Parity))
	}

	found, err := b.lister.List(ctx)
	if err != nil {
		return replacement{}, err
	}
	var d storage.Disk
	ok = false
	for _, x := range found {
		if x.ID == rp.ID {
			d, ok = x, true
		}
	}
	switch {
	case !ok:
		return refuse("디스크 %s를 찾을 수 없음", rp.ID)
	case d.System:
		return refuse("%s는 부팅/시스템 디스크", d.Name)
	}
	for _, p := range d.Partitions {
		if len(p.Mountpoints) > 0 {
			return refuse("%s는 사용 중 (%s에 마운트됨)", d.Name, strings.Join(p.Mountpoints, ", "))
		}
	}
	for _, m := range b.members() {
		if m.ID == rp.ID || (b.resolve(m.ID) != "" && b.resolve(m.ID) == d.Device) {
			return refuse("%s는 이미 어레이의 %s", d.Name, m.Name)
		}
	}

	byDev := map[string]storage.Disk{}
	for _, x := range found {
		byDev[x.Device] = x
	}
	var largestData, smallestParity uint64
	for _, m := range b.members() {
		md, ok := byDev[b.resolve(m.ID)]
		if !ok || m.Name == old.Name {
			continue
		}
		if strings.HasPrefix(m.Name, "parity") {
			if smallestParity == 0 || md.SizeBytes < smallestParity {
				smallestParity = md.SizeBytes
			}
		} else {
			largestData = max(largestData, md.SizeBytes)
		}
	}

	b.mu.Lock()
	st := b.status
	b.mu.Unlock()
	if r.parity {
		if d.SizeBytes < largestData {
			return refuse("새 패리티(%s)는 가장 큰 데이터 디스크(%s) 이상이어야 함", gbs(d.SizeBytes), gbs(largestData))
		}
		r.label, r.fs = "FR-PARITY"+strings.TrimPrefix(old.Name, "parity"), "ext4"
	} else {
		if smallestParity > 0 && d.SizeBytes > smallestParity {
			return refuse("새 디스크(%s)가 패리티 디스크(%s)보다 큼", gbs(d.SizeBytes), gbs(smallestParity))
		}
		if st != nil {
			r.files, r.usedGB = st.DiskFiles[old.Name], st.DiskUsedGB[old.Name]
			// SnapRAID rounds down to whole GB; keep one GB of headroom.
			if need := (r.usedGB + 1) * 1e9; r.usedGB > 0 && d.SizeBytes < need {
				return refuse("새 디스크(%s)가 %s의 파일(약 %d GB)을 담기에 작음", gbs(d.SizeBytes), old.Name, r.usedGB)
			}
		}
		r.label = "FR-DISK" + strings.TrimPrefix(old.Name, "disk")
		r.fs = rp.Filesystem
		if r.fs == "" {
			r.fs = "xfs"
		}
	}
	r.disk = d

	switch {
	case st == nil:
		r.warning = append(r.warning, "SnapRAID 상태를 아직 읽지 못해 복구할 파일 수를 알 수 없습니다")
	case st.SyncInProgress:
		r.warning = append(r.warning, "마지막 동기화가 끝나지 않은 상태입니다 — 그 이후에 바뀐 파일은 복구되지 않거나 손상된 채로 복구될 수 있습니다")
	case st.Errors > 0:
		r.warning = append(r.warning, fmt.Sprintf("SnapRAID가 오류 블록 %d개를 보고했습니다 — 일부 파일은 복구되지 않을 수 있습니다", st.Errors))
	}

	sc := b.editable()
	sc.Parity = slices.Clone(sc.Parity)
	sc.Data = slices.Clone(sc.Data)
	if r.parity {
		i, _ := strconv.Atoi(strings.TrimPrefix(old.Name, "parity"))
		sc.Parity[i-1] = rp.ID
	} else {
		for i := range sc.Data {
			if sc.Data[i].Slot == old.Name {
				sc.Data[i].ID = rp.ID
			}
		}
	}
	sc.Rebuild = slices.Clone(b.RebuildPending())
	if !slices.Contains(sc.Rebuild, old.Name) {
		sc.Rebuild = append(sc.Rebuild, old.Name)
	}
	if err := sc.Validate(); err != nil {
		return refuse("%v", err)
	}
	r.sc = sc
	return r, nil
}

func (b *Backend) planReplace(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	var rp ReplaceParams
	if err := json.Unmarshal(params, &rp); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"slot": "disk2", "id": "..."}`}
	}
	r, err := b.checkReplace(ctx, rp)
	if err != nil {
		return storage.Plan{}, err
	}
	restore := "패리티 파일 다시 계산"
	if !r.parity {
		restore = "파일 복구"
		if r.files > 0 {
			restore = fmt.Sprintf("파일 %d개 복구 (약 %d GB)", r.files, r.usedGB)
		}
	}
	p := storage.Plan{
		Title: fmt.Sprintf("디스크 교체: %s", r.slot.Name),
		Steps: []storage.Step{
			{Title: fmt.Sprintf("새 디스크 %s (%s, %s): 파티션 테이블 초기화 → GPT 파티션 1개 → %s 포맷 (라벨 %s)",
				r.disk.Name, r.disk.Model, gbs(r.disk.SizeBytes), r.fs, r.label), Destructive: true},
			{Title: fmt.Sprintf("부팅 USB의 freeraid.yaml에서 %s를 새 디스크로 바꾸고 '복구 필요' 표시 (이전 파일은 .bak)", r.slot.Name)},
			{Title: "freeraidd 재시작 → 새 디스크 마운트"},
			{Title: fmt.Sprintf("자동으로 이어서: snapraid fix -d %s — 패리티로 %s (오래 걸림, 중단돼도 다시 시작하면 이어서 진행)", snapraidName(r.slot.Name), restore)},
		},
		Warnings: []string{fmt.Sprintf("새 디스크 %s(%s)의 모든 데이터가 지워집니다", r.disk.Name, r.disk.Model)},
		Destroys: []storage.DiskRef{{Slot: r.slot.Name, ID: r.disk.ID, Device: r.disk.Device, Model: r.disk.Model,
			Serial: r.disk.Serial, SizeBytes: r.disk.SizeBytes}},
	}
	if !r.parity {
		p.Steps = append(p.Steps,
			storage.Step{Title: fmt.Sprintf("snapraid check -d %s — 복구한 파일을 체크섬으로 검증", r.slot.Name)},
			storage.Step{Title: fmt.Sprintf("%s를 풀(%s)에 다시 연결", r.slot.Name, b.layout.Pool.Mount)})
		p.Warnings = append(p.Warnings, fmt.Sprintf("복구가 끝날 때까지 %s의 파일은 풀에 보이지 않고, 동기화·검사는 멈춥니다", r.slot.Name))
	} else {
		p.Warnings = append(p.Warnings, "복구가 끝날 때까지 동기화·검사는 멈추고 어레이는 보호되지 않습니다")
	}
	p.Warnings = append(p.Warnings, r.warning...)
	return p, nil
}

func (b *Backend) applyReplace(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var rp ReplaceParams
	if err := json.Unmarshal(p.Params, &rp); err != nil {
		return err
	}
	r, err := b.checkReplace(ctx, rp)
	if err != nil {
		return errors.New("aborted before touching the disk: " + err.Error())
	}
	report(storage.Progress{Indefinite: true, Message: r.slot.Name + " 새 디스크 포맷 중",
		LogLine: fmt.Sprintf("format %s = %s (%s)", r.slot.Name, r.disk.ID, r.fs)})
	if err := b.prep.Format(ctx, r.disk.ID, r.label, r.fs, r.parity); err != nil {
		return fmt.Errorf("%s (%s): %w", r.slot.Name, r.disk.ID, err)
	}
	return b.layoutOpt.Commit(r.sc, report)
}

func (b *Backend) planRebuild() (storage.Plan, error) {
	pending := b.RebuildPending()
	if len(pending) == 0 {
		return storage.Plan{}, &storage.RefusedError{Reason: "복구할 디스크가 없습니다"}
	}
	if err := b.RebuildReady(); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: err.Error()}
	}
	p := storage.Plan{Title: "디스크 복구: " + strings.Join(pending, ", ")}
	for _, s := range pending {
		p.Steps = append(p.Steps, storage.Step{Title: fmt.Sprintf("snapraid fix -d %s — 패리티로 복구 (이미 복구된 파일은 건너뜀)", snapraidName(s))})
		if !strings.HasPrefix(s, "parity") {
			p.Steps = append(p.Steps, storage.Step{Title: fmt.Sprintf("snapraid check -d %s — 복구한 파일 검증", s)})
		}
	}
	p.Steps = append(p.Steps, storage.Step{Title: "'복구 필요' 표시 해제, 풀에 다시 연결"})
	return p, nil
}

// RebuildReady requires every array disk mounted: fix reads all other disks.
func (b *Backend) RebuildReady() error {
	mounts, err := b.mounts()
	if err != nil {
		return err
	}
	var missing []string
	for _, d := range b.members() {
		if _, ok := mounts[d.Dir]; !ok {
			missing = append(missing, d.Name)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("디스크가 모두 마운트되어야 복구할 수 있습니다 (없음: %s)", strings.Join(missing, ", "))
	}
	return nil
}

// Rebuild restores every slot marked for rebuild from parity. It is safe to
// run again after an interruption: fix skips files that are already right.
func (b *Backend) Rebuild(ctx context.Context, report func(storage.Progress)) error {
	pending := b.RebuildPending()
	if len(pending) == 0 {
		return errors.New("복구할 디스크가 없습니다")
	}
	if err := b.RebuildReady(); err != nil {
		return err
	}
	b.refreshMu.Lock()
	lost, err := b.runRebuild(ctx, pending, report)
	b.refreshMu.Unlock()
	if err == nil {
		err = b.finishRebuild(ctx, pending, report)
	}
	if err == nil && len(lost) > 0 {
		err = &LostFilesError{Files: lost}
	}
	b.refreshAfter(ctx, err)
	return err
}

// LostFilesError reports a rebuild that finished but could not restore
// some files (their parity was stale: they or files sharing their parity
// blocks changed after the last sync). Running fix again does not help.
type LostFilesError struct{ Files []string }

func (e *LostFilesError) Error() string {
	shown := e.Files
	if len(shown) > 5 {
		shown = shown[:5]
	}
	more := ""
	if len(e.Files) > len(shown) {
		more = fmt.Sprintf(" 외 %d개", len(e.Files)-len(shown))
	}
	return fmt.Sprintf("복구는 끝났지만 파일 %d개는 되살릴 수 없었습니다 (마지막 동기화 이후 패리티가 맞지 않음): %s%s",
		len(e.Files), strings.Join(shown, ", "), more)
}

func (b *Backend) runRebuild(ctx context.Context, pending []string, report func(storage.Progress)) ([]string, error) {
	var lost []string
	for _, s := range pending {
		name := snapraidName(s)
		var unrecoverable []string
		watch := func(p storage.Progress) {
			// fix names each file it could not restore: "unrecoverable movies/big.bin"
			if f, ok := strings.CutPrefix(p.LogLine, "unrecoverable "); ok {
				unrecoverable = append(unrecoverable, s+"/"+strings.TrimSpace(f))
			}
			report(p)
		}
		report(storage.Progress{Indefinite: true, Message: s + " 복구 중", LogLine: "snapraid fix -d " + name})
		err := b.stream(ctx, "fix", []string{"-c", b.confPath, "-d", name, "fix"}, watch)
		switch {
		case err != nil && len(unrecoverable) > 0 && ctx.Err() == nil:
			// fix exits 1 when some files could not be restored. Everything
			// else is restored; a rerun would fail the same way, so finish
			// and report the lost files. check would only flag them again.
			slog.Warn("rebuild lost files", "slot", s, "files", unrecoverable)
			lost = append(lost, unrecoverable...)
			continue
		case err != nil:
			return nil, fmt.Errorf("%s 복구 실패 (다시 실행하면 이어서 진행): %w", s, err)
		}
		if strings.HasPrefix(s, "parity") {
			continue
		}
		report(storage.Progress{Indefinite: true, Message: s + " 검증 중", LogLine: "snapraid check -d " + name})
		if err := b.stream(ctx, "check", []string{"-c", b.confPath, "-d", name, "check"}, report); err != nil {
			return nil, fmt.Errorf("%s 검증 실패: %w", s, err)
		}
	}
	return lost, nil
}

// finishRebuild clears the marks (on the USB first, so a crash right after
// cannot re-run a finished rebuild over newer data... which would be
// harmless anyway) and remounts the pool with the rebuilt data disks.
func (b *Backend) finishRebuild(ctx context.Context, done []string, report func(storage.Progress)) error {
	sc := b.editable()
	sc.Rebuild = slices.DeleteFunc(slices.Clone(sc.Rebuild), func(s string) bool { return slices.Contains(done, s) })
	if len(sc.Rebuild) == 0 {
		sc.Rebuild = nil
	}
	if b.layoutOpt != nil {
		if err := b.layoutOpt.Save(sc, report); err != nil {
			return fmt.Errorf("복구는 끝났지만 '복구 필요' 표시를 지우지 못함: %w", err)
		}
	}
	b.mu.Lock()
	b.cfg.Rebuild = sc.Rebuild
	b.rebuild = slices.Clone(sc.Rebuild)
	b.mu.Unlock()
	report(storage.Progress{Indefinite: true, Message: "풀에 다시 연결", LogLine: "remount pool"})
	if err := b.start(ctx); err != nil {
		return fmt.Errorf("복구는 끝났지만 풀에 다시 연결하지 못함 — 어레이를 정지했다가 시작하세요: %w", err)
	}
	slog.Info("rebuild finished", "slots", done)
	return nil
}
