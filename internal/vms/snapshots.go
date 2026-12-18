package vms

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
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

func (m *Manager) snapDir(p Paths, name string) string {
	return filepath.Join(p.Domains, name, "snapshots")
}

// copyFiles copies a VM's files from src to dst (dst made).
func (m *Manager) copyFiles(ctx context.Context, files []string, src, dst string) error {
	if err := m.mkdir(dst); err != nil {
		return err
	}
	for _, f := range files {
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
		if sv, err := snapVM(dir); err == nil {
			s.DiskGB = sv.DiskGB
		} else if fi, err := os.Stat(filepath.Join(dir, "disk.raw")); err == nil {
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
	if err := m.copyFiles(ctx, v.files(), filepath.Join(p.Domains, name), dir); err != nil {
		_ = os.RemoveAll(dir) // never leave half a snapshot
		return Snapshot{}, err
	}
	// Its disks then (sizes, which ones) for a restore.
	if b, err := yaml.Marshal(v); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "vm.yaml"), b, 0o644)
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
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return ErrNotFound
	}
	// Snapshots from before vm.yaml was kept have the first disk only.
	then, err := snapVM(src)
	if err != nil {
		then = v
		then.Disks, then.DiskFormat = nil, ""
		if fi, err := os.Stat(filepath.Join(src, "disk.raw")); err == nil {
			then.DiskGB = int(fi.Size() >> 30)
		}
	}
	files := then.files()
	vm := filepath.Join(p.Domains, name)
	tmp := filepath.Join(vm, ".restoring")
	_ = os.RemoveAll(tmp)
	if err := m.copyFiles(ctx, files, src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	for _, f := range files {
		_ = os.RemoveAll(filepath.Join(vm, f))
		if _, err := os.Lstat(filepath.Join(tmp, f)); err == nil {
			if err := os.Rename(filepath.Join(tmp, f), filepath.Join(vm, f)); err != nil {
				return err
			}
		}
	}
	_ = os.RemoveAll(tmp)
	// The disks as they were; a disk added since stays in the folder.
	if v.DiskGB != then.DiskGB || !slices.Equal(v.Disks, then.Disks) {
		v.DiskGB, v.Disks = then.DiskGB, then.Disks
		return m.save(v)
	}
	return nil
}

// snapVM reads the definition saved with a snapshot.
func snapVM(dir string) (VM, error) {
	var v VM
	b, err := os.ReadFile(filepath.Join(dir, "vm.yaml"))
	if err == nil {
		err = yaml.Unmarshal(b, &v)
	}
	return v, err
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
	if err := m.copyFiles(ctx, v.files(), filepath.Join(p.Domains, name), dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	noCOW(dst)
	v.Name, v.MAC, v.PCI, v.USB, v.Autostart, v.Pin = to, newMAC(), nil, nil, false, nil
	for i := range v.NICs {
		v.NICs[i].MAC = newMAC()
	}
	// A whole disk belongs to one VM.
	v.Disks = slices.DeleteFunc(v.Disks, func(d Disk) bool { return d.Device != "" })
	return m.save(v)
}
