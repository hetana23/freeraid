package storage

import "testing"

func TestContents(t *testing.T) {
	// The first two are the layouts of a real DSM disk and a real Windows SSD.
	for _, tc := range []struct {
		want  string
		parts []Partition
	}{
		{"시놀로지 데이터", []Partition{{Name: "sda1", SizeBytes: 8589934592, FSType: "linux_raid_member"},
			{Name: "sda2", SizeBytes: 2147483648, FSType: "linux_raid_member"}, {Name: "sda5", SizeBytes: 7990579855360, FSType: "linux_raid_member"}}},
		{"시놀로지 데이터", []Partition{{Name: "nvme0n1p1", SizeBytes: 8589934592}, {Name: "nvme0n1p2", SizeBytes: 2147483648},
			{Name: "nvme0n1p3", SizeBytes: 501129494528, FSType: "linux_raid_member"}}},
		{"Windows", []Partition{{Name: "nvme0n1p1", FSType: "vfat"}, {Name: "nvme0n1p2"},
			{Name: "nvme0n1p3", FSType: "ntfs"}, {Name: "nvme0n1p4", FSType: "ntfs"}}},
		{"RAID 디스크 데이터", []Partition{{Name: "sdb1", SizeBytes: 4e12, FSType: "linux_raid_member"}}},
		{"Windows 파일(NTFS)", []Partition{{Name: "sdb1", FSType: "ntfs"}}},
		{"파일(xfs)", []Partition{{Name: "sdb1", FSType: "xfs"}, {Name: "sdb2", FSType: "xfs"}}},
		{"알 수 없는 파티션", []Partition{{Name: "sdb1"}}},
		{"", nil},
	} {
		if got := Contents(Disk{Partitions: tc.parts}); got != tc.want {
			t.Errorf("Contents(%+v) = %q, want %q", tc.parts, got, tc.want)
		}
	}
}
