package usbcopy

import (
	"os"
	"path/filepath"
	"testing"
)

func put(t *testing.T, p, s string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func area(t *testing.T) Area {
	dev := filepath.Join(t.TempDir(), "usb")
	put(t, dev, "")
	if err := os.Truncate(dev, 32<<20); err != nil {
		t.Fatal(err)
	}
	return Area{dev, 8 << 20}
}

func save(t *testing.T, a Area, dir string, want bool) {
	t.Helper()
	if did, err := a.Save(dir); err != nil || did != want {
		t.Fatal("save:", did, err)
	}
}

func TestSaveAndRestore(t *testing.T) {
	a, dir := area(t), filepath.Join(t.TempDir(), "config")
	put(t, filepath.Join(dir, "freeraid.yaml"), "one")
	save(t, a, dir, false) // no account yet
	put(t, filepath.Join(dir, "admin.hash"), "hash")
	put(t, filepath.Join(dir, "ssh/key"), "key")
	save(t, a, dir, true)
	save(t, a, dir, false) // unchanged
	put(t, filepath.Join(dir, "freeraid.yaml"), "two")
	save(t, a, dir, true)

	if did, err := a.Restore(dir); did || err != nil { // has settings
		t.Fatal(did, err)
	}
	fresh := filepath.Join(t.TempDir(), "config")
	restored := func(want string) {
		t.Helper()
		_ = os.RemoveAll(fresh)
		put(t, filepath.Join(fresh, "README.txt"), "new stick")
		if did, err := a.Restore(fresh); !did || err != nil {
			t.Fatal(did, err)
		}
		b, _ := os.ReadFile(filepath.Join(fresh, "freeraid.yaml"))
		k, _ := os.ReadFile(filepath.Join(fresh, "ssh/key"))
		if string(b) != want || string(k) != "key" {
			t.Fatalf("%s %s", b, k)
		}
	}
	restored("two")

	// The newest copy is damaged (second slot): the one before it counts.
	f, _ := os.OpenFile(a.Dev, os.O_RDWR, 0)
	_, _ = f.WriteAt([]byte("x"), a.Off+slotSize+headLen+600)
	_ = f.Close()
	restored("one")

	// Erasing: no new copy before the restart, nothing to restore after it.
	put(t, filepath.Join(dir, EraseMark), "")
	save(t, a, dir, false)
	if err := a.Wipe(); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(fresh)
	if did, err := a.Restore(fresh); did || err != nil {
		t.Fatal(did, err)
	}
}

func TestFind(t *testing.T) {
	d := t.TempDir()
	disk := filepath.Join(d, "devices/sdb")
	mi := filepath.Join(d, "mountinfo")
	put(t, mi, "29 1 8:17 / /boot rw - vfat /dev/sdb1 rw\n")
	put(t, filepath.Join(disk, "size"), "30031872\n")
	put(t, filepath.Join(disk, "sdb1/partition"), "1\n")
	put(t, filepath.Join(disk, "sdb1/start"), "2048\n")
	put(t, filepath.Join(disk, "sdb1/size"), "2179072\n")
	_ = os.MkdirAll(filepath.Join(d, "dev/block"), 0o700)
	if err := os.Symlink("../../devices/sdb/sdb1", filepath.Join(d, "dev/block/8:17")); err != nil {
		t.Fatal(err)
	}
	a, err := find(mi, d, "/dev", "/boot")
	if err != nil || a.Dev != "/dev/sdb" || a.Off%(1<<20) != 0 || a.Off+2*slotSize > 30031872*512-(32<<20) {
		t.Fatal(a, err)
	}
	put(t, filepath.Join(disk, "size"), "2183168\n") // the stick is just the image
	if _, err := find(mi, d, "/dev", "/boot"); err != ErrNoRoom {
		t.Fatal(err)
	}
	if _, err := find(mi, d, "/dev", "/other"); err == nil {
		t.Fatal("not mounted")
	}
}
