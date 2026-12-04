#!/usr/bin/env bash
# VM test of the power schedule: refused over scheduled tasks; at the set time,
# and when switched off by hand, the clock's alarm is set when the VM goes off.
# Hyper-V does not wake a VM by its clock: that needs a real PC.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
p() { at "$IP" "$1" /api/v1/system/power-schedule "${2:-}" | cut -c1-300; }
clock() { con 'date +now=%H:%M' | grep -oE '^now=[0-9:]+' | cut -c5-; }
# Records the alarm while the machine shuts down (a unit's stop command).
echo 'echo "$(date +%T) alarm=$(cat /sys/class/rtc/rtc0/wakealarm) $(date -d @$(cat /sys/class/rtc/rtc0/wakealarm) +set-for-%H:%M)" > /boot/alarm.txt; sync' > "$T/alarm.sh"
record() {
	push_file "$T/alarm.sh" /run/alarm.sh
	con 'rm -f /boot/alarm.txt; systemd-run --quiet --unit=alarmlog -p RemainAfterExit=yes -p RequiresMountsFor=/boot -p "ExecStop=/bin/sh /run/alarm.sh" true; systemctl is-active alarmlog' | tail -1
}
off_and_on() {
	for i in $(seq 1 90); do sleep 5; [ "$(vps "(Get-VM $FR_VM).State")" = Off ] && { echo "   off at $(date +%H:%M:%S)"; break; }; done
	vps "Start-VM $FR_VM; Start-Sleep 70" >/dev/null
	IP=$(vmip | tr -d '\r')
	con 'cat /boot/alarm.txt; echo "disk recoveries: $(journalctl -b -k | grep -ci "starting recovery")"; rm -f /boot/alarm.txt' | grep -v '^###' | tail -2
}
IP=$(vmip | tr -d '\r')
echo "== the alarm itself"
con 'cd /sys/class/rtc/rtc0; echo 0 > wakealarm; echo $(($(cat since_epoch)+3600)) > wakealarm; echo "now [$(cat wakealarm)]"; sleep 5; echo "5 s later [$(cat wakealarm)]"; grep -i alarm /proc/driver/rtc; echo 0 > wakealarm' | grep -v '^###'
echo "== over the app backup: refused"; p PUT '{"off":"00:30","on":"07:00"}'
NOW=$(clock); OFF=$(date -d "$NOW 5 minutes" +%H:%M); ON=$(date -d "$NOW 65 minutes" +%H:%M)
echo "== off at $OFF, on at $ON (now $NOW)"; record; p PUT "{\"off\":\"$OFF\",\"on\":\"$ON\"}"; off_and_on
NOW=$(clock); OFF=$(date -d "$NOW 120 minutes" +%H:%M); ON=$(date -d "$NOW 180 minutes" +%H:%M)
echo "== switched off by hand, on at $ON"; record; p PUT "{\"off\":\"$OFF\",\"on\":\"$ON\"}"
at "$IP" POST /api/v1/system/shutdown '{}' | cut -c1-80; off_and_on
NOW=$(clock); OFF=$(date -d "$NOW 5 minutes" +%H:%M)
echo "== off only at $OFF, the time for on is kept but paused: no alarm"; record; p PUT "{\"off\":\"$OFF\",\"on\":\"07:00\",\"onDays\":\"12345\",\"onPaused\":true}"; off_and_on
echo "== kept after the restart"; p GET | grep -q '"on":"07:00","onDays":"12345","onPaused":true' && echo "   ok" || { echo "   FAIL"; p GET; }
DAY=$(con 'date +day=%w' | grep -oE '^day=[0-9]' | cut -c5); NOW=$(clock); OFF=$(date -d "$NOW 4 minutes" +%H:%M)
echo "== another weekday only: stays on past $OFF"; p PUT "{\"off\":\"$OFF\",\"offDays\":\"$(((DAY + 3) % 7))\"}"
sleep 360; [ "$(vps "(Get-VM $FR_VM).State" | tr -d '\r')" = Running ] && echo "   ok" || echo "   FAIL: went off"
echo "== restart from the web UI: the server's start time changes"
started() { at "$IP" GET /api/v1/health | grep -o '"started":[0-9]*'; }
A=$(started); at "$IP" POST /api/v1/system/reboot '{}' | cut -c1-80
for i in $(seq 1 60); do sleep 5; IP=$(vmip | tr -d '\r'); B=$(started); [ -n "$B" ] && [ "$A" != "$B" ] && break; done
[ -n "$B" ] && [ "$A" != "$B" ] && echo "   ok" || echo "   FAIL: $A $B"
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; echo ok' >/dev/null
echo done
