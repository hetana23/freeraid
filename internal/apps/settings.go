package apps

import (
	"context"
	"log/slog"
	"reflect"

	"github.com/freeraid/freeraid/internal/config"
)

// Settings are the app maintenance settings (config apps section).
type Settings struct {
	Backup string `json:"backup"` // cron or "off"
	Keep   int    `json:"keep"`

	Enabled     bool   `json:"enabled"`     // false: the engine and every app stay off
	UpdateCheck string `json:"updateCheck"` // cron or "off"
	AutoUpdate  bool   `json:"autoUpdate"`
	// LAN: apps may take their own address on the home network (nil: off).
	LAN *config.AppsLAN `json:"lan"`
	// LANTaken are the addresses apps use there (read only).
	LANTaken []string `json:"lanTaken,omitempty"`
	// Leftover app folders on the data disk after an SSD pool was added
	// (read only), and their size.
	Leftover      []string `json:"leftover,omitempty"`
	LeftoverBytes int64    `json:"leftoverBytes,omitempty"`
}

// Settings returns the effective values.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	c := m.cfg
	m.mu.Unlock()
	return Settings{Backup: c.BackupSpec(), Keep: c.Keep(), Enabled: !c.Disabled,
		UpdateCheck: c.UpdateCheckSpec(), AutoUpdate: c.AutoUpdate, LAN: c.LAN, LANTaken: m.LANTaken()}
}

// SetConfig records the apps section the daemon started with.
func (m *Manager) SetConfig(c config.AppsConfig, configPath string) {
	m.cfg, m.configPath = c, configPath
	m.BackupKeep = c.Keep()
}

// SaveSettings writes the apps section to the boot USB and reschedules
// the backup (no restart). Defaults are stored as unset.
func (m *Manager) SaveSettings(s Settings) error {
	if err := m.checkWritable(); err != nil {
		return err
	}
	c := config.AppsConfig{Backup: s.Backup, BackupKeep: s.Keep, Disabled: !s.Enabled,
		UpdateCheck: s.UpdateCheck, AutoUpdate: s.AutoUpdate, LAN: s.LAN}
	if c.UpdateCheck == config.DefaultUpdateCheck {
		c.UpdateCheck = ""
	}
	if c.Backup == config.DefaultAppBackup {
		c.Backup = ""
	}
	if c.BackupKeep == config.DefaultAppBackupKeep {
		c.BackupKeep = 0
	}
	if s.Keep < 1 {
		return &RefusedError{Reason: "보관 개수는 1 이상이어야 합니다"}
	}
	if err := c.Validate(); err != nil {
		return &RefusedError{Reason: err.Error()}
	}
	cfg, err := config.Load(m.configPath, false)
	if err != nil {
		return err
	}
	cfg.Apps = c
	if err := config.Save(m.configPath, cfg); err != nil {
		return err
	}
	m.mu.Lock()
	was := m.cfg.Disabled
	lanChanged := !reflect.DeepEqual(m.cfg.LAN, c.LAN)
	m.cfg = c
	m.BackupKeep = c.Keep()
	m.mu.Unlock()
	if was != c.Disabled {
		m.Async(func() {
			run := m.Start
			if c.Disabled {
				run = m.Stop
			}
			if err := run(context.Background()); err != nil {
				slog.Error("Docker switched", "on", s.Enabled, "err", err)
			}
		})
	}
	if lanChanged && !c.Disabled && was == c.Disabled {
		// Before answering: a LAN network in use is refused, and said so.
		if m.engineUp(context.Background()) {
			if err := m.ensureNetworks(context.Background()); err != nil {
				return &RefusedError{Reason: "설정은 저장했지만 " + err.Error()}
			}
		}
	}
	if m.OnSettings != nil {
		m.OnSettings() // reschedule the backup
	}
	return nil
}
