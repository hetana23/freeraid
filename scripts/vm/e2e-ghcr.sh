#!/usr/bin/env bash
# VM test: an app from ghcr.io (GitHub's registry) — pull, run, update check,
# and the login for private images. A real private image needs a real token:
# that is for the user. Needs a running array and the internet.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	pull_file /boot/config/freeraid.yaml "$T/array.yaml"
	make image-dev >"$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -5 "$T/build.log"; exit 1; }
	vm_update_boot
	push_file "$T/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
fi
IP=$(vmip | tr -d '\r')
a() { at "$IP" "$1" "/api/v1/apps$2" "${3:-}"; }
l() { at "$IP" "$1" /api/v1/system/github-login "${2:-}" | cut -c1-250; }
wait_for() { for i in $(seq 1 45); do sleep 4; S=$(a GET ''); echo "$S" | grep -q "$1" && { echo "   ok: $2"; return; }; done; echo "   FAIL: $2: $(echo "$S" | cut -c1-500)"; }
echo "== a wrong token is refused by GitHub"; R=$(l PUT '{"token":"ghp_wrong"}'); echo "   $R"
echo "$R" | grep -q 409 || echo "   FAIL: not refused"
echo "== docker-compose uses the saved login (a wrong one is refused by ghcr.io)"
echo '{"auths":{"ghcr.io":{"auth":"b2N0bzpiYWQ="}}}' > "$T/config.json"
con 'mkdir -p /boot/config/docker; docker-compose version' | tail -1
push_file "$T/config.json" /boot/config/docker/config.json
l GET
a POST '' '{"name":"ghcrtest","compose":"services:\n  web:\n    image: ghcr.io/traefik/whoami:latest\n    ports:\n      - \"8089:80\"\n"}' | cut -c1-200
wait_for 'GitHub' 'the error says what to do'
echo "== log out, then the public image works"; l DELETE; l GET
a POST /ghcrtest/start | cut -c1-100
wait_for '"state":"running"' running
vps "try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 8 -Uri 'http://$IP:8089/').Content.Split([char]10)[0] } catch { 'FAIL: ' + \$_.Exception.Message }"
echo "== update check (asks ghcr.io)"; R=$(a POST /check-updates); echo "$R" | cut -c1-200
echo "$R" | grep -qE 'HTTP 20' || echo "   FAIL: update check"
con 'ls -A /boot/config/docker; echo "token in logs: $(journalctl -b | grep -c ghp_wrong)"' | tail -2
a DELETE /ghcrtest | cut -c1-80
echo done
