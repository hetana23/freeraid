#!/usr/bin/env bash
# VM end-to-end test of virtual machines (docs/ko/design-vms.md), nested in
# the Hyper-V test VM (needs ExposeVirtualizationExtensions):
#  1. upload an ISO, create and start a VM (Alpine Linux), look at its screen
#  2. the guest gets an address, reaches the NAS and the internet (also with
#     Docker running)
#  3. the web console answers; freeraidd restarting leaves the VM running
#  4. array stop shuts it down; array start boots it again (autostart)
#  5. refusals and delete
# dist/iso/alpine-virt-*.iso must be there. Keeps the array config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0}
ISO=$(ls dist/iso/alpine-virt-*.iso 2>/dev/null | tail -1)
[ -n "$ISO" ] || { echo "FAIL: no Alpine ISO in dist/iso"; exit 1; }
SHOTS=dist/vm-shots; mkdir -p "$SHOTS"
list() { at "$IP" GET /api/v1/vms | sed 's/^HTTP 200 //' | python3 -c "
import sys,json
for v in json.load(sys.stdin): print('   vm:', v['name'], v['state'], v['mac'], (v.get('error') or '')[:200])"; }
shot() { con "python3 /root/k.py guest shot /run/freeraid/vms/guest/s.png" | tail -1; pull_file /run/freeraid/vms/guest/s.png "$SHOTS/$1.png"; echo "   screen: $SHOTS/$1.png"; }
key() { con "python3 /root/k.py guest type '$1'" >/dev/null; }
plan() { local id; id=$(at "$IP" POST /api/v1/storage/plans "{\"op\":\"$1\",\"params\":{}}" | sed 's/^HTTP 200 //' | json_get id)
	at "$IP" POST "/api/v1/storage/plans/$id/apply" '{"acknowledged":true}' >/dev/null
	for i in $(seq 1 70); do sleep 3; at "$IP" GET /api/v1/jobs | sed 's/^HTTP 200 //' | python3 -c "import sys,json; j=json.load(sys.stdin)[0]; print('   job:', j['kind'], j['state'], j.get('error') or ''); sys.exit(j['state']=='running')" > "$TMP/job" && break; done; cat "$TMP/job"; }

echo "===== 0. image"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-vm.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
fi
push_file scripts/vm/guestkeys.py /root/k.py
IP=$(vmip | tr -d '\r')

echo "===== 1. upload, create, start"
cp "$ISO" "$FR_WSL_DIR/alpine.iso"
vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.UploadFile('https://$IP/api/v1/isos/alpine.iso','PUT','$FR_WIN_DIR\\alpine.iso') | Out-Null; 'uploaded'"
at "$IP" GET /api/v1/isos; echo
at "$IP" POST /api/v1/vms '{"name":"guest","os":"linux","cpus":2,"memoryMB":512,"diskGB":4,"iso":"alpine.iso","autostart":true}' | cut -c1-160; echo
at "$IP" POST /api/v1/vms/guest/start | cut -c1-300; echo
list
con 'ls -la /mnt/disk1/system/domains/guest | tail -n +2; ps -o user,nlwp,args -C qemu-system-x86_64 | cut -c1-80; ls -la /dev/vhost-net; lsof -p $(pidof qemu-system-x86_64) 2>/dev/null | grep -c vhost' | tail -9
sleep 45; shot vm-boot

echo "===== 2. the guest's network"
key 'root\n'; sleep 3
key 'ip link set eth0 up; udhcpc -q -i eth0; ping -c 2 1.1.1.1; nc -w 2 10.213.77.1 445 && echo smb; nslookup example.com | tail -3\n'
sleep 25; shot vm-net
con 'networkctl status vmbr0 --no-pager | grep -iE "offered|address|state" ; nft list chain inet freeraid input | grep -c vmbr0; sysctl net.ipv4.ip_forward' | tail -6
at "$IP" POST /api/v1/apps '{"name":"whoami","compose":"services:\n  web:\n    image: traefik/whoami\n    ports: [\"8081:80\"]\n","env":""}' | cut -c1-100; echo
for i in $(seq 1 40); do at "$IP" GET /api/v1/apps | grep -q '"state":"running"' && break; sleep 3; done
key 'clear; ping -c 2 1.1.1.1\n'; sleep 8; shot vm-net-docker
con 'iptables -S FORWARD 2>/dev/null | head -1' | tail -1
at "$IP" DELETE '/api/v1/apps/whoami?data=1' | cut -c1-40; echo

echo "===== 3. web console; daemon restart"
con 'python3 -c "
import socket
s=socket.create_connection((\"127.0.0.1\",80)); s.settimeout(5)
s.sendall(b\"GET /api/v1/vms/guest/console HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n\")
d=s.recv(400)
while b\"RFB\" not in d: d+=s.recv(400)
print(d.split(b\"\r\n\")[0], d[-12:])"; P=$(pidof qemu-system-x86_64); systemctl restart freeraidd; sleep 12; echo "qemu pid $P -> $(pidof qemu-system-x86_64)"' | tail -2
list

echo "===== 4. array stop and start"
plan stop
con 'echo "qemu running: $(pidof qemu-system-x86_64 | wc -w)"' | tail -1
plan start
sleep 10; list

echo "===== 5. refusals, delete"
at "$IP" DELETE /api/v1/vms/guest | cut -c1-120; echo
at "$IP" POST /api/v1/vms '{"name":"big","os":"linux","cpus":1,"memoryMB":65536,"diskGB":1}' | cut -c1-60; echo
at "$IP" POST /api/v1/vms/big/start | cut -c1-200; echo
at "$IP" POST '/api/v1/vms/guest/stop?force=1' | cut -c1-40; echo
sleep 3
at "$IP" DELETE '/api/v1/vms/guest?disk=1' | cut -c1-60; echo
at "$IP" DELETE '/api/v1/vms/big?disk=1' | cut -c1-60; echo
at "$IP" DELETE /api/v1/isos/alpine.iso | cut -c1-40; echo
con 'ls /mnt/disk1/system/domains /boot/config/vms | tr "\n" " "; echo' | tail -1
list; rm -f "$FR_WSL_DIR/alpine.iso"
echo done
