#!/usr/bin/env bash
# VM end-to-end test:
#  A) parity swap — hot-add a 10 GB disk, move parity1 onto it by copying the
#     parity file, reuse the old 8 GB parity disk as data disk4, then verify
#     parity with a full `snapraid check`.
#  B) copy-in — build an NTFS disk on Windows with known files, hot-add it,
#     copy it into the pool, compare checksums.
# DESTROYS the VM's test disks. The 10 GB disk stays attached as parity1;
# run e2e-create.sh afterwards to get the standard test array back.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
VMDIR='C:\freeraid-dev\freeraid-dev'
BIG="$VMDIR\\big-10G.vhdx"
NTFS="$VMDIR\\ntfs-2G.vhdx"
mounts() { con 'findmnt -rn -o TARGET | grep /mnt/ | sort | tr "\n" " "; echo' | tail -1; }
arr() { api /api/v1/array | scripts/vm/check-array.py; }
planapply() { # <op> <params-json>: print the plan, apply it acknowledged, wait for the job
	local plan id
	plan=$(apijson /api/v1/storage/plans "{\"op\":\"$1\",\"params\":$2}")
	echo "$plan" | python3 -c "
import sys,json
t=sys.stdin.read()
try: p=json.loads(t)
except Exception: print('  ', t[:300]); sys.exit()
print('  title:', p['title'])
for s in p['steps']: print('   step:', s['title'][:150])
for w in p['warnings']: print('   warn:', w[:150])
for d in p.get('destroys') or []: print('   erase:', d['slot'], d['device'], d['sizeBytes'])"
	id=$(echo "$plan" | json_get id 2>/dev/null)
	[ -n "$id" ] || return 1
	apijson "/api/v1/storage/plans/$id/apply" '{"acknowledged":true}' >/dev/null
	vm_wait_job
}
newdisk() { api /api/v1/disks | python3 -c "import sys,json; print([d['id'] for d in json.load(sys.stdin) if d['role']=='unassigned' and not d['system'] and d['sizeBytes']>$1][0])"; }

echo "===== 0. boot with a 1 parity + 3 data array"
vm_update_boot
push_file scripts/vm/freeraid-test-array.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
con 'mkdir -p /mnt/disk1/photos /mnt/disk2/music && head -c 200M /dev/urandom > /mnt/disk1/photos/a.bin && head -c 150M /dev/urandom > /mnt/disk2/music/b.bin && echo files ok' | tail -1
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
arr | head -2

echo "===== A1. hot-add a 10 GB disk"
vps "if (Test-Path '$BIG') { Remove-Item '$BIG' }; New-VHD -Path '$BIG' -SizeBytes 10GB -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path '$BIG'; Start-Sleep 35" >/dev/null
NEW=$(newdisk 9000000000)
echo "  new disk: $NEW"
echo "  add as data (expect refusal pointing to parity swap):"
apijson /api/v1/storage/plans "{\"op\":\"add-disk\",\"params\":{\"id\":\"$NEW\",\"role\":\"data\"}}" | cut -c1-220; echo

echo "===== A2. parity swap, reuse the old parity disk as data"
con 'ls -l /mnt/parity1/ | grep -v total; md5sum /mnt/parity1/snapraid.parity > /boot/parity.md5; cat /boot/parity.md5' | tail -2
planapply parity-swap "{\"slot\":\"parity1\",\"id\":\"$NEW\",\"reuseOld\":true}"
api /api/v1/jobs | python3 -c "import sys,json; [print('   log:', l) for l in (json.load(sys.stdin)[0].get('log') or [])[-8:]]"
sleep 25 # restart into the new layout
echo "  mounts: $(mounts)"
con 'grep -A6 "parity:" /boot/config/freeraid.yaml | head -12; lsblk -o NAME,SIZE,FSTYPE,LABEL,MOUNTPOINTS | grep -E "sd[a-z]1"; cd /mnt/parity1 && sed "s#/mnt/parity1/##" /boot/parity.md5 | md5sum -c; grep What= /run/systemd/system/mnt-user.mount'
arr

echo "===== A3. parity still valid: full snapraid check, then sync"
con 'snapraid -c /etc/snapraid.conf check 2>&1 | tail -4' | tail -4
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
arr | head -2

echo "===== B1. build an NTFS disk on Windows and hot-add it"
vps "if (Test-Path '$NTFS') { Remove-Item '$NTFS' }; \$v=New-VHD -Path '$NTFS' -SizeBytes 2GB -Dynamic; \$d=Mount-VHD -Path '$NTFS' -Passthru | Get-Disk; Initialize-Disk -Number \$d.Number -PartitionStyle GPT; \$p=New-Partition -DiskNumber \$d.Number -UseMaximumSize -AssignDriveLetter; Format-Volume -Partition \$p -FileSystem NTFS -NewFileSystemLabel WINDATA -Confirm:\$false | Out-Null; \$r=\$p.DriveLetter+':'; New-Item -ItemType Directory \"\$r\\사진\\2024\" | Out-Null; Set-Content \"\$r\\사진\\2024\\메모.txt\" '안녕 freeRaid' -Encoding UTF8; \$b=New-Object byte[] (60MB); (New-Object Random 42).NextBytes(\$b); [IO.File]::WriteAllBytes(\"\$r\\big.bin\", \$b); New-Item -ItemType Directory \"\$r\\\$RECYCLE.BIN\" | Out-Null; Set-Content \"\$r\\\$RECYCLE.BIN\\junk.txt\" 'junk'; (Get-FileHash \"\$r\\big.bin\" -Algorithm MD5).Hash; Dismount-VHD -Path '$NTFS'; Add-VMHardDiskDrive -VMName $FR_VM -Path '$NTFS'; Start-Sleep 35" > "${TMPDIR:-/tmp}/ntfs-hash.txt"
WINMD5=$(tail -1 "${TMPDIR:-/tmp}/ntfs-hash.txt" | tr 'A-F' 'a-f')
grep -v -x '[0-9A-F]\{32\}' "${TMPDIR:-/tmp}/ntfs-hash.txt" | head -5
echo "  windows md5 of big.bin: $WINMD5"
api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
  if d['role']=='unassigned' and not d['system']:
    for p in d.get('partitions') or []: print('  ', d['name'], d['id'], p['name'], p['fstype'], p['label'])"
NT=$(api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
  for p in d.get('partitions') or []:
    if p['fstype']=='ntfs' and p['label']=='WINDATA': print(d['id'], p['name'])" | head -1)
NTID=${NT% *}; NTPART=${NT#* }

echo "===== B2. copy-in"
planapply copy-in "{\"id\":\"$NTID\",\"partition\":\"$NTPART\"}"
api /api/v1/jobs | python3 -c "import sys,json; j=json.load(sys.stdin)[0]; print('   progress:', j['progress']); [print('   log:', l[:160]) for l in (j.get('log') or [])[-5:]]"
con 'ls -R /mnt/user/imported-WINDATA | head; cat "/mnt/user/imported-WINDATA/사진/2024/메모.txt"; md5sum /mnt/user/imported-WINDATA/big.bin; findmnt /mnt/import/'"$NTPART"' || echo "  source unmounted"; ls /run/systemd/system | grep -c import'
echo "  (compare with windows md5 above)"
arr | head -2

echo "===== cleanup: detach the NTFS disk (the 10 GB disk is parity1 now and stays)"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$NTFS' | Remove-VMHardDiskDrive" >/dev/null
echo done
