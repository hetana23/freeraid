#!/usr/bin/env bash
# VM end-to-end test of the firewall and the web UI ports
# (docs/ko/design-settings.md §6), reached from the Windows host:
#  1. only running services have open ports; SSH on/off opens/closes 22
#  2. a host-network app is blocked until it declares its port
#  3. a new HTTPS port: both answer, only a confirmation through the new one
#     counts, then the old one closes; without confirmation it reverts
#  4. a range without the client is refused; "firewall off once" at the
#     console holds until the settings are saved again
# Needs internet (pulls traefik/whoami) and a running array; keeps the config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0}
tcp() { vps "\$c=New-Object Net.Sockets.TcpClient; try { if (\$c.ConnectAsync('$IP',$1).Wait(3000)) { 'open' } else { 'blocked' } } catch { 'closed' }" | tr -d '\r'; }
rules() { con 'nft list chain inet freeraid lan 2>&1 | grep -E "dport|Error" | tr -s "\t " " "' | tail -2; }
sec() { at "$IP${1:-}" GET /api/v1/system/security | sed 's/^HTTP 200 //'; }
put() { # <python edit of s>: change the settings; prints the answer
	local body
	body=$(sec "$P" | python3 -c "
import sys,json; s=json.load(sys.stdin); s={k:s[k] for k in ('firewall','allow','httpPort','httpsPort')}
$1
print(json.dumps(s))")
	at "$IP$P" PUT /api/v1/system/security "$body"
}
tok() { python3 -c "import sys,json; t=sys.stdin.read(); print((json.loads(t.split(' ',2)[2]).get('pending') or {}).get('token','') if t.startswith('HTTP 200') else '')"; }
pid() { con 'systemctl show -p MainPID --value freeraidd' | tail -1 | tr -d '\r'; }
P="" # ":port" of the web UI when it is not 443

echo "===== 0. image"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-sec.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
fi
IP=$(vmip | tr -d '\r')
PID0=$(pid)

echo "===== 1. open ports follow the services"
sec | python3 -c "import sys,json; [print('  ', 'open  ' if s['open'] else 'closed', s['name'], s['tcp'], s['udp'], '-', s['reason']) for s in json.load(sys.stdin)['services']]"
rules
echo "  from Windows: 443 $(tcp 443), 80 $(tcp 80), 22 $(tcp 22)"
rm -f "$TMP/k" "$TMP/k.pub"; ssh-keygen -q -t ed25519 -N '' -C test -f "$TMP/k"
at "$IP" PUT /api/v1/system/ssh "{\"enabled\":true,\"passwordLogin\":false,\"authorizedKeys\":\"$(cat "$TMP/k.pub")\"}" | cut -c1-60; echo
sleep 8; echo "  SSH on:  22 $(tcp 22)"
at "$IP" PUT /api/v1/system/ssh '{"enabled":false,"passwordLogin":false,"authorizedKeys":""}' | cut -c1-60; echo
sleep 8; echo "  SSH off: 22 $(tcp 22)"

echo "===== 2. host-network app"
app() { python3 -c "
import json
c='services:\n  web:\n    image: traefik/whoami\n    network_mode: host\n    command: [\"--port\", \"8123\"]\n'
if $1: c+='x-freeraid:\n  ports: [8123]\n'
print(json.dumps({'name':'hostapp','compose':c,'env':'','acknowledged':True}))"; }
at "$IP" POST /api/v1/apps "$(app False)" | cut -c1-120; echo
for i in $(seq 1 60); do at "$IP" GET /api/v1/apps | grep -q '"state":"running"' && break; sleep 3; done
sleep 6; echo "  port not declared: 8123 $(tcp 8123)"
at "$IP" PUT /api/v1/apps/hostapp "$(app True)" | cut -c1-120; echo
sleep 12; echo "  port declared:     8123 $(tcp 8123)"
at "$IP" POST /api/v1/apps/hostapp/stop | cut -c1-60; echo
sleep 20; rules
at "$IP" DELETE /api/v1/apps/hostapp?data=1 | cut -c1-60; echo

echo "===== 3. a new HTTPS port"
T=$(put "s['httpsPort']=8443" | tok)
echo "  waiting: 443 $(tcp 443), 8443 $(tcp 8443)"
echo "  confirm through the old port: $(at "$IP" POST /api/v1/system/security/confirm "{\"token\":\"$T\"}" | cut -c1-110)"
echo "  confirm through the new port: $(at "$IP:8443" POST /api/v1/system/security/confirm "{\"token\":\"$T\"}" | cut -c1-60)"
P=:8443; sleep 8
echo "  after: 443 $(tcp 443), 8443 $(tcp 8443)"
vps "\$r=[Net.HttpWebRequest]::Create('http://$IP/storage'); \$r.AllowAutoRedirect=\$false; \$x=\$r.GetResponse(); '  http redirect: ' + [int]\$x.StatusCode + ' ' + \$x.Headers['Location']"
con 'grep -E "listen" /boot/config/freeraid.yaml' | tail -2
vps "Restart-VM $FR_VM -Force; Start-Sleep 50" >/dev/null; IP=$(vmip | tr -d '\r')
for _ in $(seq 30); do [ "$(tcp 8443)" = open ] || [ "$(tcp 8443)" = True ] && break; sleep 3; done
echo "  after a restart of the machine: 443 $(tcp 443), 8443 $(tcp 8443)"
T=$(put "s['httpsPort']=9443" | tok)
echo "  unconfirmed 9443: $(tcp 9443), waiting 95 s…"; sleep 95
echo "  after the window: 9443 $(tcp 9443), 8443 $(tcp 8443)"
T=$(put "s['httpsPort']=443" | tok)
echo "  back to 443: $(at "$IP" POST /api/v1/system/security/confirm "{\"token\":\"$T\"}" | cut -c1-60)"
P=""; sleep 5

echo "===== 4. refusals; firewall off at the console"
put "s['allow']=['10.0.0.0/8']" | cut -c1-200; echo
put "s['httpsPort']=445" | cut -c1-120; echo
con 'freeraid console firewall-off && echo off-ok' | tail -1
at "$IP" PUT /api/v1/system/ssh "{\"enabled\":true,\"passwordLogin\":false,\"authorizedKeys\":\"$(cat "$TMP/k.pub")\"}" >/dev/null
sleep 10; echo "  after a service change: $(rules)"
at "$IP" PUT /api/v1/system/ssh '{"enabled":false,"passwordLogin":false,"authorizedKeys":""}' >/dev/null
put "pass" | cut -c1-60; echo
echo "  after saving the settings: $(rules | head -1)"
echo "  freeraidd pid $PID0 -> $(pid)"

push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 8; echo ok' >/dev/null
echo done
