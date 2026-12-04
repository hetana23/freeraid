package host

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
	"github.com/freeraid/freeraid/internal/storage/diskprep"
)

// OpCreate partitions and formats the selected disks and sets them up as a
// new SnapRAID array (design-snapraid-backend.md §6.2 create_array).
// Every selected disk is erased; the plan lists them all in Destroys, so
// applying it needs the user's explicit acknowledgement.
const OpCreate = "create"

// CreateParams selects the disks (by-id names) and the data filesystem.
type CreateParams struct {
	Parity     []string `json:"parity"`
	Data       []string `json:"data"`
	Filesystem string   `json:"filesystem"` // data disks: xfs (default), ext4, btrfs
}

func (b *Backend) planCreateOp(ctx context.Context, params json.RawMessage) (storage.Plan, error) {
	if !b.setup.Writable {
		return storage.Plan{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	var cp CreateParams
	if err := json.Unmarshal(params, &cp); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: `params must be {"parity": [ids], "data": [ids], "filesystem": "xfs"}`}
	}
	disks, err := b.lister.List(ctx)
	if err != nil {
		return storage.Plan{}, err
	}
	sc, _, problems, plan := planCreate(cp, disks)
	if len(problems) > 0 {
		return storage.Plan{}, &storage.RefusedError{Reason: "만들 수 없습니다: " + strings.Join(problems, "; ")}
	}
	if err := sc.Validate(); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: err.Error()}
	}
	fp, err := b.Fingerprint(ctx)
	if err != nil {
		return storage.Plan{}, err
	}
	plan.Op, plan.Fingerprint = OpCreate, fp
	return plan, nil
}

// target is one disk to format.
type target struct {
	disk  storage.Disk
	slot  string // parity1, disk1, ...
	label string // FR-PARITY1, FR-DISK1, ...
	fs    string // ext4 for parity, the chosen one for data
}

