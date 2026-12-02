package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/freeraid/freeraid/internal/storage"
)

// fakeDevs creates stand-in device files and a by-id directory linking to them,
// returning the by-id dir and a function that maps a short name to its path.
func fakeDevs(t *testing.T, links map[string]string) (string, func(string) string) {
	t.Helper()
	root := t.TempDir()
	dev := filepath.Join(root, "dev")
	byID := filepath.Join(root, "by-id")
	for _, d := range []string{dev, byID} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := func(name string) string { return filepath.Join(dev, name) }
	for _, n := range []string{"sda", "sdb", "nvme0n1", "sdc"} {
		if err := os.WriteFile(path(n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range links {
		if err := os.Symlink(path(target), filepath.Join(byID, link)); err != nil {
			t.Fatal(err)
		}
	}
	return byID, path
}

const lsblkTemplate = `{"blockdevices": [
  {"name":"loop0","path":"/dev/loop0","type":"loop","size":1000,"model":null,"serial":null,"rota":false,"tran":null,"mountpoints":["/snap/x"]},
  {"name":"sda","path":"%[1]s","type":"disk","size":8001563222016,"model":"WDC WD80EFZZ-68BTXN0 ","serial":"VK1000AA","rota":true,"tran":"sata","mountpoints":[null],
   "children":[{"name":"sda1","path":"%[1]s1","type":"part","size":8001562173440,"model":null,"serial":null,"rota":true,"tran":null,"fstype":"xfs","label":"FR-DISK1","mountpoints":["/mnt/disk1"]}]},
  {"name":"sdb","path":"%[2]s","type":"disk","size":4000787030016,"model":"ST4000VN008","serial":"ZDH3000C","rota":true,"tran":"sata","mountpoints":[null]},
  {"name":"nvme0n1","path":"%[3]s","type":"disk","size":1000204886016,"model":"Samsung SSD 980 1TB","serial":"S6000F","rota":false,"tran":"nvme","mountpoints":[null],
   "children":[
     {"name":"nvme0n1p1","path":"%[3]sp1","type":"part","size":536870912,"model":null,"serial":null,"rota":false,"tran":null,"mountpoints":["/boot/efi"]},
     {"name":"nvme0n1p2","path":"%[3]sp2","type":"part","size":999667015680,"model":null,"serial":null,"rota":false,"tran":null,"mountpoints":["/"]}]},
  {"name":"sdc","path":"%[4]s","type":"disk","size":0,"model":"Card Reader","serial":null,"rota":true,"tran":"usb","mountpoints":[null]},
  {"name":"sr0","path":"/dev/sr0","type":"rom","size":1073741312,"model":"DVD","serial":null,"rota":true,"tran":"sata","mountpoints":[null]}
]}`

// After a RAM boot the boot disk is no longer mounted anywhere; only its
// FAT32 label identifies it.
func TestBootDiskByLabel(t *testing.T) {
	byID, path := fakeDevs(t, nil)
	lsblk := fmt.Sprintf(`{"blockdevices":[
	  {"name":"sda","path":"%[1]s","type":"disk","size":1073741824,"model":"USB","serial":"U1","rota":false,"tran":"usb","label":null,"mountpoints":[null],
	   "children":[{"name":"sda1","path":"%[1]s1","type":"part","size":1072693248,"label":"FREERAID","mountpoints":[null]}]},
	  {"name":"sdb","path":"%[2]s","type":"disk","size":8000000000,"model":"HDD","serial":"H1","rota":true,"tran":"sata","label":"data1","mountpoints":[null]}
	]}`, path("sda"), path("sdb"))
	run := func(_ context.Context, name string, _ ...string) ([]byte, error) { return []byte(lsblk), nil }
	disks, err := (&Discoverer{run: run, byIDDir: byID}).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !disks[0].System {
		t.Error("disk with a FREERAID partition must be System")
	}
	if disks[1].System {
		t.Error("ordinary data disk must not be System")
	}
}

const smartATAWarn = `{"smartctl":{"exit_status":0},"power_mode":"ACTIVE or IDLE",
 "smart_status":{"passed":true},"temperature":{"current":41},
 "ata_smart_attributes":{"table":[
   {"id":5,"name":"Reallocated_Sector_Ct","raw":{"value":8}},
   {"id":9,"name":"Power_On_Hours","raw":{"value":12000}},
   {"id":197,"name":"Current_Pending_Sector","raw":{"value":0}}]}}`

const smartStandby = `{"smartctl":{"exit_status":2},"power_mode":"STANDBY"}`

const smartNVMe = `{"smartctl":{"exit_status":0},"smart_status":{"passed":true},"temperature":{"current":44},
 "nvme_smart_health_information_log":{"critical_warning":0,"media_errors":0}}`

const smartNoPermission = `{"smartctl":{"exit_status":2,"messages":[{"string":"Permission denied","severity":"error"}]}}`

func TestList(t *testing.T) {
	byID, path := fakeDevs(t, map[string]string{
		"ata-WDC_WD80EFZZ_VK1000AA":       "sda",
		"wwn-0x5000c500a1b2c3d4":          "sda", // less descriptive, must lose
		"ata-WDC_WD80EFZZ_VK1000AA-part1": "sda", // partitions are ignored
		"nvme-Samsung_SSD_980_1TB_S6000F": "nvme0n1",
		// sdb has no by-id link: ID falls back to the device path
	})
	lsblk := fmt.Sprintf(lsblkTemplate, path("sda"), path("sdb"), path("nvme0n1"), path("sdc"))

	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch {
		case name == "lsblk":
			return []byte(lsblk), nil
		case name == "smartctl" && strings.HasSuffix(args[len(args)-1], "/sda"):
			return []byte(smartATAWarn), &exec.ExitError{} // smartctl flags findings via exit code
		case name == "smartctl" && strings.HasSuffix(args[len(args)-1], "/sdb"):
			return []byte(smartStandby), &exec.ExitError{}
		case name == "smartctl" && strings.HasSuffix(args[len(args)-1], "/nvme0n1"):
			return []byte(smartNVMe), nil
		}
		return nil, fmt.Errorf("unexpected command %s %v", name, args)
	}

	d := &Discoverer{run: run, byIDDir: byID, hasSmart: true}
	disks, err := d.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 3 {
		t.Fatalf("got %d disks, want 3 (loop, zero-size and rom skipped): %+v", len(disks), disks)
	}
	sda, sdb, nvme := disks[0], disks[1], disks[2]

	if sda.ID != "ata-WDC_WD80EFZZ_VK1000AA" || sda.Model != "WDC WD80EFZZ-68BTXN0" || sda.Transport != "sata" || !sda.Rotational {
		t.Errorf("sda identity: %+v", sda)
	}
	if sda.Role != storage.RoleUnassigned || sda.System {
		t.Errorf("sda role/system: %+v", sda)
	}
	if len(sda.Partitions) != 1 || sda.Partitions[0].FSType != "xfs" || sda.Partitions[0].Label != "FR-DISK1" ||
		len(sda.Partitions[0].Mountpoints) != 1 {
		t.Errorf("sda partitions: %+v", sda.Partitions)
	}
	if !sda.SMARTKnown || sda.SMARTOK || sda.TempC == nil || *sda.TempC != 41 {
		t.Errorf("sda SMART: known=%v ok=%v temp=%v", sda.SMARTKnown, sda.SMARTOK, sda.TempC)
	}
	if len(sda.Warnings) != 1 || sda.Warnings[0] != "Reallocated_Sector_Ct: 8" {
		t.Errorf("sda warnings: %v", sda.Warnings)
	}

	if sdb.ID != path("sdb") {
		t.Errorf("sdb ID fallback = %q", sdb.ID)
	}
	if sdb.State != storage.DiskStandby || sdb.SMARTKnown || sdb.TempC != nil {
		t.Errorf("sdb standby: %+v", sdb)
	}

	if !nvme.System {
		t.Error("nvme holds / and /boot/efi, must be System")
	}
	if nvme.Rotational || !nvme.SMARTKnown || !nvme.SMARTOK || *nvme.TempC != 44 {
		t.Errorf("nvme: %+v", nvme)
	}
}

func TestSMARTUnavailableLeavesUnknown(t *testing.T) {
	byID, path := fakeDevs(t, nil)
	lsblk := fmt.Sprintf(`{"blockdevices":[{"name":"sda","path":"%s","type":"disk","size":100,"model":"X","serial":"Y","rota":true,"tran":"sata","mountpoints":[null]}]}`, path("sda"))
	cases := map[string]Runner{
		"permission denied": func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "lsblk" {
				return []byte(lsblk), nil
			}
			return []byte(smartNoPermission), &exec.ExitError{}
		},
		"command failed": func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "lsblk" {
				return []byte(lsblk), nil
			}
			return nil, errors.New("exec: not found")
		},
		"garbage output": func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "lsblk" {
				return []byte(lsblk), nil
			}
			return []byte("not json"), nil
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			d := &Discoverer{run: run, byIDDir: byID, hasSmart: true}
			disks, err := d.List(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if disks[0].SMARTKnown || disks[0].State != storage.DiskActive {
				t.Errorf("want unknown SMART, active: %+v", disks[0])
			}
		})
	}
}

