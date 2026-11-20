package config

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// SnapRAIDConfig is the storage.snapraid section — docs/ko/design-snapraid-backend.md §4.
// Disks are referenced by their /dev/disk/by-id name; slots ("disk1") stay
// fixed when a disk is replaced, only the id changes.
type SnapRAIDConfig struct {
	Parity     []string   `yaml:"parity"` // by-id names, parity1..parity6 in order
	Data       []DataSlot `yaml:"data"`
	Exclude    []string   `yaml:"exclude"`
	Pool       PoolConfig `yaml:"pool"`
	Autostart  *bool      `yaml:"autostart"`  // start the array when the daemon starts (default true)
	Filesystem string     `yaml:"filesystem"` // for newly formatted data disks: xfs | ext4 | btrfs
}

// DataSlot binds a slot name to a disk.
type DataSlot struct {
	Slot string `yaml:"slot"` // disk1, disk2, ...
	ID   string `yaml:"id"`   // by-id name of the whole disk
}

// PoolConfig configures the mergerfs pool.
type PoolConfig struct {
	Mount        string `yaml:"mount"`         // default /mnt/user
	CreatePolicy string `yaml:"create_policy"` // epmfs | mfs | lfs | pfrd
	MinFree      string `yaml:"min_free"`      // mergerfs minfreespace, e.g. 50G
}

// AutostartEnabled reports whether the array should start with the daemon.
func (s SnapRAIDConfig) AutostartEnabled() bool { return s.Autostart == nil || *s.Autostart }

// WithDefaults fills optional fields.
func (s SnapRAIDConfig) WithDefaults() SnapRAIDConfig {
	if s.Pool.Mount == "" {
		s.Pool.Mount = "/mnt/user"
	}
	if s.Pool.CreatePolicy == "" {
		s.Pool.CreatePolicy = "epmfs"
	}
	if s.Pool.MinFree == "" {
		s.Pool.MinFree = "50G"
	}
	if s.Filesystem == "" {
		s.Filesystem = "xfs"
	}
	if s.Exclude == nil {
		s.Exclude = []string{"*.tmp", "/lost+found/", ".Trash-*/"}
	}
	return s
}

var (
	slotRE    = regexp.MustCompile(`^disk[1-9][0-9]?$`)
	byIDRE    = regexp.MustCompile(`^[A-Za-z0-9._:+-]+$`)
	minFreeRE = regexp.MustCompile(`^[0-9]+[KMGT]?$`)
	policies  = []string{"epmfs", "mfs", "lfs", "pfrd", "eplfs", "epff", "ff"}
	fsTypes   = []string{"xfs", "ext4", "btrfs"}
)

// Validate checks the section. Every value ends up in generated files or
// command lines, so it is checked strictly.
func (s SnapRAIDConfig) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf("storage.snapraid: "+format, a...)) }

	switch n := len(s.Parity); {
	case n == 0:
		add("at least one parity disk is required")
	case n > 6:
		add("at most 6 parity disks are supported, got %d", n)
	}
	if len(s.Data) == 0 {
		add("at least one data disk is required")
	}

	seenID := map[string]string{}
	checkID := func(id, where string) {
		switch {
		case id == "":
			add("%s: empty disk id", where)
		case !byIDRE.MatchString(id) || strings.Contains(id, "-part"):
			add("%s: %q is not a whole-disk /dev/disk/by-id name", where, id)
		case seenID[id] != "":
			add("%s: disk %s is already used by %s", where, id, seenID[id])
		default:
			seenID[id] = where
		}
	}
	for i, id := range s.Parity {
		checkID(id, fmt.Sprintf("parity%d", i+1))
	}
	seenSlot := map[string]bool{}
	for _, d := range s.Data {
		if !slotRE.MatchString(d.Slot) {
			add("data slot %q must be disk1..disk99", d.Slot)
		} else if seenSlot[d.Slot] {
			add("data slot %s is listed twice", d.Slot)
		}
		seenSlot[d.Slot] = true
		checkID(d.ID, d.Slot)
	}

	p := s.WithDefaults().Pool
	if !strings.HasPrefix(p.Mount, "/mnt/") || strings.ContainsAny(p.Mount, " ,:") {
		add("pool.mount %q must be a plain path under /mnt/", p.Mount)
	}
	if !slices.Contains(policies, p.CreatePolicy) {
		add("pool.create_policy %q is not one of %s", p.CreatePolicy, strings.Join(policies, ", "))
	}
	if !minFreeRE.MatchString(p.MinFree) {
		add("pool.min_free %q must look like 50G", p.MinFree)
	}
	if fs := s.WithDefaults().Filesystem; !slices.Contains(fsTypes, fs) {
		add("filesystem %q is not one of %s", fs, strings.Join(fsTypes, ", "))
	}
	for _, e := range s.Exclude {
		if e == "" || strings.ContainsAny(e, "\n\r") {
			add("exclude pattern %q is invalid", e)
		}
	}
	return errors.Join(errs...)
}
