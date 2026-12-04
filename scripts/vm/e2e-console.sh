#!/usr/bin/env bash
# VM test of the menu on the monitor (freeraid console), typed on the VM's
# keyboard: shell, fixed IP and back, admin password, restart, erase settings.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
source scripts/vm/netlib.sh
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
pull_file /boot/config/freeraid.yaml "$T/array.yaml"
grep -q 'backend: snapraid' "$T/array.yaml" || { echo "FAIL: no array config"; exit 1; }
# The helpers below use HTTPS; the create test leaves a config without it.
grep -q tls_listen "$T/array.yaml" || sed -i 's/^\( *\)listen: .*/&\n\1tls_listen: ":443"/' "$T/array.yaml"
if [ "${SKIP_BUILD:-0}" != 1 ]; then
	make image-dev > "$T/build.log" 2>&1 && make usb-img vhdx >/dev/null 2>&1 || { echo "FAIL: build"; tail -5 "$T/build.log"; exit 1; }
	vm_update_boot
fi
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'systemctl restart freeraidd; sleep 10; echo ok' >/dev/null
keys() { # each argument is typed key by key, then Enter (TypeText arrives garbled in Linux)
	local c="\$k=Get-CimInstance -Namespace root\\virtualization\\v2 -ClassName Msvm_ComputerSystem -Filter \"ElementName='$FR_VM'\" | Get-CimAssociatedInstance -ResultClassName Msvm_Keyboard;" a
	c+="function K(\$m,\$n){Invoke-CimMethod -InputObject \$k -MethodName \$m -Arguments @{keyCode=[uint32]\$n} | Out-Null};"
	c+="function T(\$s){foreach(\$ch in \$s.ToCharArray()){\$n=[int]\$ch; \$sh=[char]::IsUpper(\$ch) -or \$ch -eq '>'; if([char]::IsLetter(\$ch)){\$n=[int][char]::ToUpper(\$ch)} elseif(\$ch -eq '-'){\$n=0xBD} elseif(\$ch -eq '>'){\$n=0xBE} elseif(\$ch -eq '/'){\$n=0xBF}; if(\$sh){K PressKey 16}; K TypeKey \$n; if(\$sh){K ReleaseKey 16}}; K TypeKey 13; Start-Sleep 2};"
	for a in "$@"; do c+="T '$a';"; done
	vps "$c"
}
look() { con 'fold -w $(stty size </dev/tty1 | cut -d" " -f2) /dev/vcs1 | sed "s/ *$//" | grep -v "^$" | tail -'"${1:-6}" | grep -v '^###'; }
want() { # <text on the screen>
	look 30 > "$T/s"; grep -qF -- "$1" "$T/s" && echo "  ok: $1" || { echo "  FAIL: not on the screen: $1"; tail -8 "$T/s"; }
}
check() { [ "$2" = "$3" ] && echo "  ok: $1" || echo "  FAIL: $1: got '$2', expected '$3'"; }
last() { con "$1" | grep -v '^###' | tail -1; }
waitup() { for i in $(seq 1 40); do IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/health 2>/dev/null | grep -q 'HTTP 200' && return; sleep 4; done; echo "  FAIL: web UI not back"; }
con 'userdel -r admin 2>/dev/null; rm -f /boot/config/admin.hash /boot/config/ssh/admin.shadow; systemctl restart freeraid-console; echo ok' >/dev/null
echo "== the screen"; look 30
echo "== shell, no account yet"
keys 3 'id -u > /run/who' 'tty >> /run/who' exit
check "root shell on the monitor" "$(last 'cat /run/who | tr "\n" " "')" "0 /dev/tty1 "
want "Number, then Enter"
echo "== fixed IP (the address it has now), and back"
keys 1 '' '' '' y; sleep 15
want "- fixed IP -"; check "saved" "$(last 'grep -c "mode: static" /boot/config/freeraid.yaml')" 1
waitup; echo "  web UI at $IP"
keys 6 y; sleep 15; want "- automatic -"; waitup; echo "  web UI at $IP"
echo "== admin account"
keys 2; want "No admin account yet"
at "$IP" POST /api/v1/auth/setup '{"username":"admin","password":"Correct-Horse-9"}' | cut -c1-9
keys 3 wrong; sleep 3; want "Wrong password."
keys 3 Correct-Horse-9 'echo in > /run/who' exit
check "shell with the password" "$(last 'cat /run/who')" in
keys 2 New-Horse-99 New-Horse-99; sleep 2; want "Password changed."
check "not shown while typing" "$(con 'cat /dev/vcs1' | grep -c New-Horse)" 0
echo "  old password: $(at "$IP" POST /api/v1/auth/login '{"username":"admin","password":"Correct-Horse-9"}' | cut -c1-8)"
echo "  new password: $(at "$IP" POST /api/v1/auth/login '{"username":"admin","password":"New-Horse-99"}' | cut -c1-8)"
echo "== restart"
B=$(last 'cat /proc/sys/kernel/random/boot_id'); keys 4 y; sleep 60; waitup
[ "$B" != "$(last 'cat /proc/sys/kernel/random/boot_id')" ] && echo "  ok: restarted" || echo "  FAIL: not restarted"
check "disk recoveries" "$(last 'journalctl -b -k | grep -ci "starting recovery"')" 0
echo "== erase all settings"
keys 9 y; sleep 60; waitup
check "old settings kept" "$(last 'grep -c "backend: snapraid" /boot/config.old/freeraid.yaml')" 1
check "no array settings now" "$(last 'grep -c "backend: snapraid" /boot/config/freeraid.yaml')" 0
at "$IP" GET /api/v1/auth/status | grep -o '"setupRequired":[a-z]*'
check "files still on the disks" "$(last 'mkdir -p /run/d; mount -o ro /dev/disk/by-label/FR-DISK1 /run/d && ls /run/d | grep -c . | sed "s/^[1-9][0-9]*$/yes/"; umount /run/d')" yes
echo "== cleanup"
push_file "$T/array.yaml" /boot/config/freeraid.yaml
con 'userdel -r admin 2>/dev/null; rm -rf /boot/config.old /boot/config/admin.hash /boot/config/ssh/admin.shadow; systemctl restart freeraidd; sleep 12; echo ok' >/dev/null
IP=$(vmip | tr -d '\r'); at "$IP" GET /api/v1/array | grep -o '"state":"[a-z]*"' | head -1
echo done
