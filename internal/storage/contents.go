package storage

import (
	"slices"
	"strings"
)

// dsmSwapBytes is the size of partition 2 on every DSM disk (Synology's
// swap); partition 1 (the DSM system) is 2.4 or 8 GB depending on the version.
const dsmSwapBytes = 2 << 30

// Contents says in plain words what a disk holds now, so nobody formats a
// Synology or Windows disk by mistake. "" means nothing was found on it.
func Contents(d Disk) string {
	var raid, ntfs, efi, dsmSwap bool
	var other []string
	for _, p := range d.Partitions {
		// On an SSD, DSM leaves partitions 1 and 2 empty.
		dsmSwap = dsmSwap || strings.HasSuffix(p.Name, "2") && p.SizeBytes == dsmSwapBytes
		switch fs := p.FSType; fs {
		case "linux_raid_member":
			raid = true
		case "ntfs", "BitLocker":
			ntfs = true
		case "vfat":
			efi = true
		case "", "swap":
		default:
			if !slices.Contains(other, fs) {
				other = append(other, fs)
			}
		}
	}
	var out []string
	if raid && dsmSwap {
		out = append(out, "시놀로지 데이터")
	} else if raid {
		out = append(out, "RAID 디스크 데이터")
	}
	switch {
	case ntfs && efi:
		out = append(out, "Windows")
	case ntfs:
		out = append(out, "Windows 파일(NTFS)")
	case efi:
		out = append(out, "파일(FAT)")
	}
	if len(other) > 0 {
		out = append(out, "파일("+strings.Join(other, ", ")+")")
	}
	if len(out) == 0 && len(d.Partitions) > 0 {
		return "알 수 없는 파티션"
	}
	return strings.Join(out, ", ")
}
