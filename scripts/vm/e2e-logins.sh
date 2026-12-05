#!/usr/bin/env bash
# VM test: sign-ins are recorded, and warnings survive a hard power-off.
# Needs a dev image with a running array; sets an admin password for a moment.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
check() { [[ "$2" == *"$3"* ]] && echo "  ok: $1" || echo "  FAIL: $1: got '${2:0:300}', expected '$3'"; }
up() { for _ in $(seq 40); do IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/array 2>/dev/null | grep -q '"state":"started"' && return; sleep 4; done; echo "  FAIL: array not up"; }
# It talks HTTPS, as an installed NAS does; create leaves the VM on HTTP only.
T=${TMPDIR:-/tmp}/logins.yaml; pull_file /boot/config/freeraid.yaml "$T"
scripts/vm/tls-on.py "$T" | grep -q on && { push_file "$T" /boot/config/freeraid.yaml; con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null; }
up
PW=$(head -c 12 /dev/urandom | base64 | tr -dc 'a-zA-Z0-9')x1
con 'cp -a /boot/config/admin.hash /boot/e2e-admin.hash 2>/dev/null; rm -f /boot/config/admin.hash; systemctl restart freeraidd; sleep 8; echo ok' >/dev/null; up
at "$IP" POST /api/v1/auth/setup "{\"username\":\"tester\",\"password\":\"$PW\"}" | head -c 8; echo
for i in 1 2 3 4 5; do at "$IP" POST /api/v1/auth/login '{"username":"tester","password":"wrong-one"}' | head -c 8 >/dev/null; done
L=$(at "$IP" GET /api/v1/auth/logins)
check "five wrong passwords in one line" "$L" '"ok":false,"count":5'
check "notification" "$(at "$IP" GET /api/v1/notifications)" "로그인 실패 반복"
sleep 32 # the lock
at "$IP" POST /api/v1/auth/login "{\"username\":\"tester\",\"password\":\"$PW\"}" | head -c 8; echo
check "sign-in" "$(at "$IP" GET /api/v1/auth/logins)" '"via":"web","ok":true'
con 'logger -p kern.warning -t e2e "a warning to keep"; logger -p kern.err -t e2e "an error to keep"' >/dev/null
sleep 70
vps "Stop-VM $FR_VM -TurnOff -Force; Start-Sleep 2; Start-VM $FR_VM" >/dev/null; sleep 45; up
S=$(at "$IP" GET '/api/v1/system/logs?source=saved')
check "the error survives a power cut" "$S" "an error to keep"
check "so does the warning before it" "$S" "a warning to keep"
check "start of the machine" "$S" "서버가 켜졌습니다"
check "sign-ins survive" "$(at "$IP" GET /api/v1/auth/logins)" '"count":5'
con 'if [ -f /boot/e2e-admin.hash ]; then mv /boot/e2e-admin.hash /boot/config/admin.hash; else rm -f /boot/config/admin.hash; fi; systemctl restart freeraidd; echo ok' >/dev/null
echo done
