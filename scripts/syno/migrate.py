"""Moves the disks of disks.py into freeRaid in the Hyper-V test VM.

For each case: attach the disks, copy them in through the API, compare every
file, and check that the disks have not changed by a single byte.
  python3 scripts/syno/migrate.py [case...]     needs a running array in the VM
"""
from common import *
from disks import LAYOUTS, files

WIN, WSL = 'C:\\freeraid-dev\\syno', Path('/mnt/c/freeraid-dev/syno')
# case: (layout, disks left out, what must happen)
#   'copy'        everything arrives
#   'part: text'  everything that can be read arrives, and the job says what not
#   'refuse'      nothing is copied, with a reason
CASES = {n: (n, (), 'copy') for n in (
    'basic-ext4', 'basic-btrfs', 'shr-1disk', 'jbod', 'jbod-lvm-ext4', 'raid0', 'raid1', 'raid5', 'raid6', 'raid10',
    'shr1-mixed', 'shr2', 'two-volumes', 'power-cut', 'stale-mirror', 'raid0-uneven-old', 'raid0-uneven-new')}
CASES |= {
    'encrypted-volume': ('encrypted-volume', (), 'part: 암호화된 볼륨'),
    'raid1-one-left': ('raid1', (0,), 'copy'),
    'raid5-one-missing': ('raid5', (1,), 'copy'),
    'raid6-two-missing': ('raid6', (0, 2), 'copy'),
    'shr1-small-missing': ('shr1-mixed', (0,), 'copy'),
    'shr2-two-missing': ('shr2', (0, 4), 'copy'),
    'expanding': ('expanding', (), 'refuse'),
    'raid0-three-sizes': ('raid0-three-sizes', (), 'fail: RAID 0'),
    'raid5-two-missing': ('raid5', (0, 1), 'refuse'),
    'raid0-one-missing': ('raid0', (1,), 'refuse'),
    'jbod-one-missing': ('jbod', (2,), 'refuse'),
    'same-name': ('same-name', (), 'copy'),
}

CASES |= {n: (n, (), 'copy') for n in LAYOUTS if n.startswith('x-')} | {
    'shr1-three-sizes': ('shr1-three-sizes', (), 'copy'),
    'old-format': ('old-format', (), 'copy'),
    'damaged-file': ('damaged-file', (), 'part: movie 2.mkv'),
    # Interrupted in the middle, then done again: all files, nothing left behind.
    'killed': ('raid5', (), 'again: systemctl kill -s KILL freeraidd'),
    'power-off': ('shr1-mixed', (), 'again: echo b > /proc/sysrq-trigger'),
    'unplugged': ('jbod', (), 'again: for d in /sys/block/sd*; do n=$(cat $d/size); [ $n -gt 600000 ] && [ $n -lt 1500000 ] && echo 1 > $d/device/delete; done'),
    'disk-full': ('raid1', (), 'full'),
    'twice': ('basic-ext4', (), 'twice'),
    'two-at-once': (('basic-ext4', 'same-name'), (), 'copy'),
}

# Runs in the VM and here: one line per file, then a digest of all of them.
LIST = r'''
import hashlib,os,sys
def listing(root):
    out=[]
    root=os.fsencode(root)
    for d,ds,fs in os.walk(root):
        rel=os.path.relpath(d,root)
        ds[:]=[x for x in ds if x not in (b'@eaDir',b'#recycle') and not (rel==b'.' and (x==b'lost+found' or x[:1]==b'@' and x[-1:]!=b'@'))]
        for f in fs+[x for x in ds if os.path.islink(os.path.join(d,x))]:
            p=os.path.join(d,f)
            if os.path.islink(p): h='link '+os.fsdecode(os.readlink(p))
            else:
                m=hashlib.sha256()
                with open(p,'rb') as o:
                    while b:=o.read(1<<20): m.update(b)
                h=m.hexdigest()
                st=os.stat(p)
            out.append(repr(os.path.relpath(p,root))+' '+h)
    return sorted(out)
'''


def sh(cmd, timeout=900):
    r = subprocess.run(['bash', '-c', f'cd {REPO}; source scripts/vm/vmlib.sh; source scripts/vm/netlib.sh; {cmd}'],
                       capture_output=True, text=True, errors='replace', timeout=timeout)
    return r.stdout


def con(cmd, timeout=900):
    import shlex
    return '\n'.join(l for l in sh('con ' + shlex.quote(cmd), timeout).splitlines() if not l.startswith('###'))


def vm_digest(path):
    out = con(f'python3 /run/list.py {path}')
    return next((l.strip() for l in out.splitlines() if l.startswith('digest ')), out[-300:])


exec(LIST)


