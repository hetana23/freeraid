package host

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
	"github.com/freeraid/freeraid/internal/storage/arrayconf"
)

// OpImport registers disks that already hold a filesystem as a SnapRAID
// array — without formatting anything (design-snapraid-backend.md §7.1).
const OpImport = "import"

// ImportParams selects the disks by their /dev/disk/by-id name.
type ImportParams struct {
	Parity []string `json:"parity"`
	Data   []string `json:"data"` // become disk1, disk2, ... in this order
}

// SetupOptions wires array setup (import, create) to the running daemon.
type SetupOptions = arrayconf.Options

// importable filesystems: what SnapRAID data/parity disks may use.
var importFS = []string{"xfs", "ext4", "btrfs"}

// EnableSetup turns on the import and create plans.
func (b *Backend) EnableSetup(o SetupOptions) { b.setup = &o }

// Fingerprint implements storage.Planner: disks, partitions, filesystems
// and mounts as discovered right now.
func (b *Backend) Fingerprint(ctx context.Context) (string, error) {
	disks, err := b.lister.List(ctx)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, d := range disks {
		lines = append(lines, fmt.Sprintf("disk %s %s %d %s %v", d.ID, d.Device, d.SizeBytes, d.Serial, d.System))
		for _, p := range d.Partitions {
			lines = append(lines, fmt.Sprintf("part %s %s %d %s %s", d.ID, p.Path, p.SizeBytes, p.FSType, strings.Join(p.Mountpoints, ",")))
		}
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:]), nil
}

// PlanOp implements storage.Planner.
func (b *Backend) PlanOp(ctx context.Context, op string, params json.RawMessage) (storage.Plan, error) {
	if b.setup == nil || (op != OpImport && op != OpCreate && op != OpKeepSHR) {
		return storage.Plan{}, fmt.Errorf("%w: %s", storage.ErrUnknownOp, op)
	}
	switch op {
	case OpCreate:
		return b.planCreateOp(ctx, params)
	case OpKeepSHR:
		return b.planKeepSHR(ctx, params)
	}
	if !b.setup.Writable {
		return storage.Plan{}, &storage.RefusedError{Reason: arrayconf.NotWritable}
	}
	var ip ImportParams
	if err := json.Unmarshal(params, &ip); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: "params must be {\"parity\": [ids], \"data\": [ids]}"}
	}
	disks, err := b.lister.List(ctx)
	if err != nil {
		return storage.Plan{}, err
	}
	sc, problems, plan := b.planImport(ip, disks)
	if len(problems) > 0 {
		return storage.Plan{}, &storage.RefusedError{Reason: "가져올 수 없습니다: " + strings.Join(problems, "; ")}
	}
	if err := sc.Validate(); err != nil {
		return storage.Plan{}, &storage.RefusedError{Reason: err.Error()}
	}
	fp, err := b.Fingerprint(ctx)
	if err != nil {
		return storage.Plan{}, err
	}
	plan.Op, plan.Fingerprint = OpImport, fp
	return plan, nil
}

