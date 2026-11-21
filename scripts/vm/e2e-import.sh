#!/usr/bin/env bash
# VM end-to-end test: import the existing test-array disks (no formatting),
# daemon restarts into the snapraid backend, sync works incrementally.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
P=scsi-3600224804970dc5c79b7673c6eca18a5
D1=scsi-36002248051ef877a1a0fe8534c3ce1b4
D2=scsi-360022480773a33622b14776fb2d20436
D3=scsi-3600224801fdfd4fc48f2c5dcd1c47c92
sysinfo() { api /api/v1/system | python3 -c "import sys,json; s=json.load(sys.stdin); print('  backend=%s config=%s uptime=%ss' % (s['backend'], s['configSource'], s['daemonUptimeSeconds']))"; }

echo "===== 0. boot new image without an array"
vm_update_boot
push_file scripts/vm/freeraid-host.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 8; findmnt -rn -o TARGET | grep -c /mnt/ || true' | tail -1
sysinfo
api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
    p=[x for x in (d.get('partitions') or []) if x['name'].endswith('1')]
    print('  %-4s %-12s system=%-5s fs=%s' % (d['name'], d['id'][-12:], d['system'], p[0]['fstype'] if p else '-'))"

echo "===== 1. refusal: 4 GB disk as parity for 8 GB data"
apijson /api/v1/storage/plans "{\"op\":\"import\",\"params\":{\"parity\":[\"$D3\"],\"data\":[\"$D1\"]}}" | cut -c1-160

echo "===== 2. import plan"
PLAN=$(apijson /api/v1/storage/plans "{\"op\":\"import\",\"params\":{\"parity\":[\"$P\"],\"data\":[\"$D1\",\"$D2\",\"$D3\"]}}")
echo "$PLAN" | python3 -c "import sys,json; p=json.load(sys.stdin); print('  title:', p['title']); [print('   step:', s['title']) for s in p['steps']]; print('   destroys:', len(p['destroys'] or []))"
ID=$(echo "$PLAN" | json_get id)

echo "===== 3. apply → config saved → daemon restarts"
apijson "/api/v1/storage/plans/$ID/apply" '{}' | json_get state
sleep 25
sysinfo
con 'ls /boot/config/; grep -A8 "^storage:" /boot/config/freeraid.yaml; journalctl -b -u freeraidd -o cat --no-pager | grep -E "restarting|array started|Main process exited" | tail -3' 
api /api/v1/array | scripts/vm/check-array.py

echo "===== 4. sync on the imported array"
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
api /api/v1/array | scripts/vm/check-array.py | head -2
