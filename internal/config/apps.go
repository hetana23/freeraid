package config

import (
	"fmt"

	"github.com/robfig/cron/v3"
)

// AppsConfig: maintenance of Docker apps (docs/ko/design-docker.md).
type AppsConfig struct {
	// Backup copies every app's appdata to the array (cron or "off").
	// Default weekly, Monday 04:00.
	Backup string `yaml:"backup,omitempty"`
	// BackupKeep is how many backups per app to keep (default 4).
	BackupKeep int `yaml:"backup_keep,omitempty"`
}

const (
	DefaultAppBackup     = "0 4 * * 1"
	DefaultAppBackupKeep = 4
)

// BackupSpec is the backup schedule with its default.
func (a AppsConfig) BackupSpec() string {
	if a.Backup == "" {
		return DefaultAppBackup
	}
	return a.Backup
}

// Keep is BackupKeep with its default.
func (a AppsConfig) Keep() int {
	if a.BackupKeep <= 0 {
		return DefaultAppBackupKeep
	}
	return a.BackupKeep
}

// Validate checks the apps section.
func (a AppsConfig) Validate() error {
	if a.Backup != "" && a.Backup != ScheduleOff {
		if _, err := cron.ParseStandard(a.Backup); err != nil {
			return fmt.Errorf("apps.backup %q is not a cron expression (or \"off\"): %v", a.Backup, err)
		}
	}
	if a.BackupKeep < 0 || a.BackupKeep > 100 {
		return fmt.Errorf("apps.backup_keep must be 1..100")
	}
	return nil
}
