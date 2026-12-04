#!/usr/bin/env bash
# VM end-to-end test of Docker apps (docs/ko/design-docker.md):
#  0. new image: the engine is off with no apps; the firewall has the
#     forward (DNAT) chain
#  1. check: reserved port and privileged are reported
#  2. create a small app (traefik/whoami) — pulled from Docker Hub, so the
#     VM needs internet — reach it from Windows, data-root and appdata on
#     disk1/system (no cache), compose file on the USB, logs
#  3. an app that does not start by itself stays off across an array
#     stop/start; start it by hand
#  4. array stop stops the engine; array start brings the app back
#  5. with an SSD cache: data-root moves to /mnt/cache/system/docker
#  6. delete: containers gone, appdata kept, engine off again
# Expects a running snapraid array; keeps its config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
VMDIR='C:\freeraid-dev\freeraid-dev'
C1="$VMDIR\\cache1.vhdx"
SKIP_BUILD=${SKIP_BUILD:-0}

api_call() { # <method> <path> [json]: print "HTTP <code> <body>"
	vps "$(tlsok)try { \$r=Invoke-WebRequest -UseBasicParsing -Method $1 -Uri '$(vmbase)$2' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('${3:-}')); 'HTTP ' + [int]\$r.StatusCode + ' ' + \$r.Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
planapply() {
	local p id
	p=$(apijson /api/v1/storage/plans "{\"op\":\"$1\",\"params\":$2}")
	id=$(echo "$p" | json_get id 2>/dev/null)
	[ -n "$id" ] || { echo "  plan: ${p:0:200}"; return 1; }
	apijson "/api/v1/storage/plans/$id/apply" '{"acknowledged":true}' >/dev/null
	vm_wait_job
}
apps() { api /api/v1/apps | python3 -c "
import sys,json
l=json.load(sys.stdin)
if not l: print('  apps: (none)')
for a in l: print('  app:', a['name'], a['state'], a.get('op') or '-', a['image'], a.get('ports'), 'UPDATE' if a.get('updateAvailable') else '', (a.get('error') or '')[-160:])"; }
waitstate() { # <app> <state>: wait up to 5 min
	for i in $(seq 1 100); do
		api /api/v1/apps | python3 -c "import sys,json; sys.exit(0 if any(a['name']=='$1' and a['state']=='$2' and not a.get('op') for a in json.load(sys.stdin)) else 1)" && return 0
		sleep 3
	done
	echo "  (timeout waiting for $1 $2)"
}
web() { vps "try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 5 -Uri 'http://$(vmip):$1/').Content.Split([char]10)[0] } catch { 'NO ANSWER: ' + \$_.Exception.Message }"; }
engine() { con 'echo "docker: $(systemctl is-active docker.service) containerd: $(systemctl is-active containerd.service)"' | tail -1; }
restarted() { sleep 25; for i in $(seq 1 20); do api /api/v1/health 2>/dev/null | grep -q ok && return; sleep 3; done; }
json_str() { python3 -c "import json,sys; print(json.dumps(sys.stdin.read()))"; }

WHOAMI=$(printf 'services:\n  web:\n    image: traefik/whoami\n    ports:\n      - "8081:80"\n    volumes:\n      - ./data:/data\n    restart: unless-stopped\n' | json_str)

echo "===== 0. new image, same array config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -q 'tls_listen' "$TMP/array.yaml" && export FR_SCHEME=https
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-apps.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build (see $TMP/build-apps.log)"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
fi
engine
con 'ls -la /usr/bin/docker-compose; docker-compose version; nft list chain inet freeraid forward | grep -E "dnat"' | tail -5
apps

echo "===== 1. check"
api_call POST /api/v1/apps/check '{"name":"bad","compose":"services:\n  a:\n    image: x\n    ports: [\"445:445\"]\n"}' | cut -c1-250
api_call POST /api/v1/apps/check '{"name":"priv","compose":"services:\n  a:\n    image: alpine\n    privileged: true\n"}' | cut -c1-250
api_call POST /api/v1/apps '{"name":"priv","compose":"services:\n  a:\n    image: alpine\n    privileged: true\n"}' | cut -c1-200

echo "===== 2. create whoami (no cache: disk1/system)"
api_call POST /api/v1/apps "{\"name\":\"whoami\",\"compose\":$WHOAMI}" | cut -c1-200
apps
waitstate whoami running
apps
echo "  from Windows: $(web 8081)"
con 'cat /etc/docker/daemon.json | tr -d "\n "; echo; ls /mnt/disk1/system/; stat -c "%U:%G %a %n" /mnt/disk1/system/appdata/whoami; ls /boot/config/apps/whoami; grep -c "exclude /system/" /etc/snapraid.conf' | tail -5
api /api/v1/apps/whoami/logs | python3 -c "import sys,json; l=json.load(sys.stdin)['log'].strip().splitlines(); print('  log lines:', len(l), '|', (l[-1] if l else '')[:120])"

echo "===== 3. without autostart the app stays off across an array stop/start"
api_call PUT /api/v1/apps/whoami/autostart '{"on":false}' | cut -c1-60
api_call POST /api/v1/apps/whoami/stop | cut -c1-60
waitstate whoami stopped
echo "  web: $(web 8081)"
planapply stop '{}'
engine
planapply start '{}'
sleep 10
apps
waitstate whoami stopped
api_call PUT /api/v1/apps/whoami/autostart '{"on":true}' | cut -c1-60
api_call POST /api/v1/apps/whoami/start | cut -c1-60
waitstate whoami running
echo "  web: $(web 8081)"

echo "===== 4. array stop stops the engine; start brings the app back"
planapply stop '{}'
engine
planapply start '{}'
waitstate whoami running
apps
echo "  web: $(web 8081)"

echo "===== 4b. CPU/memory, update check and apply, backup"
api /api/v1/apps >/dev/null; sleep 4
api /api/v1/apps | python3 -c "
import sys,json
for a in json.load(sys.stdin): print('  usage:', a['name'], round(a['cpuPercent'],2), '%', a['memBytes'], 'bytes')"
api_call POST /api/v1/apps/check-updates | cut -c1-200
apps
api_call POST /api/v1/apps/whoami/update | cut -c1-60
sleep 5; waitstate whoami running
apps
echo "  web: $(web 8081)"
api_call POST /api/v1/apps/backup | cut -c1-80
vm_wait_job
api /api/v1/jobs | python3 -c "import sys,json; [print('   log:', l[:160]) for l in (json.load(sys.stdin)[0].get('log') or [])[-5:]]"
con 'ls -R /mnt/user/backups/appdata | head -8' | tail -8
api /api/v1/apps | python3 -c "import sys,json; print('  lastBackup:', [a.get('lastBackup') for a in json.load(sys.stdin)])"
echo "  web after backup: $(web 8081)"

echo "===== 5. with an SSD cache: data-root on the cache"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$C1' | Remove-VMHardDiskDrive; if (Test-Path '$C1') { Remove-Item '$C1' }; New-VHD -Path '$C1' -SizeBytes 4GB -Dynamic | Out-Null; Add-VMHardDiskDrive -VMName $FR_VM -Path '$C1'; Start-Sleep 30" >/dev/null
D1=$(api /api/v1/disks | python3 -c "
import sys,json
print([d['id'] for d in json.load(sys.stdin) if d['role']=='unassigned' and not d['system'] and 3.5e9<d['sizeBytes']<4.5e9][0])")
planapply cache-create "{\"devices\":[\"$D1\"],\"filesystem\":\"xfs\"}"
restarted
waitstate whoami running
apps
echo "  web: $(web 8081)"
con 'grep data-root /etc/docker/daemon.json; ls /mnt/cache/system/ /mnt/cache/appdata/' | tail -4

echo "===== 6. delete (appdata kept), engine off"
api_call DELETE /api/v1/apps/whoami | cut -c1-60
sleep 15
apps
engine
con 'ls /boot/config/apps/ 2>&1; ls -d /mnt/cache/appdata/whoami' | tail -2

echo "===== cleanup: remove the cache"
planapply cache-remove '{}'
restarted
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$C1' | Remove-VMHardDiskDrive" >/dev/null
echo done
