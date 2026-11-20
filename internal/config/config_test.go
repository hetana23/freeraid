package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingAllowed(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "none.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	if cfg != Default() {
		t.Errorf("got %+v, want defaults", cfg)
	}
}

func TestLoadMissingNotAllowed(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "none.yaml"), false); err == nil {
		t.Fatal("expected error for missing explicit config")
	}
}

func TestLoadOverridesDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "freeraid.yaml")
	if err := os.WriteFile(p, []byte("server:\n  listen: \":9090\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p, false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.Listen != ":9090" {
		t.Errorf("listen = %q", cfg.Server.Listen)
	}
	if cfg.Storage.Backend != "mock" {
		t.Errorf("backend default lost: %q", cfg.Storage.Backend)
	}
}

func TestValidateRejectsUnknownBackend(t *testing.T) {
	c := Default()
	c.Storage.Backend = "zfs-magic"
	if err := c.Validate(); err == nil {
		t.Fatal("expected error")
	}
}
