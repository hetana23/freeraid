#!/usr/bin/env bash
# The install image boots in the VM as on a new PC: no settings, no console
# login, first-run page. Then the development image and its settings return.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
cp dist/freeraid-usb.vhdx dist/dev-usb.vhdx
if scripts/release-img.sh > "$T/build.log" 2>&1; then
	tail -2 "$T/build.log"
	qemu-img convert -f raw -O vhdx -o subformat=dynamic dist/freeraid-usb.img dist/freeraid-usb.vhdx
	vm_update_boot
	IP=$(vmip | tr -d '\r')
	for i in $(seq 1 12); do at "$IP" GET /api/v1/health | grep -q 'HTTP 200' && break; sleep 5; IP=$(vmip | tr -d '\r'); done
	echo "== web UI at $IP"
	at "$IP" GET /api/v1/health | cut -c1-200
	at "$IP" GET /api/v1/auth/status | cut -c1-200
	echo "== without an account (must be refused)"
	at "$IP" GET /api/v1/disks | cut -c1-120
	at "$IP" POST /api/v1/system/shutdown '{}' | cut -c1-120
	browser / dist/vm-shots/release-first-run.png
else
	echo "FAIL: build"; tail -15 "$T/build.log"
fi
echo "== development image back"
cp dist/dev-usb.vhdx dist/freeraid-usb.vhdx; vm_update_boot
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/array | grep -o '"state":"[a-z]*"' | head -1
echo done
