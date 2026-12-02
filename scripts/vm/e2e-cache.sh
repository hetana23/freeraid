#!/usr/bin/env bash
# VM end-to-end test of the SSD cache pool (docs/ko/design-cache-pool.md):
#  1. hot-add two virtual disks, make a one-disk XFS cache: mount unit,
#     default folders, freeRaid's system data moved onto the cache
#  2. a cache share over SMB from Windows: the file lands on /mnt/cache,
#     not on the array disks
#  3. removing the cache is refused while a cache share exists; then removed
#  4. a two-disk btrfs RAID1 mirror
#  5. a missing cache disk: the array still starts, the cache is a problem
#  6. cleanup: remove the cache, detach the disks, put the config back
# Hyper-V virtual disks report as rotational and have no SMART wear data, so
# this checks the HDD warning but not the wear numbers (unit tests do).
# Expects a running snapraid array; keeps its config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
VMDIR='C:\freeraid-dev\freeraid-dev'
C1="$VMDIR\\cache1.vhdx"
C2="$VMDIR\\cache2.vhdx"
PW='Correct-Horse-9'
SKIP_BUILD=${SKIP_BUILD:-0}

api_call() { # <method> <path> [json]: print "HTTP <code> <body>"
	vps "$(tlsok)try { \$r=Invoke-WebRequest -UseBasicParsing -Method $1 -Uri '$(vmbase)$2' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('${3:-}')); 'HTTP ' + [int]\$r.StatusCode + ' ' + \$r.Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
smb() { # <share> <user> <password> <powershell using X:>
	vps "net use X: /delete /y 2>\$null | Out-Null; \$o = net use X: \\\\$(vmip)\\$1 /user:$2 $3 2>&1; if (\$LASTEXITCODE -ne 0) { 'MAP FAILED: ' + (\$o -join ' ') } else { 'mapped'; $4; net use X: /delete /y | Out-Null }"
}
plan() { # <op> <params-json>: print the plan; sets PLAN_ID
	local p
	p=$(apijson /api/v1/storage/plans "{\"op\":\"$1\",\"params\":$2}")
	PLAN_ID=$(echo "$p" | json_get id 2>/dev/null)
	echo "$p" | python3 -c "
import sys,json
t=sys.stdin.read()
try: p=json.loads(t)
except Exception: print('   ', t[:300]); sys.exit()
print('   title:', p['title'])
for s in p['steps']: print('   step:', s['title'][:150])
for w in p['warnings'] or []: print('   warn:', w[:160])
for d in p.get('destroys') or []: print('   erase:', d['slot'], d['device'], d['sizeBytes'])"
}
planapply() {
	plan "$1" "$2"
	[ -n "$PLAN_ID" ] || return 1
	apijson "/api/v1/storage/plans/$PLAN_ID/apply" '{"acknowledged":true}' >/dev/null
	vm_wait_job
}
arraystate() { api /api/v1/array | python3 -c "
import sys,json; a=json.load(sys.stdin); c=a.get('cache')
print('  array:', a['state'], '| cache:', c and (c['filesystem'], 'mounted' if c['mounted'] else 'NOT mounted', c['sizeBytes'], c['usedBytes']))
for p in a.get('problems') or []: print('  problem:', p[:170])"; }
cachedisks() { api /api/v1/disks | python3 -c "
import sys,json
for d in json.load(sys.stdin):
  if d['role']=='cache': print('  cache disk:', d['name'], d['state'], d['sizeBytes'], 'rotational' if d['rotational'] else 'ssd', 'wear', d.get('wear'))"; }
restarted() { sleep 25; for i in $(seq 1 20); do api /api/v1/health 2>/dev/null | grep -q ok && return; sleep 3; done; }

echo "===== 0. new image, same array config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -q 'tls_listen' "$TMP/array.yaml" && export FR_SCHEME=https
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-cache.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build (see $TMP/build-cache.log)"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
fi
con 'echo "fstrim.timer: $(systemctl is-enabled fstrim.timer) $(systemctl is-active fstrim.timer)"' | tail -1
if api /api/v1/array | grep -q '"cache":{'; then
	echo "  leftover cache from an earlier run: removing"
	api_call DELETE /api/v1/shares/fast >/dev/null
	planapply cache-remove '{}' | tail -1
	restarted
fi
vps "net use * /delete /y 2>\$null | Out-Null" >/dev/null
arraystate

echo "===== 1. hot-add two disks (4 GB and 5 GB), one-disk XFS cache"
vps "foreach (\$p in @('$C1','$C2')) { Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq \$p | Remove-VMHardDiskDrive; if (Test-Path \$p) { Remove-Item \$p } }; New-VHD -Path '$C1' -SizeBytes 4GB -Dynamic | Out-Null; New-VHD -Path '$C2' -SizeBytes 5GB -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path '$C1'; Add-VMHardDiskDrive -VMName $FR_VM -Path '$C2'; Start-Sleep 35" >/dev/null
read -r D1 D2 < <(api /api/v1/disks | python3 -c "
import sys,json
ds=[d for d in json.load(sys.stdin) if d['role']=='unassigned' and not d['system'] and 3.5e9 < d['sizeBytes'] < 6e9]
ds.sort(key=lambda d: d['sizeBytes']); print(' '.join(d['id'] for d in ds))")
echo "  disks: $D1 / $D2"
[ -n "$D1" ] && [ -n "$D2" ] || { echo "FAIL: new disks not found"; exit 1; }
echo "  bad filesystem (expect refusal):"
plan cache-create "{\"devices\":[\"$D1\"],\"filesystem\":\"btrfs-raid1\"}"
echo "  xfs on one disk:"
planapply cache-create "{\"devices\":[\"$D1\"],\"filesystem\":\"xfs\"}"
restarted
arraystate
cachedisks
con 'findmnt -n -o SOURCE,FSTYPE,OPTIONS /mnt/cache; ls /mnt/cache; ls /mnt/cache/system; stat -c "%U:%G %a %n" /mnt/cache/appdata; grep -A3 "cache:" /boot/config/freeraid.yaml'

echo "===== 2. cache share over SMB"
api_call POST /api/v1/share-users "{\"name\":\"alice\",\"password\":\"$PW\"}" | cut -c1-120
api_call PUT /api/v1/share-users/alice/password "{\"password\":\"$PW\"}" | cut -c1-80 # an earlier test changed it
api_call POST /api/v1/shares '{"name":"fast","comment":"SSD 공유","access":"private","users":["alice"],"storage":"cache"}' | cut -c1-200
api /api/v1/shares | python3 -c "
import sys,json
for s in json.load(sys.stdin):
  if s['name']=='fast': print('  share:', s.get('path'), s.get('storage'), 'exists' if s.get('exists') else 'missing')"
con 'grep -A2 "^\[fast\]" /etc/samba/smb.conf' | tail -3
smb fast alice "$PW" "\$b=New-Object byte[] (20MB); (New-Object Random 7).NextBytes(\$b); [IO.File]::WriteAllBytes('X:\\game.bin', \$b); 'wrote'; (Get-FileHash X:\\game.bin -Algorithm MD5).Hash"
con 'md5sum /mnt/cache/fast/game.bin; stat -c "%U:%G" /mnt/cache/fast/game.bin; ls /mnt/disk*/fast 2>&1 | head -2'

echo "===== 3. remove: refused while the cache share exists, then removed"
plan cache-remove '{}'
api_call DELETE /api/v1/shares/fast | cut -c1-80
planapply cache-remove '{}'
restarted
arraystate
con 'findmnt /mnt/cache || echo "  /mnt/cache not mounted"; ls /run/systemd/system/ | grep -c mnt-cache; grep -c "cache:" /boot/config/freeraid.yaml; ls /boot/config/system 2>/dev/null | head -3'

echo "===== 4. two-disk btrfs mirror (different sizes: expect the size warning)"
planapply cache-create "{\"devices\":[\"$D1\",\"$D2\"]}"
restarted
arraystate
cachedisks
con 'findmnt -n -o SOURCE,FSTYPE,OPTIONS /mnt/cache; btrfs filesystem df /mnt/cache | head -3; ls /mnt/cache'

echo "===== 5. a missing cache disk: the array starts, the cache is a problem"
planapply stop '{}'
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$C2' | Remove-VMHardDiskDrive; Start-Sleep 10" >/dev/null
planapply start '{}'
arraystate
cachedisks
vps "Add-VMHardDiskDrive -VMName $FR_VM -Path '$C2'; Start-Sleep 25" >/dev/null
planapply stop '{}'
planapply start '{}'
arraystate

echo "===== 6. cleanup"
planapply cache-remove '{}'
restarted
vps "foreach (\$p in @('$C1','$C2')) { Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq \$p | Remove-VMHardDiskDrive }" >/dev/null
arraystate
echo done
