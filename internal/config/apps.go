package config

import (
	"fmt"
	"net/netip"
	"regexp"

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
	// UpdateCheck looks for newer images (cron or "off"). Default 03:30.
	UpdateCheck string `yaml:"update_check,omitempty"`
	// AutoUpdate also installs what the check found.
	AutoUpdate bool `yaml:"auto_update,omitempty"`
	// LAN lets apps take their own address on the home network, like
	// Unraid's br0: a macvlan network on one of the NAS's ports.
	LAN *AppsLAN `yaml:"lan,omitempty"`
}

// AppsLAN is the network apps get their own LAN address on.
type AppsLAN struct {
	Parent  string `yaml:"parent" json:"parent"`   // the NAS port (eno1)
	Subnet  string `yaml:"subnet" json:"subnet"`   // the home network, 192.168.0.0/24
	Gateway string `yaml:"gateway" json:"gateway"` // the router
	Range   string `yaml:"range" json:"range"`     // the addresses apps take, 192.168.0.240/28
}

var ifaceRE = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)

// Validate checks the addresses fit together.
func (l AppsLAN) Validate() error {
	if !ifaceRE.MatchString(l.Parent) {
		return fmt.Errorf("apps.lan.parent: 포트 이름이 올바르지 않습니다")
	}
	sub, err := netip.ParsePrefix(l.Subnet)
	if err != nil || !sub.Addr().Is4() || sub.Masked() != sub {
		return fmt.Errorf("apps.lan.subnet %q: 192.168.0.0/24 처럼 적으세요", l.Subnet)
	}
	gw, err := netip.ParseAddr(l.Gateway)
	if err != nil || !sub.Contains(gw) {
		return fmt.Errorf("apps.lan.gateway %q 가 %s 안에 없습니다", l.Gateway, l.Subnet)
	}
	r, err := netip.ParsePrefix(l.Range)
	if err != nil || r.Masked() != r || !sub.Contains(r.Addr()) || r.Bits() < sub.Bits() {
		return fmt.Errorf("apps.lan.range %q 가 %s 안의 범위(예: 192.168.0.240/28)가 아닙니다", l.Range, l.Subnet)
	}
	if r.Contains(gw) {
		return fmt.Errorf("apps.lan.range 에 공유기 주소 %s 가 들어 있습니다", l.Gateway)
	}
	return nil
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
	if a.LAN != nil {
		return a.LAN.Validate()
	}
	return nil
}
