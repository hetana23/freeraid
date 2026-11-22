// Package config loads the single YAML file that holds all system settings.
package config

import (
	"errors"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// DefaultPath is where the config lives on an installed system
// (the persistent partition of the boot USB).
const DefaultPath = "/boot/config/freeraid.yaml"

// Config is the root of freeraid.yaml.
type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Storage StorageConfig `yaml:"storage"`
	System  SystemConfig  `yaml:"system"`
	// SMB shares and their users (docs/ko/design-shares.md).
	Shares     []Share     `yaml:"shares,omitempty"`
	ShareUsers []ShareUser `yaml:"share_users,omitempty"`
}

// SystemConfig controls host metrics.
type SystemConfig struct {
	Metrics string `yaml:"metrics"` // host (read /proc) | mock (fixed sample values)
}

// ServerConfig controls the HTTP daemon.
type ServerConfig struct {
	Listen string `yaml:"listen"`  // e.g. ":8080"
	WebDir string `yaml:"web_dir"` // built web UI; empty disables static serving
	// AllowRemoteChanges accepts state-changing API calls from other
	// machines. Off by default until the web UI has a login.
	AllowRemoteChanges bool `yaml:"allow_remote_changes"`
}

// StorageConfig selects the array implementation.
type StorageConfig struct {
	Backend  string          `yaml:"backend"` // mock | host | snapraid | nonraid
	SnapRAID *SnapRAIDConfig `yaml:"snapraid"`
}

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
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %s: %w", path, err)
	}
	return cfg, cfg.Validate()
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

// Validate checks for values the daemon cannot run with.
func (c Config) Validate() error {
	if c.Server.Listen == "" {
		return errors.New("server.listen must not be empty")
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
	return validateShares(c.Shares, c.ShareUsers)
}
