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
	// Disabled keeps the engine and every app off.
	Disabled bool `yaml:"disabled,omitempty"`
	// HostNetwork: the app form starts with the NAS's own network.
	HostNetwork bool `yaml:"host_network,omitempty"`
	// UpdateCheck looks for newer images (cron or "off"). Default 03:30.
	UpdateCheck string `yaml:"update_check,omitempty"`
	// AutoUpdate also installs what the check found.
	AutoUpdate bool `yaml:"auto_update,omitempty"`
}

const (
	DefaultAppBackup     = "0 4 * * 1"
	DefaultAppBackupKeep = 4
	DefaultUpdateCheck   = "30 3 * * *"
)

// UpdateCheckSpec is the update check's schedule with its default.
func (a AppsConfig) UpdateCheckSpec() string {
	if a.UpdateCheck == "" {
		return DefaultUpdateCheck
	}
	return a.UpdateCheck
}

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
	for name, spec := range map[string]string{"backup": a.Backup, "update_check": a.UpdateCheck} {
		if spec == "" || spec == ScheduleOff {
			continue
		}
		if _, err := cron.ParseStandard(spec); err != nil {
			return fmt.Errorf("apps.%s %q is not a cron expression (or \"off\"): %v", name, spec, err)
		}
	}
	if a.BackupKeep < 0 || a.BackupKeep > 100 {
		return fmt.Errorf("apps.backup_keep must be 1..100")
	}
	return nil
}
