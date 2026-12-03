#!/usr/bin/env bash
# The image holds CPU fixes (in the initrd) and network card firmware, and
# still boots in the VM. Whether cards work needs real PCs.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
ls -la dist/slot | awk '/initrd|rootfs/{print "   before:", $5, $9}'
make image-dev >"$T/build.log" 2>&1 && make usb-img vhdx >>"$T/build.log" 2>&1 || { echo "FAIL: build"; tail -15 "$T/build.log"; exit 1; }
ls -la dist/slot | awk '/initrd|rootfs/{print "   after: ", $5, $9}'
echo "== CPU fixes in the initrd"; cpio -t < dist/slot/initrd.img 2>/dev/null | grep '\.bin'
vm_update_boot
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
con 'du -sh /usr/lib/firmware; ls /usr/lib/firmware | tr "\n" " "; echo; ls /usr/lib/firmware/rtl_nic | wc -l; free -m | sed -n 2p; systemd-analyze | head -1; systemctl --failed --no-legend | wc -l'
IP=$(vmip | tr -d '\r')
at "$IP" GET /api/v1/array | grep -o '"state":"[a-z]*"' | head -1
echo done
