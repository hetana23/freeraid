#!/usr/bin/env bash
# VM end-to-end test: planned stop/start, stale-plan rejection, forced sync.
# Needs the test array (prepare-test-array.sh) and a fresh `make vhdx`.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
plan() { apijson /api/v1/storage/plans "{\"op\":\"$1\"}"; }
apply() { apijson "/api/v1/storage/plans/$1/apply" '{}'; }
mounts() { con 'findmnt -rn -o TARGET | grep /mnt/ | tr "\n" " "; echo' | tail -1; }

echo "===== 0. boot new image"
vm_update_boot
push_file scripts/vm/freeraid-test-array.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
echo "  mounts: $(mounts)"

echo "===== 1. planned stop"
P=$(plan stop); ID=$(echo "$P" | json_get id)
echo "$P" | python3 -c "import sys,json; p=json.load(sys.stdin); print('  plan:', p['title'], '|', ' / '.join(s['title'] for s in p['steps']))"
apply "$ID" >/dev/null; vm_wait_job
echo "  mounts: [$(mounts)]"
api /api/v1/array | scripts/vm/check-array.py | head -1
echo "  stop again: $(plan stop | cut -c1-80)"

echo "===== 2. planned start"
ID=$(plan start | json_get id); apply "$ID" >/dev/null; vm_wait_job
echo "  mounts: $(mounts)"

echo "===== 3. stale plan (disk3 unmounted between preview and apply)"
ID=$(plan stop | json_get id)
con 'systemctl stop mnt-user.mount mnt-disk3.mount; echo changed' >/dev/null
echo "  apply: $(apply "$ID" | cut -c1-90)"
con 'systemctl start mnt-disk3.mount mnt-user.mount; echo restored' >/dev/null
echo "  mounts: $(mounts)"

echo "===== 4. forced sync through a plan"
con 'mkdir -p /mnt/user/media/many && for i in $(seq 1 60); do echo $i > /mnt/user/media/many/f$i.txt; done; echo made' >/dev/null
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
con 'rm -rf /mnt/user/media/many; echo removed' >/dev/null
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
echo "  direct force: $(apijson /api/v1/storage/sync '{"force":true}' | cut -c1-70)"
P=$(plan force-sync)
echo "$P" | python3 -c "import sys,json; p=json.load(sys.stdin); print('  plan warnings:'); [print('   -', w) for w in p['warnings']]"
apply "$(echo "$P" | json_get id)" >/dev/null; vm_wait_job

echo "===== 5. no plans while a job runs"
con 'dd if=/dev/urandom of=/mnt/disk2/photos/big7.bin bs=1M count=1500 status=none; echo ok' >/dev/null
apipost /api/v1/storage/sync '{}' >/dev/null
echo "  plan during sync: $(plan stop | cut -c1-80)"
vm_wait_job
