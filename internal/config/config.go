// Package config loads the single YAML file that holds all system settings.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"

	"gopkg.in/yaml.v3"
)

// DefaultPath is where the config lives on an installed system
// (the persistent partition of the boot USB).
const DefaultPath = "/boot/config/openraid.yaml"

// LegacyName is the settings file of installs made before the rename to
// OpenRAID (freeRaid, 2026-12). Such a stick keeps its file name: an older
// version in the other A/B slot must still find its settings after a
// rollback, so nothing is renamed on the stick.
const LegacyName = "freeraid.yaml"

// Resolve returns the settings file to use for path: the legacy file next to
// it when only that one exists. legacy says the stick predates the rename.
func Resolve(path string) (string, bool) {
	if _, err := os.Stat(path); err == nil || filepath.Base(path) != "openraid.yaml" {
		return path, false
	}
	old := filepath.Join(filepath.Dir(path), LegacyName)
	if _, err := os.Stat(old); err == nil {
		return old, true
	}
	return path, false
}

// Config is the root of openraid.yaml.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Storage StorageConfig `yaml:"storage"`
	System  SystemConfig  `yaml:"system"`
	// SMB shares and their users (docs/ko/design-shares.md).
	Shares     []Share     `yaml:"shares,omitempty"`
	ShareUsers []ShareUser `yaml:"share_users,omitempty"`
	// SharesProblem is set by Load when the shares section is invalid. The
	// rest of the config still loads (a bad share comment must not stop the
	// array); shares stay off until it is fixed. Not saved.
	SharesProblem error `yaml:"-"`
	// SSH: off by default, key-only (keys in ssh/authorized_keys next to
	// this file).
	SSH SSHConfig `yaml:"ssh,omitempty"`
	// Docker apps: backup schedule.
	Apps AppsConfig `yaml:"apps,omitempty"`
}

// SSHConfig switches the SSH server.
type SSHConfig struct {
	Enabled bool `yaml:"enabled"`
	// PasswordLogin lets the admin log in with the web UI password
	// (ssh <admin>@nas, then sudo). Local network only; off by default.
	PasswordLogin bool `yaml:"password_login,omitempty"`
}

// SystemConfig controls host metrics.
type SystemConfig struct {
	Metrics string `yaml:"metrics"` // host (read /proc) | mock (fixed sample values)
	// Hostname shown on the network (SMB, Bonjour, DHCP). Default openraid.
	Hostname string `yaml:"hostname,omitempty"`
	// Timezone, e.g. Asia/Seoul. Default UTC. Schedules follow it.
	Timezone string `yaml:"timezone,omitempty"`
	// NTPServers replace the Debian pool servers when set.
	NTPServers []string `yaml:"ntp_servers,omitempty"`
	// UpdateURL is the signed update index (https://…/index.json, or
	// file:///… for an update on a local disk). Empty: no update source.
	UpdateURL string `yaml:"update_url,omitempty"`
	// Network addressing; interfaces not listed use DHCP.
	Network NetworkConfig `yaml:"network,omitempty"`
	// WakeOnLAN lets a magic packet turn the machine on.
	WakeOnLAN bool `yaml:"wake_on_lan,omitempty"`
	// UPSMinutes is how long the NAS stays on during a power failure (0: 5,
	// -1: until the battery is low).
	UPSMinutes int `yaml:"ups_minutes,omitempty"`
	// PowerSchedule turns the NAS off and on at set times.
	PowerSchedule PowerSchedule `yaml:"power_schedule,omitempty"`
}

// PowerSchedule holds clock times like 00:30 (empty: never set). A paused
// one keeps its time and days but does nothing.
type PowerSchedule struct {
	Off       string `yaml:"off,omitempty" json:"off"`
	OffDays   string `yaml:"off_days,omitempty" json:"offDays"` // "12345": 0 is Sunday; empty: every day
	OffPaused bool   `yaml:"off_paused,omitempty" json:"offPaused"`
	On        string `yaml:"on,omitempty" json:"on"`
	OnDays    string `yaml:"on_days,omitempty" json:"onDays"`
	OnPaused  bool   `yaml:"on_paused,omitempty" json:"onPaused"`
}

// TurnsOff tells whether the NAS switches itself off.
func (p PowerSchedule) TurnsOff() bool { return p.Off != "" && !p.OffPaused }

// TurnsOn tells whether the NAS switches itself on.
func (p PowerSchedule) TurnsOn() bool { return p.On != "" && !p.OnPaused }

// ServerConfig controls the HTTP daemon.
type ServerConfig struct {
	Listen string `yaml:"listen"`  // e.g. ":8080"
	WebDir string `yaml:"web_dir"` // built web UI; empty disables static serving
	// AllowRemoteChanges lets every client use the API without logging in.
	// TEST VMs ONLY (the VM test scripts); never on a real install.
	AllowRemoteChanges bool `yaml:"allow_remote_changes"`
	// TLSListen serves the web UI over HTTPS (self-signed certificate on the
	// boot USB), e.g. ":443". Plain HTTP then redirects there, except for
	// this machine itself. Empty: HTTP only.
	TLSListen string `yaml:"tls_listen,omitempty"`
	// Firewall: "lan" (default) lets only the local network reach the NAS;
	// "off" removes OpenRAID's rules. Applied on the installed OS only.
	Firewall string `yaml:"firewall,omitempty"`
	// FirewallAllow replaces the default private ranges, e.g. for a LAN that
	// uses public addresses. CIDR networks.
	FirewallAllow []string `yaml:"firewall_allow,omitempty"`
}