// planImport checks the selection and builds the config section and the
// preview. It never touches the disks.
func (b *Backend) planImport(ip ImportParams, disks []storage.Disk) (config.SnapRAIDConfig, []string, storage.Plan) {
	byID := map[string]storage.Disk{}
	for _, d := range disks {
		byID[d.ID] = d
	}
	var problems []string
	type pick struct {
		disk storage.Disk
		part storage.Partition
	}
	check := func(id, role string) (pick, bool) {
		d, ok := byID[id]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s: 디스크를 찾을 수 없음", id))
			return pick{}, false
		case d.System:
			problems = append(problems, fmt.Sprintf("%s(%s)는 부팅/시스템 디스크라 쓸 수 없음", d.Name, role))
			return pick{}, false
		}
		if _, err := os.Stat(filepath.Join(b.byIDDir, id+"-part1")); err != nil {
			problems = append(problems, fmt.Sprintf("%s: 파티션 1이 없음 (가져오기는 포맷하지 않으므로 파티션과 파일시스템이 있어야 함)", d.Name))
			return pick{}, false
		}
		var p storage.Partition
		for _, cand := range d.Partitions {
			if strings.HasSuffix(cand.Name, "1") {
				p = cand
				break
			}
		}
		if !slices.Contains(importFS, p.FSType) {
			fs := p.FSType
			if fs == "" {
				fs = "없음"
			}
			problems = append(problems, fmt.Sprintf("%s: 파일시스템 %s는 지원하지 않음 (xfs, ext4, btrfs)", d.Name, fs))
			return pick{}, false
		}
		if len(p.Mountpoints) > 0 {
			problems = append(problems, fmt.Sprintf("%s: 이미 %s에 마운트되어 있음", d.Name, strings.Join(p.Mountpoints, ", ")))
			return pick{}, false
		}
		return pick{d, p}, true
	}

	var sc config.SnapRAIDConfig
	var parity, data []pick
	for _, id := range ip.Parity {
		if pk, ok := check(id, "패리티"); ok {
			parity = append(parity, pk)
			sc.Parity = append(sc.Parity, id)
		}
	}
	for i, id := range ip.Data {
		if pk, ok := check(id, "데이터"); ok {
			data = append(data, pk)
			sc.Data = append(sc.Data, config.DataSlot{Slot: fmt.Sprintf("disk%d", i+1), ID: id})
		}
	}

	var largest uint64
	for _, d := range data {
		largest = max(largest, d.part.SizeBytes)
	}
	for i, p := range parity {
		if p.part.SizeBytes < largest {
			problems = append(problems, fmt.Sprintf("parity%d(%s, %s)가 가장 큰 데이터 디스크(%s)보다 작음",
				i+1, p.disk.Name, gb(p.part.SizeBytes), gb(largest)))
		}
	}

	names := func(ps []pick, prefix string) string {
		var out []string
		for i, p := range ps {
			out = append(out, fmt.Sprintf("%s%d=%s(%s %s)", prefix, i+1, p.disk.Name, p.part.FSType, gb(p.part.SizeBytes)))
		}
		return strings.Join(out, ", ")
	}
	plan := storage.Plan{
		Title: "기존 디스크 가져오기",
		Steps: []storage.Step{
			{Title: "부팅 USB의 freeraid.yaml에 어레이 설정 저장 (이전 파일은 freeraid.yaml.bak으로 보관)"},
			{Title: "freeraidd 재시작 → SnapRAID 백엔드로 전환"},
			{Title: "디스크 마운트, 포맷하지 않음: " + names(parity, "parity") + "; " + names(data, "disk")},
			{Title: "이후 할 일: 첫 패리티 동기화 실행 (대시보드의 \"동기화\")"},
		},
		Warnings: []string{
			"어떤 디스크도 포맷하지 않습니다 — 데이터 디스크의 기존 파일은 그대로 풀(/mnt/user)에 나타납니다",
			"패리티 디스크의 기존 파일도 지워지지 않지만 공간을 차지합니다. 패리티 파일에는 가장 많이 쓴 데이터 디스크만큼의 공간이 필요합니다",
			"첫 동기화는 모든 데이터를 읽어 패리티를 계산하므로 오래 걸립니다. 끝나기 전까지는 보호되지 않습니다",
			"재시작하는 동안 몇 초간 화면이 끊깁니다",
		},
	}
	if len(parity) == 0 {
		plan.Warnings = append([]string{noParityWarning}, plan.Warnings...)
		plan.Steps[3].Title = "이후 할 일: 패리티 디스크를 추가해 보호 시작"
	}
	return sc, problems, plan
}

// noParityWarning explains a start without parity (allowed since a home
// user may begin with a single disk and add parity later).
const noParityWarning = "패리티 디스크 없이 시작합니다 — 디스크가 고장 나면 그 디스크의 파일을 잃습니다. 나중에 디스크 화면에서 패리티 디스크를 추가할 수 있습니다"

func gb(n uint64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }

// ApplyOp implements storage.Planner.
func (b *Backend) ApplyOp(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	if b.setup == nil {
		return fmt.Errorf("%w: %s", storage.ErrUnknownOp, p.Op)
	}
	switch p.Op {
	case OpImport:
		var ip ImportParams
		if err := json.Unmarshal(p.Params, &ip); err != nil {
			return err
		}
		disks, err := b.lister.List(ctx)
		if err != nil {
			return err
		}
		sc, problems, _ := b.planImport(ip, disks)
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return b.saveAndRestart(sc, report)
	case OpCreate:
		return b.applyCreate(ctx, p, report)
	case OpKeepSHR:
		return b.applyKeepSHR(ctx, p, report)
	}
	return fmt.Errorf("%w: %s", storage.ErrUnknownOp, p.Op)
}

// saveAndRestart writes the new layout and restarts into it.
func (b *Backend) saveAndRestart(sc config.SnapRAIDConfig, report func(storage.Progress)) error {
	return b.setup.Commit(sc, report)
}