def digest(lines):
    return f'digest {len(lines)} ' + hashlib.sha256('\n'.join(lines).encode()).hexdigest()[:32]


def api(method, path, body=None):
    import shlex
    out = sh(f"IP=$(vmip | tr -d '\\r'); at $IP {method} {path} " + (shlex.quote(json.dumps(body)) if body is not None else ''))
    _, _, rest = out.partition('HTTP ')
    code, _, text = rest.partition(' ')
    try:
        return int(code), json.loads(text)
    except ValueError:
        return int(code or 0), text.strip()


def wait_job(kind):
    for _ in range(400):
        _, jobs = api('GET', '/api/v1/jobs')
        j = next((j for j in jobs if j['kind'] == kind), None) if isinstance(jobs, list) else None
        if j and j['state'] != 'running':
            return j
        time.sleep(3)
    raise SystemExit('job does not end')


def expected(layout):
    lines = listing(str(files(LAYOUTS[layout][1])))
    extra = {'power-cut': {'photo/last/note.txt': b'written just before the power cut\n'}, 'stale-mirror': {'photo/changed-later.txt': b'new\n'}}
    for p, data in extra.get(layout, {}).items():
        lines.append(repr(p.encode()) + ' ' + hashlib.sha256(data).hexdigest())
    if layout == 'damaged-file':
        lines = [l for l in lines if 'movie 2.mkv' not in l]
    return digest(sorted(lines))


def vhdx(layout, raw):
    return WSL / f'{layout}-{raw.stem}.vhdx'


def plug(layout, raws):
    vm = os.environ.get('FR_VM', 'freeraid-dev')
    ps = ''.join(f"Add-VMHardDiskDrive -VMName {vm} -Path '{WIN}\\{vhdx(layout, r).name}';" for r in raws)
    print(sh(f'vps "{ps}"').strip(), end='')


def attach(layout, without):
    WSL.mkdir(exist_ok=True)
    raws = [p for p in sorted((WORK / 'disks' / layout).glob('*.raw')) if int(p.stem) not in without]
    for p in raws:
        run('qemu-img', 'convert', '-f', 'raw', '-O', 'vhdx', '-o', 'subformat=dynamic', p, vhdx(layout, p))
    plug(layout, raws)
    return raws


def detach():
    vm = os.environ.get('FR_VM', 'freeraid-dev')
    sh(f"""vps 'Get-VMHardDiskDrive {vm} | Where-Object Path -like "*\\syno\\*" | Remove-VMHardDiskDrive; Start-Sleep 3'""")


def unchanged(layout, raws):
    out = []
    for p in raws:
        r = subprocess.run(['qemu-img', 'compare', '-f', 'raw', '-F', 'vhdx', str(p), str(vhdx(layout, p))], capture_output=True, text=True)
        if r.returncode:
            out.append(f'DISK CHANGED {p.name}: {r.stdout.strip()} {r.stderr.strip()}')
        vhdx(layout, p).unlink(missing_ok=True)
    return out


def sources():
    for _ in range(12):
        _, src = api('GET', '/api/v1/storage/import-sources')
        if isinstance(src, dict) and src.get('raid'):
            return src['raid']
        time.sleep(6)
    return []


def copy_in(host):
    """Plans and runs a copy: (code, refusal or job)."""
    code, plan = api('POST', '/api/v1/storage/plans', {'op': 'copy-in', 'params': {'raid': host}})
    if code != 200 and code != 201:
        return code, plan.get('error', plan) if isinstance(plan, dict) else plan
    api('POST', f"/api/v1/storage/plans/{plan['id']}/apply", {'acknowledged': True})
    time.sleep(4)
    return code, wait_job('copy-in')


LEFT = 'dmsetup ls | grep -E "frimport|frlayer|vg1"; grep ^md /proc/mdstat; losetup -a | grep -v squashfs; ls /mnt/disk*/system | grep frlayer; findmnt -rno TARGET | grep /mnt/import'


def vm_up():
    for _ in range(60):
        if api('GET', '/api/v1/health')[0] == 200 and ((lambda a: a if isinstance(a, dict) else {})(api('GET', '/api/v1/array')[1])).get('state') == 'started':
            return
        time.sleep(4)
    raise SystemExit('the VM or its array does not come up')