// StorageConfig selects the array implementation.
type StorageConfig struct {
	Backend  string          `yaml:"backend"` // mock | host | snapraid | nonraid
	SnapRAID *SnapRAIDConfig `yaml:"snapraid"`
}

var (
	// HostnameRE is one DNS label, lowercase.
	HostnameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// TimezoneRE matches IANA names (Asia/Seoul, America/Argentina/Buenos_Aires, UTC).
	TimezoneRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+){0,2}$`)
	// NTPServerRE matches host names and IP addresses.
	NTPServerRE = regexp.MustCompile(`^[A-Za-z0-9.:-]{1,253}$`)
)

// Default returns a config suitable for local development.
func Default() Config {
	return Config{
		Server:  ServerConfig{Listen: ":8080", WebDir: "web/build"},
		Storage: StorageConfig{Backend: "mock"},
		System:  SystemConfig{Metrics: "host"},
	}
}

// Load reads the file at path on top of Default(). A missing file is not an
// error when allowMissing is true, so development works with zero setup.
func Load(path string, allowMissing bool) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if allowMissing && errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config: %w", err)
	}
	// An empty file is damage (seen once in the VM: a 0-byte openraid.yaml
	// after a hard reset), not "use the defaults": the defaults are the
	// development mock backend. Report it so the caller falls back to .bak.
	if len(bytes.TrimSpace(data)) == 0 {
		return cfg, fmt.Errorf("config %s is empty", path)
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := cfg.ValidateCore(); err != nil {
		return cfg, err
	}
	cfg.SharesProblem = cfg.sharesProblem()
	return cfg, nil
}

// Source tells where the running configuration came from.
type Source string

const (
	SourceFile     Source = "file"     // the requested file
	SourceBackup   Source = "backup"   // <file>.bak, because the file was unreadable or invalid
	SourceBuiltin  Source = "builtin"  // the fallback file, because neither was usable
	SourceDefaults Source = "defaults" // no file at all (development)
)

// LoadWithFallback loads path; if it is invalid it tries path+".bak"
// (written by safe saves, docs/ko/design-os-image.md §4); if neither is
// usable — e.g. the boot USB is missing — it loads fallback, the config
// built into the OS image. The returned error, if any, explains why the
// primary file was not used even when a fallback succeeded.
func LoadWithFallback(path, fallback string) (Config, Source, error) {
	cfg, err := Load(path, false)
	if err == nil {
		return cfg, SourceFile, nil
	}
	primaryErr := err
	if !errors.Is(err, os.ErrNotExist) {
		if cfg, bakErr := Load(path+".bak", false); bakErr == nil {
			return cfg, SourceBackup, primaryErr
		}
	}
	cfg, err = Load(fallback, false)
	if err != nil {
		return cfg, "", fmt.Errorf("%v; fallback: %w", primaryErr, err)
	}
	return cfg, SourceBuiltin, primaryErr
}

// Validate checks everything, shares included (used before saving share
// changes).
func (c Config) Validate() error {
	if err := c.ValidateCore(); err != nil {
		return err
	}
	return c.sharesProblem()
}

// sharesProblem validates shares, including that cache shares have a cache.
func (c Config) sharesProblem() error {
	if err := validateShares(c.Shares, c.ShareUsers); err != nil {
		return err
	}
	hasCache := c.Storage.SnapRAID != nil && c.Storage.SnapRAID.Cache != nil
	for _, s := range c.Shares {
		if s.Storage == "cache" && !hasCache {
			return fmt.Errorf("shares: %s is on the cache, but there is no cache pool", s.Name)
		}
	}
	return nil
}

// ValidateCore checks the values the daemon cannot run with (server,
// storage, system). Problems in the shares section are reported
// separately so they never take the array down.
func (c Config) ValidateCore() error {
	if c.Server.Listen == "" {
		return errors.New("server.listen must not be empty")
	}
	if err := c.Apps.Validate(); err != nil {
		return err
	}
	if err := c.System.Network.Validate(); err != nil {
		return err
	}
	switch c.Server.Firewall {
	case "", "lan", "off":
	default:
		return fmt.Errorf("server.firewall %q is not one of lan, off", c.Server.Firewall)
	}
	for _, a := range c.Server.FirewallAllow {
		if _, _, err := net.ParseCIDR(a); err != nil {
			return fmt.Errorf("server.firewall_allow: %q is not a network like 192.168.0.0/16", a)
		}
	}
	switch c.Storage.Backend {
	case "mock", "host", "snapraid", "nonraid":
	default:
		return fmt.Errorf("storage.backend %q is not one of mock, host, snapraid, nonraid", c.Storage.Backend)
	}
	if c.Storage.Backend == "snapraid" {
		if c.Storage.SnapRAID == nil {
			return errors.New("storage.backend is snapraid but the storage.snapraid section is missing")
		}
		if err := c.Storage.SnapRAID.Validate(); err != nil {
			return err
		}
	}
	if c.System.Metrics != "host" && c.System.Metrics != "mock" {
		return fmt.Errorf("system.metrics %q is not one of host, mock", c.System.Metrics)
	}
	if h := c.System.Hostname; h != "" && !HostnameRE.MatchString(h) {
		return fmt.Errorf("system.hostname %q: use lowercase letters, digits and - (1-63, not starting or ending with -)", h)
	}
	if tz := c.System.Timezone; tz != "" && !TimezoneRE.MatchString(tz) {
		return fmt.Errorf("system.timezone %q is not a time zone name like Asia/Seoul", tz)
	}
	for _, n := range c.System.NTPServers {
		if !NTPServerRE.MatchString(n) {
			return fmt.Errorf("system.ntp_servers: %q is not a host name or address", n)
		}
	}
	return nil
}
