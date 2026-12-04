#!/usr/bin/env bash
# VM test: real apps from the store, installed and used through the web UI in
# Chrome on the Windows host (needs Node there), and automatic updates.
#   scripts/vm/e2e-docker-ui.sh [app...]     the first one stays the longest
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
OUT=dist/vm-docker; mkdir -p "$OUT" "$FR_WSL_DIR/ui"
[ $# -gt 0 ] || set -- heimdall syncthing qbittorrent mariadb nextcloud jellyfin homeassistant firefox
IP=$(vmip | tr -d '\r')
cp scripts/vm/ui-docker.mjs "$FR_WSL_DIR/"
vps "[Console]::OutputEncoding=[Text.Encoding]::UTF8; node '$FR_WIN_DIR\\ui-docker.mjs' $IP '$FR_WIN_DIR\\ui' $*"
cp "$FR_WSL_DIR"/ui/*.png "$OUT/"

echo "== automatic update"
a() { at "$IP" "$1" "/api/v1/apps$2" "${3:-}"; }
# An older nginx under the newer one's name: what an outdated app looks like.
cat >/tmp/freeraid-tag.py <<'P'
import http.client, socket, sys, json
class C(http.client.HTTPConnection):
    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX); self.sock.connect('/run/docker.sock')
def call(m, p):
    c = C('d', timeout=300); c.request(m, p); r = c.getresponse(); b = r.read(); return r.status, b
if sys.argv[1] == 'prepare':
    print(call('POST', '/images/create?fromImage=nginx&tag=1.26-alpine')[0], call('POST', '/images/nginx:1.26-alpine/tag?repo=nginx&tag=alpine')[0])
print('nginx:alpine', json.loads(call('GET', '/images/nginx:alpine/json')[1])['Id'][7:19],
      'running', [c['ImageID'][7:19] for c in json.loads(call('GET', '/containers/json')[1]) if c['Names'] == ['/old-old-1']])
P
push_file /tmp/freeraid-tag.py /run/tag.py; rm /tmp/freeraid-tag.py
con 'python3 /run/tag.py prepare' | tail -2
a POST '' '{"name":"old","compose":"services:\n  old:\n    image: \"nginx:alpine\"\n    ports:\n      - \"8099:80\"\n    restart: unless-stopped\n"}' | cut -c1-100
sleep 20
MIN=$(con 'date -d "+2 minutes" "+%M %H"' | tail -1 | tr -d '\r')
a PUT /settings "{\"updateCheck\":\"$(echo "$MIN" | sed 's/0\([0-9]\)/\1/g') * * *\",\"autoUpdate\":true}" | cut -c1-80
sleep 200
con 'python3 /run/tag.py show; journalctl -u freeraidd --since -5min --no-pager | grep -i "update" | tail -3' | tail -4
R=$(a GET ''); echo "$R" | grep -q '"name":"old".*"state":"running"' && echo "   ok: running after the update" || echo "   FAIL: $(echo "$R" | cut -c1-500)"
a PUT /settings '{"updateCheck":"30 3 * * *","autoUpdate":false}' | cut -c1-80
for n in old "$1"; do a DELETE "/$n?data=1" | cut -c1-60; done
echo done
