#!/usr/bin/env bash
# VM end-to-end test of copy-in with a FAT32 source disk built inside the VM
# (Mount-VHD on Windows needs an elevated shell, so no NTFS disk here).
# Expects a running snapraid array (e.g. after e2e-swap-copyin.sh).
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
SRC='C:\freeraid-dev\freeraid-dev\fat-1G.vhdx'
arr() { api /api/v1/array | scripts/vm/check-array.py; }

echo "===== 0. kernel drivers for copy-in"
con 'for m in ntfs3 exfat vfat; do modinfo -n $m >/dev/null 2>&1 && echo "  $m: available" || echo "  $m: MISSING"; done; rsync --version | head -1'

echo "===== 1. hot-add a disk and make it a FAT32 \"USB stick\" with files"
vps "if (Test-Path '$SRC') { Remove-Item '$SRC' }; New-VHD -Path '$SRC' -SizeBytes 1GB -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path '$SRC'; Start-Sleep 30" >/dev/null
ID=$(api /api/v1/disks | python3 -c "import sys,json; print([d['id'] for d in json.load(sys.stdin) if d['role']=='unassigned' and not d['system'] and d['sizeBytes']<2e9][0])")
echo "  source disk: $ID"
con "D=/dev/disk/by-id/$ID; sgdisk --zap-all \$D >/dev/null && sgdisk --new=1:0:0 --typecode=1:0700 \$D >/dev/null && udevadm settle && mkfs.vfat -F 32 -n USBSTICK \${D}-part1 >/dev/null && mkdir -p /root/src && mount \${D}-part1 /root/src && mkdir -p '/root/src/사진/2024' /root/src/RECYCLER && printf '안녕 freeRaid\n' > '/root/src/사진/2024/메모.txt' && head -c 60M /dev/urandom > /root/src/big.bin && echo junk > /root/src/RECYCLER/junk && md5sum /root/src/big.bin | cut -d' ' -f1 > /boot/src.md5 && umount /root/src && echo '  source ready, md5' \$(cat /boot/src.md5)" | tail -1
sleep 35 # disk discovery is cached for 30 s
PART=$(api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
  if d['id']=='$ID':
    for p in d.get('partitions') or []: print(p['name'], p['fstype'], p['label'])")
echo "  discovered: $PART"
PART=${PART%% *}

echo "===== 2. copy-in plan and apply"
plan=$(apijson /api/v1/storage/plans "{\"op\":\"copy-in\",\"params\":{\"id\":\"$ID\",\"partition\":\"$PART\"}}")
echo "$plan" | python3 -c "
import sys,json; p=json.load(sys.stdin); print('  title:', p['title'])
for s in p['steps']: print('   step:', s['title'][:150])
for w in p['warnings']: print('   warn:', w[:150])
print('   destroys:', p.get('destroys'))"
id=$(echo "$plan" | json_get id)
apijson "/api/v1/storage/plans/$id/apply" '{}' >/dev/null
vm_wait_job
api /api/v1/jobs | python3 -c "import sys,json; j=json.load(sys.stdin)[0]; [print('   log:', l[:170]) for l in (j.get('log') or [])[-6:]]"

echo "===== 3. verify"
con 'cd /mnt/user/imported-USBSTICK && find . -type f | sort && cat "사진/2024/메모.txt" && [ "$(md5sum big.bin | cut -d" " -f1)" = "$(cat /boot/src.md5)" ] && echo "  big.bin identical"; [ -e RECYCLER ] && echo "  FAIL: RECYCLER copied" || echo "  RECYCLER skipped"; findmnt -rn /mnt/import/* || echo "  source unmounted"; ls /run/systemd/system | grep -c import'
echo "  source untouched (read-only):"
con "D=/dev/disk/by-id/$ID-part1; mkdir -p /root/src && mount -o ro \$D /root/src && ls /root/src && umount /root/src"
echo "===== 4. run again: resumes / nothing to copy"
plan=$(apijson /api/v1/storage/plans "{\"op\":\"copy-in\",\"params\":{\"id\":\"$ID\",\"partition\":\"$PART\"}}")
echo "$plan" | python3 -c "import sys,json; [print('   warn:', w[:150]) for w in json.load(sys.stdin)['warnings']]"
id=$(echo "$plan" | json_get id)
apijson "/api/v1/storage/plans/$id/apply" '{}' >/dev/null
vm_wait_job
arr | head -3

echo "===== cleanup"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$SRC' | Remove-VMHardDiskDrive" >/dev/null
echo done
