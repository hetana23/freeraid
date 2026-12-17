// Package usbcopy keeps a second copy of the settings folder on the boot USB,
// behind its only partition. Writing a new install image to the same stick
// replaces just the front, so the first boot finds the admin account and all
// settings again (docs/ko/design-os-image.md §4).
package usbcopy

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	magic = "OPENRAID-CONFIG1"
	// legacyMagic: copies written before the rename (freeRaid), still read.
	legacyMagic = "FREERAID-CONFIG1"
	headLen     = 16 + 8 + 8 + sha256.Size
	slotSize    = 4 << 20
	// Distance from the end of the stick. Tools that write images also clear
	// the last megabyte or so (the second partition table).
	fromEnd = 64 << 20

	settingsFile = "openraid.yaml"
	// legacySettings: a stick from before the rename keeps this name.
	legacySettings = "freeraid.yaml"
	accountFile    = "admin.hash"
	// EraseMark in the settings folder: start without settings at the next boot.
	EraseMark = ".erase-settings"
)

// ErrNoRoom: no free space behind the partition (small stick, not a USB boot).
var ErrNoRoom = errors.New("no free space behind the boot partition")

// Area is the place for the copies: two slots, written in turn, so a power
// cut while writing leaves the older one.
type Area struct {
	Dev string
	Off int64
}

// Find returns the area on the disk that mount is on.
func Find(mount string) (Area, error) { return find("/proc/self/mountinfo", "/sys", "/dev", mount) }

func find(mountinfo, sys, dev, mount string) (Area, error) {
	b, err := os.ReadFile(mountinfo)
	if err != nil {
		return Area{}, err
	}
	num := ""
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 4 && f[4] == mount {
			num = f[2]
		}
	}
	if num == "" {
		return Area{}, fmt.Errorf("%s is not mounted", mount)
	}
	part, err := filepath.EvalSymlinks(filepath.Join(sys, "dev/block", num))
	if err != nil {
		return Area{}, err
	}
	if _, err := os.Stat(filepath.Join(part, "partition")); err != nil {
		return Area{}, ErrNoRoom
	}
	disk := filepath.Dir(part)
	size, err := sectors(filepath.Join(disk, "size"))
	if err != nil {
		return Area{}, err
	}
	a := Area{Dev: filepath.Join(dev, filepath.Base(disk)), Off: (size - fromEnd) &^ (1<<20 - 1)}
	parts, _ := filepath.Glob(filepath.Join(disk, "*", "partition"))
	for _, p := range parts {
		start, err1 := sectors(filepath.Join(filepath.Dir(p), "start"))
		n, err2 := sectors(filepath.Join(filepath.Dir(p), "size"))
		if err := errors.Join(err1, err2); err != nil {
			return Area{}, err
		}
		if start+n > a.Off { // also partitions behind the area: not our layout
			return Area{}, ErrNoRoom
		}
	}
	return a, nil
}

func sectors(file string) (int64, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n * 512, err
}

type slot struct {
	seq  uint64
	data []byte
}

// read returns a slot's copy; a missing or damaged one has seq 0.
func read(f io.ReaderAt, off int64) (slot, error) {
	h := make([]byte, headLen)
	if _, err := f.ReadAt(h, off); err != nil {
		return slot{}, err
	}
	n := binary.LittleEndian.Uint64(h[24:])
	if (string(h[:16]) != magic && string(h[:16]) != legacyMagic) || n > slotSize-headLen {
		return slot{}, nil
	}
	data := make([]byte, n)
	if _, err := f.ReadAt(data, off+headLen); err != nil {
		return slot{}, err
	}
	if sum(h[:32], data) != [sha256.Size]byte(h[32:]) {
		return slot{}, nil
	}
	return slot{binary.LittleEndian.Uint64(h[16:]), data}, nil
}

func sum(head, data []byte) [sha256.Size]byte {
	return sha256.Sum256(append(bytes.Clone(head), data...))
}

// newest returns the latest good copy and the index of the other slot. One
// unreadable slot does not hide the other.
func newest(f io.ReaderAt, off int64) (slot, int64, error) {
	a, errA := read(f, off)
	b, errB := read(f, off+slotSize)
	if a.seq == 0 && b.seq == 0 {
		return slot{}, 0, errors.Join(errA, errB)
	}
	if a.seq > b.seq {
		return a, 1, nil
	}
	return b, 0, nil
}

// Save copies the settings folder when it differs from the last copy. Without
// an admin account there is nothing worth keeping yet, and an older copy is
// not replaced.
func (a Area) Save(dir string) (bool, error) {
	if !hasSettings(dir) {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(dir, accountFile)); err != nil {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(dir, EraseMark)); err == nil {
		return false, nil
	}
	data, err := pack(dir)
	if err != nil {
		return false, err
	}
	if len(data) > slotSize-headLen {
		return false, fmt.Errorf("settings are too large to copy (%d KB)", len(data)>>10)
	}
	f, err := os.OpenFile(a.Dev, os.O_RDWR, 0)
	if err != nil {
		return false, err
	}
	defer f.Close()
	last, next, err := newest(f, a.Off)
	if err != nil {
		return false, err
	}
	if last.seq > 0 && bytes.Equal(last.data, data) {
		return false, nil
	}
	h := make([]byte, 32, headLen+len(data))
	copy(h, magic)
	binary.LittleEndian.PutUint64(h[16:], last.seq+1)
	binary.LittleEndian.PutUint64(h[24:], uint64(len(data)))
	s := sum(h, data)
	if _, err := f.WriteAt(append(append(h, s[:]...), data...), a.Off+next*slotSize); err != nil {
		return false, err
	}
	return true, f.Sync()
}

// Restore brings the copy back when the folder has no settings (a freshly
// written stick). The folder is replaced in one step.
func (a Area) Restore(dir string) (bool, error) {
	for _, name := range []string{settingsFile, legacySettings} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, fs.ErrNotExist) {
			return false, err
		}
	}
	f, err := os.Open(a.Dev)
	if err != nil {
		return false, err
	}
	defer f.Close()
	s, _, err := newest(f, a.Off)
	if err != nil || s.seq == 0 {
		return false, err
	}
	tmp := dir + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return false, err
	}
	if err := unpack(s.data, tmp); err != nil {
		return false, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return false, err
	}
	return true, os.Rename(tmp, dir)
}

// Wipe overwrites both slots.
func (a Area) Wipe() error {
	f, err := os.OpenFile(a.Dev, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.WriteAt(make([]byte, 2*slotSize), a.Off); err != nil {
		return err
	}
	return f.Sync()
}

// pack is the folder as a tar without times or owners: the same settings give
// the same bytes.
func pack(dir string) ([]byte, error) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil // a temporary file, gone meanwhile
		}
		if err != nil || !d.Type().IsRegular() || strings.HasSuffix(p, ".new") {
			return err
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if b.Len()+len(data) > slotSize {
			return errors.New("settings are too large to copy")
		}
		rel, _ := filepath.Rel(dir, p)
		if err := w.WriteHeader(&tar.Header{Name: filepath.ToSlash(rel), Mode: 0o600, Size: int64(len(data))}); err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	if err != nil {
		return nil, err
	}
	err = w.Close()
	return b.Bytes(), err
}

func unpack(data []byte, dir string) error {
	r := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(h.Name) {
			return fmt.Errorf("bad name %q", h.Name)
		}
		p := filepath.Join(dir, h.Name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
			return err
		}
	}
}

// hasSettings: the folder has a settings file (either name).
func hasSettings(dir string) bool {
	for _, name := range []string{settingsFile, legacySettings} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}
