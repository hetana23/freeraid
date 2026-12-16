package shares

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/freeraid/freeraid/internal/config"
)

// Placement rules (docs/ko/design-shares.md §6.4). The pool's default
// create policy (mspmfs) is path-preserving: a new file goes to a disk
// that already has its folder. So a share is kept on chosen disks by
// making its folder there, and removing the empty folder from the others.
// Files already on other disks stay where they are, and while a folder
// there has files it can still get new ones.

// place makes the share's folder on its chosen disks and removes it, when
// empty, from the others.
func (m *Manager) place(s config.Share) {
	if len(s.Disks) == 0 || s.Storage == "cache" || m.DataDisks == nil {
		return
	}
	names, dirs := m.DataDisks()
	for _, n := range names {
		root, up := dirs[n]
		if !up {
			continue
		}
		d := filepath.Join(root, s.Dir())
		if !slices.Contains(s.Disks, n) {
			_ = os.Remove(d) // only when empty
			continue
		}
		if err := m.mkdirOwned(root, s.Dir()); err != nil {
			slog.Warn("share placement", "share", s.Name, "disk", n, "err", err)
		}
	}
}

// mkdirOwned makes root/rel and the folders on the way, owned like share
// folders.
func (m *Manager) mkdirOwned(root, rel string) error {
	p := root
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			continue
		}
		if err := os.Mkdir(p, 0o775); err != nil && !os.IsExist(err) {
			return err
		}
		_ = os.Chmod(p, 0o775)
		if m.Chown != nil {
			if err := m.Chown(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// disksOn lists the data disks that have the share's folder now.
func (m *Manager) disksOn(s config.Share) []string {
	out := []string{}
	if s.Storage == "cache" || m.DataDisks == nil {
		return out
	}
	names, dirs := m.DataDisks()
	for _, n := range names {
		if root, up := dirs[n]; up {
			if fi, err := os.Stat(filepath.Join(root, s.Dir())); err == nil && fi.IsDir() {
				out = append(out, n)
			}
		}
	}
	return out
}
