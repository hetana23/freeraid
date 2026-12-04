"""Keeps using one-disk Synology volumes without formatting, in the Hyper-V VM.

Uses the disk in freeRaid, writes to it, cuts the power, and then opens it the
way DSM does (RAID and LVM, in the VM of disks.py) to see that DSM would still
find every file.
  python3 scripts/syno/keep.py [layout...]      replaces the VM's array config
"""
import shutil
from migrate import *
import disks

# layout: True when it must work, or the reason it must be refused with
KEEP = {'basic-ext4': True, 'basic-btrfs': True, 'shr-1disk': True, 'two-volumes': '볼륨이 2개', 'encrypted-volume': '볼륨이 2개', 'raid1': '디스크 여러 개'}
HOST = '''server:
  listen: ":80"
  tls_listen: ":443"
  web_dir: /usr/share/freeraid/web
  allow_remote_changes: true
storage:
  backend: host
system:
  metrics: host
'''
SHARES = ('photo', 'video', 'homes')

BACK = r'''
for m in $(seq 20); do [ -e $1 ] && break; sleep .2; done
D=$1; mdadm --assemble --run /dev/md2 ${D}PART || echo FAILED
PART=/dev/md2; vgchange -ay -q 2>/dev/null; for v in /dev/vg1/volume_1 /dev/vg1000/lv; do [ -e $v ] && PART=$v; done
dd if=$PART of=$2 bs=4M conv=fsync status=none || echo FAILED
'''


def vm_ready():
    for _ in range(60):
        if api('GET', '/api/v1/health')[0] == 200:
            return
        time.sleep(4)
    raise SystemExit('the web UI does not come up')


def state():
    _, a = api('GET', '/api/v1/array')
    return a.get('state') if isinstance(a, dict) else a


def no_array():
    if state() == 'started':
        _, p = api('POST', '/api/v1/storage/plans', {'op': 'stop'})
        api('POST', f"/api/v1/storage/plans/{p['id']}/apply", {})
        time.sleep(12)
    (WORK / 'host.yaml').write_text(HOST)
    sh(f'push_file {WORK}/host.yaml /boot/config/freeraid.yaml')
    con('systemctl restart freeraidd; sleep 8; echo ok')
    vm_ready()


def dsm_view(layout, raw):
    """The volume as DSM's RAID and LVM show it: an image, then its files."""
    out = WORK / 'back'
    shutil.rmtree(out, ignore_errors=True)
    out.mkdir()
    img = out / 'volume.img'
    with open(img, 'wb') as f:
        f.truncate(1300 << 20)
    part = '5' if layout.startswith('shr') else '3'
    log = disks.boot(out, [('s0', raw), ('s1', img)], BACK.replace('PART ||', part + ' ||'))
    if 'FAILED' in log or 'BUILT' not in log:
        return None, log[-800:]
    to = out / 'files'
    to.mkdir()
    if 'ext4' in layout:
        c = subprocess.run(['e2fsck', '-fn', img], capture_output=True, text=True)
        subprocess.run(['debugfs', '-R', f'rdump / {to}', img], capture_output=True)
    else:
        c = subprocess.run(['btrfs', 'check', '--readonly', '--force', img], capture_output=True, text=True)
        subprocess.run(['btrfs', 'restore', '-i', '-S', img, to], capture_output=True)
    return to, (c.returncode, (c.stdout + c.stderr)[-500:])


