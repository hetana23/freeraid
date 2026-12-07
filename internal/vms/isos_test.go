package vms

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLinkISO(t *testing.T) {
	e := newEnv(t)
	user := t.TempDir()
	old := ISORoots
	ISORoots = map[string]string{"user": user, "cache": t.TempDir()}
	defer func() { ISORoots = old }()
	os.MkdirAll(filepath.Join(user, "data/iso"), 0o755)
	os.MkdirAll(filepath.Join(user, "@eaDir"), 0o755)
	os.WriteFile(filepath.Join(user, "data/iso/Ubuntu 24.04.ISO"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(user, "data/iso/notes.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(user, "data/iso/a,b.iso"), nil, 0o644)

	f, err := BrowseISOs("user", "")
	if err != nil || strings.Join(f.Folders, ",") != "data" || len(f.Files) != 0 {
		t.Fatalf("top: %+v %v", f, err)
	}
	f, _ = BrowseISOs("user", "data/iso")
	if len(f.Files) != 2 || f.Files[1].Name != "Ubuntu 24.04.ISO" || f.Files[1].Size != 5 {
		t.Fatalf("iso folder: %+v", f)
	}
	if _, err := BrowseISOs("user", "../.."); err == nil {
		if f, _ := BrowseISOs("user", "../.."); len(f.Folders) != 1 { // cleaned back to the root
			t.Error("left the root")
		}
	}
	if _, err := BrowseISOs("disk1", ""); err == nil {
		t.Error("unknown root")
	}

	name, err := e.m.LinkISO("user", "data/iso/Ubuntu 24.04.ISO")
	if err != nil || name != "Ubuntu 24.04.iso" {
		t.Fatalf("link: %q %v", name, err)
	}
	if _, err := e.m.LinkISO("user", "data/iso/Ubuntu 24.04.ISO"); err == nil {
		t.Error("linked twice")
	}
	for _, bad := range []string{"data/iso/notes.txt", "data/iso/a,b.iso", "data/iso", "../../etc/passwd", "data/iso/none.iso"} {
		if _, err := e.m.LinkISO("user", bad); err == nil {
			t.Errorf("linked %q", bad)
		}
	}
	l, _ := e.m.ISOs()
	if len(l) != 1 || l[0].Link != filepath.Join(user, "data/iso/Ubuntu 24.04.ISO") || l[0].Size != 5 || l[0].Missing {
		t.Fatalf("list: %+v", l)
	}
	// A VM can use it, like an uploaded one.
	v := linux
	v.ISO = name
	if err := e.m.Create(v); err != nil {
		t.Fatal(err)
	}
	if s := strings.Join(e.m.args(v, e.p), " "); !strings.Contains(s, "file="+filepath.Join(e.p.ISOs, name)) {
		t.Error("not on the VM's CD")
	}
	// Removing it from the list leaves the file.
	p, _ := e.m.ISOPath(name)
	os.Remove(p)
	if _, err := os.Stat(filepath.Join(user, "data/iso/Ubuntu 24.04.ISO")); err != nil {
		t.Error("the file went with the link")
	}
	// The file moved away: the list says so.
	e.m.LinkISO("user", "data/iso/Ubuntu 24.04.ISO")
	os.Remove(filepath.Join(user, "data/iso/Ubuntu 24.04.ISO"))
	if l, _ := e.m.ISOs(); len(l) != 1 || !l[0].Missing {
		t.Errorf("missing file: %+v", l)
	}
}
