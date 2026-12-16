package vms

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Snapshots and clones of stopped VMs (docs/ko/design-vms.md): the VM's
// files — disk.raw, the UEFI variables and the TPM — copied with
// cp --reflink=auto --sparse=always, which on XFS and btrfs shares the
// blocks (instant, no space until either side writes) and elsewhere copies
// only the used part of the sparse disk.

// Snapshot is one saved state of a VM.
type Snapshot struct {
	ID    string `json:"id"`    // 20060102-150405
	Time  string `json:"time"`  // RFC 3339
	Label string `json:"label"` // the user's note
	// DiskGB is the disk's size then (a restore gives it back).
	DiskGB int `json:"diskGB"`
}

const snapStamp = "20060102-150405"

var snapRE = regexp.MustCompile(`^\d{8}-\d{6}$`)

// vmFiles are a VM's files besides its definition (only those present).
var vmFiles = []string{"disk.raw", "vars.fd", "tpm"}

func (m *Manager) snapDir(p Paths, name string) string {
	return filepath.Join(p.Domains, name, "snapshots")
}

// copyFiles copies a VM's files from src to dst (dst made).
func (m *Manager) copyFiles(ctx context.Context, src, dst string) error {
	if err := m.mkdir(dst); err != nil {
		return err
	}
	for _, f := range vmFiles {
		if _, err := os.Lstat(filepath.Join(src, f)); err != nil {
			continue
		}
		res, err := m.Run(ctx, "cp", "-a", "--reflink=auto", "--sparse=always", filepath.Join(src, f), filepath.Join(dst, f))
		if err == nil && res.ExitCode != 0 {
			err = errors.New(strings.TrimSpace(string(res.Output)))
		}
		if err != nil {
			return fmt.Errorf("%s 복사 실패: %w", f, err)
		}
	}
	return nil
}

// stopped checks the VM exists and is off.
func (m *Manager) stopped(ctx context.Context, name string) (VM, Paths, error) {
	p, err := m.ready()
	if err != nil {
		return VM{}, p, err
	}
	v, err := m.Get(name)
	if err != nil {
		return v, p, err
	}
	if m.state(ctx, name) != "stopped" {
		return v, p, refuse("VM 을 끈 뒤에 할 수 있습니다")
	}
	return v, p, nil
}

// Snapshots lists a VM's snapshots, newest first.
func (m *Manager) Snapshots(name string) ([]Snapshot, error) {
	if _, err := m.Get(name); err != nil {
		return nil, err
	}
	p, err := m.Locate()
	if err != nil {
		return []Snapshot{}, nil
	}
	es, _ := os.ReadDir(m.snapDir(p, name))
	out := []Snapshot{}
	for _, e := range es {
		if !e.IsDir() || !snapRE.MatchString(e.Name()) {
			continue
		}
		dir := filepath.Join(m.snapDir(p, name), e.Name())
		t, _ := time.ParseInLocation(snapStamp, e.Name(), time.Local)
		s := Snapshot{ID: e.Name(), Time: t.Format(time.RFC3339)}
		if b, err := os.ReadFile(filepath.Join(dir, "label")); err == nil {
			s.Label = strings.TrimSpace(string(b))
		}
		if fi, err := os.Stat(filepath.Join(dir, "disk.raw")); err == nil {
			s.DiskGB = int(fi.Size() >> 30)
		}
		out = append(out, s)
	}
	slices.Reverse(out)
	return out, nil
}

