// Package mock provides a fake storage backend with mixed-size disks, so the
// API and web UI can be developed without real hardware (e.g. inside WSL).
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
	mu    sync.RWMutex
	disks []storage.Disk
}

// New returns a mock backend pre-populated with a realistic array:
// one 8TB parity disk, three data disks of different sizes, one NVMe cache.
func New() *Backend {
	return &Backend{disks: []storage.Disk{
		{
			ID: "ata-WDC_WD80EFZZ_VK1000AA", Name: "parity", Device: "/dev/sdb",
			Model: "WDC WD80EFZZ", Serial: "VK1000AA",
			SizeBytes: 8 * tb, Role: storage.RoleParity, State: storage.DiskActive,
			TempC: temp(36), SMARTOK: true,
		},
		{
			ID: "ata-WDC_WD80EFZZ_VK2000BB", Name: "disk1", Device: "/dev/sdc",
			Model: "WDC WD80EFZZ", Serial: "VK2000BB",
			SizeBytes: 8 * tb, UsedBytes: 6_560_000_000_000,
			Role: storage.RoleData, State: storage.DiskActive,
			TempC: temp(38), SMARTOK: true,
		},
		{
			ID: "ata-ST4000VN008_ZDH3000C", Name: "disk2", Device: "/dev/sdd",
			Model: "ST4000VN008", Serial: "ZDH3000C",
			SizeBytes: 4 * tb, UsedBytes: 2_040_000_000_000,
			Role: storage.RoleData, State: storage.DiskStandby,
			SMARTOK: true,
		},
		{
			ID: "ata-HGST_HUS726T6TALE_K8G4000D", Name: "disk3", Device: "/dev/sde",
			Model: "HGST HUS726T6TALE", Serial: "K8G4000D",
			SizeBytes: 6 * tb, UsedBytes: 1_800_000_000_000,
			Role: storage.RoleData, State: storage.DiskActive,
			TempC: temp(47), SMARTOK: false,
			Warnings: []string{"Reallocated_Sector_Ct: 8"},
		},
		{
			ID: "nvme-Samsung_SSD_980_1TB_S5000E", Name: "cache", Device: "/dev/nvme0n1",
			Model: "Samsung SSD 980 1TB", Serial: "S5000E",
			SizeBytes: 1 * tb, UsedBytes: 210_000_000_000,
			Role: storage.RoleCache, State: storage.DiskActive,
			TempC: temp(41), SMARTOK: true,
		},
	}}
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
	return storage.Summarize(disks, storage.ArrayStarted, storage.ParityRealtime), nil
}
