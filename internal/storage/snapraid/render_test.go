package snapraid

import (
	"flag"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/freeraid/freeraid/internal/config"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run `go test ./internal/storage/snapraid -update` to create)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs from golden file:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

// The layout of the Hyper-V test array (scripts/vm/prepare-test-array.sh).
func testConfig() config.SnapRAIDConfig {
	return config.SnapRAIDConfig{
		Parity: []string{"scsi-3600224804970dc5c79b7673c6eca18a5"},
		Data: []config.DataSlot{
			{Slot: "disk1", ID: "scsi-36002248051ef877a1a0fe8534c3ce1b4"},
			{Slot: "disk2", ID: "scsi-360022480773a33622b14776fb2d20436"},
			{Slot: "disk3", ID: "scsi-3600224801fdfd4fc48f2c5dcd1c47c92"},
		},
	}
}

func TestSnapRAIDConf(t *testing.T) {
	golden(t, "snapraid.conf", NewLayout(testConfig()).SnapRAIDConf().Content)
}

func TestTwoParityContentCopies(t *testing.T) {
	c := testConfig()
	c.Parity = append(c.Parity, "ata-SECOND")
	l := NewLayout(c)
	if len(l.Content) != 3 {
		t.Fatalf("2 parity disks need 3 content copies, got %v", l.Content)
	}
	golden(t, "snapraid-2parity.conf", l.SnapRAIDConf().Content)
}

func TestContentFallsBackToParityDisks(t *testing.T) {
	c := testConfig()
	c.Data = c.Data[:1]
	l := NewLayout(c)
	want := []string{"/mnt/disk1/.snapraid.content", "/mnt/parity1/.snapraid.content"}
	if !slices.Equal(l.Content, want) {
		t.Fatalf("1 parity + 1 data needs a copy on the parity disk: got %v", l.Content)
	}
	c.Parity = nil
	if l := NewLayout(c); len(l.Content) != 0 {
		t.Fatalf("no content files without parity: %v", l.Content)
	}
}

func TestUnits(t *testing.T) {
	l := NewLayout(testConfig())
	f := DiskUnit(l.Data[0])
	if f.Path != "/run/systemd/system/mnt-disk1.mount" {
		t.Errorf("unit path = %s", f.Path)
	}
	golden(t, "mnt-disk1.mount", f.Content)

	// disk2 missing: the pool is built from the disks that are present.
	pool := l.PoolUnit([]Disk{l.Data[0], l.Data[2]})
	if pool.Path != "/run/systemd/system/mnt-user.mount" {
		t.Errorf("pool path = %s", pool.Path)
	}
	golden(t, "mnt-user.mount", pool.Content)
}

func TestMountUnitName(t *testing.T) {
	for in, want := range map[string]string{
		"/mnt/disk1":     "mnt-disk1.mount",
		"/mnt/user/":     "mnt-user.mount",
		"/mnt/my-pool":   `mnt-my\x2dpool.mount`,
		"/mnt/a b":       `mnt-a\x20b.mount`,
		"/mnt/.hidden":   `mnt-.hidden.mount`,
		"/mnt//parity1/": "mnt-parity1.mount",
	} {
		if got := MountUnitName(in); got != want {
			t.Errorf("MountUnitName(%q) = %q, want %q", in, got, want)
		}
	}
}
