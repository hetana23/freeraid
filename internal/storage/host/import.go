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
	"time"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

// OpImport registers disks that already hold a filesystem as a SnapRAID
// array — without formatting anything (design-snapraid-backend.md §7.1).
const OpImport = "import"

// ImportParams selects the disks by their /dev/disk/by-id name.
type ImportParams struct {
	Parity []string `json:"parity"`
	Data   []string `json:"data"` // become disk1, disk2, ... in this order
}

// ImportOptions wires the import to the running daemon.
type ImportOptions struct {
	ConfigPath string        // the boot USB's freeraid.yaml
	Writable   bool          // false when running on the built-in config (no USB)
	Base       config.Config // current config; only storage is replaced
	Restart    func()        // ask the daemon to restart into the new backend
	// RestartDelay lets the job finish and be seen before the restart (default 3 s).
	RestartDelay time.Duration
}

// importable filesystems: what SnapRAID data/parity disks may use.
var importFS = []string{"xfs", "ext4", "btrfs"}

// EnableImport turns on the import plan.
func (b *Backend) EnableImport(o ImportOptions) {
	if o.RestartDelay == 0 {
		o.RestartDelay = 3 * time.Second
	}
	b.importOpts = &o
}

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
	if op != OpImport || b.importOpts == nil {
		return storage.Plan{}, fmt.Errorf("%w: %s", storage.ErrUnknownOp, op)
	}
	if !b.importOpts.Writable {
		return storage.Plan{}, &storage.RefusedError{Reason: "부팅 USB의 설정을 쓸 수 없어 가져오기를 저장할 수 없습니다 (내장 설정으로 동작 중)"}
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
	return sc, problems, plan
}

func gb(n uint64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }

// ApplyOp implements storage.Planner: save the config, then restart.
func (b *Backend) ApplyOp(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	if p.Op != OpImport || b.importOpts == nil {
		return fmt.Errorf("%w: %s", storage.ErrUnknownOp, p.Op)
	}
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
	cfg := b.importOpts.Base
	cfg.Storage = config.StorageConfig{Backend: "snapraid", SnapRAID: &sc}
	report(storage.Progress{Indefinite: true, Message: "부팅 USB에 설정 저장", LogLine: "save " + b.importOpts.ConfigPath})
	if err := config.Save(b.importOpts.ConfigPath, cfg); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	report(storage.Progress{Indefinite: true, Message: "freeraidd 재시작 예약", LogLine: "restart into the snapraid backend"})
	if b.importOpts.Restart != nil {
		// Let the job finish and be seen as succeeded before restarting.
		go func(d time.Duration, restart func()) {
			time.Sleep(d)
			restart()
		}(b.importOpts.RestartDelay, b.importOpts.Restart)
	}
	return nil
}
