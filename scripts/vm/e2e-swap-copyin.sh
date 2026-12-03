#!/usr/bin/env bash
# VM end-to-end test:
#  A) parity swap — hot-add a 10 GB disk, move parity1 onto it by copying the
#     parity file, reuse the old 8 GB parity disk as data disk4, then verify
#     parity with a full `snapraid check`.
#  (B, copy-in: e2e-copyin-vfat.sh and e2e-copyin-ntfs.sh)
# DESTROYS the VM's test disks. The 10 GB disk stays attached as parity1;
# run e2e-create.sh afterwards to get the standard test array back.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
VMDIR='C:\freeraid-dev\freeraid-dev'
BIG="$VMDIR\\big-10G.vhdx"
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
echo done
