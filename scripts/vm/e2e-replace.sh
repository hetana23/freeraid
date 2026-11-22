#!/usr/bin/env bash
# VM end-to-end test: disk2 fails (its VHDX is detached), a new empty disk
# is attached, the replace plan formats it and the rebuild job restores
# disk2's files from parity. DESTROYS the VM's test disks.
# Afterwards the original disk2 VHDX is attached again (contents stale).
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
OLD_VHDX='C:\freeraid-dev\freeraid-dev\data4-6G.vhdx' # disk2 (6 GB)
NEW_VHDX='C:\freeraid-dev\freeraid-dev\spare-6G.vhdx'
mounts() { con 'findmnt -rn -o TARGET | grep /mnt/ | sort | tr "\n" " "; echo' | tail -1; }
arr() { api /api/v1/array | scripts/vm/check-array.py; }
last_job() { api /api/v1/jobs | python3 -c "import sys,json; l=json.load(sys.stdin); j=l[0] if l else {}; print(j.get('kind',''), j.get('state',''), j.get('trigger',''), j.get('error') or '')"; }

echo "===== 0. boot with a 1 parity + 3 data array"
vm_update_boot
push_file scripts/vm/freeraid-test-array.yaml /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
echo "  mounts: $(mounts)"

echo "===== 1. files on disk2, sync"
con 'rm -rf /mnt/disk2/movies; mkdir -p /mnt/disk2/movies /mnt/disk2/docs && head -c 300M /dev/urandom > /mnt/disk2/movies/big.bin && for i in $(seq 1 50); do echo "doc $i" > /mnt/disk2/docs/d$i.txt; done; touch -d "2020-01-02 03:04:05" /mnt/disk2/docs/d1.txt; cd /mnt/disk2 && find movies docs -type f | sort | xargs md5sum > /boot/disk2.md5; wc -l < /boot/disk2.md5' | tail -1
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
arr | head -2

echo "===== 2. disk2 fails: detach it, attach a new empty disk"
vps "Stop-VM $FR_VM -Force; Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$OLD_VHDX' | Remove-VMHardDiskDrive; if (Test-Path '$NEW_VHDX') { Remove-Item '$NEW_VHDX' }; New-VHD -Path '$NEW_VHDX' -SizeBytes 6GB -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path '$NEW_VHDX'; Start-VM $FR_VM; Start-Sleep 60" >/dev/null
echo "  mounts: $(mounts)"
arr
NEW=$(api /api/v1/disks | python3 -c "import sys,json; print([d['id'] for d in json.load(sys.stdin) if d['role']=='unassigned' and not d['system']][0])")
echo "  new disk: $NEW"

echo "===== 3. refusals"
apijson /api/v1/storage/plans "{\"op\":\"replace\",\"params\":{\"slot\":\"disk1\",\"id\":\"$NEW\"}}" | cut -c1-160
echo
echo "===== 4. replace plan"
plan=$(apijson /api/v1/storage/plans "{\"op\":\"replace\",\"params\":{\"slot\":\"disk2\",\"id\":\"$NEW\"}}")
echo "$plan" | python3 -c "
import sys,json; p=json.load(sys.stdin); print('  title:', p['title'])
for s in p['steps']: print('   step:', s['title'][:150])
for w in p['warnings']: print('   warn:', w[:150])
for d in p['destroys']: print('   erase:', d['slot'], d['device'], d['sizeBytes'])"
id=$(echo "$plan" | json_get id)
apijson "/api/v1/storage/plans/$id/apply" '{"acknowledged":true}' >/dev/null
vm_wait_job
sleep 25 # restart into the new layout
echo "  pending after restart: $(api /api/v1/array | python3 -c "import sys,json; print(json.load(sys.stdin).get('rebuildPending'))")"
con 'grep -A3 "rebuild:" /boot/config/freeraid.yaml; grep What= /run/systemd/system/mnt-user.mount'

echo "===== 5. automatic rebuild job"
for i in $(seq 1 150); do
	j=$(last_job)
	case $j in "rebuild succeeded"* | "rebuild failed"* | "rebuild cancelled"*) break ;; esac
	sleep 4
done
echo "  job: $j"
api /api/v1/jobs | python3 -c "import sys,json; [print('   log:', l) for l in (json.load(sys.stdin)[0].get('log') or [])[-12:]]"
con 'cd /mnt/disk2 && md5sum -c --quiet /boot/disk2.md5 && echo "  all files restored and identical"; stat -c "  d1.txt mtime %y" /mnt/disk2/docs/d1.txt; ls /mnt/user/docs | wc -l; grep What= /run/systemd/system/mnt-user.mount; grep -c "rebuild:" /boot/config/freeraid.yaml'
arr

echo "===== 6. sync after the rebuild"
apipost /api/v1/storage/sync '{}' >/dev/null; vm_wait_job
arr
con 'snapraid -c /etc/snapraid.conf status 2>&1 | grep -iE "warning|error|uuid|content" | head'

echo "===== 7. put the original disk2 VHDX back (stale contents, not part of the array)"
vps "Stop-VM $FR_VM -Force; Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$NEW_VHDX' | Remove-VMHardDiskDrive; Add-VMHardDiskDrive -VMName $FR_VM -Path '$OLD_VHDX'; Start-VM $FR_VM" >/dev/null
echo done
