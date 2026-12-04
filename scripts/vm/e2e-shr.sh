#!/usr/bin/env bash
# VM end-to-end test: copy-in from a Synology-like SHR-1 disk set.
# Builds the DSM layout on three hot-added disks (2/3/3 GB): partition 1 =
# system RAID1 (0.90), partition 5 = RAID5 "DiskStation:2" on all three,
# partition 6 = RAID1 "DiskStation:3" on the two larger, LVM vg1000 over both,
# btrfs volume_1 with a subvolume share. Then checks that nothing assembles
# on its own, copies through the API, and that the source superblocks are
# unchanged. Expects a running snapraid array; keeps its config across the
# boot-disk update.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
VMDIR='C:\freeraid-dev\freeraid-dev'
FAT="$VMDIR\\fat-1G.vhdx"
TMP=${TMPDIR:-/tmp}
arr() { api /api/v1/array | scripts/vm/check-array.py; }
planapply() { # <params-json>
	local plan id
	plan=$(apijson /api/v1/storage/plans "{\"op\":\"copy-in\",\"params\":$1}")
	echo "$plan" | python3 -c "
import sys,json
t=sys.stdin.read()
try: p=json.loads(t)
except Exception: print('  ', t[:300]); sys.exit()
print('  title:', p['title'])
for s in p['steps']: print('   step:', s['title'][:160])
for w in p['warnings']: print('   warn:', w[:160])"
	id=$(echo "$plan" | json_get id 2>/dev/null)
	[ -n "$id" ] || return 1
	apijson "/api/v1/storage/plans/$id/apply" '{}' >/dev/null
	vm_wait_job
	api /api/v1/jobs | python3 -c "import sys,json; j=json.load(sys.stdin)[0]; [print('   log:', l[:170]) for l in (j.get('log') or [])[-14:]]"
}
events() { con 'for p in /dev/disk/by-id/scsi-*-part5 /dev/disk/by-id/scsi-*-part6; do mdadm --examine $p 2>/dev/null | grep -E "Events" | sed "s#^#$(basename $p) #"; done | sort' | grep Events | grep -v "^###"; }

echo "===== 0. new image, same array config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
vm_update_boot
push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
con 'cat /etc/mdadm/mdadm.conf | grep -v "^#"; ls /etc/udev/rules.d/; mdadm --version 2>&1; lvm version | head -1'

