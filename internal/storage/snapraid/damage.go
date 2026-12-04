package snapraid

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A btrfs source knows when a file is damaged, but Linux 6.12 sometimes hands
// out zeros for the damaged part without an error (seen in about 2 of 100
// reads). The copy then looks fine. The filesystem's own counter and the
// kernel log still tell.

// btrfsErrors is how often btrfs found damage on src (0 for other filesystems).
func (b *Backend) btrfsErrors(ctx context.Context, src string) (n int) {
	out, err := b.cmd(ctx, "btrfs", "device", "stats", src)
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && (strings.HasSuffix(f[0], ".read_io_errs") || strings.HasSuffix(f[0], ".corruption_errs")) {
			v, _ := strconv.Atoi(f[1])
			n += v
		}
	}
	return n
}

var reCsum = regexp.MustCompile(`csum failed root (\d+) ino (\d+) `)

// btrfsDamaged lists the damaged files (below src) the kernel reported since.
func (b *Backend) btrfsDamaged(ctx context.Context, src string, since time.Time) (files []string) {
	out, err := b.cmd(ctx, "journalctl", "-k", "-o", "cat", "--no-pager", "--since", fmt.Sprintf("@%d", since.Unix()))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, m := range reCsum.FindAllStringSubmatch(out, -1) {
		if seen[m[0]] {
			continue
		}
		seen[m[0]] = true
		top := src
		if m[1] != "5" {
			sub, err := b.cmd(ctx, "btrfs", "inspect-internal", "subvolid-resolve", m[1], src)
			if err != nil {
				continue
			}
			top = filepath.Join(src, sub)
		}
		names, err := b.cmd(ctx, "btrfs", "inspect-internal", "inode-resolve", m[2], top)
		if err != nil {
			continue
		}
		for _, p := range strings.Split(names, "\n") {
			if rel, err := filepath.Rel(src, p); err == nil && filepath.IsLocal(rel) {
				files = append(files, rel)
			}
		}
	}
	return files
}

// damagedName keeps the extension, so that a film still opens.
func damagedName(p string) string {
	ext := filepath.Ext(p)
	return strings.TrimSuffix(p, ext) + ".손상" + ext
}

// setAside renames the copy of a damaged file. Otherwise the next run would
// take it for a good one. Anything else of that name is left alone.
func (b *Backend) setAside(src, dest, rel string) {
	s, err := os.Stat(b.root + filepath.Join(src, rel))
	d, err2 := os.Stat(b.root + filepath.Join(dest, rel))
	if err == nil && err2 == nil && d.Mode().IsRegular() && s.Size() == d.Size() && s.ModTime().Unix() == d.ModTime().Unix() {
		p := b.root + filepath.Join(dest, rel)
		_ = os.Rename(p, damagedName(p))
	}
}

// salvage keeps what could be read of a damaged file.
func (b *Backend) salvage(dest, rel string) {
	p := b.root + filepath.Join(dest, rel)
	dir := filepath.Join(filepath.Dir(p), partialDir)
	part := filepath.Join(dir, filepath.Base(p))
	if os.Rename(part, damagedName(p)) == nil {
		_ = os.Chmod(damagedName(p), 0o664)
		_ = os.Chown(damagedName(p), 65534, 100) // nobody:users, like the other files
		_ = os.Remove(dir)
	}
}

// watch tells later whether one of the disks was unplugged meanwhile. One that
// came back has a new device node.
func watch(disks []string) func() bool {
	was := map[string]os.FileInfo{}
	for _, d := range disks {
		if i, err := os.Stat(d); err == nil {
			was[d] = i
		}
	}
	return func() bool {
		for d, i := range was {
			if now, err := os.Stat(d); err != nil || !os.SameFile(i, now) {
				return true
			}
		}
		return false
	}
}

var reTemp = regexp.MustCompile(`^\.(.+)\.[A-Za-z0-9]{6}$`)

// clearTemp removes the half-written files of a copy that was killed. rsync
// keeps them private (0600) until they are complete.
func (b *Backend) clearTemp(src, dest string) {
	top := b.root + dest
	_ = filepath.WalkDir(top, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		m := reTemp.FindStringSubmatch(d.Name())
		if m == nil {
			return nil
		}
		rel, _ := filepath.Rel(top, filepath.Dir(p))
		from := filepath.Join(b.root+src, rel)
		if i, err := d.Info(); err != nil || i.Mode().Perm() != 0o600 {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(from, d.Name())); err == nil {
			return nil // the user's own file
		}
		if _, err := os.Lstat(filepath.Join(from, m[1])); err == nil {
			_ = os.Remove(p)
		}
		return nil
	})
}