func TestNoSmartctlSkipsSMART(t *testing.T) {
	byID, path := fakeDevs(t, nil)
	lsblk := fmt.Sprintf(`{"blockdevices":[{"name":"sda","path":"%s","type":"disk","size":100,"model":null,"serial":null,"rota":false,"tran":null,"mountpoints":[]}]}`, path("sda"))
	run := func(_ context.Context, name string, _ ...string) ([]byte, error) {
		if name != "lsblk" {
			t.Fatalf("smartctl must not run when unavailable, got %s", name)
		}
		return []byte(lsblk), nil
	}
	d := &Discoverer{run: run, byIDDir: byID, hasSmart: false}
	disks, err := d.List(context.Background())
	if err != nil || len(disks) != 1 || disks[0].SMARTKnown {
		t.Fatalf("disks=%+v err=%v", disks, err)
	}
}

func TestLsblkErrors(t *testing.T) {
	for name, run := range map[string]Runner{
		"fails": func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("boom") },
		"bad":   func(context.Context, string, ...string) ([]byte, error) { return []byte("{"), nil },
	} {
		d := &Discoverer{run: run, byIDDir: t.TempDir()}
		if _, err := d.List(context.Background()); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestSSDWear(t *testing.T) {
	cases := map[string]struct {
		json         string
		used         int
		written      uint64
		hours        int
		perDay, left bool
	}{
		"nvme": {`{"smartctl":{"exit_status":0},"smart_status":{"passed":true},"power_on_time":{"hours":8760},
			"nvme_smart_health_information_log":{"critical_warning":0,"percentage_used":12,"data_units_written":20000000}}`,
			12, 20000000 * 512000, 8760, true, true},
		"samsung sata": {`{"smartctl":{"exit_status":0},"smart_status":{"passed":true},"power_on_time":{"hours":4380},
			"ata_smart_attributes":{"table":[{"id":177,"name":"Wear_Leveling_Count","value":97,"raw":{"value":30}},
			{"id":241,"name":"Total_LBAs_Written","value":99,"raw":{"value":100000000000}}]}}`,
			3, 100000000000 * 512, 4380, true, true},
		"intel sata": {`{"smartctl":{"exit_status":0},"smart_status":{"passed":true},
			"ata_smart_attributes":{"table":[{"id":233,"name":"Media_Wearout_Indicator","value":88,"raw":{"value":0}}]}}`,
			12, 0, 0, false, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := &Discoverer{run: func(context.Context, string, ...string) ([]byte, error) { return []byte(c.json), nil }}
			disk := storage.Disk{Device: "/dev/x", Rotational: false}
			d.readSMART(context.Background(), &disk)
			w := disk.Wear
			if w == nil || w.UsedPercent != c.used || w.WrittenBytes != c.written || w.PowerOnHours != c.hours {
				t.Fatalf("wear = %+v", w)
			}
			if (w.PerDay() > 0) != c.perDay || (w.YearsLeft() > 0) != c.left {
				t.Errorf("perDay=%d yearsLeft=%.1f", w.PerDay(), w.YearsLeft())
			}
		})
	}
	// HDDs get no wear.
	d := &Discoverer{run: func(context.Context, string, ...string) ([]byte, error) {
		return []byte(cases["samsung sata"].json), nil
	}}
	hdd := storage.Disk{Device: "/dev/y", Rotational: true}
	d.readSMART(context.Background(), &hdd)
	if hdd.Wear != nil {
		t.Error("an HDD must not report SSD wear")
	}
}
