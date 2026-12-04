#!/usr/bin/env bash
# Writing a new image to the same USB keeps the admin account and settings;
# "erase all settings" does not bring them back.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
mkdir -p dist; T=$(mktemp -d -p dist); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
grep -q tls_listen "$T/array.yaml" || sed -i 's|^\( *\)listen: .*|&\n\1tls_listen: ":443"|' "$T/array.yaml"
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	make image-dev > "$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -5 "$T/build.log"; exit 1; }
fi
BOOT=$FR_WSL_DIR/$FR_VM/boot.vhdx
check() { [ "$2" = "$3" ] && echo "  ok: $1" || echo "  FAIL: $1: got '$2', expected '$3'"; }
last() { con "$1" | grep -v '^###' | tail -1; }
waitup() { for i in $(seq 1 40); do IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/health 2>/dev/null | grep -q 'HTTP 200' && return; sleep 4; done; echo "  FAIL: web UI not up"; }
stopvm() { vps "Stop-VM $FR_VM -Force; (Get-VM $FR_VM).State"; }
write_image() { # as balenaEtcher does: first and last MB cleared, then the image over the front
	stopvm
	[ -f "$T/usb.raw" ] && qemu-img convert -O raw "$BOOT" "$T/usb.raw" || truncate -s 8G "$T/usb.raw"
	dd if=/dev/zero of="$T/usb.raw" bs=1M count=1 conv=notrunc status=none
	dd if=/dev/zero of="$T/usb.raw" bs=1M seek=8191 count=1 conv=notrunc status=none
	dd if=dist/freeraid-usb.img of="$T/usb.raw" bs=1M conv=notrunc status=none
	qemu-img convert -f raw -O vhdx -o subformat=dynamic "$T/usb.raw" "$T/usb.vhdx" && cp "$T/usb.vhdx" "$BOOT"
	vps "Start-VM $FR_VM; Start-Sleep 50" >/dev/null; waitup
}
echo "== an 8 GB stick, first install"
write_image
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null; waitup
at "$IP" POST /api/v1/auth/setup '{"username":"admin","password":"Correct-Horse-9"}' | cut -c1-9
KEY=$(last 'sha256sum < /etc/ssh/ssh_host_ed25519_key.pub')
echo "== switched off at once, the image written again"
write_image
con 'journalctl -b -u freeraid-net --no-pager -o cat | grep -i settings' | grep -v '^###'
at "$IP" GET /api/v1/auth/status | grep -o '"setupRequired":[a-z]*'
check "login" "$(at "$IP" POST /api/v1/auth/login '{"username":"admin","password":"Correct-Horse-9"}' | cut -c1-8)" "HTTP 200"
check "array settings" "$(last 'grep -c "backend: snapraid" /boot/config/freeraid.yaml')" 1
check "same SSH host key" "$(last 'sha256sum < /etc/ssh/ssh_host_ed25519_key.pub')" "$KEY"
sleep 130 # once is fine: the certificate follows a new address
check "not written again and again" "$(last '[ $(journalctl -b -u freeraidd --no-pager | grep -c "settings copied") -le 1 ] && echo yes')" yes
echo "== erase all settings: the copy goes too"
con 'touch /boot/config/.erase-settings; sync; systemd-run -q --on-active=3 systemctl reboot; echo ok' >/dev/null; sleep 60; waitup
at "$IP" GET /api/v1/auth/status | grep -o '"setupRequired":[a-z]*'
write_image
check "still no account after writing the image" "$(at "$IP" GET /api/v1/auth/status | grep -o '"setupRequired":[a-z]*')" '"setupRequired":true'
echo "== cleanup"
vm_update_boot >/dev/null
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
waitup; at "$IP" GET /api/v1/array | grep -o '"state":"[a-z]*"' | head -1
echo done
