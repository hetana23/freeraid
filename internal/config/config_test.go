package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadMissingAllowed(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "none.yaml"), true)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, Default()) {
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

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadWithFallback(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "freeraid.yaml")
	builtin := filepath.Join(dir, "builtin.yaml")
	write(t, builtin, "server:\n  listen: \":80\"\n")

	// USB missing → builtin, with the reason reported.
	cfg, src, err := LoadWithFallback(primary, builtin)
	if src != SourceBuiltin || cfg.Server.Listen != ":80" || err == nil {
		t.Fatalf("missing: src=%q listen=%q err=%v", src, cfg.Server.Listen, err)
	}

	// Valid primary wins.
	write(t, primary, "server:\n  listen: \":8081\"\n")
	if cfg, src, err = LoadWithFallback(primary, builtin); src != SourceFile || cfg.Server.Listen != ":8081" || err != nil {
		t.Fatalf("valid: src=%q listen=%q err=%v", src, cfg.Server.Listen, err)
	}

	// Corrupt primary → .bak.
	write(t, primary, "server: [this is not\n")
	write(t, primary+".bak", "server:\n  listen: \":8082\"\n")
	if cfg, src, err = LoadWithFallback(primary, builtin); src != SourceBackup || cfg.Server.Listen != ":8082" || err == nil {
		t.Fatalf("corrupt: src=%q listen=%q err=%v", src, cfg.Server.Listen, err)
	}

	// Corrupt primary and corrupt backup → builtin.
	write(t, primary+".bak", "storage:\n  backend: nope\n")
	if _, src, _ = LoadWithFallback(primary, builtin); src != SourceBuiltin {
		t.Fatalf("both bad: src=%q", src)
	}

	// Nothing usable at all → error.
	if _, _, err = LoadWithFallback(primary, filepath.Join(dir, "none.yaml")); err == nil {
		t.Fatal("expected error when fallback is missing too")
	}
}
