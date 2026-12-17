package apps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openraid/openraid/internal/config"
	"github.com/openraid/openraid/internal/sysexec"
)

func TestRestoreAndAutoUpdate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.m.Create(ctx, Input{Name: "web", Compose: whoami}, true); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	e.m.BackupRoot = func() (string, error) { return root, nil }
	stamp := time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)
	backup := filepath.Join(root, "web", stamp.Format(backupStamp))
	if err := os.MkdirAll(backup, 0o755); err != nil {
		t.Fatal(err)
	}
	list, err := e.m.Backups("web")
	if err != nil || len(list) != 1 || list[0] != stamp.Format(time.RFC3339) {
		t.Fatalf("backups: %v %v", list, err)
	}
	data := filepath.Join(e.paths.AppData, "web")
	if err := os.WriteFile(filepath.Join(data, "now"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.calls = nil
	if err := e.m.Restore(ctx, "web", list[0]); err != nil {
		t.Fatal(err)
	}
	got := e.joined()
	if !strings.Contains(got, "rsync -a "+backup+"/ "+data+"/") {
		t.Errorf("calls: %s", got)
	}
	// The folder as it was stays aside.
	if _, err := os.Stat(filepath.Join(data+beforeRestore, "now")); err != nil {
		t.Errorf("before restore: %v", err)
	}
	if err := e.m.Restore(ctx, "web", "2020-01-01T00:00:00Z"); err == nil {
		t.Error("restored a backup that does not exist")
	}
	// A failed copy puts the folder back.
	os.RemoveAll(data + beforeRestore)
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "keep"), nil, 0o644)
	e.m.Run = func(_ context.Context, name string, args ...string) (sysexec.Result, error) {
		if name == "rsync" {
			return sysexec.Result{ExitCode: 23, Output: []byte("no space")}, nil
		}
		return sysexec.Result{}, nil
	}
	if err := e.m.Restore(ctx, "web", list[0]); err != nil {
		t.Fatal(err) // async: the error is the app's
	}
	if _, err := os.Stat(filepath.Join(data, "keep")); err != nil {
		t.Errorf("folder not put back: %v", err)
	}

	// Automatic updates: the Docker setting, unless the app chose.
	if e.m.autoUpdate("web") {
		t.Error("off by default")
	}
	e.m.cfg = config.AppsConfig{AutoUpdate: true}
	if !e.m.autoUpdate("web") {
		t.Error("the setting")
	}
	if err := e.m.SetAutoUpdate("web", false); err != nil || e.m.autoUpdate("web") {
		t.Errorf("app's own choice: %v", err)
	}
	e.m.cfg = config.AppsConfig{}
	if err := e.m.SetAutoUpdate("web", true); err != nil || !e.m.autoUpdate("web") {
		t.Errorf("app's own choice: %v", err)
	}
}
