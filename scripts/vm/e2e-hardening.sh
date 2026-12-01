#!/usr/bin/env bash
# VM end-to-end test of: HTTPS (self-signed cert, HTTP redirect), the LAN-only
# firewall, the mspmfs placement policy with a nearly full disk, the content
# file space warning, and host name / time zone / NTP settings.
# Needs a dev image and a running snapraid array (min_free 1G in the test
# config). Keeps the array config across the boot-disk update.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
put() { # <path> <json>: PUT over HTTPS, print the body or the error
	vps "$(FR_SCHEME=https tlsok)try { (Invoke-WebRequest -UseBasicParsing -Method Put -Uri 'https://$(vmip)$1' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('$2'))).Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
waitapi() { for i in $(seq 1 40); do FR_SCHEME=https api /api/v1/health 2>/dev/null | grep -q ok && return; sleep 3; done; echo "  (API not back)"; }

echo "===== 0. new dev image; array config + tls_listen"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -v 'tls_listen\|firewall\|create_policy' "$TMP/array.yaml" | sed 's/^server:$/server:\n    tls_listen: ":443"/' > "$TMP/array-tls.yaml"
vm_update_boot
push_file "$TMP/array-tls.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; ls -l /boot/config/tls/; journalctl -u freeraidd -b --no-pager | grep -m2 "TLS\|HTTPS"' | tail -4 | cut -c1-160

echo "===== 1. HTTPS"
IP=$(vmip)
vps "try { \$r=Invoke-WebRequest -UseBasicParsing -Uri 'http://$IP/storage?x=1' -MaximumRedirection 0 -ErrorAction Stop; [int]\$r.StatusCode } catch { [int]\$_.Exception.Response.StatusCode; \$_.Exception.Response.Headers['Location'] }" | sed 's/^/  http -> /'
SERVED=$(vps "\$t=New-Object Net.Sockets.TcpClient('$IP',443); \$s=New-Object Net.Security.SslStream(\$t.GetStream(),\$false,{\$true}); \$s.AuthenticateAsClient('$IP'); \$s.RemoteCertificate.GetCertHashString('SHA256'); \$t.Close()" | tail -1)
SHOWN=$(FR_SCHEME=https api /api/v1/system/tls | python3 -c "import sys,json; print(json.load(sys.stdin)['certificate']['fingerprint'].replace(':',''))")
echo "  served cert  $SERVED"
echo "  shown in UI  $SHOWN"
[ "$SERVED" = "$SHOWN" ] && echo "  fingerprints match" || echo "  FAIL: fingerprints differ"
FR_SCHEME=https api /api/v1/system/tls | python3 -c "import sys,json; c=json.load(sys.stdin)['certificate']; print('  names', c['names'], 'ips', c['ips'], 'until', c['notAfter'][:10])"
echo "  CLI on the NAS over plain HTTP (no redirect):"
con 'FREERAID_SERVER=http://127.0.0.1 freeraid status 2>&1 | head -1' | tail -1

echo "===== 2. firewall"
con 'nft list table inet freeraid | grep -E "policy|elements|dport" | head -6' | tail -6
echo "  from Windows (172.x, allowed): $(FR_SCHEME=https api /api/v1/health | head -c 40)"
con "sed -i 's/^server:\$/server:\n    firewall_allow: [\"10.99.0.0\/16\"]/' /boot/config/freeraid.yaml; systemctl restart freeraidd; sleep 8; nft list table inet freeraid | grep elements" | tail -1
echo "  from Windows (now NOT allowed):"
vps "try { Invoke-WebRequest -UseBasicParsing -Uri 'http://$IP/api/v1/health' -TimeoutSec 6 | Out-Null; 'reachable (FAIL)' } catch { 'blocked: ' + \$_.Exception.Message }" | head -1 | cut -c1-90
con "sed -i '/firewall_allow/d' /boot/config/freeraid.yaml; systemctl restart freeraidd; sleep 8; echo restored" | tail -1
echo "  from Windows again: $(FR_SCHEME=https api /api/v1/health | head -c 40)"

echo "===== 3. mspmfs: a folder on a nearly full disk keeps working; content space warning"
con 'grep -o "category.create=[a-z]*" /run/systemd/system/mnt-user.mount; mkdir -p /mnt/disk1/filltest && F=$(( $(df --output=avail -B1 /mnt/disk1 | tail -1) - 300*1024*1024 )) && fallocate -l $F /mnt/disk1/filltest/ballast && df -h --output=target,avail /mnt/disk1 | tail -1' | tail -2
con 'head -c 100M /dev/urandom > /mnt/user/filltest/new.bin && echo "  write into the folder: ok" || echo "  write into the folder: FAILED"; ls /mnt/disk*/filltest/new.bin 2>/dev/null | sed "s/^/  landed on /"'
FR_SCHEME=https apipost /api/v1/storage/refresh >/dev/null 2>&1; sleep 2
FR_SCHEME=https api /api/v1/array | python3 -c "import sys,json; [print('  problem:', p[:120]) for p in json.load(sys.stdin)['problems'] if 'content' in p or '쓸 수 없습니다' in p]"
con 'rm -rf /mnt/disk*/filltest; echo cleaned' | tail -1

echo "===== 4. name, time zone, NTP"
FR_SCHEME=https api /api/v1/system/settings; echo
put /api/v1/system/settings '{"hostname":"Bad Name","timezone":"UTC","ntpServers":[]}'; echo
put /api/v1/system/settings '{"hostname":"testnas","timezone":"Asia/Seoul","ntpServers":["time.cloudflare.com"]}' | cut -c1-160; echo
sleep 6; waitapi
con 'hostname; readlink /etc/localtime; date +"%Z %z"; cat /etc/systemd/timesyncd.conf.d/freeraid.conf | tail -1; timedatectl show -p NTPSynchronized --value' | tail -5
FR_SCHEME=https api /api/v1/system/tls | python3 -c "import sys,json; print('  cert names now', json.load(sys.stdin)['certificate']['names'])"
FR_SCHEME=https api /api/v1/system/settings; echo
echo "  restore the name (keep the zone)"
put /api/v1/system/settings '{"hostname":"freeraid","timezone":"Asia/Seoul","ntpServers":[]}' | cut -c1-120; echo
echo done
