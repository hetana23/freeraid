package vms

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDetailedVM(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	v := linux
	v.Name = "full"
	v.Machine, v.Firmware, v.USBController, v.Video, v.Sound = "i440fx", "bios", "ehci", "vga", "ac97"
	v.DiskBus, v.NetModel, v.BootFrom = "scsi", "e1000", "cd"
	v.Pin = []int{6, 7}
	v.Disks = []Disk{{SizeGB: 4, Bus: "sata"}, {SizeGB: 2, Format: "qcow2"}}
	v.NICs = []NIC{{Model: "rtl8139"}}
	if err := e.m.Create(v); err != nil {
		t.Fatal(err)
	}
	got, _ := e.m.Get("full")
	if got.CPUs != 2 || got.Disks[0].File != "disk2.raw" || got.Disks[1].File != "disk3.qcow2" || got.Disks[1].Bus != "scsi" {
		t.Fatalf("saved: %+v", got)
	}
	if fi, err := os.Stat(filepath.Join(e.p.Domains, "full/disk2.raw")); err != nil || fi.Size() != 4<<30 {
		t.Errorf("disk2: %v", err)
	}
	if !slices.ContainsFunc(e.calls, func(c string) bool {
		return strings.HasPrefix(c, "qemu-img create") && strings.Contains(c, "disk3.qcow2 2G")
	}) {
		t.Errorf("qcow2 not made: %v", e.calls)
	}
	if n := got.NICs[0]; !macRE.MatchString(n.MAC) || n.MAC == got.MAC || n.Model != "rtl8139" {
		t.Errorf("second card: %+v", n)
	}
	a := strings.Join(e.m.args(got, e.p), " ")
	for _, want := range []string{"-machine pc,", "ich9-usb-ehci1", "AC97", "-device VGA", "virtio-scsi-pci", "scsi-hd,bus=scsi0.0,drive=disk0,bootindex=1",
		"ide-hd,drive=disk1,bus=ide.0,unit=0", "disk3.qcow2", "driver=qcow2", "rtl8139,netdev=net1", "e1000,netdev=net0", "-overcommit mem-lock=on"} {
		if !strings.Contains(a, want) {
			t.Errorf("args lack %q:\n%s", want, a)
		}
	}
	if strings.Contains(a, "pflash") {
		t.Error("BIOS VM with UEFI firmware")
	}

	// Grow one, add one; a disk cannot shrink, its file and format stay.
	got.Disks[0].SizeGB = 8
	got.Disks[1].Format = "raw"
	got.Disks = append(got.Disks, Disk{SizeGB: 1, Bus: "virtio"})
	if err := e.m.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	got, _ = e.m.Get("full")
	if fi, _ := os.Stat(filepath.Join(e.p.Domains, "full/disk2.raw")); fi.Size() != 8<<30 || got.Disks[1].Format != "qcow2" || got.Disks[2].File != "disk4.raw" {
		t.Errorf("after update: %+v", got.Disks)
	}
	got.Disks[0].SizeGB = 1
	if err := e.m.Update(ctx, got); err == nil {
		t.Error("shrank a disk")
	}

	// A snapshot takes every disk; a restore brings their list back.
	os.WriteFile(filepath.Join(e.p.Domains, "full/disk3.qcow2"), nil, 0o644) // qemu-img did not run
	s, err := e.m.TakeSnapshot(ctx, "full", "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(e.calls, func(c string) bool { return strings.HasPrefix(c, "cp ") && strings.Contains(c, "disk3.qcow2") }) {
		t.Error("snapshot left a disk out")
	}
	got, _ = e.m.Get("full")
	got.Disks = got.Disks[:1]
	if err := e.m.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := e.m.RestoreSnapshot(ctx, "full", s.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ = e.m.Get("full"); len(got.Disks) != 3 {
		t.Errorf("restored disks: %+v", got.Disks)
	}

	// A copy gets new addresses for every card.
	if err := e.m.Clone(ctx, "full", "copy"); err != nil {
		t.Fatal(err)
	}
	c, _ := e.m.Get("copy")
	if c.MAC == got.MAC || c.NICs[0].MAC == got.NICs[0].MAC || c.Pin != nil {
		t.Errorf("copy: %+v", c)
	}
}

func TestDetailRefusals(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(e.p.ISOs, 0o755)
	os.WriteFile(filepath.Join(e.p.ISOs, "a.iso"), nil, 0o644)
	os.WriteFile(filepath.Join(e.p.ISOs, "b.iso"), nil, 0o644)
	yes := true
	for name, f := range map[string]func(*VM){
		"machine":        func(v *VM) { v.Machine = "isapc" },
		"video":          func(v *VM) { v.Video = "qxl" },
		"pin twice":      func(v *VM) { v.Pin = []int{1, 1} },
		"pin past end":   func(v *VM) { v.Pin = []int{8} },
		"secure on bios": func(v *VM) { v.Firmware, v.SecureBoot = "bios", &yes },
		"bad mac":        func(v *VM) { v.MAC = "01:00:5e:00:00:01" },
		"same mac":       func(v *VM) { v.MAC = "52:54:00:00:00:01"; v.NICs = []NIC{{MAC: "52:54:00:00:00:01"}} },
		"disk size":      func(v *VM) { v.Disks = []Disk{{}} },
		"partition":      func(v *VM) { v.Disks = []Disk{{Device: "ata-X-part1"}} },
		"too much sata": func(v *VM) {
			v.Machine, v.DiskBus, v.ISO, v.DriverISO = "i440fx", "sata", "a.iso", "b.iso"
			v.Disks = []Disk{{SizeGB: 1, Bus: "sata"}, {SizeGB: 1, Bus: "sata"}}
		},
		"driver iso":   func(v *VM) { v.DriverISO = "missing.iso" },
		"share":        func(v *VM) { v.Shares = []string{"media"} }, // no SharesRoot
		"description":  func(v *VM) { v.Description = "a\nb" },
		"five cards":   func(v *VM) { v.NICs = make([]NIC, 4) },
		"card network": func(v *VM) { v.NICs = []NIC{{Network: "eth0"}} },
	} {
		v := linux
		v.Name = "x"
		f(&v)
		if err := e.m.Create(v); err == nil {
			t.Errorf("%s: accepted", name)
			e.m.Delete(context.Background(), "x", true)
		}
	}
}

// A whole disk goes to a VM only when the NAS has no use for it, and to
// one VM at a time.
func TestWholeDisk(t *testing.T) {
	e := newEnv(t)
	e.m.Dev = t.TempDir()
	os.MkdirAll(filepath.Join(e.m.Dev, "disk/by-id"), 0o755)
	for id, dev := range map[string]string{"ata-FREE_1": "sdb", "ata-ARRAY_1": "sda", "wwn-0x1": "sdb", "dm-name-openraid-disk1": "dm-0"} {
		os.WriteFile(filepath.Join(e.m.Dev, dev), nil, 0o644)
		os.Symlink("../../"+dev, filepath.Join(e.m.Dev, "disk/by-id", id))
	}
	e.m.DiskInUse = func(n string) bool { return n != "sdb" }
	if l := e.m.HostDisks(); len(l) != 2 || l[0].Dev != "sda" || l[0].Blocked == "" || l[1].ID != "ata-FREE_1" || l[1].Blocked != "" {
		t.Fatalf("list: %+v", l)
	}
	v := linux
	v.Disks = []Disk{{Device: "ata-ARRAY_1"}}
	if err := e.m.Create(v); err == nil {
		t.Error("gave an array disk")
	}
	v.Disks = []Disk{{Device: "ata-FREE_1", SizeGB: 5}}
	if err := e.m.Create(v); err != nil {
		t.Fatal(err)
	}
	got, _ := e.m.Get("ubuntu")
	if got.Disks[0].SizeGB != 0 || got.Disks[0].File != "" || !strings.Contains(strings.Join(e.m.args(got, e.p), " "), "file.driver=host_device,file.aio=native,file.filename="+e.m.Dev+"/disk/by-id/ata-FREE_1") {
		t.Errorf("whole disk: %+v\n%s", got.Disks, strings.Join(e.m.args(got, e.p), " "))
	}
	w := linux
	w.Name, w.Disks = "other", []Disk{{Device: "ata-FREE_1"}}
	if err := e.m.Create(w); err == nil {
		t.Error("one disk in two VMs")
	}
	if l := e.m.HostDisks(); l[1].UsedBy != "ubuntu" {
		t.Errorf("used by: %+v", l[1])
	}
}

func TestShareNames(t *testing.T) {
	e := newEnv(t)
	e.m.SharesRoot = t.TempDir()
	for _, d := range []string{"data", "@appstore", "#recycle", ".hidden", "a,b"} {
		os.Mkdir(filepath.Join(e.m.SharesRoot, d), 0o755)
	}
	if got := e.m.ShareNames(); !slices.Equal(got, []string{"data"}) {
		t.Errorf("shares: %v", got)
	}
}
