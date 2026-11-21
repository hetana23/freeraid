package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveKeepsBackupAndReloads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "freeraid.yaml")
	write(t, path, "server:\n  listen: \":80\"\n")

	cfg := Default()
	cfg.Server.Listen = ":80"
	cfg.Storage = StorageConfig{Backend: "snapraid", SnapRAID: &SnapRAIDConfig{
		Parity: []string{"ata-P"}, Data: []DataSlot{{Slot: "disk1", ID: "ata-A"}},
	}}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	got, src, err := LoadWithFallback(path, "")
	if err != nil || src != SourceFile || got.Storage.Backend != "snapraid" || got.Storage.SnapRAID.Data[0].ID != "ata-A" {
		t.Fatalf("reload: src=%s err=%v cfg=%+v", src, err, got.Storage)
	}
	bak, _ := os.ReadFile(path + ".bak")
	if !strings.Contains(string(bak), `listen: ":80"`) || strings.Contains(string(bak), "snapraid") {
		t.Errorf(".bak must hold the previous version:\n%s", bak)
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Error("temporary file left behind")
	}
}

func TestSaveRefusesInvalidConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "freeraid.yaml")
	cfg := Default()
	cfg.Storage.Backend = "snapraid" // section missing
	if err := Save(path, cfg); err == nil {
		t.Fatal("invalid config must not be written")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("nothing may be written")
	}
}