def case(name):
    layout, without, want = CASES[name]
    layouts = layout if isinstance(layout, tuple) else (layout,)
    free_cache()
    vm_up()
    raws = {l: attach(l, without) for l in layouts}
    time.sleep(33)  # discovery cache
    fails = []

    def check(ok, what):
        if not ok:
            fails.append(str(what)[:700])
    src = sources()
    check(len(src) == len(layouts), f'sources: {src}')
    digests = []
    if want == 'full':
        con('for d in /mnt/disk?; do fallocate -l $(($(df --output=avail -B1 $d | tail -1) - 60000000)) $d/filler; done')
    for s in src:
        folder = '/mnt/user/imported-' + s['host']
        if want.startswith('again: '):
            act = want[7:]
            (WORK / 'act.sh').write_text(f"until pgrep -x rsync && [ $(du -scm /mnt/disk?/imported-* | tail -1 | cut -f1) -gt 60 ]; do sleep .05; done >/dev/null 2>&1\npkill -STOP -x rsync; sync; {act}\npkill -CONT -x rsync\n")
            sh(f'push_file {WORK}/act.sh /run/act.sh')
            con('systemd-run --collect bash /run/act.sh')  # a plain background job ends with the console login
            code, plan = api('POST', '/api/v1/storage/plans', {'op': 'copy-in', 'params': {'raid': s['host']}})
            api('POST', f"/api/v1/storage/plans/{plan['id']}/apply", {'acknowledged': True})
            time.sleep(45)
            vm_up()
            jobs = api('GET', '/api/v1/jobs')[1]
            j = next((j for j in jobs if j['kind'] == 'copy-in'), {})
            print('    interrupted:', j.get('state'), str(j.get('error'))[:200])
            check('끊겼습니다' in str(j.get('error')), f'the interruption is not reported: {j.get("error")}')
            if name == 'unplugged':
                detach()
                plug(layout, raws[layout])
            sh(f'push_file {WORK}/list.py /run/list.py')
            time.sleep(33)
            sources()
        code, j = copy_in(s['host'])
        if want in ('refuse', 'full'):
            said = j if isinstance(j, str) else j.get('error') or ''
            check(code == 409 if want == 'refuse' else '여유 공간' in said, f'not refused: {code} {j}')
            print('    says:', said)
            con('rm -f /mnt/disk?/filler')
            continue
        if not isinstance(j, dict) or 'state' not in j:
            check(False, f'plan: {code} {j}')
            continue
        err = j.get('error') or ''
        if want.startswith('fail: '):
            check(j['state'] == 'failed' and want[6:] in err, j)
            print('    says:', err[:300])
            continue
        # The encrypted shared folder in every set is reported on purpose.
        check('암호화된 공유 폴더' in err or want.startswith('part') and want[6:] in err + str(j.get('log')), f"{j['state']}: {err} {(j.get('log') or [])[-4:]}")
        if want.startswith('part: '):
            check(want[6:] in err + str(j.get('log')), f'says {err}')
            print('    says:', err[:300])
        if want == 'twice':
            v = con(f'ls {folder}').split()[0]
            con(f'echo mine > {folder}/{v}/photo/same.txt')
            code, j = copy_in(s['host'])
            kept = con(f'cat {folder}/{v}/photo/same.txt.*')
            check(kept.strip() == 'mine', f'the changed file was lost: {kept}')
            con(f'rm {folder}/{v}/photo/same.txt.*')
        vols = con(f'ls {folder}').split()
        check(len(vols) == (2 if layout == 'two-volumes' else 1), f'volumes {vols}')
        for v in vols:
            if name == 'damaged-file':
                kept = con(f'stat -c %s "{folder}/{v}/video/movie 2.손상.mkv"; rm "{folder}/{v}/video/movie 2.손상.mkv"')
                check(kept.strip() == '60008194', f'what could be read is not there: {kept}')
            digests.append(vm_digest(f'{folder}/{v}'))
    exp = sorted(expected(l) for l in layouts for _ in range(2 if l == 'two-volumes' else 1)) if want not in ('refuse', 'full') and not want.startswith('fail') else []
    check(sorted(digests) == exp, f'files differ: {digests}, expected {exp}')
    left = con(LEFT)
    check(not left.strip(), f'left behind: {left}')
    con('rm -rf /mnt/user/imported-*')
    detach()
    for l in layouts:
        fails += unchanged(l, raws[l])
    print(f'ok   {name}  {digests}' if not fails else f'FAIL {name}: ' + ' | '.join(fails), flush=True)


if __name__ == '__main__':
    prog = WORK / 'list.py'
    prog.write_text(LIST + "l=listing(sys.argv[1]); print('digest',len(l),hashlib.sha256('\\n'.join(l).encode()).hexdigest()[:32])\n")
    sh(f'push_file {prog} /run/list.py')
    detach()
    for n in sys.argv[1:] or CASES:
        need = CASES[n][0] if isinstance(CASES[n][0], tuple) else (CASES[n][0],)
        if not all((WORK / 'disks' / l / 'done').exists() for l in need):
            print('FAIL', n, 'disks not built')
            continue
        try:
            case(n)
        except Exception as e:
            print('FAIL', n, repr(e)[:600], flush=True)
            detach()
