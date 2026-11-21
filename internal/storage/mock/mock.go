// Package mock provides a fake storage backend with mixed-size disks, so the
// API and web UI can be developed without real hardware (e.g. inside WSL).
// The data matches DESIGN_GUIDE.md §4: six disks (1 parity, 4 data, 1 cache)
// including one hot (56°C) and nearly full (92%) disk; Sync/Scrub simulate
// progress so the UI can be developed without SnapRAID.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/freeraid/freeraid/internal/storage"
)

const tb = uint64(1_000_000_000_000)

// Backend is an in-memory storage backend.
type Backend struct {
	mu       sync.RWMutex
	disks    []storage.Disk
	lastSync time.Time
	pending  int
	stopped  bool
}

func pct(size uint64, p float64) uint64 { return uint64(float64(size) * p / 100) }

// New returns a mock backend pre-populated with a realistic array.
func New() *Backend {
	return &Backend{
		lastSync: time.Now().Add(-9 * time.Hour),
		pending:  12,
		disks: []storage.Disk{
			{
				ID: "ata-WDC_WD80EFZZ_VK1000AA", Name: "parity", Device: "/dev/sdb",
				Model: "WDC WD80EFZZ", Serial: "VK1000AA",
				SizeBytes: 8 * tb, Role: storage.RoleParity, State: storage.DiskActive,
				TempC: temp(38), SMARTKnown: true, SMARTOK: true, Rotational: true,
			},
			{
				ID: "ata-WDC_WD80EFZZ_VK2000BB", Name: "disk1", Device: "/dev/sdc",
				Model: "WDC WD80EFZZ", Serial: "VK2000BB",
				SizeBytes: 8 * tb, UsedBytes: pct(8*tb, 64),
				Role: storage.RoleData, State: storage.DiskActive,
				TempC: temp(41), SMARTKnown: true, SMARTOK: true, Rotational: true,
			},
			{
				ID: "ata-ST4000VN008_ZDH3000C", Name: "disk2", Device: "/dev/sdd",
				Model: "ST4000VN008", Serial: "ZDH3000C",
				SizeBytes: 4 * tb, UsedBytes: pct(4*tb, 92),
				Role: storage.RoleData, State: storage.DiskActive,
				TempC: temp(56), SMARTKnown: true, SMARTOK: false, Rotational: true,
				Warnings: []string{"Reallocated_Sector_Ct: 8", "Temperature above 55°C"},
			},
			{
				ID: "ata-HGST_HUS726T6TALE_K8G4000D", Name: "disk3", Device: "/dev/sde",
				Model: "HGST HUS726T6TALE", Serial: "K8G4000D",
				SizeBytes: 6 * tb, UsedBytes: pct(6*tb, 75),
				Role: storage.RoleData, State: storage.DiskActive,
				TempC: temp(47), SMARTKnown: true, SMARTOK: true, Rotational: true,
			},
			{
				ID: "ata-ST4000VN008_ZDH5000E", Name: "disk4", Device: "/dev/sdf",
				Model: "ST4000VN008", Serial: "ZDH5000E",
				SizeBytes: 4 * tb, UsedBytes: pct(4*tb, 31),
				Role: storage.RoleData, State: storage.DiskStandby,
				SMARTKnown: true, SMARTOK: true, Rotational: true,
			},
			{
				ID: "nvme-Samsung_SSD_980_1TB_S6000F", Name: "cache", Device: "/dev/nvme0n1",
				Model: "Samsung SSD 980 1TB", Serial: "S6000F",
				SizeBytes: 1 * tb, UsedBytes: pct(1*tb, 21),
				Role: storage.RoleCache, State: storage.DiskActive,
				TempC: temp(44), SMARTKnown: true, SMARTOK: true, Transport: "nvme",
			},
		},
	}
}

func temp(c int) *int { return &c }

// Name implements storage.Backend.
func (b *Backend) Name() string { return "mock" }

// Disks implements storage.Backend. It returns deep copies so callers cannot
// mutate backend state through pointers or slices.
func (b *Backend) Disks(_ context.Context) ([]storage.Disk, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]storage.Disk, len(b.disks))
	for i, d := range b.disks {
		if d.TempC != nil {
			d.TempC = temp(*d.TempC)
		}
		d.Warnings = slices.Clone(d.Warnings)
		out[i] = d
	}
	return out, nil
}

