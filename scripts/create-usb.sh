#!/usr/bin/env bash
# Write the OpenRAID image to a USB stick (Linux). Windows/macOS users can
# write dist/openraid-usb.img with balenaEtcher or Rufus ("DD image" mode).
#
#   sudo scripts/create-usb.sh                 # pick from the USB disks found
#   sudo scripts/create-usb.sh /dev/sdX        # a specific disk
#   options: --image FILE (default dist/openraid-usb.img), --force (allow a
#            non-USB or unusually large disk), --yes (no question; scripts)
#
# Safety: only whole disks, USB/removable by default, nothing mounted, never
# the disk the running system lives on, and an existing OpenRAID config on
# the stick is backed up before it is overwritten.
set -euo pipefail

IMAGE=dist/openraid-usb.img
FORCE=0
YES=0
DEV=""
while [ $# -gt 0 ]; do
	case $1 in
	--image) IMAGE=$2; shift 2 ;;
	--force) FORCE=1; shift ;;
	--yes) YES=1; shift ;;
	-h | --help) sed -n '2,13p' "$0"; exit 0 ;;
	/dev/*) DEV=$1; shift ;;
	*) echo "unknown argument: $1" >&2; exit 2 ;;
	esac
done

die() { echo "error: $*" >&2; exit 1; }
[ "$(id -u)" -eq 0 ] || die "run as root (sudo)"
[ -f "$IMAGE" ] || die "$IMAGE not found — build it with 'make image usb-img'"
IMG_BYTES=$(stat -c %s "$IMAGE")

# Disks that hold the running system (/, /boot, swap) are never candidates.
system_disks() {
	for src in $(findmnt -rno SOURCE / /boot /boot/efi 2>/dev/null) $(swapon --noheadings --raw --show=NAME 2>/dev/null); do
		lsblk -nso NAME,TYPE "$src" 2>/dev/null | awk '$2=="disk"{print "/dev/"$1}'
	done | sort -u
}
SYSTEM=$(system_disks)

candidates() {
	lsblk -dnpo NAME,TRAN,RM,TYPE | while read -r name tran rm type; do
		[ "$type" = disk ] || continue
		echo "$SYSTEM" | grep -qx "$name" && continue
		if [ "$tran" = usb ] || [ "$rm" = 1 ]; then echo "$name"; fi
	done
}

if [ -z "$DEV" ]; then
	mapfile -t list < <(candidates)
	[ ${#list[@]} -gt 0 ] || die "no USB disk found — plug one in (or name the disk and use --force)"
	echo "USB disks:"
	i=1
	for d in "${list[@]}"; do
		printf '  %d) %s  %s  %s\n' $i "$d" "$(lsblk -dno SIZE "$d" | xargs)" "$(lsblk -dno VENDOR,MODEL "$d" | xargs)"
		i=$((i + 1))
	done
	read -rp "Which one? [1-${#list[@]}] " n
	[[ $n =~ ^[0-9]+$ ]] && [ "$n" -ge 1 ] && [ "$n" -le ${#list[@]} ] || die "no disk chosen"
	DEV=${list[$((n - 1))]}
fi

[ -b "$DEV" ] || die "$DEV is not a block device"
[ "$(lsblk -dno TYPE "$DEV")" = disk ] || die "$DEV is not a whole disk (give /dev/sdX, not a partition)"
echo "$SYSTEM" | grep -qx "$DEV" && die "$DEV holds the running system"
TRAN=$(lsblk -dno TRAN "$DEV" | xargs)
RM=$(lsblk -dno RM "$DEV" | xargs)
BYTES=$(lsblk -bdno SIZE "$DEV")
if [ "$TRAN" != usb ] && [ "$RM" != 1 ] && [ $FORCE -eq 0 ]; then
	die "$DEV is not a USB/removable disk (transport: ${TRAN:-unknown}) — use --force if you are sure"
fi
if [ "$BYTES" -gt $((512 * 1000 ** 3)) ] && [ $FORCE -eq 0 ]; then
	die "$DEV is larger than 512 GB — unusual for a boot stick; use --force if you are sure"
fi
[ "$BYTES" -ge "$IMG_BYTES" ] || die "$DEV is smaller than the image ($IMG_BYTES bytes)"
if lsblk -nro MOUNTPOINTS "$DEV" | grep -q .; then
	die "partitions of $DEV are mounted: $(lsblk -nro MOUNTPOINTS "$DEV" | xargs) — unmount them first"
fi

# An existing OpenRAID stick holds the array layout and passwords: back them up.
BACKUP=""
FR_PART=$(lsblk -nrpo NAME,LABEL "$DEV" | awk '$2=="OPENRAID"||$2=="FREERAID"{print $1; exit}') # FREERAID: made before the rename
if [ -n "$FR_PART" ]; then
	tmp=$(mktemp -d)
	if mount -o ro "$FR_PART" "$tmp" 2>/dev/null; then
		if [ -d "$tmp/config" ]; then
			BACKUP="openraid-config-backup-$(date +%Y%m%d-%H%M%S).tar"
			tar -C "$tmp" -cf "$BACKUP" config
			chmod 600 "$BACKUP"
		fi
		umount "$tmp"
	fi
	rmdir "$tmp"
fi

echo
echo "  Write: $IMAGE ($(numfmt --to=iec "$IMG_BYTES"))"
echo "  To:    $DEV  $(lsblk -dno SIZE "$DEV" | xargs)  $(lsblk -dno VENDOR,MODEL,SERIAL "$DEV" | xargs)  [${TRAN:-?}]"
echo "  Partitions now on it:"
lsblk -no NAME,SIZE,FSTYPE,LABEL "$DEV" | sed 1d | sed 's/^/    /'
[ -n "$FR_PART" ] && echo "  !! This is already a OpenRAID boot stick. Its settings were saved to ./$BACKUP" \
	&& echo "     (to update OpenRAID, use the web UI instead of re-writing the stick)"
echo "  EVERYTHING on $DEV will be erased."
if [ $YES -eq 0 ]; then
	read -rp "  Erase $DEV and write OpenRAID? [y/N] " a
	[ "$a" = y ] || [ "$a" = Y ] || die "cancelled, nothing written"
fi

dd if="$IMAGE" of="$DEV" bs=4M conv=fsync oflag=direct status=progress
sync
echo "verifying..."
cmp -n "$IMG_BYTES" "$IMAGE" "$DEV" || die "verification failed: the stick may be faulty"
blockdev --rereadpt "$DEV" 2>/dev/null || true
echo
echo "done. Boot the NAS from this stick (UEFI), then open http://<NAS address>/ from a PC on the same network."
[ -n "$BACKUP" ] && echo "Old settings: ./$BACKUP — copy its config/ folder onto the stick's OPENRAID partition to restore them."
exit 0
