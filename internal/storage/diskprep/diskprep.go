// Package diskprep partitions and formats disks for the array. It is used by
// "create array" and "add disk"; both reach it only through a confirmed
// plan that re-checks the disks right before.
package diskprep

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/freeraid/freeraid/internal/sysexec"
)

// Preparer formats disks addressed by their /dev/disk/by-id name.
type Preparer struct {
	Run     sysexec.Runner
	ByIDDir string        // default /dev/disk/by-id
	Timeout time.Duration // wait for the new partition link (default 20 s)
}

// Default returns a Preparer for the running system.
func Default() Preparer { return Preparer{Run: sysexec.Run, ByIDDir: "/dev/disk/by-id"} }

// Format gives the disk a fresh GPT with one partition named label and a
// filesystem. All commands use the by-id path, never sdX, so a renamed
// device cannot be hit by mistake. Parity disks get ext4 tuned for one huge
// file; data disks get fs (xfs, ext4 or btrfs).
func (p Preparer) Format(ctx context.Context, id, label, fs string, parity bool) error {
	part, err := p.Partition(ctx, id, label)
	if err != nil {
		return err
	}
	var mkfs []string
	switch {
	case parity:
		// One huge parity file: no reserved blocks, few inodes.
		mkfs = []string{"mkfs.ext4", "-F", "-q", "-m", "0", "-T", "largefile4", "-L", label}
	case fs == "ext4":
		mkfs = []string{"mkfs.ext4", "-F", "-q", "-L", label}
	case fs == "xfs":
		mkfs = []string{"mkfs.xfs", "-f", "-q", "-L", label}
	case fs == "btrfs":
		mkfs = []string{"mkfs.btrfs", "-f", "-q", "-L", label}
	default:
		return fmt.Errorf("unsupported filesystem %q", fs)
	}
	return p.must(ctx, mkfs[0], append(mkfs[1:], part)...)
}

// Partition gives the disk a fresh GPT with one partition and returns the
// partition's by-id path (no filesystem yet).
func (p Preparer) Partition(ctx context.Context, id, label string) (string, error) {
	dev := filepath.Join(p.ByIDDir, id)
	part := dev + "-part1"
	for _, s := range [][]string{
		{"wipefs", "--all", dev},
		{"sgdisk", "--zap-all", dev},
		{"sgdisk", "--new=1:0:0", "--typecode=1:8300", "--change-name=1:" + label, dev},
		{"udevadm", "settle"},
	} {
		if err := p.must(ctx, s[0], s[1:]...); err != nil {
			return "", err
		}
	}
	return part, p.waitFor(ctx, part)
}

// FormatBtrfsRAID1 makes one btrfs filesystem mirrored (data and metadata)
// over two disks — the two-SSD cache pool.
func (p Preparer) FormatBtrfsRAID1(ctx context.Context, ids [2]string, label string) error {
	var parts []string
	for _, id := range ids {
		part, err := p.Partition(ctx, id, label)
		if err != nil {
			return err
		}
		parts = append(parts, part)
	}
	return p.must(ctx, "mkfs.btrfs", append([]string{"-f", "-q", "-L", label, "-d", "raid1", "-m", "raid1"}, parts...)...)
}

func (p Preparer) must(ctx context.Context, name string, args ...string) error {
	r, err := p.Run(ctx, name, args...)
	if err != nil {
		return err
	}
	if r.ExitCode != 0 {
		return fmt.Errorf("%s %s: exit %d: %s", name, strings.Join(args, " "), r.ExitCode, strings.TrimSpace(string(r.Output)))
	}
	return nil
}

// waitFor waits until udev has created the partition's by-id link.
func (p Preparer) waitFor(ctx context.Context, path string) error {
	timeout := p.Timeout
	if timeout == 0 {
		timeout = 20 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("partition %s did not appear", path)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}
