package apps

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/sysexec"
)

func TestMoveAppData(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.m.Create(ctx, Input{Name: "web", Compose: whoami}, true); err != nil {
		t.Fatal(err)
	}
	// No other place yet.
	if n, _ := e.m.Leftover(); len(n) != 0 {
		t.Fatalf("leftover without a disk place: %v", n)
	}
	disk := filepath.Join(t.TempDir(), "mnt/disk1/system/appdata")
	e.m.DiskAppData = func() string { return disk }
	os.MkdirAll(filepath.Join(disk, "web/config"), 0o755)
	os.WriteFile(filepath.Join(disk, "web/config/db"), []byte("12345"), 0o644)
	os.MkdirAll(filepath.Join(disk, "web.before-restore"), 0o755)
	names, size := e.m.Leftover()
	if strings.Join(names, ",") != "web" || size != 5 {
		t.Fatalf("leftover: %v %d", names, size)
	}
	// The app already made a fresh folder on the SSD: kept aside.
	e.calls = nil
	var lines []string
	if err := e.m.MoveAppData(ctx, func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(e.paths.AppData, "web")
	if !strings.Contains(e.joined(), "rsync -aHAX "+filepath.Join(disk, "web")+"/ "+dst+"/") {
		t.Errorf("calls: %s", e.joined())
	}
	if _, err := os.Stat(dst + beforeMove); err != nil {
		t.Errorf("fresh folder not kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(disk, "web")); !os.IsNotExist(err) {
		t.Error("old folder stays after the copy")
	}
	// A failed copy leaves the old folder and puts the SSD one back.
	os.RemoveAll(dst + beforeMove)
	os.MkdirAll(filepath.Join(disk, "web"), 0o755)
	os.MkdirAll(dst, 0o755)
	os.WriteFile(filepath.Join(dst, "mine"), nil, 0o644)
	e.m.Run = func(_ context.Context, name string, _ ...string) (sysexec.Result, error) {
		if name == "rsync" {
			return sysexec.Result{ExitCode: 11, Output: []byte("no space left")}, nil
		}
		return sysexec.Result{}, nil
	}
	if err := e.m.MoveAppData(ctx, func(string) {}); err == nil {
		t.Fatal("failed copy reported as done")
	}
	if _, err := os.Stat(filepath.Join(disk, "web")); err != nil {
		t.Error("old folder gone after a failed copy")
	}
	if _, err := os.Stat(filepath.Join(dst, "mine")); err != nil {
		t.Error("SSD folder not put back")
	}
}
