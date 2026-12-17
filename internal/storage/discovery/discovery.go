// Package discovery finds the physical disks of the running system using
// lsblk, and reads their health with smartctl when it is available.
//
// smartctl is always called with "-n standby" so that checking a spun-down
// disk never wakes it up — on a NAS, waking disks for a status poll would
// defeat spin-down entirely.
package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openraid/openraid/internal/storage"
)

// Runner executes a command and returns its stdout. It exists so tests can
// replace real commands with fixtures.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Discoverer lists disks.
type Discoverer struct {
	run      Runner
	byIDDir  string
	hasSmart bool
}

// New returns a Discoverer for the running system.
func New() *Discoverer {
	_, err := exec.LookPath("smartctl")
	return &Discoverer{run: execRunner, byIDDir: "/dev/disk/by-id", hasSmart: err == nil}
}

func execRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Output()
}

// lsblk -J output (only the fields we use).
type lsblkOutput struct {
	BlockDevices []lsblkDevice `json:"blockdevices"`
}

type lsblkDevice struct {
	Name        string        `json:"name"`
	Path        string        `json:"path"`
	Type        string        `json:"type"`
	Size        uint64        `json:"size"`
	Model       *string       `json:"model"`
	Serial      *string       `json:"serial"`
	Rota        bool          `json:"rota"`
	Tran        *string       `json:"tran"`
	Label       *string       `json:"label"`  // filesystem label
	FSType      *string       `json:"fstype"` // filesystem type
	Mountpoints []*string     `json:"mountpoints"`
	Children    []lsblkDevice `json:"children"`
}

var lsblkArgs = []string{"--json", "--bytes", "--output", "NAME,PATH,TYPE,SIZE,MODEL,SERIAL,ROTA,TRAN,LABEL,FSTYPE,MOUNTPOINTS"}

// systemMounts are mount points that mark the disk holding the OS.
var systemMounts = []string{"/", "/boot", "/boot/efi", "/usr"}

// BootLabel is the filesystem label of the OpenRAID boot disk
// (docs/ko/design-os-image.md §2). The OS runs from RAM and live-boot
// unmounts the boot disk after copying the image, so mount points alone
// cannot identify it — the label can.
const BootLabel = "OPENRAID"

// LegacyBootLabel is the label of boot disks made before the rename
// (freeRaid). They keep it: the kernel options in their boot entries name it.
const LegacyBootLabel = "FREERAID"

// IsBootLabel reports whether a filesystem label marks the boot disk.
func IsBootLabel(l string) bool { return l == BootLabel || l == LegacyBootLabel }

// List returns every whole disk (no partitions, loop, zram or optical
// drives), all as unassigned. Array backends assign roles on top of this.
func (d *Discoverer) List(ctx context.Context) ([]storage.Disk, error) {
	out, err := d.run(ctx, "lsblk", lsblkArgs...)
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var parsed lsblkOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("parse lsblk output: %w", err)
	}

	ids := d.byIDNames()
	var disks []storage.Disk
	for _, dev := range parsed.BlockDevices {
		if dev.Type != "disk" || dev.Size == 0 || isVirtualName(dev.Name) {
			continue
		}
		disk := storage.Disk{
			ID:         ids[dev.Path],
			Name:       dev.Name,
			Device:     dev.Path,
			Model:      strings.TrimSpace(deref(dev.Model)),
			Serial:     strings.TrimSpace(deref(dev.Serial)),
			SizeBytes:  dev.Size,
			Role:       storage.RoleUnassigned,
			State:      storage.DiskActive,
			Rotational: dev.Rota,
			Transport:  deref(dev.Tran),
			System:     holdsSystem(dev),
			Partitions: partitions(dev),
		}
		if disk.ID == "" {
			disk.ID = dev.Path
		}
		if d.hasSmart {
			d.readSMART(ctx, &disk)
		}
		disks = append(disks, disk)
	}
	return disks, nil
}

