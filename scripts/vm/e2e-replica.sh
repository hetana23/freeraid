#!/usr/bin/env bash
# VM end-to-end test of backup jobs to another NAS (internal/replica). The
# "other NAS" is this VM's own SMB share nas2 (mounted over its own address),
# so the mount, rsync and #versions paths are real; a separate box is not.
#  1. source files, target share and user
#  2. "연결 확인": wrong password, missing share, unreachable host, right
#  3. versions job: first copy (recycle bin left out, owner nobody:users)
#  4. change + delete: old copies land in #versions/<time>
#  5. stop in the middle, run again: it goes on and the copy is complete
#  6. the password is never sent back, nothing left mounted
#  7. on a schedule (every minute)
#  8. mirror mode
#  9. a failing job: result and notification
# 10. reboot: jobs and the last result come back
# 12. pull (the other NAS → this one): read-only mount, a new folder owned
#     nobody:users, a folder with other files refused, versions kept here
# Expects a running array; keeps its config.
set -u
cd "$(dirname "$0")/../.."
source scripts/vm/vmlib.sh
TMP=${TMPDIR:-/tmp}
export FR_SCHEME=https # the test turns HTTPS on itself (as an installed NAS has it); HTTP only redirects
PW='Backup-Pass-42'
api_call() { # <method> <path> [json]: print "HTTP <code> <body>"
	vps "$(tlsok)try { \$r=Invoke-WebRequest -UseBasicParsing -Method $1 -Uri '$(vmbase)$2' -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes('${3:-}')); 'HTTP ' + [int]\$r.StatusCode + ' ' + \$r.Content } catch { 'HTTP ' + [int]\$_.Exception.Response.StatusCode + ' ' + \$_.ErrorDetails.Message }"
}
show() { # print the jobs, one line each
	api /api/v1/backup-jobs | python3 -c "
import sys,json
for j in json.load(sys.stdin):
  l=j.get('last') or {}
  print('   %s %s %s running=%s pw=%s last: ok=%s by=%s files=%s bytes=%s pruned=%s err=%s' % (j['name'], j['mode'], j['schedule'], j['running'], j['hasPassword'], l.get('ok'), l.get('by'), l.get('files'), l.get('bytes'), l.get('pruned'), l.get('error')))"
}
wait_done() { # <job>: wait until it is not running, printing progress now and then
	local i p
	for i in $(seq 1 150); do
		p=$(api /api/v1/backup-jobs | python3 -c "import sys,json; j=[x for x in json.load(sys.stdin) if x['name']=='$1'][0]; print(j.get('progress','') if j['running'] else 'DONE')")
		[ "$p" = DONE ] && break
		[ $((i % 3)) = 1 ] && echo "   … $p"
		sleep 2
	done
	show
}
ok() { if eval "$2"; then echo "   ok: $1"; else echo "   FAIL: $1"; fi; }

echo "===== 0. new image, same array config"
pull_file /boot/config/openraid.yaml "$TMP/array.yaml"
grep -q 'backend: snapraid' "$TMP/array.yaml" || { echo "FAIL: could not read the array config"; exit 1; }
scripts/vm/tls-on.py "$TMP/array.yaml" >/dev/null
vm_update_boot
push_file "$TMP/array.yaml" /boot/config/openraid.yaml
con 'systemctl restart openraidd; sleep 15; cat /etc/openraid-version 2>/dev/null; openraidd -version 2>/dev/null; findmnt -n /mnt/user >/dev/null && echo pool up' | tail -2
IP=$(vmip)
echo "   VM $IP"
api /api/v1/backup-jobs | grep -q '^\[' || { echo "FAIL: backup-jobs API not reachable"; exit 1; }

echo "===== 1. source files, target share nas2 and user bk"
for x in backup-jobs/photos shares/nas2 shares/data share-users/bk; do api_call DELETE /api/v1/$x >/dev/null; done
con 'rm -rf /mnt/user/data/사진 /mnt/user/nas2; mkdir -p /mnt/user/data/사진/2024 "/mnt/user/data/사진/#recycle" && echo v1 > /mnt/user/data/사진/2024/a.jpg && echo b > /mnt/user/data/사진/b.jpg && echo x > "/mnt/user/data/사진/#recycle/old.jpg" && head -c 200M /dev/urandom > /mnt/user/data/사진/big.bin && chown -R nobody:users /mnt/user/data && echo made' | tail -1
api_call POST /api/v1/share-users "{\"name\":\"bk\",\"password\":\"$PW\"}"; echo
api_call POST /api/v1/shares '{"name":"data","access":"public-read","users":["bk"]}'; echo
api_call POST /api/v1/shares '{"name":"nas2","comment":"백업 받는 쪽 (다른 NAS 역할)","access":"private","users":["bk"]}'; echo
sleep 3
con 'systemctl is-active smbd'

echo "===== 2. 연결 확인"
t() { api_call POST /api/v1/backup-jobs-test "$1"; echo; }
echo "  wrong password:";   t "{\"host\":\"$IP\",\"share\":\"nas2\",\"user\":\"bk\",\"password\":\"wrong\"}"
echo "  missing share:";    t "{\"host\":\"$IP\",\"share\":\"nope\",\"user\":\"bk\",\"password\":\"$PW\"}"
echo "  unreachable host:"; s=$(date +%s); t "{\"host\":\"192.0.2.1\",\"share\":\"x\",\"user\":\"bk\",\"password\":\"$PW\"}"; echo "   ($(( $(date +%s) - s ))s)"
echo "  bad host name:";    t '{"host":"a b","share":"x"}'
echo "  right:";            t "{\"host\":\"$IP\",\"share\":\"nas2\",\"user\":\"bk\",\"password\":\"$PW\"}"
con 'findmnt -rn | grep -c backup-target; ls -A /mnt/user/nas2 | wc -l; ls -A /run/openraid/backup-jobs 2>/dev/null | wc -l' | tail -3 | tr '\n' ' '; echo '(mounted, files left in nas2, credentials left: all 0)'

echo "===== 3. versions job: first copy"
JOB="{\"name\":\"photos\",\"description\":\"가족 사진\",\"source\":\"data/사진\",\"host\":\"$IP\",\"share\":\"nas2\",\"path\":\"openraid/사진\",\"user\":\"bk\",\"password\":\"$PW\",\"mode\":\"versions\",\"keepDays\":30,\"schedule\":\"off\"}"
api_call POST /api/v1/backup-jobs "$JOB"; echo
api_call POST /api/v1/backup-jobs/photos/run; echo
wait_done photos
con 'cd /mnt/user/nas2/openraid/사진 && find . -printf "%M %u:%g %s %p\n" | sort -k4; md5sum /mnt/user/data/사진/big.bin big.bin | cut -c1-32 | uniq | wc -l'
api /api/v1/backup-jobs/photos/log | python3 -c "import sys,json; print(''.join('   | '+l+'\n' for l in json.load(sys.stdin)['log'].splitlines()[-6:]))"

echo "===== 4. change one file, delete one: old copies kept in #versions"
con 'echo v2-changed > /mnt/user/data/사진/2024/a.jpg; rm /mnt/user/data/사진/b.jpg; echo new > /mnt/user/data/사진/c.jpg; chown -R nobody:users /mnt/user/data/사진' >/dev/null
api_call POST /api/v1/backup-jobs/photos/run >/dev/null
wait_done photos
con 'cd /mnt/user/nas2/openraid/사진 && find . -type f | sort; echo "a now: $(cat 2024/a.jpg)  a kept: $(cat "#versions"/*/2024/a.jpg)  b kept: $(cat "#versions"/*/b.jpg)"'

echo "===== 5. stop in the middle, then run again"
con 'head -c 2500M /dev/urandom > /mnt/user/data/사진/big2.bin; chown nobody:users /mnt/user/data/사진/big2.bin; echo made' | tail -1
api_call POST /api/v1/backup-jobs/photos/run >/dev/null
sleep 1; show
api_call POST /api/v1/backup-jobs/photos/stop; echo
show
con 'ls -la /mnt/user/nas2/openraid/사진/ /mnt/user/nas2/openraid/사진/.rsync-partial 2>&1 | grep -E "big2|partial"; findmnt -rn | grep -c backup-target; pgrep -c rsync'
api_call POST /api/v1/backup-jobs/photos/run >/dev/null
wait_done photos
con 'md5sum /mnt/user/data/사진/big2.bin /mnt/user/nas2/openraid/사진/big2.bin | cut -c1-32 | uniq | wc -l; ls -A /mnt/user/nas2/openraid/사진/ | tr "\n" " "' | tail -2

echo "===== 6. the password stays on the server"
api /api/v1/backup-jobs | grep -c "$PW" | sed 's/^/   password in the API answer: /'
con 'ls -l /boot/config/backup-jobs/; grep -c Backup-Pass /boot/config/backup-jobs/photos.yaml; findmnt -rn | grep -c backup-target; ls -A /run/openraid/backup-jobs | tr "\n" " "' | tail -6

echo "===== 7. schedule: every minute"
api_call PUT /api/v1/backup-jobs/photos "${JOB/\"schedule\":\"off\"/\"schedule\":\"* * * * *\"}" | sed "s/$PW/***/"; echo
api_call PUT /api/v1/backup-jobs/photos "$(echo "$JOB" | sed "s/\"password\":\"$PW\"/\"password\":\"\"/; s/\"schedule\":\"off\"/\"schedule\":\"* * * * *\"/")"; echo
sleep 80
show
api_call PUT /api/v1/backup-jobs/photos "$(echo "$JOB" | sed "s/\"password\":\"$PW\"/\"password\":\"\"/")" >/dev/null
sleep 5; wait_done photos