// TakeSnapshot saves a stopped VM's state.
func (m *Manager) TakeSnapshot(ctx context.Context, name, label string) (Snapshot, error) {
	v, _, err := m.stopped(ctx, name)
	if err != nil {
		return Snapshot{}, err
	}
	p, _ := m.Locate()
	label = strings.TrimSpace(strings.ReplaceAll(label, "\n", " "))
	if len(label) > 100 {
		return Snapshot{}, refuse("메모는 100자까지입니다")
	}
	now := time.Now()
	id := now.Format(snapStamp)
	dir := filepath.Join(m.snapDir(p, name), id)
	if _, err := os.Stat(dir); err == nil {
		return Snapshot{}, refuse("방금 만든 스냅샷이 있습니다. 1초 뒤에 다시 하세요")
	}
	if err := m.mkdir(m.snapDir(p, name)); err != nil {
		return Snapshot{}, err
	}
	if err := m.copyFiles(ctx, filepath.Join(p.Domains, name), dir); err != nil {
		_ = os.RemoveAll(dir) // never leave half a snapshot
		return Snapshot{}, err
	}
	if label != "" {
		_ = os.WriteFile(filepath.Join(dir, "label"), []byte(label+"\n"), 0o644)
	}
	return Snapshot{ID: id, Time: now.Format(time.RFC3339), Label: label, DiskGB: v.DiskGB}, nil
}

// RestoreSnapshot puts a stopped VM back to a snapshot. Its files now are
// replaced only after the snapshot's were copied in full.
func (m *Manager) RestoreSnapshot(ctx context.Context, name, id string) error {
	v, p, err := m.stopped(ctx, name)
	if err != nil {
		return err
	}
	src := filepath.Join(m.snapDir(p, name), id)
	if !snapRE.MatchString(id) {
		return ErrNotFound
	}
	if _, err := os.Stat(filepath.Join(src, "disk.raw")); err != nil {
		return ErrNotFound
	}
	vm := filepath.Join(p.Domains, name)
	tmp := filepath.Join(vm, ".restoring")
	_ = os.RemoveAll(tmp)
	if err := m.copyFiles(ctx, src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	for _, f := range vmFiles {
		_ = os.RemoveAll(filepath.Join(vm, f))
		if _, err := os.Lstat(filepath.Join(tmp, f)); err == nil {
			if err := os.Rename(filepath.Join(tmp, f), filepath.Join(vm, f)); err != nil {
				return err
			}
		}
	}
	_ = os.RemoveAll(tmp)
	if fi, err := os.Stat(filepath.Join(vm, "disk.raw")); err == nil && int(fi.Size()>>30) != v.DiskGB {
		v.DiskGB = int(fi.Size() >> 30)
		return m.save(v)
	}
	return nil
}

// DeleteSnapshot removes one snapshot.
func (m *Manager) DeleteSnapshot(name, id string) error {
	p, err := m.ready()
	if err != nil {
		return err
	}
	if _, err := m.Get(name); err != nil {
		return err
	}
	dir := filepath.Join(m.snapDir(p, name), id)
	if !snapRE.MatchString(id) {
		return ErrNotFound
	}
	if _, err := os.Stat(dir); err != nil {
		return ErrNotFound
	}
	return os.RemoveAll(dir)
}

// Clone copies a stopped VM to a new one: same disk and settings, a new
// network card address, no passed-through devices (one VM at a time can
// have them) and not started with the array.
func (m *Manager) Clone(ctx context.Context, name, to string) error {
	v, p, err := m.stopped(ctx, name)
	if err != nil {
		return err
	}
	if !nameRE.MatchString(to) {
		return refuse("이름은 영문 소문자·숫자·- 로 31자까지입니다")
	}
	if _, err := m.Get(to); err == nil {
		return refuse("VM %s 가 이미 있습니다", to)
	}
	dst := filepath.Join(p.Domains, to)
	if _, err := os.Stat(dst); err == nil {
		return refuse("예전 VM %s 의 폴더가 남아 있습니다 (%s) — 다른 이름을 쓰세요", to, dst)
	}
	if err := m.copyFiles(ctx, filepath.Join(p.Domains, name), dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	noCOW(dst)
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	v.Name, v.MAC, v.PCI, v.USB, v.Autostart = to, fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2]), nil, nil, false
	return m.save(v)
}
