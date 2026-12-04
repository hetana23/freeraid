package apps

import (
	"context"
	"log/slog"

	"github.com/freeraid/freeraid/internal/config"
)

// Settings are the app maintenance settings (config apps section).
type Settings struct {
	Backup string `json:"backup"` // cron or "off"
	Keep   int    `json:"keep"`

	Enabled     bool   `json:"enabled"`     // false: the engine and every app stay off
	HostNetwork bool   `json:"hostNetwork"` // what the app form starts with
	UpdateCheck string `json:"updateCheck"` // cron or "off"
	AutoUpdate  bool   `json:"autoUpdate"`
}

// Settings returns the effective values.
func (m *Manager) Settings() Settings {
	m.mu.Lock()
	c := m.cfg
	m.mu.Unlock()
	return Settings{Backup: c.BackupSpec(), Keep: c.Keep(), Enabled: !c.Disabled, HostNetwork: c.HostNetwork,
		UpdateCheck: c.UpdateCheckSpec(), AutoUpdate: c.AutoUpdate}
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
	c := config.AppsConfig{Backup: s.Backup, BackupKeep: s.Keep, Disabled: !s.Enabled, HostNetwork: s.HostNetwork,
		UpdateCheck: s.UpdateCheck, AutoUpdate: s.AutoUpdate}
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
	if m.OnSettings != nil {
		m.OnSettings() // reschedule the backup
	}
	return nil
}
