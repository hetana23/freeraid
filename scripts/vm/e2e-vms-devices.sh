#!/usr/bin/env bash
# VM end-to-end test of giving real devices to a VM: scripts/vm/rig.py boots
# a second freeRaid inside the test VM, in an emulated PC with an IOMMU.
# Emulated devices only — a real GPU has to be tried on real hardware.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0}
ISO=$(ls dist/iso/alpine-virt-*.iso | tail -1)
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: no array config"; exit 1; }
vps "Stop-VM $FR_VM -TurnOff -Force; Set-VMProcessor $FR_VM -Count 4 -ExposeVirtualizationExtensions \$true; Set-VMMemory $FR_VM -StartupBytes 6GB" >/dev/null
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-dev.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; exit 1; }
	vm_update_boot
	push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
else
	vps "Start-VM $FR_VM; Start-Sleep 60" >/dev/null
fi
IP=$(vmip | tr -d '\r')
cp "$ISO" "$FR_WSL_DIR/alpine.iso"
vps "$(FR_SCHEME=https tlsok)\$c=New-Object Net.WebClient; \$c.UploadFile('https://$IP/api/v1/isos/alpine.iso','PUT','$FR_WIN_DIR\\alpine.iso') | Out-Null; 'uploaded'"
push_file scripts/vm/guestkeys.py /root/k.py
push_file scripts/vm/rig.py /root/rig.py
# As a unit: the console session ends with each command and takes its children along.
con 'systemd-run --quiet --unit=rig --collect -p StandardOutput=file:/root/rig.log -p StandardError=file:/root/rig.log python3 -u /root/rig.py /mnt/disk1/system/isos/alpine.iso /root/rig.png; echo started' | tail -1
for i in $(seq 1 60); do sleep 10; con 'echo "state=$(systemctl is-active rig)"' | grep -q '^state=inactive' && break; done
pull_file /root/rig.log "$TMP/rig.log"; cat "$TMP/rig.log"
mkdir -p dist/vm-shots; pull_file /root/rig.png dist/vm-shots/vm-devices.png
at "$IP" DELETE /api/v1/isos/alpine.iso | cut -c1-30; echo
rm -f "$FR_WSL_DIR/alpine.iso"
echo done