// Array implements storage.Backend.
func (b *Backend) Array(ctx context.Context) (storage.ArrayStatus, error) {
	disks, err := b.Disks(ctx)
	if err != nil {
		return storage.ArrayStatus{}, err
	}
	b.mu.RLock()
	last, pending, stopped := b.lastSync, b.pending, b.stopped
	b.mu.RUnlock()
	state := storage.ArrayStarted
	if stopped {
		state = storage.ArrayStopped
	}
	s := storage.Summarize(disks, state, storage.ParitySnapshot)
	s.StoppedByUser = stopped
	now := time.Now()
	s.Snapshot = &storage.SnapshotInfo{LastSync: &last, CheckedAt: &now, PendingChanges: pending, Added: pending, NeverScrubbedPct: 35, OldestScrubDays: 40}
	return s, nil
}

// Sync simulates a parity sync of about 20 seconds so the UI can show
// progress during development.
func (b *Backend) Sync(ctx context.Context, _ storage.SyncOptions, report func(storage.Progress)) error {
	if err := simulate(ctx, "sync", 20*time.Second, report); err != nil {
		return err
	}
	b.mu.Lock()
	b.lastSync, b.pending = time.Now(), 0
	b.mu.Unlock()
	return nil
}

// Scrub simulates a scrub.
func (b *Backend) Scrub(ctx context.Context, _ storage.ScrubOptions, report func(storage.Progress)) error {
	return simulate(ctx, "scrub", 15*time.Second, report)
}

func simulate(ctx context.Context, what string, total time.Duration, report func(storage.Progress)) error {
	const step = 500 * time.Millisecond
	report(storage.Progress{Indefinite: true, Message: "mock " + what + " starting", LogLine: "mock " + what})
	for el := time.Duration(0); el <= total; el += step {
		pct := float64(el) / float64(total) * 100
		report(storage.Progress{Percent: pct, BytesPerS: 180_000_000, ETA: total - el,
			BytesDone: uint64(pct * 40_000_000), Message: fmt.Sprintf("%.0f%%", pct)})
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(step):
		}
	}
	return nil
}

// Fingerprint implements storage.Planner.
func (b *Backend) Fingerprint(context.Context) (string, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return fmt.Sprintf("mock-stopped=%v", b.stopped), nil
}

// PlanOp implements storage.Planner with the same operations as the
// SnapRAID backend, so the UI's preview/confirm flow can be developed here.
func (b *Backend) PlanOp(ctx context.Context, op string, _ json.RawMessage) (storage.Plan, error) {
	fp, _ := b.Fingerprint(ctx)
	b.mu.RLock()
	stopped := b.stopped
	b.mu.RUnlock()
	p := storage.Plan{Op: op, Fingerprint: fp}
	switch {
	case op == "stop" && stopped, op == "start" && !stopped:
		return p, &storage.RefusedError{Reason: "어레이가 이미 그 상태입니다"}
	case op == "stop":
		p.Title = "어레이 정지"
		p.Steps = []storage.Step{{Title: "풀 /mnt/user 마운트 해제 (mergerfs)"}, {Title: "디스크 6개 마운트 해제"}}
		p.Warnings = []string{"/mnt/user 를 쓰는 공유 폴더·앱은 다시 시작할 때까지 파일에 접근할 수 없습니다"}
	case op == "start":
		p.Title = "어레이 시작"
		p.Steps = []storage.Step{{Title: "디스크 마운트"}, {Title: "풀 /mnt/user 마운트 (mergerfs)"}}
	case op == "force-sync":
		p.Title = "강제 패리티 동기화"
		p.Steps = []storage.Step{{Title: "안전장치를 무시하고 현재 디스크 상태를 패리티에 기록", Destructive: true}}
		p.Warnings = []string{"(mock) 마지막 동기화 이후 파일 120개가 삭제됨 (한도 50개)"}
	default:
		return p, fmt.Errorf("%w: %s", storage.ErrUnknownOp, op)
	}
	return p, nil
}

// ApplyOp implements storage.Planner.
func (b *Backend) ApplyOp(ctx context.Context, p storage.Plan, report func(storage.Progress)) error {
	switch p.Op {
	case "stop", "start":
		if err := simulate(ctx, p.Op, 2*time.Second, report); err != nil {
			return err
		}
		b.mu.Lock()
		b.stopped = p.Op == "stop"
		b.mu.Unlock()
		return nil
	case "force-sync":
		return b.Sync(ctx, storage.SyncOptions{Force: true}, report)
	}
	return fmt.Errorf("%w: %s", storage.ErrUnknownOp, p.Op)
}
