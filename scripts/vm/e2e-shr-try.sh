#!/usr/bin/env bash
# VM test: open a one-disk Synology SHR (btrfs with Synology's own flags, which
# the kernel refuses) without changing the disk. DESTROYS the VM's spare 10 GB
# disk. Works with or without an array. Needs the current image in the VM.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
export FR_SCHEME=https
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/c.yaml"
grep -q tls_listen "$T/c.yaml" || { sed -i 's/^\( *\)listen: .*/&\n\1tls_listen: ":443"/' "$T/c.yaml"; push_file "$T/c.yaml" /boot/config/freeraid.yaml; con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null; }
echo "== a Synology-like disk"
push_file scripts/vm/testdata/syno-btrfs.img.gz.gz /root/syno.gz
con 'D=/dev/$(lsblk -dbno NAME,SIZE | awk "\$2==10737418240{print \$1}"); echo "disk=$D"; [ -b "$D" ] || exit; wipefs -aq ${D}?* $D; sgdisk -Z $D >/dev/null; sgdisk -n1:0:+2400M -n2:0:+2G -n5:0:0 $D >/dev/null; udevadm settle; for n in 1 2 5; do mdadm --create /dev/md/t$n --run --force --level=1 --raid-devices=1 --metadata=1.2 --homehost=SynologyNAS --name=$n $D$n 2>&1 | grep -v -i -E "note|metadata|started|default"; done; pvcreate -q /dev/md/t5 && vgcreate -q vg1000 /dev/md/t5 && lvcreate -q -y -l 100%FREE -n lv vg1000; zcat /root/syno.gz | zcat | dd of=/dev/vg1000/lv bs=1M conv=fsync status=none; sync; mount -o ro /dev/vg1000/lv /mnt 2>/dev/null && echo "FAIL: the kernel opened it, nothing is tested" || echo "  the kernel refuses it, as expected"; umount /mnt 2>/dev/null; vgchange -an vg1000 >/dev/null; for n in 1 2 5; do mdadm --stop /dev/md/t$n 2>/dev/null; done; udevadm settle; lsblk -no NAME,SIZE,FSTYPE,LABEL $D; sha256sum $D | cut -c1-32 > /run/before'
IP=$(vmip | tr -d '\r')
ID=$(api /api/v1/disks | python3 -c "
import sys,json
print(next((d['id'] for d in json.load(sys.stdin) if d['sizeBytes']==10737418240), ''))")
echo "== try it"
apijson /api/v1/storage/shr-try "{\"id\":\"$ID\"}" | cut -c1-200
sleep 5; vm_wait_job
api /api/v1/jobs | python3 -c "
import sys,json
j=next(j for j in json.load(sys.stdin) if j['kind']=='shr-try')
for l in j['log'] or []: print('   ', l)
print('  ok: opened' if j['state']=='succeeded' else '  FAIL: %s %s' % (j['state'], j.get('error')))"
echo "== the disk is unchanged, nothing is left behind"
con 'D=/dev/$(lsblk -dbno NAME,SIZE | awk "\$2==10737418240{print \$1}"); sha256sum $D | cut -c1-32 | cmp - /run/before && echo "  ok: same checksum" || echo "  FAIL: the disk changed"; [ -z "$(dmsetup ls | grep -E "frshr|vg1000")$(losetup -a | grep -v squashfs)" ] && echo "  ok: cleaned up" || { echo "  FAIL: left behind"; dmsetup ls; losetup -a; }' | grep -v '^###'
