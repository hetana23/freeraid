#!/usr/bin/env bash
# VM test of joining two network ports: same address as before, survives
# unplugging either cable and a restart, and comes apart again.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
NIC2=freeraid-nic2
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	make image-dev >"$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -5 "$T/build.log"; exit 1; }
	vm_update_boot
	push_file "$T/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
fi
IP=$(vmip | tr -d '\r')
nic() { vps "Get-VMNetworkAdapter -VMName $FR_VM | Where-Object Name $1 '$NIC2' | $2" >/dev/null; }
# Hyper-V's switch gives a new address on every new lease: read it on the console.
follow() { local n; n=$(con 'ip -4 -o addr show scope global; echo end' | grep -E 'inet ' | grep -vE 'docker|br-|vmbr' | head -1 | grep -oE 'inet [0-9.]+' | cut -c6-); [ -n "$n" ] && IP=$n; }
up() { for i in 1 2 3 4 5 6; do at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && { echo "   $1: answers at $IP"; return; }; sleep 3; done; echo "   FAIL $1: no answer at $IP"; }
state() { con 'ip -4 -br addr | grep -v "^lo"; grep -h "Currently Active\|Slave Interface" /proc/net/bonding/* 2>/dev/null; ls /run/systemd/network; echo end' | grep -v '^###\|^end'; }
apply() { # <json>: apply and confirm at the same address
	local r t; r=$(at "$IP" PUT /api/v1/system/network "$1"); t=$(echo "$r" | pending_token)
	[ -n "$t" ] || { echo "   FAIL: $r" | cut -c1-200; return; }
	sleep 12; follow; echo "   confirm at $IP: $(at "$IP" POST /api/v1/system/network/confirm "{\"token\":\"$t\"}" | cut -c1-60)"
}
echo "== second port"
nic -eq Remove-VMNetworkAdapter
vps "Add-VMNetworkAdapter -VMName $FR_VM -Name $NIC2 -SwitchName 'Default Switch'; Set-VMNetworkAdapter -VMName $FR_VM -Name $NIC2 -MacAddressSpoofing On; Start-Sleep 25" >/dev/null
status "$IP"
read -r M1 M2 < <(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json; ls=json.load(sys.stdin)['links']
a=[l['mac'] for l in ls if any(x.startswith('$IP/') for x in l['addrs'])]; print(a[0], [l['mac'] for l in ls if l['mac']!=a[0]][0])")
echo "== join port 2 to port 1 ($M1 + $M2)"
apply "{\"mac\":\"$M2\",\"mode\":\"dhcp\",\"bond\":\"$M1\"}"
status "$IP"; state
echo "== unplug port 1, then port 2"
nic -ne Disconnect-VMNetworkAdapter; sleep 4; up "only port 2"
nic -ne "Connect-VMNetworkAdapter -SwitchName 'Default Switch'"; sleep 8
nic -eq Disconnect-VMNetworkAdapter; sleep 4; up "only port 1"
nic -eq "Connect-VMNetworkAdapter -SwitchName 'Default Switch'"; sleep 4; up "both"
echo "== restart"
con 'systemctl reboot' >/dev/null 2>&1; sleep 80
follow; up "after restart"; state
echo "== apart again"
apply "{\"mac\":\"$M2\",\"mode\":\"dhcp\"}"
up "apart"; status "$IP"; state
echo "== cleanup"
con 'freeraid console reset-network && echo reset-ok' | tail -1
nic -eq Remove-VMNetworkAdapter; sleep 10; IP=$(vmip | tr -d '\r'); up "one port"
echo done
