package snapraid

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
	"github.com/freeraid/freeraid/internal/storage/diskprep"
)

// OpAddDisk formats an unused disk and adds it as a parity or data disk
// (design §6.2 add_data_disk / add_parity_disk). This is also how an array
// started with a single disk gets its first parity disk.
const OpAddDisk = "add-disk"

// AddDiskParams selects the disk and its role.
type AddDiskParams struct {
	ID         string `json:"id"`         // by-id name of an unassigned disk
	Role       string `json:"role"`       // parity | data
	Filesystem string `json:"filesystem"` // data disks: xfs (default), ext4, btrfs
}

// EnableChanges allows layout changes (add disk), which are saved to the
// boot USB and applied by restarting the daemon.
func (b *Backend) EnableChanges(o arrayconf.Options) {
	b.layoutOpt = &o
	if b.prep.Run == nil {
		b.prep = diskprep.Preparer{Run: b.run, ByIDDir: b.byIDDir}
	}
}

// addition is a checked add-disk request.
type addition struct {
	disk  storage.Disk
	role  string
	slot  string
	label string
	fs    string
	sc    config.SnapRAIDConfig // the layout after the addition
}

func (b *Backend) checkAddDisk(ctx context.Context, ap AddDiskParams) (addition, error) {
	refuse := func(format string, a ...any) (addition, error) {
		return addition{}, &storage.RefusedError{Reason: "추가할 수 없습니다: " + fmt.Sprintf(format, a...)}
	}
	if b.layoutOpt == nil {
		return addition{}, fmt.Errorf("%w: %s", storage.ErrUnknownOp, OpAddDisk)
	}
	if !b.layoutOpt.Writable {
		return addition{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	if r := b.RebuildPending(); len(r) > 0 {
		return refuse("%s 복구가 끝난 뒤에 추가하세요", strings.Join(r, ", "))
	}
	if ap.Role != "parity" && ap.Role != "data" {
		return refuse("role must be parity or data")
	}
	found, err := b.lister.List(ctx)
	if err != nil {
		return addition{}, err
	}
	var d storage.Disk
	ok := false
	for _, x := range found {
		if x.ID == ap.ID {
			d, ok = x, true
		}
	}
	switch {
	case !ok:
		return refuse("디스크 %s를 찾을 수 없음", ap.ID)
	case d.System:
		return refuse("%s는 부팅/시스템 디스크", d.Name)
	}
	for _, p := range d.Partitions {
		if len(p.Mountpoints) > 0 {
			return refuse("%s는 사용 중 (%s에 마운트됨)", d.Name, strings.Join(p.Mountpoints, ", "))
		}
	}
	for _, m := range b.members() {
		if m.ID == ap.ID || (b.resolve(m.ID) != "" && b.resolve(m.ID) == d.Device) {
			return refuse("%s는 이미 어레이의 %s", d.Name, m.Name)
		}
	}

	// Sizes of the current members, from discovery.
	byDev := map[string]storage.Disk{}
	for _, x := range found {
		byDev[x.Device] = x
	}
	var largestData, smallestParity uint64
	for _, m := range b.members() {
		md, ok := byDev[b.resolve(m.ID)]
		if !ok {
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

	sc := b.editable()
	sc.Parity = append([]string(nil), sc.Parity...)
	sc.Data = append([]config.DataSlot(nil), sc.Data...)
	a := addition{disk: d, role: ap.Role}
	if ap.Role == "parity" {
		if len(sc.Parity) >= 6 {
			return refuse("패리티 디스크는 최대 6개")
		}
		if d.SizeBytes < largestData {
			return refuse("패리티(%s)는 가장 큰 데이터 디스크(%s) 이상이어야 함", gbs(d.SizeBytes), gbs(largestData))
		}
		n := len(sc.Parity) + 1
		a.slot, a.label, a.fs = fmt.Sprintf("parity%d", n), fmt.Sprintf("FR-PARITY%d", n), "ext4"
		sc.Parity = append(sc.Parity, ap.ID)
	} else {
		if smallestParity > 0 && d.SizeBytes > smallestParity {
			return refuse("데이터 디스크(%s)가 패리티 디스크(%s)보다 큼 — '패리티 옮기기'로 이 디스크를 패리티로 쓰고, 지금 패리티 디스크는 데이터로 돌리세요", gbs(d.SizeBytes), gbs(smallestParity))
		}
		next := 1
		for _, s := range sc.Data {
			if n, err := strconv.Atoi(strings.TrimPrefix(s.Slot, "disk")); err == nil && n >= next {
				next = n + 1
			}
		}
		fs := ap.Filesystem
		if fs == "" {
			fs = "xfs"
		}
		a.slot, a.label, a.fs = fmt.Sprintf("disk%d", next), fmt.Sprintf("FR-DISK%d", next), fs
		sc.Data = append(sc.Data, config.DataSlot{Slot: a.slot, ID: ap.ID})
	}
	if err := sc.Validate(); err != nil {
		return refuse("%v", err)
	}
	a.sc = sc
	return a, nil
}

func (b *Backend) planAddDisk(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	var ap AddDiskParams
	if err := json.Unmarshal(params, &ap); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"id": "...", "role": "parity|data"}`}
	}
	a, err := b.checkAddDisk(ctx, ap)
	if err != nil {
		return storage.Plan{}, err
	}
	what := "데이터"
	if a.role == "parity" {
		what = "패리티"
	}
	p := storage.Plan{
		Title: fmt.Sprintf("%s 디스크 추가", what),
		Steps: []storage.Step{
			{Title: fmt.Sprintf("%s = %s (%s, %s): 파티션 테이블 초기화 → GPT 파티션 1개 → %s 포맷 (라벨 %s)",
				a.slot, a.disk.Name, a.disk.Model, gbs(a.disk.SizeBytes), a.fs, a.label), Destructive: true},
			{Title: "부팅 USB의 freeraid.yaml에 새 구성 저장 (이전 파일은 .bak)"},
			{Title: "freeraidd 재시작 → 새 구성으로 어레이 다시 마운트"},
		},
		Warnings: []string{fmt.Sprintf("%s(%s)의 모든 데이터가 지워집니다", a.disk.Name, a.disk.Model)},
		Destroys: []storage.DiskRef{{Slot: a.slot, ID: a.disk.ID, Device: a.disk.Device, Model: a.disk.Model,
			Serial: a.disk.Serial, SizeBytes: a.disk.SizeBytes}},
	}
	if a.role == "parity" {
		p.Steps = append(p.Steps, storage.Step{Title: "이후 할 일: 패리티 동기화 실행 (전체 패리티 계산, 오래 걸림)"})
		p.Warnings = append(p.Warnings, "동기화가 끝나기 전까지는 보호되지 않습니다")
	} else {
		p.Warnings = append(p.Warnings, "새 디스크는 풀(/mnt/user)에 바로 추가되고, 새 파일은 배치 정책에 따라 이 디스크에도 쓰입니다")
	}
	return p, nil
}

func (b *Backend) applyAddDisk(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var ap AddDiskParams
	if err := json.Unmarshal(p.Params, &ap); err != nil {
		return err
	}
	// Re-check right before erasing (design §8); any doubt aborts untouched.
	a, err := b.checkAddDisk(ctx, ap)
	if err != nil {
		return errors.New("aborted before touching the disk: " + err.Error())
	}
	report(storage.Progress{Indefinite: true, Message: a.slot + " 포맷 중", LogLine: fmt.Sprintf("format %s = %s (%s)", a.slot, a.disk.ID, a.fs)})
	if err := b.prep.Format(ctx, a.disk.ID, a.label, a.fs, a.role == "parity"); err != nil {
		return fmt.Errorf("%s (%s): %w", a.slot, a.disk.ID, err)
	}
	return b.layoutOpt.Commit(a.sc, report)
}

func gbs(n uint64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }
