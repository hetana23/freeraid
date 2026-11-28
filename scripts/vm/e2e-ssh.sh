#!/usr/bin/env bash
# VM end-to-end test of SSH from the Windows host: off by default, refuses
# passwords, works with a key added through the API, stays on after a
# reboot, and turns off again. Needs a dev image (console login) and keeps
# the array config across the boot-disk update.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
KEYDIR='C:\freeraid-dev\sshtest'
ssh_try() { # <extra ssh options...>: run "echo ok-from-ssh" as root on the VM
	vps "ssh.exe -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=NUL -o ConnectTimeout=8 $* root@$(vmip) 'echo ok-from-ssh; hostname' 2>&1"
}

echo "===== 0. new dev image, same array config"
pull_file /boot/config/freeraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
vm_update_boot
push_file "$TMP/array.yaml" /boot/config/freeraid.yaml
con 'rm -f /boot/config/ssh/authorized_keys; systemctl restart freeraidd; sleep 8; systemctl is-active ssh; head -3 /etc/issue' | tail -4

echo "===== 1. off by default"
ssh_try

echo "===== 2. a key from Windows, enabled through the API"
vps "New-Item -ItemType Directory -Force '$KEYDIR' | Out-Null; Remove-Item '$KEYDIR\\id*' -ErrorAction SilentlyContinue; ssh-keygen.exe -q -t ed25519 -N '\"\"' -C freeraid-e2e -f '$KEYDIR\\id_ed25519'; Test-Path '$KEYDIR\\id_ed25519.pub'"
PUB=$(vps "Get-Content '$KEYDIR\\id_ed25519.pub'" | tail -1)
echo "  key: ${PUB:0:40}..."
echo "  enable without a key (must be refused):"
vps "try { (Invoke-WebRequest -UseBasicParsing -Method Put -Uri 'http://$(vmip)/api/v1/system/ssh' -ContentType 'application/json' -Body '{\"enabled\":true,\"authorizedKeys\":\"\"}').StatusCode } catch { [int]\$_.Exception.Response.StatusCode; \$_.ErrorDetails.Message }"
echo "  enable with the key:"
vps "\$b = @{ enabled = \$true; authorizedKeys = '$PUB' } | ConvertTo-Json; (Invoke-WebRequest -UseBasicParsing -Method Put -Uri 'http://$(vmip)/api/v1/system/ssh' -ContentType 'application/json' -Body \$b).Content"
echo
echo "  password login (must be refused):"
ssh_try -o PreferredAuthentications=password,keyboard-interactive -o PubkeyAuthentication=no
echo "  key login:"
ssh_try -i "$KEYDIR\\id_ed25519"

echo "===== 3. reboot: still on, same host key"
FP1=$(con 'ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub' | tail -1 | cut -d' ' -f2)
vps "Restart-VM $FR_VM -Force; Start-Sleep 65" >/dev/null
for i in $(seq 1 30); do # Hyper-V reports the address a little after boot
	[ -n "$(vmip)" ] && api /api/v1/health 2>/dev/null | grep -q ok && break
	sleep 5
done
FP2=$(con 'ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub' | tail -1 | cut -d' ' -f2)
[ "$FP1" = "$FP2" ] && echo "  host key unchanged ($FP1)" || echo "  FAIL: host key changed $FP1 -> $FP2"
ssh_try -i "$KEYDIR\\id_ed25519"

con 'grep -A1 "^ssh:" /boot/config/freeraid.yaml; systemctl is-active ssh' | tail -3
echo "===== 4. admin account: SSH with the web UI password"
ADMIN_PW='Admin-Pass-2026'
con 'rm -f /boot/config/admin.hash /boot/config/ssh/admin.shadow; systemctl restart freeraidd; sleep 8; echo ok' | tail -1
vps "\$b='{\"username\":\"nasadmin\",\"password\":\"$ADMIN_PW\"}'; (Invoke-WebRequest -UseBasicParsing -Method Post -Uri 'http://$(vmip)/api/v1/auth/setup' -ContentType 'application/json' -Body \$b).StatusCode"
con 'id nasadmin; cut -d: -f1 /boot/config/ssh/admin.shadow; ls /etc/ssh/sshd_config.d/' | tail -3
vps "Set-Content '$KEYDIR\\askpass.cmd' '@echo $ADMIN_PW'"
pw_try() { # <user> : password login through SSH_ASKPASS, then sudo
	vps "\$env:SSH_ASKPASS='$KEYDIR\\askpass.cmd'; \$env:SSH_ASKPASS_REQUIRE='force'; \$env:DISPLAY='x'; ssh.exe -o StrictHostKeyChecking=no -o UserKnownHostsFile=NUL -o PubkeyAuthentication=no -o PreferredAuthentications=password -o NumberOfPasswordPrompts=1 -o ConnectTimeout=8 $1@$(vmip) 'echo ok-password-ssh; echo $ADMIN_PW | sudo -S -k id -un 2>/dev/null' 2>&1"
}
echo "  password login while the switch is off (must be refused):"
pw_try nasadmin | grep -v "Warning: Perm\|위치\|^+ \|Category\|FullyQ"
vps "\$b = @{ enabled = \$true; passwordLogin = \$true; authorizedKeys = '$PUB' } | ConvertTo-Json; (Invoke-WebRequest -UseBasicParsing -Method Put -Uri 'http://$(vmip)/api/v1/system/ssh' -ContentType 'application/json' -Body \$b).StatusCode"
echo "  admin with the web UI password, then sudo:"
pw_try nasadmin | grep -v "Warning: Perm\|위치\|^+ \|Category\|FullyQ"
echo "  root with the same password (must be refused):"
pw_try root | grep -v "Warning: Perm\|위치\|^+ \|Category\|FullyQ"
echo "  reboot: the account and password come back"
vps "Restart-VM $FR_VM -Force; Start-Sleep 65" >/dev/null
for i in $(seq 1 30); do [ -n "$(vmip)" ] && api /api/v1/health 2>/dev/null | grep -q ok && break; sleep 5; done
pw_try nasadmin | grep -v "Warning: Perm\|위치\|^+ \|Category\|FullyQ"
con 'rm -f /boot/config/admin.hash /boot/config/ssh/admin.shadow; echo admin removed' | tail -1

echo "===== 5. turn off"
vps "\$b = @{ enabled = \$false; authorizedKeys = '$PUB' } | ConvertTo-Json; (Invoke-WebRequest -UseBasicParsing -Method Put -Uri 'http://$(vmip)/api/v1/system/ssh' -ContentType 'application/json' -Body \$b).Content"
echo
ssh_try -i "$KEYDIR\\id_ed25519"
echo done
