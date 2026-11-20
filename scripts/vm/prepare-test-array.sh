#!/bin/sh
# DEV/VM ONLY — builds a SnapRAID + mergerfs array by hand on the empty test
# disks of the Hyper-V VM, so the snapraid backend has a real array to read
# (docs/ko/design-snapraid-backend.md §11 step 1).
#
# DESTROYS ALL DATA on every disk except the FREERAID boot disk. Refuses to
# run unless the machine looks like the test VM (all disks are "Virtual Disk").
#
# Largest disk -> parity (ext4), the rest -> data disks (XFS), labelled
# FR-PARITY1 / FR-DISK1.. and listed in /root/array.txt as "slot by-id-name".
set -eu

boot=$(lsblk -no PKNAME /dev/disk/by-label/FREERAID)
[ -n "$boot" ] || { echo "boot disk not found" >&2; exit 1; }

disks=$(lsblk -dnbo NAME,SIZE,TYPE,MODEL | awk -v b="$boot" '$3=="disk" && $1!=b {print $1":"$2":"$4" "$5}')
echo "$disks" | grep -qv ':Virtual Disk$' && { echo "refusing: non-virtual disk present" >&2; exit 1; }

byid() { # stable name of a whole disk, preferring scsi-/ata-/nvme- over wwn-
	for l in $(udevadm info -q symlink -n "$1"); do
		case $l in disk/by-id/*-part*) ;; disk/by-id/scsi-*|disk/by-id/ata-*|disk/by-id/nvme-*) echo "${l#disk/by-id/}"; return;; esac
	done
}

: > /root/array.txt
i=0
for entry in $(echo "$disks" | cut -d: -f1,2 | sort -t: -k2 -nr); do
	dev=/dev/${entry%%:*}
	if [ $i -eq 0 ]; then slot=parity1; label=FR-PARITY1; else slot=disk$i; label=FR-DISK$i; fi
	sgdisk -Z "$dev" >/dev/null
	sgdisk -n1:0:0 -t1:8300 -c1:"$label" "$dev" >/dev/null
	udevadm settle
	if [ $i -eq 0 ]; then
		mkfs.ext4 -q -F -m 0 -T largefile4 -L "$label" "${dev}1"
	else
		mkfs.xfs -q -f -L "$label" "${dev}1"
	fi
	echo "$slot $(byid "$dev")" >> /root/array.txt
	i=$((i + 1))
done
udevadm settle
cat /root/array.txt
