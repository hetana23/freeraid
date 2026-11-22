#!/usr/bin/env bash
# VM end-to-end test: start with ONE data disk (no parity), then add a
# parity disk and more data disks. DESTROYS the VM's test disks.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
P=scsi-3600224804970dc5c79b7673c6eca18a5
D1=scsi-36002248051ef877a1a0fe8534c3ce1b4
D2=scsi-360022480773a33622b14776fb2d20436
D3=scsi-3600224801fdfd4fc48f2c5dcd1c47c92
mounts() { con 'findmnt -rn -o TARGET | grep /mnt/ | sort | tr "\n" " "; echo' | tail -1; }
planapply() { # <op> <params-json>
	local id
	id=$(apijson /api/v1/storage/plans "{\"op\":\"$1\",\"params\":$2}" | tee /dev/stderr | json_get id) 2>/dev/null
	apijson "/api/v1/storage/plans/$id/apply" '{"acknowledged":true}' >/dev/null
	vm_wait_job
	sleep 25 # restart into the new layout
}

echo "===== 0. boot without an array"
vm_update_boot
push_file scripts/vm/freeraid-host.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 8; echo ok' >/dev/null

echo "===== 1. create with one data disk, no parity"
planapply create "{\"parity\":[],\"data\":[\"$D1\"]}" 2>/dev/null
echo "  mounts: $(mounts)"
api /api/v1/array | scripts/vm/check-array.py
echo "  sync without parity: $(apijson /api/v1/storage/sync '{}' | json_get state)"; vm_wait_job

echo "===== 2. write a file, then add the parity disk"
out=$(con 'echo precious > /mnt/user/precious.txt && echo WRITE-OK || echo WRITE-FAILED' 2>&1 | grep -v '^###')
echo "  write to pool: $(echo "$out" | grep -oE 'WRITE-(OK|FAILED)')"
echo "$out" | grep -q WRITE-OK || { echo "FAIL: cannot write to the pool"; echo "$out"; exit 1; }
planapply add-disk "{\"id\":\"$P\",\"role\":\"parity\"}" 2>/dev/null
echo "  mounts: $(mounts)"
api /api/v1/array | scripts/vm/check-array.py | head -2
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
api /api/v1/array | scripts/vm/check-array.py | head -2

echo "===== 3. add data disks"
echo "  data larger than parity? D2 (6 GB) ok; D3 (4 GB) ok"
planapply add-disk "{\"id\":\"$D2\",\"role\":\"data\"}" 2>/dev/null
planapply add-disk "{\"id\":\"$D3\",\"role\":\"data\"}" 2>/dev/null
echo "  mounts: $(mounts)"
con 'grep -q precious /mnt/user/precious.txt && echo "  precious.txt survived" || echo "  FAIL: precious.txt lost"; grep fuse.mergerfs /proc/mounts | cut -d" " -f1-2; ps -o args= -C mergerfs; cat /run/systemd/system/mnt-user.mount | grep What=; touch /mnt/user/after-add && echo "  write after add ok"; grep -E "^ +- (slot|scsi)|parity:|data:" /boot/config/freeraid.yaml'
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
api /api/v1/array | scripts/vm/check-array.py | head -2
