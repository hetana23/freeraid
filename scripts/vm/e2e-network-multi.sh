#!/usr/bin/env bash
# VM end-to-end test with two network ports (docs/ko/design-settings.md §5):
#  1. hot-add a second adapter: two cards, a warning (both got the same
#     subnet by DHCP)
#  2. port 2 into port 1's subnet: refused
#  3. port 2 static in another subnet, confirmed in place through port 1
#  4. reboot: port 2 still static; boot does not wait for every port
#  5. port 2 unplugged + reboot: boot does not hang, the UI answers
#  6. cleanup: console reset, remove the adapter
# Expects a running VM on Hyper-V's Default Switch; keeps the config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
SKIP_BUILD=${SKIP_BUILD:-0}
TMP=${TMPDIR:-/tmp}
NIC2=freeraid-nic2
source scripts/vm/netlib.sh
# The VM has two adapters here: follow port 1 (IPv4).
vmip() { vps "(Get-VMNetworkAdapter -VMName $FR_VM | Where-Object Name -ne '$NIC2').IPAddresses | Where-Object { \$_ -notmatch ':' } | Select-Object -First 1"; }
token() { python3 -c "import sys,json; t=sys.stdin.read(); print(json.loads(t.split(' ',2)[2]).get('token','') if t.startswith('HTTP 20') and 'token' in t else '')"; }
bootinfo() { con 'systemd-analyze | head -1; systemctl show -p ActiveEnterTimestampMonotonic -p InactiveExitTimestampMonotonic systemd-networkd-wait-online.service | tr "\n" " "; echo' | tail -2; }

echo "===== 0. image"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-net2.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
fi
IP=$(vmip | tr -d '\r')

echo "===== 1. second adapter"
vps "Get-VMNetworkAdapter -VMName $FR_VM | Where-Object Name -eq '$NIC2' | Remove-VMNetworkAdapter; Add-VMNetworkAdapter -VMName $FR_VM -Name $NIC2 -SwitchName 'Default Switch'; Start-Sleep 25" >/dev/null
at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json; s=json.load(sys.stdin)
for l in s['links']: print('  ', l['name'], l['mac'], l['addrs'], l['gateway'])
for w in s.get('warnings') or []: print('   warning:', w[:120])"
read -r MAC2 < <(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json; ls=json.load(sys.stdin)['links']
print([l['mac'] for l in ls if not any(a.startswith('$IP/') for a in l['addrs'])][0])")
SUB=$(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json,ipaddress; ls=json.load(sys.stdin)['links']
a=[x for l in ls for x in l['addrs'] if x.startswith('$IP/')][0]; n=ipaddress.ip_interface(a).network
print([h for h in n.hosts() if int(h)&0xff==210][0], n.prefixlen)")
echo "  port 2: $MAC2"

echo "===== 2. port 2 into port 1's subnet: refused"
set -- $SUB
at "$IP" PUT /api/v1/system/network "{\"mac\":\"$MAC2\",\"mode\":\"static\",\"address\":\"$1/$2\",\"dns\":[\"1.1.1.1\"]}" | cut -c1-200

echo "===== 3. port 2 static in another subnet, confirmed through port 1"
R=$(at "$IP" PUT /api/v1/system/network "{\"mac\":\"$MAC2\",\"mode\":\"static\",\"address\":\"10.88.0.10/24\",\"dns\":[\"1.1.1.1\"]}")
echo "$R" | cut -c1-260
T=$(echo "$R" | token)
sleep 10
echo "  port 1 before $IP, after $(vmip | tr -d '\r') (must be the same)"
echo "  confirm at port 1 ($IP): $(at "$IP" POST /api/v1/system/network/confirm "{\"token\":\"$T\"}" | cut -c1-40)"
status "$IP"
con 'ip -4 -br addr show | grep -v "^lo"; ip route | grep default' | tail -4

echo "===== 4. reboot: port 2 still static, no wait for every port"
vps "Restart-VM $FR_VM -Force; Start-Sleep 70" >/dev/null
IP=$(vmip | tr -d '\r')
for i in $(seq 1 20); do at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && break; sleep 5; IP=$(vmip | tr -d '\r'); done
status "$IP"
bootinfo

echo "===== 5. port 2 unplugged, reboot: boot does not hang"
vps "Get-VMNetworkAdapter -VMName $FR_VM | Where-Object Name -eq '$NIC2' | Disconnect-VMNetworkAdapter; Restart-VM $FR_VM -Force; Start-Sleep 70" >/dev/null
IP=$(vmip | tr -d '\r')
for i in $(seq 1 20); do at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && break; sleep 5; IP=$(vmip | tr -d '\r'); done
echo "  UI: $(at "$IP" GET /api/v1/health | cut -c1-40)"
status "$IP"
bootinfo

echo "===== 6. cleanup"
con 'freeraid console reset-network && echo reset-ok' | tail -1
vps "Get-VMNetworkAdapter -VMName $FR_VM | Where-Object Name -eq '$NIC2' | Remove-VMNetworkAdapter" >/dev/null
for i in $(seq 1 20); do sleep 3; IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && break; done
status "$IP"
echo done
