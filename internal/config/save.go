package config

import (
	"errors"
	"fmt"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const savedHeader = "# freeraid.yaml — written by freeraidd. Edits are kept, comments are not.\n" +
	"# The previous version is kept next to it as freeraid.yaml.bak.\n"

// Save writes cfg to path so that a power loss at any moment leaves either
// the old file or the new one readable (design-os-image.md §4): write
// path.new and fsync it, move the current file to path.bak, move path.new
// into place, fsync the directory. Load falls back to path.bak if path is
// ever unreadable. The boot USB is FAT32, where rename is not atomic, which
// is why the backup step exists.
func Save(path string, cfg Config) error {
	// Core values must be valid. An invalid shares section the user wrote
	// by hand is kept as it is (shares are validated when they are edited),
	// so saving a disk change never throws away their share settings.
	if err := cfg.ValidateCore(); err != nil {
		return fmt.Errorf("refusing to save an invalid config: %w", err)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	data = append([]byte(savedHeader), data...)

	tmp := path + ".new"
	if err := writeSynced(tmp, data); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		bak := path + ".bak"
		if err := os.Remove(bak); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := os.Rename(path, bak); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(path)); err != nil {
		return err
	}
	SyncFS(path)
	return nil
}

// SyncFS flushes the whole filesystem holding path (syncfs). On the FAT32
// boot USB this also writes out the FAT and directory entries, which a
// per-file fsync followed by rename may leave behind; only that one
// filesystem is flushed, not the data disks. Best effort.
func SyncFS(path string) {
	f, err := os.Open(filepath.Dir(path))
	if err != nil {
		return
	}
	defer f.Close()
	_ = unix.Syncfs(int(f.Fd()))
}

func writeSynced(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