echo "===== 1. three hot-added disks become a Synology SHR-1"
vps "foreach (\$n in @('a-2','b-3','c-3')) { \$p=\"$VMDIR\\syno-\${n}G.vhdx\"; if (Test-Path \$p) { Remove-Item \$p }; New-VHD -Path \$p -SizeBytes ([int64](\$n.Split('-')[1])*1GB) -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path \$p }; Start-Sleep 30" >/dev/null
IDS=$(api /api/v1/disks | python3 -c "
import sys,json
d=[x for x in json.load(sys.stdin) if x['role']=='unassigned' and not x['system'] and 1.5e9<x['sizeBytes']<3.5e9]
d.sort(key=lambda x:(x['sizeBytes'],x['id']))
print(' '.join(x['id'] for x in d))")
set -- $IDS
[ $# -eq 3 ] || { echo "FAIL: expected 3 new disks, got: $IDS"; exit 1; }
A=/dev/disk/by-id/$1; B=/dev/disk/by-id/$2; C=/dev/disk/by-id/$3
echo "  disks: $IDS"
con "for d in $A $B $C; do sgdisk --zap-all \$d >/dev/null; sgdisk -n1:0:+256M -t1:fd00 -n2:0:+128M -t2:fd00 -n5:0:+1500M -t5:fd00 \$d >/dev/null; done; for d in $B $C; do sgdisk -n6:0:0 -t6:fd00 \$d >/dev/null; done; udevadm settle; echo parts ok" \
	"mdadm --create /dev/md/syno0 --metadata=0.90 --level=1 --raid-devices=3 --run $A-part1 $B-part1 $C-part1 2>&1 | tail -1; mdadm --create /dev/md/syno2 --metadata=1.2 --level=5 --raid-devices=3 --homehost=DiskStation --name=2 --run $A-part5 $B-part5 $C-part5 2>&1 | tail -1; mdadm --create /dev/md/syno3 --metadata=1.2 --level=1 --raid-devices=2 --homehost=DiskStation --name=3 --run $B-part6 $C-part6 2>&1 | tail -1; mdadm --wait /dev/md/syno2 /dev/md/syno3; mdadm --examine $A-part5 | grep -E 'Name|Raid Level'; cat /proc/mdstat | grep ^md" \
	"pvcreate -q /dev/md/syno2 /dev/md/syno3 && vgcreate -q vg1000 /dev/md/syno2 /dev/md/syno3 && lvcreate -q -l 100%FREE -n volume_1 vg1000 && mkfs.btrfs -q -L '2024.01.01-00:00:00 v64570' /dev/vg1000/volume_1 && mkdir -p /root/syno && mount /dev/vg1000/volume_1 /root/syno && echo lvm ok" \
	"cd /root/syno && btrfs subvolume create photo >/dev/null && btrfs subvolume create video >/dev/null && mkdir -p photo/2024 photo/@eaDir '#recycle' @database && printf '안녕 시놀로지\n' > photo/2024/메모.txt && echo thumb > photo/@eaDir/t.jpg && echo old > '#recycle/old.txt' && echo db > @database/x && head -c 300M /dev/urandom > video/movie.bin && md5sum video/movie.bin photo/2024/메모.txt > /mnt/user/system/test-shr.md5 && cd / && umount /root/syno && vgchange -an vg1000 >/dev/null && mdadm --stop /dev/md/syno0 /dev/md/syno2 /dev/md/syno3 2>&1 | tail -1; cat /proc/mdstat | grep -c ^md"
events > "$TMP/events.before"; echo "  superblock events before:"; sed 's/^/    /' "$TMP/events.before"

echo "===== 2. attaching (udev add) must not assemble or activate anything"
con 'udevadm trigger --action=add --subsystem-match=block; udevadm settle; sleep 3; echo "  md arrays: $(grep -c ^md /proc/mdstat)"; echo "  vg1000 active: $(ls /dev/vg1000 2>/dev/null | wc -l)"'

echo "===== 3. import sources"
sleep 31 # discovery cache
api /api/v1/storage/import-sources | python3 -c "
import sys,json
for s in json.load(sys.stdin)['raid']:
  print('  ', s['host'], s['disks'], repr(s['problem']))
  for a in s['arrays']: print('     ', a['name'], a['level'], a['present'], '/', a['devices'], a['members'])"

echo "===== 4. copy-in from DiskStation"
SRC=$(api /api/v1/storage/import-sources | python3 -c "import sys,json; print(json.load(sys.stdin)['raid'][0]['host'])")
planapply "{\"raid\":\"$SRC\"}"
con 'cd /mnt/user/imported-DiskStation-*/volume_1 && find . -type f | sort; md5sum -c /mnt/user/system/test-shr.md5; echo "  md arrays after: $(grep -c ^md /proc/mdstat)  vg1000: $(ls /dev/vg1000 2>/dev/null | wc -l)  import units: $(ls /run/systemd/system | grep -c import)"'
events > "$TMP/events.after"
diff "$TMP/events.before" "$TMP/events.after" >/dev/null && echo "  superblock events unchanged" || { echo "  FAIL: superblocks changed"; diff "$TMP/events.before" "$TMP/events.after"; }

echo "===== 5. degraded: the 2 GB disk is gone (RAID5 2/3, RAID1 2/2)"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -like '*syno-a-2G*' | Remove-VMHardDiskDrive; Start-Sleep 33" >/dev/null
api /api/v1/storage/import-sources | python3 -c "
import sys,json
for s in json.load(sys.stdin)['raid']:
  print('  ', s['host'], repr(s['problem']), [(a['level'], a['present'], a['devices']) for a in s['arrays']])"
planapply "{\"raid\":\"$SRC\"}"
events > "$TMP/events.degraded"
grep -v "$(basename $A)" "$TMP/events.before" | diff - "$TMP/events.degraded" >/dev/null && echo "  superblock events unchanged (remaining disks)" || { echo "  FAIL: superblocks changed"; cat "$TMP/events.degraded"; }

echo "===== 6. FAT32 copy-in again (rsync option fix)"
vps "Add-VMHardDiskDrive -VMName $FR_VM -Path '$FAT'; Start-Sleep 33" >/dev/null
FATID=$(api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
  for p in d.get('partitions') or []:
    if p['label']=='USBSTICK': print(d['id'], p['name'])" | head -1)
planapply "{\"id\":\"${FATID% *}\",\"partition\":\"${FATID#* }\"}"
con "mkdir -p /root/src && mount -o ro /dev/disk/by-id/${FATID% *}-part1 /root/src && a=\$(md5sum /root/src/big.bin | cut -d' ' -f1) && umount /root/src && b=\$(md5sum /mnt/user/imported-USBSTICK/big.bin | cut -d' ' -f1) && [ \$a = \$b ] && echo '  big.bin identical to the source' || echo '  FAIL: big.bin differs'; [ -e /mnt/user/imported-USBSTICK/RECYCLER ] && echo '  FAIL: RECYCLER copied' || echo '  RECYCLER skipped'"

echo "===== 7. reboot with the Synology disks attached: nothing assembles at boot"
vps "Restart-VM $FR_VM -Force; Start-Sleep 60" >/dev/null
con 'echo "  md arrays: $(grep -c ^md /proc/mdstat)  vg1000: $(ls /dev/vg1000 2>/dev/null | wc -l)"; findmnt -rn -o TARGET | grep /mnt/ | sort | tr "\n" " "'
arr | head -2

echo "===== cleanup: detach the test disks"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object { \$_.Path -like '*syno-*' -or \$_.Path -eq '$FAT' } | Remove-VMHardDiskDrive" >/dev/null
echo done
