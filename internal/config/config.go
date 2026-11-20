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
}

// SystemConfig controls host metrics.
type SystemConfig struct {
	Metrics string `yaml:"metrics"` // host (read /proc) | mock (fixed sample values)
}

// ServerConfig controls the HTTP daemon.
type ServerConfig struct {
	Listen string `yaml:"listen"`  // e.g. ":8080"
	WebDir string `yaml:"web_dir"` // built web UI; empty disables static serving
}

// StorageConfig selects the array implementation.
type StorageConfig struct {
	Backend string `yaml:"backend"` // mock | host | snapraid | nonraid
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
	if c.System.Metrics != "host" && c.System.Metrics != "mock" {
		return fmt.Errorf("system.metrics %q is not one of host, mock", c.System.Metrics)
	}
	return nil
}
