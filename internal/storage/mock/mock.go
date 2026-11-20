// Package mock provides a fake storage backend with mixed-size disks, so the
// API and web UI can be developed without real hardware (e.g. inside WSL).
// The data matches DESIGN_GUIDE.md §4: six disks (1 parity, 4 data, 1 cache)
// including one hot (56°C) and nearly full (92%) disk, and a parity check
// in progress.
package mock

import (
	"context"
	"slices"
	"sync"

	"github.com/freeraid/freeraid/internal/storage"
)

const tb = uint64(1_000_000_000_000)

// Backend is an in-memory storage backend.
type Backend struct {
	mu     sync.RWMutex
	disks  []storage.Disk
	parity storage.ParityCheck
}

func pct(size uint64, p float64) uint64 { return uint64(float64(size) * p / 100) }

// New returns a mock backend pre-populated with a realistic array.
func New() *Backend {
	return &Backend{
		parity: storage.ParityCheck{
			Running: true, ProgressPct: 42, SpeedBytesPerSec: 182_000_000, ETASeconds: 4*3600 + 35*60,
		},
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
	s := storage.Summarize(disks, storage.ArrayStarted, storage.ParityRealtime)
	b.mu.RLock()
	pc := b.parity
	b.mu.RUnlock()
	s.ParityCheck = &pc
	return s, nil
}
