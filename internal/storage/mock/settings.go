package mock

import (
	"sync"

	"github.com/freeraid/freeraid/internal/config"
	"github.com/freeraid/freeraid/internal/storage"
)

// In-memory array settings, so the settings page works in development.
var (
	settingsMu sync.Mutex
	settings   *storage.Settings
)

// Settings implements storage.SettingsStore.
func (b *Backend) Settings() storage.Settings {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	if settings == nil {
		d := config.SnapRAIDConfig{}.WithDefaults()
		settings = &storage.Settings{
			Sync: d.Schedule.Sync, Scrub: d.Schedule.Scrub, ScrubPercent: d.Schedule.ScrubPercent,
			ScrubOlderThanDays: d.Schedule.ScrubOlderThanDays, MaxDeleted: d.Safety.MaxDeletedBeforeSync,
			Autostart: true, CreatePolicy: d.Pool.CreatePolicy, MinFree: d.Pool.MinFree,
			Filesystem: d.Filesystem, SpindownMinutes: d.Spindown(),
		}
	}
	return *settings
}

// SaveSettings implements storage.SettingsStore (validated like the real
// backend, kept in memory, no restart).
func (b *Backend) SaveSettings(s storage.Settings) error {
	m := s.SpindownMinutes
	sc := config.SnapRAIDConfig{
		Parity: []string{"ata-mock-parity"}, Data: []config.DataSlot{{Slot: "disk1", ID: "ata-mock-1"}},
		Schedule:        config.Schedule{Sync: s.Sync, Scrub: s.Scrub, ScrubPercent: s.ScrubPercent, ScrubOlderThanDays: s.ScrubOlderThanDays},
		Safety:          config.Safety{MaxDeletedBeforeSync: s.MaxDeleted},
		Pool:            config.PoolConfig{CreatePolicy: s.CreatePolicy, MinFree: s.MinFree},
		Filesystem:      s.Filesystem,
		SpindownMinutes: &m,
	}
	if err := sc.Validate(); err != nil {
		return &storage.RefusedError{Reason: err.Error()}
	}
	settingsMu.Lock()
	settings = &s
	settingsMu.Unlock()
	return nil
}
