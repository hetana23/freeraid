#!/usr/bin/env bash
# VM end-to-end test of: notifications (ntfy to a listener inside the VM),
# real network info, A/B update (check → stage → reboot → confirm →
# rollback), automatic fallback from a broken slot, and boot USB removal.
#
# Builds two dev images: v1 is booted, v2 is signed as an update and put on
# a small FAT disk ("FRUPDATE") attached to the VM. Keeps the array config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
export FR_SCHEME=https # installed config has tls_listen: plain HTTP redirects
TMP=${TMPDIR:-/tmp}
SKIP_BUILD=${SKIP_BUILD:-0} # 1: reuse the booted v1 and dist/release (v2)
VMDIR='C:\freeraid-dev\freeraid-dev'
UPD="$VMDIR\\update.vhdx"
ok() { echo "  $*"; }
st() { api /api/v1/system/update | python3 -c "
import sys,json; s=json.load(sys.stdin); r=s['running']; o=s.get('other') or {}
print('  running', r['slot'], r['version'][:24], r['state'], '| other', o.get('slot'), (o.get('version') or '')[:24], o.get('state'), o.get('triesLeft'), '| staged', s['staged'], '| avail', (s.get('available') or {}).get('version','-')[:24], '|', s['disabled'] or s['checkError'])"; }
waitboot() { # wait for the API after a reboot
	sleep 50
	for i in $(seq 1 40); do [ -n "$(vmip)" ] && api /api/v1/health 2>/dev/null | grep -q ok && return 0; sleep 5; done
	echo "  (API not back)"; return 1
}

echo "===== 0. build and boot v1"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -v 'update_url' "$TMP/array.yaml" | sed 's/^system:$/system:\n    update_url: file:\/\/\/mnt\/update\/index.json/' > "$TMP/array-upd.yaml"
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-v1.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build v1"; exit 1; }
	V1=$(cat dist/slot/VERSION)-$(cat dist/slot/SERIAL)
	vm_update_boot
else
	V1="(booted)"
fi
push_file "$TMP/array-upd.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; cat /boot/loader/entries/*.conf | grep -E "^(version|options)"; cat /boot/loader/loader.conf | grep -v "^#"' | tail -4
ok "v1 = $V1"

echo "===== 1. notifications (ntfy to a listener in the VM) and network"
con 'cat > /root/ntfy.py <<"PY"
import http.server as h
class H(h.BaseHTTPRequestHandler):
    def do_POST(s):
        n = int(s.headers.get("Content-Length", 0)); b = s.rfile.read(n).decode()
        open("/root/ntfy.log", "a").write(s.path + " | " + s.headers.get("Title", "") + " | " + b + "\n")
        s.send_response(200); s.end_headers()
    def log_message(s, *a): pass
h.HTTPServer(("127.0.0.1", 8099), H).serve_forever()
PY
systemd-run --unit=ntfytest --quiet python3 /root/ntfy.py; sleep 1; systemctl is-active ntfytest' | tail -1
apijson /api/v1/notifications/test '{"name":"local","type":"ntfy","enabled":true,"ntfy":{"server":"http://127.0.0.1:8099","topic":"nas"}}'; echo
vps "$(tlsok)\$b='{\"minLevel\":\"info\",\"channels\":[{\"name\":\"local\",\"type\":\"ntfy\",\"enabled\":true,\"ntfy\":{\"server\":\"http://127.0.0.1:8099\",\"topic\":\"nas\"}}]}'; (Invoke-WebRequest -UseBasicParsing -Method Put -Uri '$(vmbase)/api/v1/notifications/settings' -ContentType 'application/json' -Body \$b).StatusCode"
con 'cat /root/ntfy.log' | tail -2
api /api/v1/network | python3 -c "import sys,json; [print('  nic', n['name'], n['up'], n['speedMbps'], n.get('addrs'), round(n['rxBytesPerSec'])) for n in json.load(sys.stdin)]"

echo "===== 2. build v2 and put it on an update disk"
if [ "$SKIP_BUILD" != 1 ]; then
	make image-dev >"$TMP/build-v2.log" 2>&1 && make usb-img >/dev/null 2>&1 && make release-dev >/dev/null 2>&1 || { echo "FAIL: build v2"; exit 1; }
fi
V2=$(cat dist/slot/VERSION)-$(cat dist/slot/SERIAL)
ok "v2 = $V2"
SZ=$(( $(du -sm dist/release | cut -f1) + 64 ))
truncate -s 0 "$TMP/update.img"; truncate -s ${SZ}M "$TMP/update.img"
mkfs.vfat -F 32 -n FRUPDATE "$TMP/update.img" >/dev/null
MTOOLS_SKIP_CHECK=1 mcopy -s -i "$TMP/update.img" dist/release/* ::/
qemu-img convert -f raw -O vhdx -o subformat=dynamic "$TMP/update.img" "$TMP/update.vhdx"
cp "$TMP/update.vhdx" "$FR_WSL_DIR/freeraid-dev/update.vhdx"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$UPD' | Remove-VMHardDiskDrive; Add-VMHardDiskDrive -VMName $FR_VM -Path '$UPD'; Start-Sleep 8" >/dev/null
con 'udevadm settle; mkdir -p /mnt/update && mount -o ro /dev/disk/by-label/FRUPDATE /mnt/update && ls /mnt/update' | tail -2

echo "===== 3. check, stage, reboot into v2, confirm"
apipost /api/v1/system/update/check >/dev/null
st
apipost /api/v1/system/update/stage >/dev/null; vm_wait_job
st
con 'ls /boot/loader/entries/; ls /boot/images/'
apipost /api/v1/system/reboot >/dev/null; waitboot
con 'cat /proc/cmdline | grep -o "live-media-path=[^ ]*"; ls /boot/loader/entries/' | tail -2
st
echo "  waiting for the boot confirmation (1 min after the array starts)..."
sleep 80
con 'ls /boot/loader/entries/' | tail -1
st

echo "===== 4. manual rollback to v1"
apipost /api/v1/system/update/rollback >/dev/null
con 'ls /boot/loader/entries/' | tail -1
apipost /api/v1/system/reboot >/dev/null; waitboot
con 'cat /proc/cmdline | grep -o "live-media-path=[^ ]*"' | tail -1
st

echo "===== 5. a broken slot falls back on its own"
echo "  break slot B (truncate its squashfs) and make it the next boot with 3 tries"
con 'cd /boot/loader/entries && for f in freeraid-b*.conf; do mv "$f" freeraid-b+3.conf; done; truncate -s 1M /boot/images/b/rootfs.squashfs; sync; ls' | tail -1
vps "Restart-VM $FR_VM -Force" >/dev/null
echo "  waiting for three failed boots (panic=30) and the fallback to A..."
sleep 240; waitboot
con 'cat /proc/cmdline | grep -o "live-media-path=[^ ]*"; ls /boot/loader/entries/' | tail -2
st

echo "===== 6. boot USB pulled out (device removed in the VM)"
con 'echo 1 > /sys/block/$(lsblk -no PKNAME /dev/disk/by-label/FREERAID)/device/delete; sleep 3; ls /dev/disk/by-label/ | grep -c FREERAID' | tail -1
sleep 5
api /api/v1/system | python3 -c "import sys,json; print('  warnings:', json.load(sys.stdin).get('configWarnings'))"
echo "  (waiting for the problem watcher)"; sleep 130
con 'grep -c "부팅 USB" /root/ntfy.log; tail -1 /root/ntfy.log | cut -c1-140' | tail -2
echo "  bring it back"
con 'for h in /sys/class/scsi_host/host*/scan; do echo "- - -" > $h; done; sleep 5; ls /dev/disk/by-label/ | grep FREERAID' | tail -1
api /api/v1/system >/dev/null # the warning check remounts /boot
sleep 3
con 'findmnt -n -o SOURCE,TARGET /boot || echo "  FAIL: /boot not mounted again"; ls /boot/config | head -3' | tail -4

echo "===== cleanup: detach the update disk"
vps "Get-VMHardDiskDrive $FR_VM | Where-Object Path -eq '$UPD' | Remove-VMHardDiskDrive" >/dev/null
echo done
