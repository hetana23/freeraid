package apps

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Per-app automatic updates, and restoring an app's folder from a backup
// (docs/ko/design-docker.md): what Unraid's CA Auto Update and CA Backup /
// Restore Appdata do.

// autoUpdate: the app's own choice (a marker on the USB), else the Docker
// setting.
func (m *Manager) autoUpdate(name string) bool {
	return m.ownAutoUpdate(name, m.Settings().AutoUpdate)
}

// ownAutoUpdate: the app's own choice, else def (for callers holding mu).
func (m *Manager) ownAutoUpdate(name string, def bool) bool {
	dir := m.appDir(name)
	if _, err := os.Stat(filepath.Join(dir, "update-auto")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "update-manual")); err == nil {
		return false
	}
	return def
}

// SetAutoUpdate sets the app's own choice; the Docker setting stays the
// default for the other apps.
func (m *Manager) SetAutoUpdate(name string, on bool) error {
	if err := m.checkWritable(); err != nil {
		return err
	}
	if !m.exists(name) {
		return ErrNotFound
	}
	if err := m.mark(name, "update-auto", on); err != nil {
		return err
	}
	return m.mark(name, "update-manual", !on)
}

// Backups lists an app's backups, newest first (RFC 3339).
func (m *Manager) Backups(name string) ([]string, error) {
	if !m.exists(name) {
		return nil, ErrNotFound
	}
	if m.BackupRoot == nil {
		return []string{}, nil
	}
	root, err := m.BackupRoot()
	if err != nil {
		return []string{}, nil
	}
	out := []string{}
	for _, s := range backups(filepath.Join(root, name)) {
		t, _ := time.ParseInLocation(backupStamp, s, time.Local)
		out = append(out, t.Format(time.RFC3339))
	}
	slices.Reverse(out)
	return out, nil
}

// beforeRestore is where the app's folder goes while a backup replaces it;
// it stays until the next restore, in case the backup was the wrong one.
const beforeRestore = ".before-restore"

// Restore puts an app's folder back as it was at a backup (at, RFC 3339):
// the app is stopped, its folder moved aside to <name>.before-restore
// (replacing an older one), the backup copied in, and the app started
// again if it ran.
func (m *Manager) Restore(ctx context.Context, name, at string) error {
	if err := m.checkWritable(); err != nil {
		return err
	}
	if !m.exists(name) {
		return ErrNotFound
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil || m.BackupRoot == nil {
		return &RefusedError{Reason: "백업을 찾을 수 없습니다"}
	}
	root, err := m.BackupRoot()
	if err != nil {
		return err
	}
	src := filepath.Join(root, name, t.In(time.Local).Format(backupStamp))
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return &RefusedError{Reason: "백업을 찾을 수 없습니다"}
	}
	running := false
	if m.engineUp(ctx) {
		if cs, err := m.Engine.Containers(ctx); err == nil {
			for _, c := range cs {
				running = running || (c.Labels["com.docker.compose.project"] == name && c.State == "running")
			}
		}
	}
	return m.background(name, "restore", func(ctx context.Context) error {
		p, err := m.Locate()
		if err != nil {
			return err
		}
		if m.engineUp(ctx) {
			if err := m.compose(ctx, p, name, "stop"); err != nil {
				return err
			}
		}
		dst := filepath.Join(p.AppData, name)
		old := dst + beforeRestore
		if _, err := os.Stat(dst); err == nil {
			if err := os.RemoveAll(old); err != nil {
				return err
			}
			if err := os.Rename(dst, old); err != nil {
				return err
			}
		}
		res, err := m.Run(ctx, "rsync", "-a", src+"/", dst+"/")
		if err == nil && res.ExitCode != 0 {
			err = errors.New(lastLines(string(res.Output), 3))
		}
		if err != nil {
			// Put the folder back as it was.
			_ = os.RemoveAll(dst)
			if _, serr := os.Stat(old); serr == nil {
				_ = os.Rename(old, dst)
			}
			return fmt.Errorf("백업을 복사하지 못해 원래대로 두었습니다: %w", err)
		}
		if !running {
			return nil
		}
		if err := m.compose(ctx, p, name, "up", "-d", "--remove-orphans"); err != nil {
			return err
		}
		m.rejoin(ctx, p, name)
		return nil
	})
}
