#!/usr/bin/env bash
# VM test of the power schedule (run after e2e-ups.sh, same image): a schedule
# over the nightly sync is refused; at the time the alarm is set and the VM
# goes off. Hyper-V does not wake a VM by its clock: that needs a real PC.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
IP=$(vmip | tr -d '\r')
p() { at "$IP" "$1" /api/v1/system/power-schedule "${2:-}" | cut -c1-300; }
p GET
echo "== over the nightly sync: refused"; p PUT '{"off":"00:30","on":"07:00"}'
# A daytime pair around now + 5 minutes (the daemon must run for 3 first).
NOW=$(con 'date +now=%H:%M' | grep -oE '^now=[0-9:]+' | cut -c5-)
OFF=$(date -d "$NOW 5 minutes" +%H:%M); ON=$(date -d "$NOW 65 minutes" +%H:%M)
echo "== off at $OFF, on at $ON (now $NOW)"; p PUT "{\"off\":\"$OFF\",\"on\":\"$ON\"}"
printf 'while sleep 1; do a=$(cat /sys/class/rtc/rtc0/wakealarm); echo "$(date +%%T) alarm=$a" >> /boot/alarm.txt; sync; done\n' > "$T/alarm.sh"
push_file "$T/alarm.sh" /run/alarm.sh
con 'rm -f /boot/alarm.txt; systemd-run --quiet --unit=alarmlog sh /run/alarm.sh; echo ok' >/dev/null
for i in $(seq 1 90); do sleep 5; [ "$(vps "(Get-VM $FR_VM).State")" = Off ] && { echo "   off at $(date +%H:%M:%S)"; break; }; done
vps "(Get-VM $FR_VM).State"
vps "Start-VM $FR_VM; Start-Sleep 70" >/dev/null
con 'grep "alarm=[0-9]" /boot/alarm.txt | sed -n "1p"; tail -n 2 /boot/alarm.txt; date -d @$(grep -o "alarm=[0-9]*" /boot/alarm.txt | tail -n 1 | cut -c7-) "+set for %H:%M"; echo "disk recoveries: $(journalctl -b -k | grep -ci "starting recovery")"; rm -f /boot/alarm.txt' | grep -v '^###' | tail -5
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; echo ok' >/dev/null
echo done