echo "===== 8. mirror mode: deletions follow, nothing new in #versions"
api_call POST /api/v1/backup-jobs "{\"name\":\"mirror\",\"source\":\"data/사진/2024\",\"host\":\"$IP\",\"share\":\"nas2\",\"path\":\"mirror\",\"user\":\"bk\",\"password\":\"$PW\",\"mode\":\"mirror\",\"schedule\":\"off\"}"; echo
con 'echo z > /mnt/user/data/사진/2024/z.jpg' >/dev/null
api_call POST /api/v1/backup-jobs/mirror/run >/dev/null; wait_done mirror >/dev/null
con 'rm /mnt/user/data/사진/2024/z.jpg' >/dev/null
api_call POST /api/v1/backup-jobs/mirror/run >/dev/null; wait_done mirror
con 'ls -A /mnt/user/nas2/mirror | tr "\n" " "' | tail -1

echo "===== 9. a failing job: wrong password now"
api_call PUT /api/v1/share-users/bk/password '{"password":"Changed-Pass-77"}'; echo
api_call POST /api/v1/backup-jobs/mirror/run >/dev/null; wait_done mirror
api /api/v1/notifications | python3 -c "
import sys,json
d=json.load(sys.stdin); l=d if isinstance(d,list) else d.get('events') or d.get('items') or []
print(''.join('   notice: %s — %s\n' % (n.get('title'), n.get('message')) for n in l if '백업' in (n.get('title') or '')))"
api_call PUT /api/v1/share-users/bk/password "{\"password\":\"$PW\"}" >/dev/null

echo "===== 10. reboot: jobs and last results come back"
vps "Restart-VM $FR_VM -Force; Start-Sleep 75" >/dev/null
show
api_call POST /api/v1/backup-jobs/mirror/run >/dev/null; wait_done mirror

echo "===== 11. delete a job: the copy stays"
api_call DELETE /api/v1/backup-jobs/mirror; echo
con 'ls /boot/config/backup-jobs/ | tr "\n" " "; ls -A /mnt/user/nas2/mirror | wc -l' | tail -2
echo "===== 12. pull: the other NAS's folder into this NAS"
echo "  connection check (read only, folder must exist):"
t "{\"direction\":\"pull\",\"host\":\"$IP\",\"share\":\"nas2\",\"path\":\"openraid/사진\",\"user\":\"bk\",\"password\":\"$PW\"}"
t "{\"direction\":\"pull\",\"host\":\"$IP\",\"share\":\"nas2\",\"path\":\"nope\",\"user\":\"bk\",\"password\":\"$PW\"}"
PULL="{\"name\":\"pull\",\"direction\":\"pull\",\"source\":\"data/받은백업/사진\",\"host\":\"$IP\",\"share\":\"nas2\",\"path\":\"openraid/사진\",\"user\":\"bk\",\"password\":\"$PW\",\"mode\":\"versions\",\"keepDays\":30,\"schedule\":\"off\"}"
api_call POST /api/v1/backup-jobs "$PULL"; echo
# the VM's disks are small: drop the 2.5 GB file before a third copy of it
con 'rm -rf /mnt/user/data/받은백업 /mnt/user/data/사진/big2.bin /mnt/user/nas2/openraid/사진/big2.bin "/mnt/user/nas2/openraid/사진/#versions"; df -h /mnt/user | tail -1' | tail -1
api_call POST /api/v1/backup-jobs/pull/run >/dev/null
sleep 2; con 'findmnt -rn -o TARGET,OPTIONS | grep backup-target | cut -c1-60' | tail -1
wait_done pull
con 'cd /mnt/user/data/받은백업/사진 && find . -maxdepth 2 -printf "%M %u:%g %p\n" | sort -k3 | head -12; cat .openraid-backup; md5sum big.bin /mnt/user/nas2/openraid/사진/big.bin | cut -c1-32 | uniq | wc -l; ls -ld /mnt/user/data/받은백업'
echo "  a change over there is kept here in #versions:"
con 'echo v3-remote > /mnt/user/nas2/openraid/사진/c.jpg' >/dev/null
api_call POST /api/v1/backup-jobs/pull/run >/dev/null; wait_done pull >/dev/null
con 'cd /mnt/user/data/받은백업/사진 && cat c.jpg && cat "#versions"/*/c.jpg' | tail -2
echo "  into a folder that already has files (data/사진): refused, nothing touched:"
api_call POST /api/v1/backup-jobs "$(echo "$PULL" | sed 's/"name":"pull"/"name":"pull2"/; s#data/받은백업/사진#data/사진#')"; echo
con 'find /mnt/user/data/사진 -type f | wc -l' | tail -1
api_call POST /api/v1/backup-jobs/pull2/run >/dev/null; wait_done pull2 | grep pull2
con 'find /mnt/user/data/사진 -type f | wc -l; ls /mnt/user/data/사진/.openraid-backup 2>&1 | tail -1' | tail -2
for x in pull pull2 photos; do api_call DELETE /api/v1/backup-jobs/$x >/dev/null; done
echo done
