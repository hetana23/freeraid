#!/usr/bin/env bash
# VM end-to-end test: a guest on the LAN bridge and performance mode.
#  1. bridge on (confirm as for any network change): the NAS stays reachable,
#     also after a reboot
#  2. a guest gets its address from the LAN and answers the Windows host;
#     its vCPUs have their own cores
#  3. too many cores: refused; bridge off: device gone, guest refused
# Needs 4 vCPUs, nested virtualization and MAC spoofing (set below).
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0}
ISO=$(ls dist/iso/alpine-virt-*.iso | tail -1)
SHOTS=dist/vm-shots; mkdir -p "$SHOTS"
up() { for i in $(seq 1 40); do IP=$(vmip | tr -d '\r'); [ -n "$IP" ] && at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && return; sleep 3; done; echo "  (no answer)"; }
bridge() { # <true|false>: change and confirm
	local t; t=$(at "$IP" PUT /api/v1/system/network "{\"mac\":\"$MAC\",\"mode\":\"dhcp\",\"bridge\":$1}" | pending_token)
	echo "  before: $IP"; sleep 12; up
	echo "  after:  $IP  confirm: $(at "$IP" POST /api/v1/system/network/confirm "{\"token\":\"$t\"}" | cut -c1-60)"; }
key() { con "python3 /root/k.py guest type '$1'" >/dev/null; }

echo "===== 0. image"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: no array config"; exit 1; }
vps "Stop-VM $FR_VM -TurnOff -Force; Set-VMProcessor $FR_VM -Count 4 -ExposeVirtualizationExtensions \$true; Get-VMNetworkAdapter -VMName $FR_VM | Set-VMNetworkAdapter -MacAddressSpoofing On" >/dev/null
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-vm2.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
else
	vps "Start-VM $FR_VM; Start-Sleep 60" >/dev/null
fi
up
MAC=$(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "import sys,json; print(json.load(sys.stdin)['links'][0]['mac'])")

echo "===== 1. bridge on, reboot"
bridge true
status "$IP"
vps "Restart-VM $FR_VM -Force; Start-Sleep 60" >/dev/null; up
echo "  after reboot: $IP"; status "$IP"
con 'ip -br addr | grep -v "^lo"; ls /run/systemd/network; systemd-analyze | head -1' | tail -8

echo "===== 2. guest on the LAN, performance mode"
push_file scripts/vm/guestkeys.py /root/k.py
BR=$(at "$IP" GET /api/v1/system/network | sed 's/^HTTP 200 //' | python3 -c "import sys,json; print(json.load(sys.stdin)['links'][0]['bridge'])")
cp "$ISO" "$FR_WSL_DIR/alpine.iso"
vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.UploadFile('https://$IP/api/v1/isos/alpine.iso','PUT','$FR_WIN_DIR\\alpine.iso') | Out-Null; 'uploaded'"
vm() { echo "{\"name\":\"guest\",\"os\":\"linux\",\"cpus\":$1,\"memoryMB\":512,\"diskGB\":2,\"iso\":\"alpine.iso\",\"performance\":true,\"network\":\"$BR\"}"; }
at "$IP" POST /api/v1/vms "$(vm 2)" | cut -c1-120; echo
at "$IP" POST /api/v1/vms/guest/start | cut -c1-300; echo
cat > "$TMP/pins.py" <<'PY'
import os, collections
p = os.popen('pidof qemu-system-x86_64').read().strip()
c = collections.Counter()
for t in os.listdir(f'/proc/{p}/task'):
    n = open(f'/proc/{p}/task/{t}/comm').read().strip()
    c['vCPU %s' % sorted(os.sched_getaffinity(int(t))) if 'KVM' in n else 'other %s' % sorted(os.sched_getaffinity(int(t)))] += 1
print('   threads:', dict(c), '| siblings:', [open(f'/sys/devices/system/cpu/cpu{i}/topology/thread_siblings_list').read().strip() for i in range(os.cpu_count())])
print('   locked:', [l.split()[1] for l in open(f'/proc/{p}/status') if l.startswith('VmLck')], 'kB')
PY
push_file "$TMP/pins.py" /root/pins.py >/dev/null; con 'python3 /root/pins.py' | tail -2
sleep 40
key 'root\n'; sleep 3; key 'ip link set eth0 up; udhcpc -q -i eth0; ip -4 -o addr show eth0\n'; sleep 12
con 'python3 /root/k.py guest shot /run/freeraid/vms/guest/s.png' >/dev/null; pull_file /run/freeraid/vms/guest/s.png "$SHOTS/vm-lan.png"
GMAC=$(at "$IP" GET /api/v1/vms | sed 's/^HTTP 200 //' | python3 -c "import sys,json; print(json.load(sys.stdin)[0]['mac'].replace(':','-').upper())")
vps "\$n=Get-NetNeighbor -LinkLayerAddress '$GMAC' -AddressFamily IPv4 -ErrorAction SilentlyContinue | Select-Object -First 1; if (\$n) { '  guest at ' + \$n.IPAddress + ', ping from Windows: ' + (Test-Connection \$n.IPAddress -Count 2 -Quiet) } else { '  guest not seen on the LAN' }"

echo "===== 3. refusals; bridge off"
at "$IP" POST '/api/v1/vms/guest/stop?force=1' | cut -c1-30; echo; sleep 3
at "$IP" PUT /api/v1/vms/guest "$(vm 4)" | cut -c1-60; echo
at "$IP" POST /api/v1/vms/guest/start | cut -c1-260; echo
at "$IP" PUT /api/v1/vms/guest "$(vm 2)" | cut -c1-60; echo
bridge false
con 'ip -br addr | grep -v "^lo"; ls /run/systemd/network' | tail -4
at "$IP" POST /api/v1/vms/guest/start | cut -c1-260; echo
at "$IP" DELETE '/api/v1/vms/guest?disk=1' | cut -c1-30; echo
con 'ip -br link | grep -cE "^(lan|vm)"' | tail -1
at "$IP" DELETE /api/v1/isos/alpine.iso | cut -c1-30; echo
rm -f "$FR_WSL_DIR/alpine.iso"
echo done
