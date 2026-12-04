package shr

import (
	"testing"

	"github.com/freeraid/freeraid/internal/storage"
)

func TestDataPartition(t *testing.T) {
	md := func(n string) storage.Partition { return storage.Partition{Name: n, FSType: "linux_raid_member"} }
	disk := storage.Disk{Name: "sda", Role: storage.RoleUnassigned, Partitions: []storage.Partition{md("sda1"), md("sda2"), md("sda5")}}
	if p, err := DataPartition(disk); err != nil || p.Name != "sda5" {
		t.Errorf("got %v %v", p, err)
	}
	for name, change := range map[string]func(*storage.Disk){
		"system disk": func(d *storage.Disk) { d.System = true },
		"array disk":  func(d *storage.Disk) { d.Role = storage.RoleData },
		"mounted": func(d *storage.Disk) {
			d.Partitions = []storage.Partition{{Name: "sda5", FSType: "linux_raid_member", Mountpoints: []string{"/x"}}}
		},
		"no data":        func(d *storage.Disk) { d.Partitions = d.Partitions[:2] },
		"several parts":  func(d *storage.Disk) { d.Partitions = append(d.Partitions[:3:3], md("sda6")) },
		"not a Synology": func(d *storage.Disk) { d.Partitions = []storage.Partition{{Name: "sda3", FSType: "ntfs"}} },
	} {
		d := disk
		change(&d)
		if _, err := DataPartition(d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