// partitions lists the device's partitions (and a filesystem made on the
// whole disk, if any) — what an import needs to know.
func partitions(dev lsblkDevice) []storage.Partition {
	var out []storage.Partition
	add := func(d lsblkDevice) {
		p := storage.Partition{Name: d.Name, Path: d.Path, SizeBytes: d.Size, FSType: deref(d.FSType), Label: deref(d.Label)}
		for _, m := range d.Mountpoints {
			if m != nil && *m != "" {
				p.Mountpoints = append(p.Mountpoints, *m)
			}
		}
		out = append(out, p)
	}
	if deref(dev.FSType) != "" {
		add(dev) // filesystem directly on the disk, no partition table
	}
	for _, c := range dev.Children {
		if c.Type == "part" {
			add(c)
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func isVirtualName(name string) bool {
	for _, p := range []string{"loop", "zram", "ram", "sr", "fd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// holdsSystem reports whether the device or any partition on it is the
// OpenRAID boot disk (by label) or is mounted at a system path.
func holdsSystem(dev lsblkDevice) bool {
	if dev.Label != nil && IsBootLabel(*dev.Label) {
		return true
	}
	for _, m := range dev.Mountpoints {
		if m != nil && slices.Contains(systemMounts, *m) {
			return true
		}
	}
	for _, c := range dev.Children {
		if holdsSystem(c) {
			return true
		}
	}
	return false
}

// byIDNames maps /dev/sdX to its most descriptive /dev/disk/by-id name
// (ata-/nvme-/usb- before scsi- before wwn-), which stays stable when
// kernel names change between boots.
func (d *Discoverer) byIDNames() map[string]string {
	entries, err := os.ReadDir(d.byIDDir)
	if err != nil {
		return map[string]string{}
	}
	rank := func(name string) int {
		switch {
		case strings.HasPrefix(name, "ata-"), strings.HasPrefix(name, "nvme-"), strings.HasPrefix(name, "usb-"):
			return 0
		case strings.HasPrefix(name, "scsi-"):
			return 1
		case strings.HasPrefix(name, "wwn-"):
			return 2
		default:
			return 3
		}
	}
	best := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if strings.Contains(name, "-part") {
			continue
		}
		target, err := filepath.EvalSymlinks(filepath.Join(d.byIDDir, name))
		if err != nil {
			continue
		}
		if cur, ok := best[target]; !ok || rank(name) < rank(cur) || (rank(name) == rank(cur) && name < cur) {
			best[target] = name
		}
	}
	return best
}

// smartctl --json output (only the fields we use).
type smartOutput struct {
	Smartctl struct {
		ExitStatus int `json:"exit_status"`
	} `json:"smartctl"`
	PowerMode   string `json:"power_mode"`
	SmartStatus *struct {
		Passed bool `json:"passed"`
	} `json:"smart_status"`
	Temperature *struct {
		Current int `json:"current"`
	} `json:"temperature"`
	ATAAttributes *struct {
		Table []struct {
			ID    int    `json:"id"`
			Name  string `json:"name"`
			Value int    `json:"value"` // normalized
			Raw   struct {
				Value int64 `json:"value"`
			} `json:"raw"`
		} `json:"table"`
	} `json:"ata_smart_attributes"`
	NVMeHealth *struct {
		CriticalWarning  int    `json:"critical_warning"`
		MediaErrors      int64  `json:"media_errors"`
		PercentageUsed   int    `json:"percentage_used"`
		DataUnitsWritten uint64 `json:"data_units_written"`
	} `json:"nvme_smart_health_information_log"`
	PowerOnTime *struct {
		Hours int `json:"hours"`
	} `json:"power_on_time"`
}

// ATA attributes whose normalized value is the life LEFT in percent
// (vendors differ; the first one present wins).
var lifeLeftAttrs = []int{
	231, // SSD_Life_Left
	233, // Media_Wearout_Indicator (Intel)
	202, // Percent_Lifetime_Remain (Crucial/Micron)
	169, // Remaining_Lifetime_Perc
	177, // Wear_Leveling_Count (Samsung: normalized 100 -> 0)
}

// ataWear reads SSD wear from ATA attributes.
func ataWear(s smartOutput) *storage.SSDWear {
	if s.ATAAttributes == nil {
		return nil
	}
	w := &storage.SSDWear{UsedPercent: -1}
	byID := map[int]int{}
	for _, a := range s.ATAAttributes.Table {
		byID[a.ID] = a.Value
		if a.ID == 241 && a.Raw.Value > 0 { // Total_LBAs_Written, 512-byte units on most drives
			w.WrittenBytes = uint64(a.Raw.Value) * 512
		}
	}
	for _, id := range lifeLeftAttrs {
		if v, ok := byID[id]; ok && v > 0 && v <= 100 {
			w.UsedPercent = 100 - v
			break
		}
	}
	if w.UsedPercent < 0 && w.WrittenBytes == 0 {
		return nil
	}
	return w
}

// smartctl exit status bits (man smartctl, "RETURN VALUES").
const (
	exitCmdLine    = 1 << 0
	exitOpenFailed = 1 << 1 // also used when the disk is in standby with -n standby
)

// ATA attributes whose raw value must stay at zero on a healthy disk.
var badIfNonZero = map[int]bool{
	5:   true, // Reallocated_Sector_Ct
	187: true, // Reported_Uncorrect
	197: true, // Current_Pending_Sector
	198: true, // Offline_Uncorrectable
}

// readSMART fills health fields. Any failure leaves SMARTKnown false.
func (d *Discoverer) readSMART(ctx context.Context, disk *storage.Disk) {
	// smartctl uses non-zero exit codes for health findings too, so the
	// output is parsed even when the command "fails".
	out, err := d.run(ctx, "smartctl", "--json", "-n", "standby", "-H", "-A", disk.Device)
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && len(out) == 0 {
		return
	}
	var s smartOutput
	if json.Unmarshal(out, &s) != nil {
		return
	}
	if strings.EqualFold(s.PowerMode, "standby") || strings.EqualFold(s.PowerMode, "sleep") {
		disk.State = storage.DiskStandby
		return
	}
	if s.Smartctl.ExitStatus&(exitCmdLine|exitOpenFailed) != 0 || s.SmartStatus == nil {
		return // could not talk to the device (permissions, unsupported bridge, ...)
	}

	disk.SMARTKnown = true
	disk.SMARTOK = s.SmartStatus.Passed
	if !s.SmartStatus.Passed {
		disk.Warnings = append(disk.Warnings, "SMART overall-health self-assessment: FAILED")
	}
	if s.Temperature != nil && s.Temperature.Current > 0 {
		t := s.Temperature.Current
		disk.TempC = &t
	}
	if s.ATAAttributes != nil {
		for _, a := range s.ATAAttributes.Table {
			if badIfNonZero[a.ID] && a.Raw.Value > 0 {
				disk.SMARTOK = false
				disk.Warnings = append(disk.Warnings, fmt.Sprintf("%s: %d", a.Name, a.Raw.Value))
			}
		}
	}
	if !disk.Rotational {
		switch {
		case s.NVMeHealth != nil:
			disk.Wear = &storage.SSDWear{UsedPercent: s.NVMeHealth.PercentageUsed,
				WrittenBytes: s.NVMeHealth.DataUnitsWritten * 512000} // NVMe data units are 1000 x 512 bytes
		default:
			disk.Wear = ataWear(s)
		}
		if disk.Wear != nil && s.PowerOnTime != nil {
			disk.Wear.PowerOnHours = s.PowerOnTime.Hours
		}
	}
	if n := s.NVMeHealth; n != nil {
		if n.CriticalWarning != 0 {
			disk.SMARTOK = false
			disk.Warnings = append(disk.Warnings, fmt.Sprintf("NVMe critical warning: 0x%02x", n.CriticalWarning))
		}
		if n.MediaErrors > 0 {
			disk.SMARTOK = false
			disk.Warnings = append(disk.Warnings, fmt.Sprintf("NVMe media errors: %d", n.MediaErrors))
		}
	}
}
