#!/usr/bin/env bash
# VM end-to-end test of the web UI login, from the Windows host as a LAN
# client. Runs with server.allow_remote_changes OFF, then restores the
# original config. Removes the admin password at the end so the test can
# run again.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}

echo "===== 0. new image; array config without allow_remote_changes"
con 'cat /boot/config/freeraid.yaml' | grep -v '^###' > "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
grep -v 'allow_remote_changes' "$TMP/array.yaml" > "$TMP/array-auth.yaml"
vm_update_boot
push_file "$TMP/array-auth.yaml" /boot/config/freeraid.yaml
con 'rm -f /boot/config/admin.hash /boot/config/session.key; systemctl restart freeraidd; sleep 10; journalctl -u freeraidd -b --no-pager | grep -m1 "no admin password"' | tail -1
IP=$(vmip)

echo "===== 1. first password and session"
vps "& '$FR_WIN_DIR\\Test-FreeraidAuth.ps1' -Ip $IP -Step setup"
con 'head -c 40 /boot/config/admin.hash; echo; ls -l /boot/config/admin.hash /boot/config/session.key | cut -c1-10,30-'

echo "===== 2. daemon restart keeps the session; throttling; logout"
con 'systemctl restart freeraidd; sleep 8; echo restarted' | tail -1
vps "& '$FR_WIN_DIR\\Test-FreeraidAuth.ps1' -Ip $IP -Step after-restart"
echo "  CLI on the NAS itself (loopback, no login):"
con 'FREERAID_SERVER=http://127.0.0.1 freeraid status 2>&1 | head -3'

echo "===== cleanup: original config, no admin password"
push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
con 'rm -f /boot/config/admin.hash /boot/config/session.key; systemctl restart freeraidd; sleep 8; echo ok' | tail -1
echo done
