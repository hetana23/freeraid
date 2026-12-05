#!/usr/bin/env bash
# VM end-to-end test of an app with an added container (docs/ko/design-docker.md §4.2):
# qbittorrent sends everything through gluetun (network_mode: service:gluetun).
#  1. the app is accepted, and reads back as two containers for the UI form
#  2. without a VPN account gluetun never connects: qbittorrent has NO
#     internet, while another container on the NAS has it (the leak check)
#  3. delete: both containers gone
# Needs internet in the VM (pulls from Docker Hub). Expects a running array.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
grep -q tls_listen <(con 'cat /boot/config/freeraid.yaml') && export FR_SCHEME=https
api_call() { # <method> <path> [json]
	vps "$(tlsok)try { \$r=Invoke-WebRequest -UseBasicParsing -Method $1 -Uri '$(vmbase)$2' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('${3:-}')); 'HTTP ' + [int]\$r.StatusCode + ' ' + \$r.Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
json_str() { python3 -c "import json,sys; print(json.dumps(sys.stdin.read()))"; }
waitup() { for i in $(seq 1 100); do api /api/v1/apps 2>/dev/null | python3 -c "import sys,json; sys.exit(0 if any(a['name']=='$1' and not a.get('op') and a['state']!='stopped' for a in json.load(sys.stdin)) else 1)" 2>/dev/null && return 0; sleep 3; done; echo "  FAIL: timeout waiting for $1"; }

COMPOSE=$(cat <<'Y' | json_str
services:
  qbittorrent:
    image: "lscr.io/linuxserver/qbittorrent:latest"
    network_mode: "service:gluetun"
    depends_on:
      - "gluetun"
    environment:
      - "PUID=${PUID}"
      - "PGID=${PGID}"
      - "TZ=${TZ}"
      - "WEBUI_PORT=8080"
    volumes:
      - "./config:/config"
    restart: unless-stopped
  gluetun:
    image: "qmcgaw/gluetun:latest"
    cap_add:
      - "NET_ADMIN"
    environment:
      - "VPN_SERVICE_PROVIDER=mullvad"
      - "VPN_TYPE=wireguard"
      - "WIREGUARD_PRIVATE_KEY=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
      - "WIREGUARD_ADDRESSES=10.64.0.2/32"
      - "TZ=${TZ}"
    ports:
      - "8080:8080"
    volumes:
      - "./gluetun:/gluetun"
    devices:
      - "/dev/net/tun:/dev/net/tun"
    restart: unless-stopped
Y
)

echo "===== 1. create qbittorrent + gluetun"
api_call POST /api/v1/apps/check "{\"name\":\"qbit\",\"compose\":$COMPOSE}" | cut -c1-400
r=$(api_call POST /api/v1/apps "{\"name\":\"qbit\",\"compose\":$COMPOSE,\"autostart\":true,\"acknowledged\":true}")
echo "${r:0:300}"
case "$r" in "HTTP 20"*) ;; *) echo "  FAIL: the app was not accepted"; exit 1 ;; esac
waitup qbit
api /api/v1/apps/qbit | python3 -c "
import sys,json
a=json.load(sys.stdin); f=a.get('forms') or []
print('  form containers:', [x['name'] for x in f], '| qbittorrent network:', f[0]['network'] if f else None, '| depends:', f[0].get('dependsOn') if f else None)
print('  ok: two containers in the form' if len(f)==2 and f[0]['network']=='service:gluetun' else '  FAIL: the form does not show both containers')"

echo "===== 2. no VPN: qbittorrent must not reach the internet"
sleep 30
con 'docker ps --format "{{.Names}} {{.Status}}" | grep qbit; q=$(docker ps -q -f name=qbittorrent | head -1); echo "  network mode: $(docker inspect -f "{{.HostConfig.NetworkMode}}" $q)"; docker exec $q curl -s -m 10 -o /dev/null -w "%{http_code}" https://www.google.com >/dev/null 2>&1 && echo "  FAIL: qbittorrent reached the internet without the VPN" || echo "  ok: qbittorrent has no internet without the VPN"; docker run --rm --pull missing alpine wget -q -T 10 -O /dev/null http://www.google.com && echo "  (another container does reach the internet)" || echo "  (note: no container reaches the internet: the check above proves nothing)"' | tail -5

echo "===== 3. delete"
api_call DELETE /api/v1/apps/qbit | cut -c1-200
sleep 10
con 'docker ps -a --format "{{.Names}}" | grep -c qbit || true' | tail -1 | sed 's/^/  containers left: /'