def keep(layout):
    want, fails = KEEP[layout], []

    def check(ok, what):
        print(f"    {'ok' if ok else 'FAIL'}: {what}"[:400], flush=True)
        if not ok:
            fails.append(what)
    no_array()
    known = {d['id'] for d in api('GET', '/api/v1/disks')[1]}
    raws = attach(layout, (1,) if layout == 'raid1' else ())
    time.sleep(33)
    new = [d for d in api('GET', '/api/v1/disks')[1] if d['id'] not in known]
    check(len(new) == 1, f'new disk {[d["id"] for d in new]}, holds {[d.get("contents") for d in new]}')
    _, plan = api('POST', '/api/v1/storage/plans', {'op': 'keep-shr', 'params': {'id': new[0]['id']}})
    api('POST', f"/api/v1/storage/plans/{plan['id']}/apply", {'acknowledged': True})
    if want is not True:
        time.sleep(4)
        j = wait_job('keep-shr')
        check(j['state'] == 'failed' and want in j.get('error', ''), f"refused: {j.get('error')}")
        detach()
        check(not (c := unchanged(layout, raws)), f'the refused disk is unchanged {c}')
        return fails
    time.sleep(30)
    vm_ready()
    check(state() == 'started', f'array {state()}')
    src = files_of(layout)
    exp = {s: digest(listing(str(src / s))) for s in SHARES}
    for s in SHARES:
        got = vm_digest(f'/mnt/disk1/{s}')
        check(got == exp[s], f'{s}: {got}')
    # Use it, with a power cut in the middle of writing.
    con("cd /mnt/disk1/photo && mkdir -m 777 -p /mnt/disk1/photo/freeraid && head -c 20000000 /dev/zero | tr '\\0' x > freeraid/new.bin && echo hi > freeraid/hello.txt && sync && rm same.txt && sync")
    vm = os.environ.get('FR_VM', 'freeraid-dev')
    con('systemd-run --collect bash -c "while :; do head -c 5000000 /dev/urandom > /mnt/disk1/photo/freeraid/busy.\\$RANDOM; done"; sleep 4; ls /mnt/disk1/photo/freeraid | head -3')
    sh(f"vps 'Stop-VM {vm} -TurnOff -Force; Start-Sleep 2; Start-VM {vm}; Start-Sleep 45'")
    vm_ready()
    time.sleep(20)
    sh(f'push_file {WORK}/list.py /run/list.py')
    check(state() == 'started', f'array after a power cut: {state()}')
    for s in ('video', 'homes'):
        got = vm_digest(f'/mnt/disk1/{s}')
        check(got == exp[s], f'{s} after a power cut: {got}')
    check(con('cat /mnt/disk1/photo/freeraid/hello.txt').strip() == 'hi', 'the file written before is there')
    _, p = api('POST', '/api/v1/storage/plans', {'op': 'stop'})
    api('POST', f"/api/v1/storage/plans/{p['id']}/apply", {})
    time.sleep(15)
    check(not con('dmsetup ls | grep freeraid').strip(), 'closed')
    detach()
    raw, v = WORK / 'kept.raw', WSL / f'{layout}-0.vhdx'
    run('qemu-img', 'convert', '-f', 'vhdx', '-O', 'raw', v, raw)
    v.unlink()
    to, fsck = dsm_view(layout, raw)
    check(to is not None and fsck[0] == 0, f'DSM side opens it, filesystem check {fsck}')
    if to:
        for s in ('video', 'homes'):
            got = digest(listing(str(to / s)))
            check(got == exp[s], f'DSM side {s}: {got}')
        check((to / 'photo/freeraid/hello.txt').read_text() == 'hi\n', 'DSM side: the new file')
        check(not (to / 'photo/same.txt').exists(), 'DSM side: the deleted file is gone')
    return fails


def files_of(layout):
    return disks.files(disks.LAYOUTS[layout][1])


if __name__ == '__main__':
    old = WORK / 'array.yaml'
    sh(f'pull_file /boot/config/freeraid.yaml {old}')
    sh(f'push_file {WORK}/list.py /run/list.py')
    for n in sys.argv[1:] or KEEP:
        print(f'== {n}', flush=True)
        try:
            f = keep(n)
            print(f'ok   {n}' if not f else f'FAIL {n}', flush=True)
        except BaseException as e:
            print('FAIL', n, repr(e)[:600], flush=True)
            detach()
    no_array()
    sh(f'push_file {old} /boot/config/freeraid.yaml')
    con('systemctl restart freeraidd; sleep 12; echo ok')
