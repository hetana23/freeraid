package shares

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/openraid/openraid/internal/config"
)

// The recycle bins (docs/ko/design-shares.md): Samba moves files deleted
// over SMB into <share>/#recycle; this empties what has been there longer
// than the share keeps it. The time a file went in is its ctime: moving a
// file changes it (ext4, btrfs, xfs, through mergerfs), its mtime stays the
// file's own.

// CleanRecycle removes from every bin the files older than their share's
// days, and the folders that became empty. It returns the bytes freed.
func (m *Manager) CleanRecycle(ctx context.Context) (int64, error) {
	m.mu.Lock()
	list := append([]config.Share(nil), m.shares...)
	m.mu.Unlock()
	now := m.now()
	var freed int64
	seen := map[string]bool{} // two shares of one folder
	for _, s := range list {
		dir := filepath.Join(m.dir(s), config.RecycleFolder)
		if !s.Recycle || seen[dir] {
			continue
		}
		seen[dir] = true
		n, err := clean(ctx, dir, now.Add(-time.Duration(s.KeepDays())*24*time.Hour))
		freed += n
		if err != nil {
			return freed, err
		}
	}
	return freed, nil
}

// EmptyRecycle empties one share's bin now.
func (m *Manager) EmptyRecycle(ctx context.Context, name string) (int64, error) {
	m.mu.Lock()
	var dir string
	for _, s := range m.shares {
		if s.Name == name {
			dir = filepath.Join(m.dir(s), config.RecycleFolder)
		}
	}
	m.mu.Unlock()
	if dir == "" {
		return 0, ErrNotFound
	}
	return clean(ctx, dir, m.now().Add(time.Hour)) // everything
}

// clean removes files changed before cut under dir, then empty folders.
func clean(ctx context.Context, dir string, cut time.Time) (int64, error) {
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() {
		return 0, nil // no bin yet
	}
	var freed int64
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // vanished meanwhile
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() {
			if p != dir {
				dirs = append(dirs, p)
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil || !changed(fi).Before(cut) {
			return nil
		}
		if os.Remove(p) == nil && fi.Mode().IsRegular() {
			freed += fi.Size()
		}
		return nil
	})
	// Deepest first: a folder empties when its subfolders went.
	for i := len(dirs) - 1; i >= 0; i-- {
		_ = os.Remove(dirs[i]) // fails while not empty
	}
	return freed, err
}

func changed(fi fs.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Sec, st.Ctim.Nsec)
	}
	return fi.ModTime()
}

func (m *Manager) now() time.Time {
	if m.Now == nil {
		return time.Now()
	}
	return m.Now()
}

// MeasureUsage adds up the space each share's folder takes (once a day:
// walking every file wakes the disks). List shows the last result.
func (m *Manager) MeasureUsage(ctx context.Context) error {
	m.mu.Lock()
	list := append([]config.Share(nil), m.shares...)
	m.mu.Unlock()
	if !m.PoolUp() {
		return nil
	}
	got := map[string]uint64{}
	for _, s := range list {
		var n uint64
		err := filepath.WalkDir(m.dir(s), func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				if st, ok := fi.Sys().(*syscall.Stat_t); ok {
					n += uint64(st.Blocks) * 512 // the space taken, sparse files counted as they are
				} else {
					n += uint64(fi.Size())
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		got[s.Name] = n
	}
	m.mu.Lock()
	m.usage, m.usageAt = got, m.now()
	m.on = map[string][]string{}
	for _, s := range m.shares {
		m.on[s.Name] = m.disksOn(s)
	}
	m.mu.Unlock()
	return nil
}
