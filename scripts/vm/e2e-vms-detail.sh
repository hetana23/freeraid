#!/usr/bin/env bash
# VM test of the detailed VM settings (docs/ko/design-vms.md §6), nested in
# the Hyper-V test VM like e2e-vms.sh:
#  1. the form's options: cores, shares, whole disks, virtiofs
#  2. an old-style PC: i440FX + SeaBIOS + EHCI + VGA + HD audio, emulated
#     CPU pinned by hand, SATA first disk, SCSI qcow2 and USB extra disks,
#     e1000 + rtl8139 cards, a NAS share as a folder (virtiofs)
#     -> the Alpine guest sees all of it; screenshot
#  3. Q35 + UEFI, VirtIO SCSI disk, booting from the CD first
#  4. edit (grow, add a disk), snapshot, clone, the QEMU command, delete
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
for v in json.load(sys.stdin): print('   vm:', v['name'], v['state'], (v.get('error') or '')[:300])"; }
shot() { con "python3 /root/k.py $1 shot /run/openraid/vms/$1/s.png" | tail -1; pull_file /run/openraid/vms/$1/s.png "$SHOTS/$2.png"; echo "   screen: $SHOTS/$2.png"; }
key() { con "python3 /root/k.py $1 type '$2'" >/dev/null; }

echo "===== 0. image"
pull_file /boot/config/openraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-vm.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/openraid.yaml
	con 'systemctl restart openraidd; sleep 15; echo ok' >/dev/null
fi
push_file scripts/vm/guestkeys.py /root/k.py
IP=$(vmip | tr -d '\r')
con 'ls /usr/libexec/virtiofsd; mkdir -p /mnt/user/vmshare && echo "hello from the NAS" > /mnt/user/vmshare/hello.txt && chown -R nobody:users /mnt/user/vmshare; ls /mnt/user' | tail -2

echo "===== 1. options"
at "$IP" GET /api/v1/vm-options | cut -c1-400; echo
cp "$ISO" "$FR_WSL_DIR/alpine.iso"
vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.UploadFile('https://$IP/api/v1/isos/alpine.iso','PUT','$FR_WIN_DIR\\alpine.iso') | Out-Null; 'uploaded'"

echo "===== 2. old-style PC with everything"
at "$IP" POST /api/v1/vms '{"name":"old","os":"linux","cpus":1,"memoryMB":768,"diskGB":2,"iso":"alpine.iso",
 "template":"other","description":"i440fx test","cpuMode":"emulated","pin":[1],"machine":"i440fx","firmware":"bios",
 "usbController":"ehci","video":"vga","sound":"ich9","diskBus":"sata","netModel":"e1000",
 "disks":[{"sizeGB":1,"bus":"scsi","format":"qcow2"},{"sizeGB":1,"bus":"usb"}],
 "nics":[{"network":"","model":"rtl8139","mac":""}],"shares":["vmshare"]}' | cut -c1-200; echo
at "$IP" POST /api/v1/vms/old/start | cut -c1-400; echo
list
con 'ls /mnt/disk1/system/domains/old; systemctl list-units "openraid-vm*" --no-legend | cut -c1-70; P=$(pidof qemu-system-x86_64 | cut -d" " -f1); [ -n "$P" ] && taskset -acp $P | sort -u -k6 | tail -3' | tail -8
sleep 50; shot old old-boot
key old 'root\n'; sleep 3
key old 'clear; cat /proc/cpuinfo | grep -m1 "model name"; ls /sys/block; ip -br link; lspci | cut -c1-60; modprobe virtiofs; mount -t virtiofs vmshare /mnt && cat /mnt/hello.txt && echo "from the VM" > /mnt/from-vm.txt\n'
sleep 12; shot old old-hw
con 'cat /mnt/user/vmshare/from-vm.txt; ls -ln /mnt/user/vmshare' | tail -4

echo "===== 3. Q35 + UEFI, SCSI, CD first"
at "$IP" POST /api/v1/vms '{"name":"uefi","os":"linux","cpus":1,"memoryMB":512,"diskGB":2,"iso":"alpine.iso","diskBus":"scsi","bootFrom":"cd","usbController":"nec","video":"vga","netModel":"vmxnet3","mac":"52:54:00:aa:bb:cc"}' | cut -c1-200; echo
at "$IP" POST /api/v1/vms/uefi/start | cut -c1-400; echo
sleep 45; shot uefi uefi-boot
key uefi 'root\n'; sleep 3
key uefi 'clear; ls /sys/firmware/efi >/dev/null && echo UEFI; ls /sys/block; ip -br link\n'
sleep 6; shot uefi uefi-hw

echo "===== 4. edit, snapshot, clone, command, delete"
at "$IP" POST '/api/v1/vms/old/stop?force=1' | cut -c1-40; echo
at "$IP" POST '/api/v1/vms/uefi/stop?force=1' | cut -c1-40; echo
sleep 3
at "$IP" GET /api/v1/vms/old/command | cut -c1-200; echo
at "$IP" GET /api/v1/vms | sed 's/^HTTP 200 //' > "$TMP/vms.json"
python3 - "$TMP/vms.json" > "$TMP/old.json" <<'EOF'
import json,sys
v=[x for x in json.load(open(sys.argv[1])) if x['name']=='old'][0]
v['diskGB']=3; v['disks'][0]['sizeGB']=2; v['disks'].append({'sizeGB':1,'bus':'virtio'})
print(json.dumps(v))
EOF
at "$IP" PUT /api/v1/vms/old "$(cat "$TMP/old.json")" | cut -c1-200; echo
at "$IP" POST /api/v1/vms/old/snapshots '{"label":"t"}' | cut -c1-200; echo
at "$IP" POST /api/v1/vms/old/clone '{"name":"old-2"}' | cut -c1-200; echo
con 'ls -l /mnt/disk1/system/domains/old /mnt/disk1/system/domains/old-2; qemu-img info /mnt/disk1/system/domains/old/disk2.qcow2 | grep virtual; grep -A12 "^disks" /boot/config/vms/old-2.yaml; grep mac /boot/config/vms/old*.yaml' | tail -40
for v in old old-2 uefi; do at "$IP" DELETE "/api/v1/vms/$v?disk=1" | cut -c1-60; echo; done
at "$IP" DELETE /api/v1/isos/alpine.iso | cut -c1-40; echo
con 'rm -rf /mnt/user/vmshare; ls /mnt/disk1/system/domains /boot/config/vms | tr "\n" " "; echo' | tail -1
list; rm -f "$FR_WSL_DIR/alpine.iso"
echo done
