#!/usr/bin/env bash
# VM end-to-end test: create a new array (DESTROYS the VM's test disks),
# with the erase acknowledgement, restart into the snapraid backend, first sync.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
P=scsi-3600224804970dc5c79b7673c6eca18a5
D1=scsi-36002248051ef877a1a0fe8534c3ce1b4
D2=scsi-360022480773a33622b14776fb2d20436
D3=scsi-3600224801fdfd4fc48f2c5dcd1c47c92
body() { echo "{\"op\":\"create\",\"params\":{\"parity\":[\"$1\"],\"data\":[\"$2\",\"$3\",\"$4\"],\"filesystem\":\"xfs\"}}"; }

echo "===== 0. boot new image without an array"
vm_update_boot
push_file scripts/vm/freeraid-host.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 8; echo ok' >/dev/null
api /api/v1/system | python3 -c "import sys,json; print('  backend:', json.load(sys.stdin)['backend'])"

echo "===== 1. refusal: 4 GB parity"
apijson /api/v1/storage/plans "$(body $D3 $D1 $D2 $P)" | cut -c1-150

echo "===== 2. create plan"
PLAN=$(apijson /api/v1/storage/plans "$(body $P $D1 $D2 $D3)")
echo "$PLAN" | python3 -c "
import sys,json; p=json.load(sys.stdin)
print('  title:', p['title'])
for d in p['destroys']: print('   erase: %-8s %-4s %5.1f GB' % (d['slot'], d['device'][-3:], d['sizeBytes']/1e9))
for w in p['warnings']: print('   warn:', w[:110])"
ID=$(echo "$PLAN" | json_get id)

echo "===== 3. apply: without acknowledgement, then acknowledged"
apijson "/api/v1/storage/plans/$ID/apply" '{}' | cut -c1-120
apijson "/api/v1/storage/plans/$ID/apply" '{"acknowledged":true}' | json_get state
vm_wait_job
sleep 25
api /api/v1/system | python3 -c "import sys,json; print('  backend after restart:', json.load(sys.stdin)['backend'])"
con 'lsblk -o NAME,SIZE,FSTYPE,LABEL,PARTLABEL,MOUNTPOINTS | grep -v loop' 'ls -A /mnt/disk1 /mnt/user'
api /api/v1/array | scripts/vm/check-array.py

echo "===== 4. first sync on the empty array"
con 'echo hello > /mnt/user/first.txt; echo ok' >/dev/null
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
api /api/v1/array | scripts/vm/check-array.py | head -2