// planCreate checks the selection and builds the config, the format list
// and the preview. It never touches the disks.
func planCreate(cp CreateParams, disks []storage.Disk) (config.SnapRAIDConfig, []target, []string, storage.Plan) {
	fs := cp.Filesystem
	if fs == "" {
		fs = "xfs"
	}
	byID := map[string]storage.Disk{}
	for _, d := range disks {
		byID[d.ID] = d
	}
	var problems []string
	seen := map[string]bool{}
	check := func(id string) (storage.Disk, bool) {
		d, ok := byID[id]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s: 디스크를 찾을 수 없음", id))
		case seen[id]:
			problems = append(problems, fmt.Sprintf("%s: 두 번 선택됨", d.Name))
		case d.System:
			problems = append(problems, fmt.Sprintf("%s는 부팅/시스템 디스크라 지울 수 없음", d.Name))
		case mountedParts(d) != "":
			problems = append(problems, fmt.Sprintf("%s: 사용 중 (%s에 마운트됨)", d.Name, mountedParts(d)))
		default:
			seen[id] = true
			return d, true
		}
		return storage.Disk{}, false
	}

	var sc config.SnapRAIDConfig
	sc.Filesystem = fs
	var targets []target
	for i, id := range cp.Parity {
		if d, ok := check(id); ok {
			n := i + 1
			targets = append(targets, target{d, fmt.Sprintf("parity%d", n), fmt.Sprintf("FR-PARITY%d", n), "ext4"})
			sc.Parity = append(sc.Parity, id)
		}
	}
	for i, id := range cp.Data {
		if d, ok := check(id); ok {
			n := i + 1
			slot := fmt.Sprintf("disk%d", n)
			targets = append(targets, target{d, slot, fmt.Sprintf("FR-DISK%d", n), fs})
			sc.Data = append(sc.Data, config.DataSlot{Slot: slot, ID: id})
		}
	}

	var largest uint64
	for _, t := range targets {
		if strings.HasPrefix(t.slot, "disk") {
			largest = max(largest, t.disk.SizeBytes)
		}
	}
	for _, t := range targets {
		if strings.HasPrefix(t.slot, "parity") && t.disk.SizeBytes < largest {
			problems = append(problems, fmt.Sprintf("%s(%s, %s)가 가장 큰 데이터 디스크(%s)보다 작음", t.slot, t.disk.Name, gb(t.disk.SizeBytes), gb(largest)))
		}
	}

	plan := storage.Plan{Title: "새 어레이 만들기 (포맷)"}
	var existing []string
	importable := false
	for _, t := range targets {
		plan.Destroys = append(plan.Destroys, storage.DiskRef{Slot: t.slot, ID: t.disk.ID, Device: t.disk.Device,
			Model: t.disk.Model, Serial: t.disk.Serial, SizeBytes: t.disk.SizeBytes})
		plan.Steps = append(plan.Steps, storage.Step{
			Title:       fmt.Sprintf("%s = %s (%s, %s): 파티션 테이블 초기화 → GPT 파티션 1개 → %s 포맷 (라벨 %s)", t.slot, t.disk.Name, t.disk.Model, gb(t.disk.SizeBytes), t.fs, t.label),
			Destructive: true,
		})
		if c := storage.Contents(t.disk); c != "" {
			existing = append(existing, fmt.Sprintf("%s(%s)", t.disk.Name, c))
		}
		for _, p := range t.disk.Partitions {
			importable = importable || slices.Contains([]string{"xfs", "ext4", "btrfs"}, p.FSType)
		}
	}
	plan.Steps = append(plan.Steps,
		storage.Step{Title: "부팅 USB의 freeraid.yaml에 어레이 설정 저장 (이전 파일은 .bak)"},
		storage.Step{Title: "freeraidd 재시작 → SnapRAID 백엔드로 전환, 빈 어레이 마운트"},
	)
	plan.Warnings = []string{fmt.Sprintf("선택한 디스크 %d개의 모든 데이터가 영구히 지워집니다. 되돌릴 수 없습니다", len(targets))}
	if len(sc.Parity) == 0 {
		plan.Warnings = append(plan.Warnings, noParityWarning)
	}
	if len(existing) > 0 {
		w := "다음 디스크에 데이터가 있습니다: " + strings.Join(existing, ", ") + " — 지키고 싶은 파일이 있다면 취소하세요"
		if importable {
			w += ". 파일(xfs, ext4, btrfs)이 있는 디스크는 \"가져오기\"로 그대로 쓸 수 있습니다"
		}
		plan.Warnings = append(plan.Warnings, w)
	}
	return sc, targets, problems, plan
}

func mountedParts(d storage.Disk) string {
	var m []string
	for _, p := range d.Partitions {
		m = append(m, p.Mountpoints...)
	}
	return strings.Join(m, ", ")
}

// applyCreate formats the disks, then saves the config and restarts.
func (b *Backend) applyCreate(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	var cp CreateParams
	if err := json.Unmarshal(p.Params, &cp); err != nil {
		return err
	}
	// Second line of defense (design §8): look at the disks again right
	// before erasing. Any doubt aborts before the first disk is touched.
	disks, err := b.lister.List(ctx)
	if err != nil {
		return err
	}
	sc, targets, problems, _ := planCreate(cp, disks)
	if len(problems) > 0 {
		return errors.New("aborted before touching any disk: " + strings.Join(problems, "; "))
	}
	for i, t := range targets {
		pct := float64(i) / float64(len(targets)) * 100
		report(storage.Progress{Percent: pct, Message: fmt.Sprintf("%s 포맷 중 (%d/%d)", t.slot, i+1, len(targets)),
			LogLine: fmt.Sprintf("format %s = %s (%s)", t.slot, t.disk.ID, t.fs)})
		prep := diskprep.Preparer{Run: b.run, ByIDDir: b.byIDDir}
		if err := prep.Format(ctx, t.disk.ID, t.label, t.fs, strings.HasPrefix(t.slot, "parity")); err != nil {
			return fmt.Errorf("%s (%s): %w", t.slot, t.disk.ID, err)
		}
	}
	report(storage.Progress{Percent: 100, Message: "포맷 완료"})
	return b.saveAndRestart(sc, report)
}
