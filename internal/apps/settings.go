package apps

import (
	"github.com/freeraid/freeraid/internal/config"
)

// Settings are the app maintenance settings (config apps section).
type Settings struct {
	Backup string `json:"backup"` // cron or "off"
	Keep   int    `json:"keep"`
}

// Settings returns the effective values.
func (m *Manager) Settings() Settings {
	return Settings{Backup: m.cfg.BackupSpec(), Keep: m.cfg.Keep()}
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
	c := config.AppsConfig{Backup: s.Backup, BackupKeep: s.Keep}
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
	m.cfg = c
	m.BackupKeep = c.Keep()
	if m.OnSettings != nil {
		m.OnSettings() // reschedule the backup
	}
	return nil
}
