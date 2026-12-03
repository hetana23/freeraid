#!/usr/bin/env bash
# VM check of the log viewer and Wake-on-LAN (the booted image, no rebuild).
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
IP=$(vmip | tr -d '\r')
for s in errors freeraid shares apps vms network kernel all; do
	at "$IP" GET "/api/v1/system/logs?source=$s" | sed 's/^HTTP 200 //' | python3 -c "
import sys,json
t=sys.stdin.read()
try: l=json.loads(t)['log'].strip().splitlines(); print('   $s:', len(l), 'lines |', (l[-1] if l else '')[:110])
except Exception: print('   $s:', t[:200])"
done
at "$IP" GET '/api/v1/system/logs?source=-f' | cut -c1-80; echo
at "$IP" GET /api/v1/system/wake; echo
at "$IP" PUT /api/v1/system/wake '{"enabled":true}'; echo
con 'grep -c wake_on_lan /boot/config/freeraid.yaml' | tail -1
at "$IP" PUT /api/v1/system/wake '{"enabled":false}' >/dev/null
echo done
