#!/usr/bin/env bash
# Build a bootable OpenRAID disk image from the mkosi root filesystem tarball.
# docs/ko/design-os-image.md §2 (layout) and §3 (boot).
#
#   scripts/make-usb-image.sh <rootfs.tar> <out.img>
#
# Runs without root: sqfstar reads ownership straight from the tarball, sfdisk
# partitions a plain file, mkfs.vfat/mtools write the FAT32 partition in place.
#
# Result: GPT disk, one EFI system partition formatted FAT32 with label
# OPENRAID, holding systemd-boot, slot A (kernel, initrd, rootfs.squashfs)
# and an empty config/ directory. The same image can be written to a USB stick
# (dd) or converted to VHDX for Hyper-V.
set -euo pipefail

if [[ $# -ne 2 ]]; then
	echo "usage: $0 <rootfs.tar> <out.img>" >&2
	exit 2
fi
TAR=$1
OUT=$2
ROOT=$(cd "$(dirname "$0")/.." && pwd)
VERSION=${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}
LABEL=OPENRAID
ESP_TYPE=C12A7328-F81F-11D2-BA4B-00A0C93EC93B

for tool in tar sqfstar sfdisk mkfs.vfat mmd mcopy sha256sum; do
	command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 1; }
done

WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# --- 1. kernel, initrd and bootloader from the tarball -----------------------
# mkosi tarballs may or may not prefix entries with "./". Probe for a known
# member instead of piping `tar -t` into head/grep, which under pipefail
# turns tar's SIGPIPE into a false "no prefix".
EFI_MEMBER=usr/lib/systemd/boot/efi/systemd-bootx64.efi
if tar -tf "$TAR" "./$EFI_MEMBER" >/dev/null 2>&1; then
	prefix=./
elif tar -tf "$TAR" "$EFI_MEMBER" >/dev/null 2>&1; then
	prefix=
else
	echo "systemd-boot not found in $TAR (is systemd-boot-efi installed?)" >&2
	exit 1
fi
mkdir -p "$WORK/x"
tar -xf "$TAR" -C "$WORK/x" --wildcards \
	"${prefix}boot/vmlinuz-*" "${prefix}boot/initrd.img-*" \
	"${prefix}usr/lib/systemd/boot/efi/systemd-bootx64.efi" \
	"${prefix}usr/lib/openraid/release.json"

pick_one() { # newest match of a glob, error if none
	local f
	f=$(ls -1 $1 2>/dev/null | sort -V | tail -n1)
	[[ -n $f ]] || { echo "not found in image: $1" >&2; exit 1; }
	echo "$f"
}
KERNEL=$(pick_one "$WORK/x/boot/vmlinuz-*")
INITRD=$(pick_one "$WORK/x/boot/initrd.img-*")
BOOTEFI=$WORK/x/usr/lib/systemd/boot/efi/systemd-bootx64.efi

# --- 2. root filesystem as squashfs (live-boot mounts every *.squashfs) -------
echo ">> building rootfs.squashfs"
# With SOURCE_DATE_EPOCH set (make does), sqfstar uses it for the filesystem
# and file times: the same tar gives the same squashfs.
# Without the kernel and initrd: they are on the USB next to it, and this file
# is copied to RAM.
KVER=${KERNEL##*/vmlinuz-}
sqfstar -comp zstd -Xcompression-level 15 -no-progress "$WORK/rootfs.squashfs" \
	"boot/${KERNEL##*/}" "boot/${INITRD##*/}" "usr/lib/modules/$KVER/vmlinuz" < "$TAR" >/dev/null

mkdir -p "$WORK/slot"
cp "$KERNEL" "$WORK/slot/vmlinuz"
cp "$INITRD" "$WORK/slot/initrd.img"
mv "$WORK/rootfs.squashfs" "$WORK/slot/rootfs.squashfs"
echo "$VERSION" > "$WORK/slot/VERSION"
# The serial (build time) orders A/B slots: systemd-boot boots the highest
# "version" first and skips entries whose boot tries ran out.
SERIAL=$(sed -n 's/.*"serial":\([0-9]*\).*/\1/p' "$WORK/x/usr/lib/openraid/release.json")
[[ -n $SERIAL ]] || { echo "no serial in release.json" >&2; exit 1; }
echo "$SERIAL" > "$WORK/slot/SERIAL"
(cd "$WORK/slot" && sha256sum vmlinuz initrd.img rootfs.squashfs > SHA256SUMS)

cat > "$WORK/openraid-a.conf" <<EOF
title   OpenRAID $VERSION (A)
sort-key openraid
version $SERIAL
linux   /images/a/vmlinuz
initrd  /images/a/initrd.img
options boot=live toram=rootfs.squashfs live-media=/dev/disk/by-label/$LABEL live-media-path=/images/a console=tty0 console=ttyS0,115200 panic=30 quiet
EOF

cat > "$WORK/config-README.txt" <<'EOF'
OpenRAID settings live in this folder (openraid.yaml, network, users, keys).
Back it up to restore the server on a new USB stick.
EOF

# --- 3. disk image: room for slot A + a future slot B + headroom -------------
# At least 2 GiB: images grow with features (265 MB → 430 MB in the first
# year) and the FAT32 partition cannot grow on the USB later. Every USB
# stick sold today has that.
slot_mib=$(( ($(du -sb "$WORK/slot" | cut -f1) + 1048575) / 1048576 ))
size_mib=$(( slot_mib * 2 + 256 ))
(( size_mib < 2048 )) && size_mib=2048
echo ">> creating ${size_mib} MiB disk image (slot A: ${slot_mib} MiB)"

rm -f "$OUT"
truncate -s "${size_mib}M" "$OUT"
start=2048                                   # 1 MiB alignment
sectors=$(( size_mib * 2048 - start - 2048 )) # leave 1 MiB for the backup GPT
sfdisk --quiet "$OUT" <<EOF
label: gpt
start=$start, size=$sectors, type=$ESP_TYPE, name="$LABEL"
EOF
mkfs.vfat -F 32 -n "$LABEL" --offset "$start" "$OUT" $(( sectors / 2 )) >/dev/null

# --- 4. populate the FAT32 partition ------------------------------------------
export MTOOLS_SKIP_CHECK=1
IMG="$OUT@@$(( start * 512 ))"
mmd -i "$IMG" ::/EFI ::/EFI/BOOT ::/EFI/systemd ::/loader ::/loader/entries ::/images ::/images/a ::/config
mcopy -i "$IMG" "$BOOTEFI" ::/EFI/BOOT/BOOTX64.EFI
mcopy -i "$IMG" "$BOOTEFI" ::/EFI/systemd/systemd-bootx64.efi
mcopy -i "$IMG" "$ROOT/image/usb/loader/loader.conf" ::/loader/loader.conf
mcopy -i "$IMG" "$WORK/openraid-a.conf" ::/loader/entries/openraid-a.conf
mcopy -i "$IMG" "$WORK/slot/"* ::/images/a/
mcopy -i "$IMG" "$WORK/config-README.txt" ::/config/README.txt

# Keep the slot files next to the image: make-release.sh signs them as an update.
mkdir -p "$(dirname "$OUT")/slot"
cp "$WORK/slot/"* "$(dirname "$OUT")/slot/"

echo ">> done: $OUT ($VERSION)"
du -h --apparent-size "$OUT"
