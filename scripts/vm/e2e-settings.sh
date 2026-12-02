#!/usr/bin/env bash
# VM end-to-end test of settings phase 1 (docs/ko/design-settings.md §11):
#  1. storage settings: defaults, spin down timer set at start (hdparm),
#     save → freeraidd restarts → new values; defaults not written; a bad
#     value is refused
#  2. app settings: save → restart → new values
#  4. shutdown: the array stops in order, the VM powers off; started again
#     the array comes back by itself (the stop is not remembered)
# Expects a running snapraid array; keeps its config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0}

api_call() { # <method> <path> [json]: print "HTTP <code> <body>"
	vps "$(tlsok)try { \$r=Invoke-WebRequest -UseBasicParsing -Method $1 -Uri '$(vmbase)$2' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('${3:-}')); 'HTTP ' + [int]\$r.StatusCode + ' ' + \$r.Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
restarted() { sleep 8; for i in $(seq 1 30); do api /api/v1/health 2>/dev/null | grep -q ok && return; sleep 2; done; echo "  (API not back)"; }
show() { api "$1" | python3 -c "import sys,json; print('  ', json.dumps(json.load(sys.stdin), ensure_ascii=False))"; }

echo "===== 0. new image, same array config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -q 'tls_listen' "$TMP/array.yaml" && export FR_SCHEME=https
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-settings.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build (see $TMP/build-settings.log)"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
fi

echo "===== 1. storage settings"
show /api/v1/storage/settings
con 'journalctl -u freeraidd -b --no-pager | grep -c "spin down timer"; for d in $(lsblk -dno NAME,ROTA | awk "\$2==1{print \$1}"); do echo "$d $(hdparm -C /dev/$d 2>/dev/null | tail -1 | tr -s " ")"; done' | tail -8
echo "  (warnings above = hdparm failed on that disk; 0 = all accepted)"
NEW=$(api /api/v1/storage/settings | python3 -c "
import sys,json; s=json.load(sys.stdin)
s.update(sync='30 2 * * 1', spindownMinutes=60, scrubPercent=5)
print(json.dumps(s))")
api_call PUT /api/v1/storage/settings "$NEW" | cut -c1-120
restarted
show /api/v1/storage/settings
con 'sed -n "/snapraid:/,/^[a-z]/p" /boot/config/freeraid.yaml | grep -E "schedule|sync:|scrub|spindown|create_policy|min_free" ; journalctl -u freeraidd -n 200 --no-pager | grep -c "hdparm\|spin down"' | tail -6
BAD=$(echo "$NEW" | python3 -c "import sys,json; s=json.load(sys.stdin); s['sync']='every day'; print(json.dumps(s))")
api_call PUT /api/v1/storage/settings "$BAD" | cut -c1-160
# Back to the defaults (nothing written).
DEF=$(echo "$NEW" | python3 -c "
import sys,json; s=json.load(sys.stdin)
s.update(sync='0 3 * * *', spindownMinutes=30, scrubPercent=8)
print(json.dumps(s))")
api_call PUT /api/v1/storage/settings "$DEF" | cut -c1-60
restarted
con 'grep -cE "spindown|scrub_percent|sync:" /boot/config/freeraid.yaml' | tail -1

echo "===== 2. app settings"
show /api/v1/apps/settings
api_call PUT /api/v1/apps/settings '{"backup":"0 5 * * 3","keep":6}' | cut -c1-80
restarted
show /api/v1/apps/settings
api_call PUT /api/v1/apps/settings '{"backup":"0 4 * * 1","keep":4}' | cut -c1-60
restarted

echo "===== 3. settings apply without a restart"
pid() { con 'systemctl show -p MainPID --value freeraidd' | tail -1 | tr -d '\r'; }
P0=$(pid)
ORIG=$(api /api/v1/storage/settings)
LIVE=$(echo "$ORIG" | python3 -c "
import sys,json; s=json.load(sys.stdin)
s.update(sync='30 2 * * 1', createPolicy='mfs', minFree='2G', spindownMinutes=10)
print(json.dumps(s))")
api_call PUT /api/v1/storage/settings "$LIVE" | cut -c1-90
sleep 2
con 'python3 -c "import os; print(\"  pool now:\", os.getxattr(\"/mnt/user/.mergerfs\",\"user.mergerfs.category.create\").decode(), os.getxattr(\"/mnt/user/.mergerfs\",\"user.mergerfs.minfreespace\").decode())"; grep -o "category.create=[a-z]*,minfreespace=[0-9A-Z]*" /run/systemd/system/mnt-user.mount; journalctl -u freeraidd -n 30 --no-pager | grep "task=sync" | tail -1 | sed "s/.*msg=//"' | tail -3
api_call PUT /api/v1/apps/settings '{"backup":"0 6 * * 2","keep":3}' | cut -c1-40
api_call PUT /api/v1/storage/settings "$ORIG" | cut -c1-40
api_call PUT /api/v1/apps/settings '{"backup":"0 4 * * 1","keep":4}' | cut -c1-40
P1=$(pid)
echo "  freeraidd pid before $P0, after $P1 ($( [ "$P0" = "$P1" ] && echo 'no restart' || echo 'RESTARTED' ))"

echo "===== 3b. HTTPS: the user's own certificate"
CT=${TMPDIR:-/tmp}/own-cert
mkdir -p "$CT"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 90 -subj "/CN=nas.example.com" \
	-addext "subjectAltName=DNS:nas.example.com" -addext "extendedKeyUsage=serverAuth" \
	-keyout "$CT/key.pem" -out "$CT/cert.pem" 2>/dev/null
BODY=$(python3 -c "import json; print(json.dumps({'cert': open('$CT/cert.pem').read(), 'key': open('$CT/key.pem').read()}))")
SELF=$(api /api/v1/system/tls | python3 -c "import sys,json; print(json.load(sys.stdin)['certificate']['fingerprint'])")
api_call PUT /api/v1/system/tls '{"cert":"junk","key":"junk"}' | cut -c1-120
api_call PUT /api/v1/system/tls "$BODY" | python3 -c "
import sys; t=sys.stdin.read(); import json; j=json.loads(t.split(' ',2)[2]); c=j['certificate']
print('  ', t.split(' ')[1], 'custom' if c['custom'] else 'self', c['names'], c['issuer'], c.get('warnings'))"
push_file "$CT/cert.pem" /root/own.pem >/dev/null
con 'python3 -c "
import ssl; served = ssl.get_server_certificate((\"127.0.0.1\", 443))
own = open(\"/root/own.pem\").read()
print(\"  served certificate is the uploaded one:\", ssl.PEM_cert_to_DER_cert(served) == ssl.PEM_cert_to_DER_cert(own))"; ls /boot/config/tls/' | tail -2
api_call DELETE /api/v1/system/tls | python3 -c "
import sys,json; t=sys.stdin.read(); c=json.loads(t.split(' ',2)[2])['certificate']; print('   back:', 'custom' if c['custom'] else 'self-signed', 'same as before' if c['fingerprint']=='$SELF' else 'DIFFERENT')"
P2=$(pid)
echo "  freeraidd pid $P2 ($( [ "$P0" = "$P2" ] && echo 'no restart' || echo 'RESTARTED' ))"

echo "===== 4. shutdown, then power on again"
api_call POST /api/v1/system/shutdown | cut -c1-80
for i in $(seq 1 40); do
	st=$(vps "(Get-VM $FR_VM).State" | tr -d '\r')
	[ "$st" = Off ] && break
	sleep 5
done
echo "  VM state after shutdown: $st (after ~$((i * 5)) s)"
vps "Start-VM $FR_VM; Start-Sleep 60" >/dev/null
for i in $(seq 1 30); do api /api/v1/health 2>/dev/null | grep -q ok && break; sleep 5; done
api /api/v1/array | python3 -c "import sys,json; a=json.load(sys.stdin); print('  array after power on:', a['state'], 'stoppedByUser' if a.get('stoppedByUser') else '')"
# The journal of the previous boot is gone (RAM OS); an unclean unmount
# shows up as XFS log recovery on this boot instead.
con 'n=$(journalctl -k -b --no-pager | grep -c "Starting recovery"); echo "  XFS log recoveries at boot: $n (0 = disks were unmounted cleanly)"' | tail -1

echo "===== cleanup: put the original config back"
push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
echo done
