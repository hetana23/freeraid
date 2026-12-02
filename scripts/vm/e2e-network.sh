#!/usr/bin/env bash
# VM end-to-end test of network settings (docs/ko/design-settings.md §4–5):
#  1. status; boot units; what the monitor (tty1) shows
#  2. a wrong address (another subnet): the VM drops off the network, then
#     comes back by itself after the confirmation window; nothing saved
#  3. a static address in the right subnet, confirmed from the new address:
#     saved, and still static after a reboot (rendered before networkd)
#  4. DHCP with own DNS servers, confirmed in place (same address)
#  5. console recovery: `freeraid console reset-network` back to DHCP
# Expects a running VM on Hyper-V's Default Switch (DHCP); keeps the config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
LOG_ECHO=$TMP/net-apply.txt # apply answers (tee to /dev/stderr would truncate a redirected log)
: > "$LOG_ECHO"
SKIP_BUILD=${SKIP_BUILD:-0}

source scripts/vm/netlib.sh

echo "===== 0. new image, same config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend:' "$TMP/array.yaml" || { echo "FAIL: could not read the config"; exit 1; }
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-net.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build (see $TMP/build-net.log)"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
fi
IP=$(vmip | tr -d '\r')
echo "  DHCP address: $IP"

echo "===== 1. status, boot units, the monitor"
status "$IP"
read -r MAC CIDR GW < <(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json; l=json.load(sys.stdin)['links'][0]; print(l['mac'], [a for a in l['addrs'] if ':' not in a][0], l['gateway'])")
PFX=${CIDR#*/}
con 'systemctl is-active freeraid-net.service freeraid-console.service | tr "\n" " "; systemctl is-active getty@tty1.service; echo; cat /dev/vcs1 | fold -w 160 | tr -s " " | grep -v "^ *$" | head -16' | tail -15

echo "===== 2. a wrong address: drops off, comes back by itself"
T=$(at "$IP" PUT /api/v1/system/network "{\"mac\":\"$MAC\",\"mode\":\"static\",\"address\":\"10.99.99.50/24\",\"gateway\":\"10.99.99.1\",\"dns\":[\"10.99.99.1\"]}" | tee -a "$LOG_ECHO" | pending_token)
[ -n "$T" ] || { echo "FAIL: apply refused"; exit 1; }
sleep 12
echo "  old address after 12 s: $(at "$IP" GET /api/v1/health | cut -c1-40)"
con 'ip -4 -br addr show | grep -v "^lo"; ls /run/systemd/network/' | tail -3
echo "  waiting for the revert (90 s window)…"
sleep 90
# Hyper-V's Default Switch hands out a new DHCP address each time (a home
# router keeps the lease per MAC): follow the VM's address.
for i in $(seq 1 30); do IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && break; sleep 3; done
echo "  back after the window at $IP: $(at "$IP" GET /api/v1/health | cut -c1-40)"
read -r CIDR GW < <(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "
import sys,json; l=json.load(sys.stdin)['links'][0]; print([a for a in l['addrs'] if ':' not in a][0], l['gateway'])")
PFX=${CIDR#*/}
at "$IP" POST /api/v1/system/network/confirm "{\"token\":\"$T\"}" | cut -c1-120
con 'grep -c "network:" /boot/config/freeraid.yaml; ls /run/systemd/network/ | wc -l' | tail -2
at "$IP" GET /api/v1/notifications | sed 's/^HTTP 200 //' | python3 -c "import sys,json; [print('   event:', e.get('title'), '-', e['message'][:70]) for e in json.load(sys.stdin)[:2]]" 2>/dev/null

echo "===== 3. a static address in the right subnet, confirmed from it"
NEW=$(python3 -c "
import ipaddress; n=ipaddress.ip_interface('$CIDR'); net=n.network
c=[h for h in net.hosts() if int(h) & 0xff == 200 and h != n.ip][0]; print(c)")
echo "  new address: $NEW/$PFX (gateway $GW)"
T=$(at "$IP" PUT /api/v1/system/network "{\"mac\":\"$MAC\",\"mode\":\"static\",\"address\":\"$NEW/$PFX\",\"gateway\":\"$GW\",\"dns\":[\"$GW\",\"1.1.1.1\"]}" | pending_token)
sleep 8
echo "  pending at the new address: $(at "$NEW" GET "/api/v1/system/network/pending?token=$T" | cut -c1-80)"
echo "  wrong token: $(at "$NEW" POST /api/v1/system/network/confirm '{"token":"0000"}' | cut -c1-60)"
echo "  confirm: $(at "$NEW" POST /api/v1/system/network/confirm "{\"token\":\"$T\"}" | cut -c1-40)"
con 'sed -n "/network:/,/^[a-z]/p" /boot/config/freeraid.yaml | head -10' | tail -10
echo "  reboot…"
vps "Restart-VM $FR_VM -Force; Start-Sleep 75" >/dev/null
for i in $(seq 1 20); do at "$NEW" GET /api/v1/health | grep -q 'HTTP 200' && break; sleep 5; done
echo "  after reboot, $NEW: $(at "$NEW" GET /api/v1/health | cut -c1-40)"
status "$NEW"
con 'cat /run/systemd/network/10-freeraid-*.network | grep -E "Address|Gateway|DNS"; resolvectl dns | head -3' | tail -6

echo "===== 4. back to DHCP with own DNS, confirmed in place"
T=$(at "$NEW" PUT /api/v1/system/network "{\"mac\":\"$MAC\",\"mode\":\"dhcp\",\"dns\":[\"9.9.9.9\"]}" | tee -a "$LOG_ECHO" | pending_token)
for i in $(seq 1 20); do sleep 3; IP2=$(vmip | tr -d '\r'); [ "$IP2" != "$NEW" ] && at "$IP2" GET /api/v1/health | grep -q 'HTTP 200' && break; done
echo "  DHCP address now: $IP2"
echo "  confirm: $(at "$IP2" POST /api/v1/system/network/confirm "{\"token\":\"$T\"}" | cut -c1-40)"
status "$IP2"

echo "===== 5. console recovery: back to plain DHCP"
con 'freeraid console reset-network && echo reset-ok; sleep 8; grep -c "network:" /boot/config/freeraid.yaml; ls /run/systemd/network/ | wc -l; ip -4 -br addr show | grep -v "^lo"' | tail -4
for i in $(seq 1 20); do sleep 3; IP3=$(vmip | tr -d '\r'); at "$IP3" GET /api/v1/health | grep -q 'HTTP 200' && break; done
status "$IP3"
echo "  apply answers:"; sed "s/^/    /" "$LOG_ECHO" | cut -c1-200
echo done
