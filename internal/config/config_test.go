package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

// Seen in the VM after a hard reset: a 0-byte freeraid.yaml must not load
// as the development defaults; the backup is used instead.
func TestEmptyConfigFallsBackToBackup(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "freeraid.yaml")
	good := Default()
	good.Server.Listen = ":80"
	if err := Save(p, good); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, good); err != nil { // second save leaves a .bak
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, false); err == nil {
		t.Fatal("empty config must be an error")
	}
	cfg, src, err := LoadWithFallback(p, filepath.Join(d, "builtin.yaml"))
	if src != SourceBackup || cfg.Server.Listen != ":80" {
		t.Errorf("src=%s listen=%s err=%v", src, cfg.Server.Listen, err)
	}
}

// Seen in the VM: one bad share comment made the whole config invalid and
// the daemon came up without its array. Shares problems are now separate.
func TestBadSharesDoNotStopTheArray(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "freeraid.yaml")
	yaml := `server: {listen: ":80"}
storage: {backend: host}
system: {metrics: host}
shares:
  - {name: photos, access: private, comment: "` + strings.Repeat("가", 201) + `"}
`
	if err := os.WriteFile(p, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p, false)
	if err != nil || cfg.Storage.Backend != "host" || cfg.SharesProblem == nil {
		t.Fatalf("err=%v backend=%s sharesProblem=%v", err, cfg.Storage.Backend, cfg.SharesProblem)
	}
	// Saving (e.g. a disk change) keeps the user's share text as it is.
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}
	again, _ := Load(p, false)
	if len(again.Shares) != 1 {
		t.Error("shares must survive a save")
	}
	// 200 Korean characters are fine (counted in characters, not bytes).
	cfg.Shares[0].Comment = strings.Repeat("가", 200)
	if err := cfg.Validate(); err != nil {
		t.Errorf("200 characters: %v", err)
	}
}
