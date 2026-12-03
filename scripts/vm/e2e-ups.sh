#!/usr/bin/env bash
# VM test of the UPS support with NUT's simulated UPS (dev image only): found,
# outage, power back, low battery -> the VM switches itself off cleanly.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	make image-dev >"$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -15 "$T/build.log"; exit 1; }
	vm_update_boot
	push_file "$T/array.yaml" /boot/config/freeraid.yaml
	con 'systemctl restart freeraidd; sleep 15; echo ok' >/dev/null
fi
ls -la dist/slot/*.squashfs 2>/dev/null | awk '{print "   image:", $5, $9}'
IP=$(vmip | tr -d '\r')
u() { at "$IP" GET /api/v1/system/ups | cut -c1-300; }
cat > "$T/ol" <<'X'
ups.status: OL
battery.charge: 97
battery.runtime: 1800
ups.load: 12
device.mfr: Test
device.model: UPS 700
X
sed 's/: OL/: OB DISCHRG/' "$T/ol" > "$T/ob"
sed 's/: OL/: OB LB/; s/1800/100/; s/97/8/' "$T/ol" > "$T/lb"
for f in ol ob lb; do push_file "$T/$f" /root/ups.$f; done
echo "== no UPS"; u
con 'ls /usr/lib/nut | tr "\n" " "; echo; systemctl list-units --all --no-legend "nut*" | wc -l'
echo "== simulated UPS plugged in"
con 'mkdir -p /run/systemd/system/freeraidd.service.d; printf "[Service]\nEnvironment=FREERAID_UPS_TEST=/run/ups-test.dev\n" > /run/systemd/system/freeraidd.service.d/t.conf; install -m 644 /root/ups.ol /run/ups-test.dev; systemctl daemon-reload; systemctl restart freeraidd; sleep 25; echo ok' >/dev/null
u
con 'ps -o user,args -C dummy-ups; ss -ltn | grep -c 3493; journalctl -b --no-pager -u freeraid-ups | tail -5'
echo "== outage"; con 'cat /root/ups.ob > /run/ups-test.dev; sleep 20; echo ok' >/dev/null; u
echo "== power back"; con 'cat /root/ups.ol > /run/ups-test.dev; sleep 20; echo ok' >/dev/null; u
echo "== setting"; at "$IP" PUT /api/v1/system/ups '{"minutes":-1}' | cut -c1-200; at "$IP" PUT /api/v1/system/ups '{"minutes":0}' | cut -c1-200
echo "== low battery: must switch off"
con 'journalctl -b --no-pager -u freeraidd | grep "msg=ups" | sed "s/.*msg=//" | cut -c1-60; cat /root/ups.lb > /run/ups-test.dev; echo ok' | tail -5
for i in $(seq 1 48); do sleep 5; [ "$(vps "(Get-VM $FR_VM).State")" = Off ] && { echo "   off after $((i * 5)) s"; break; }; done
vps "(Get-VM $FR_VM).State"
echo "== on again"
vps "Start-VM $FR_VM; Start-Sleep 70" >/dev/null
IP=$(vmip | tr -d '\r')
at "$IP" GET /api/v1/array | grep -o '"state":"[a-z]*"' | head -1
con 'echo "disk recoveries: $(journalctl -b -k | grep -ci "starting recovery")"; grep ups_minutes /boot/config/freeraid.yaml' | tail -2
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; echo ok' >/dev/null
echo done
