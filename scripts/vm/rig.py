"""Runs on the test VM: boots a second freeRaid in an emulated PC with an
IOMMU, an audio card, a spare USB device and a second network port, makes an
array there and gives the devices to a VM inside it. Prints what happened.
rig.py <alpine.iso> <screenshot.png>"""
import base64, json, os, re, socket, ssl, subprocess, sys, time, urllib.request
iso, shot = sys.argv[1:3]
D = os.path.dirname(iso) + '/rig'
sh = lambda c: subprocess.run(c, shell=True, capture_output=True, text=True).stdout.strip()
sh(f'mkdir -p {D}; umount {D}/m; rm -f {D}/*.img {D}/*.sock')
# The boot disk with fresh settings (no array, no login).
boot = sh("lsblk -rno PKNAME,LABEL | grep FREERAID | cut -d' ' -f1")
sh(f'cp --sparse=always /dev/{boot} {D}/boot.img; mkdir -p {D}/m; mount -o loop,offset=1048576 {D}/boot.img {D}/m')
cfg = open('/usr/share/freeraid/freeraid.yaml').read().replace('server:', 'server:\n  allow_remote_changes: true', 1)
sh(f'rm -rf {D}/m/config/*'); open(f'{D}/m/config/freeraid.yaml', 'w').write(cfg)
sh(f'umount {D}/m; truncate -s 6G {D}/d1.img; cp /usr/share/OVMF/OVMF_VARS_4M.fd {D}/vars.img')
q = subprocess.Popen(['qemu-system-x86_64', '-enable-kvm', '-cpu', 'host', '-smp', '2', '-m', '3000', '-machine', 'q35,kernel-irqchip=split',
    '-device', 'intel-iommu,intremap=on,caching-mode=on', '-display', 'none', '-nodefaults', '-vga', 'std',
    '-drive', 'if=pflash,unit=0,format=raw,readonly=on,file=/usr/share/OVMF/OVMF_CODE_4M.fd', '-drive', f'if=pflash,unit=1,format=raw,file={D}/vars.img',
    '-device', 'virtio-scsi-pci',
    '-drive', f'if=none,id=b,format=raw,file={D}/boot.img', '-device', 'scsi-hd,drive=b,serial=BOOT,bootindex=0',
    '-drive', f'if=none,id=d1,format=raw,file={D}/d1.img', '-device', 'scsi-hd,drive=d1,serial=RIGDISK1',
    '-netdev', 'user,id=n1,hostfwd=tcp:127.0.0.1:18443-:443', '-device', 'virtio-net-pci,netdev=n1',
    '-device', 'e1000e,id=spare', '-audiodev', 'none,id=a0', '-device', 'ich9-intel-hda,id=snd', '-device', 'hda-output,audiodev=a0',
    '-device', 'qemu-xhci,id=xh', '-device', 'usb-tablet,bus=xh.0',
    '-serial', f'unix:{D}/tty.sock,server=on,wait=off'], stderr=open(f'{D}/qemu.log', 'w'))
ctx = ssl._create_unverified_context()
def api(method, path, body=None, raw=None, timeout=90):
    r = urllib.request.Request('https://127.0.0.1:18443/api/v1' + path, method=method, data=raw if raw is not None else json.dumps(body).encode() if body is not None else None, headers={'Content-Type': 'application/json'})
    try:
        t = urllib.request.urlopen(r, context=ctx, timeout=timeout).read().decode()
        return json.loads(t) if t else 'ok'
    except urllib.error.HTTPError as e:
        return f'{e.code} {e.read().decode()}'
def up(n=90):
    for _ in range(n):
        try:
            if api('GET', '/health', timeout=3)['status'] == 'ok': return True
        except Exception: time.sleep(2)
def job():
    time.sleep(2)
    while api('GET', '/jobs')[0]['state'] == 'running': time.sleep(1)
    return api('GET', '/jobs')[0]['state']
tty = None
def run(cmd, t=20):
    """A command on the inner freeRaid's serial console."""
    global tty
    if not tty:
        tty = socket.socket(socket.AF_UNIX); tty.connect(f'{D}/tty.sock'); tty.settimeout(1)
        for s in ('\n', 'root\n', 'freeraid\n', 'stty -echo; PS1=\n', 'dmesg -n 1\n'): tty.sendall(s.encode()); time.sleep(2.5)
    try:
        while tty.recv(65536): pass
    except socket.timeout: pass
    tty.sendall((cmd + '; echo E""ND\n').encode()); out = b''; end = time.time() + t
    while b'END' not in out and time.time() < end:
        try: out += tty.recv(65536)
        except socket.timeout: pass
    return re.sub(r'\x1b\[[?0-9;]*[a-zA-Z]', '', out.decode(errors='replace')).replace('\r', '').split('END')[0].strip()
try:
    print('inner freeRaid up:', up())
    disk = [d for d in api('GET', '/disks') if not d['system']][0]
    p = api('POST', '/storage/plans', {'op': 'create', 'params': {'parity': [], 'data': [disk['id']], 'filesystem': 'xfs'}})
    print('create:', p['title'] if isinstance(p, dict) else p)
    api('POST', f"/storage/plans/{p['id']}/apply", {'acknowledged': True}); print(job()); time.sleep(15); up(); time.sleep(10)
    print('array:', api('GET', '/array')['state'])
    dev = api('GET', '/vm-devices')
    print('IOMMU:', dev['iommu'])
    for x in dev['pci'] + dev['usb']: print('  ', x['id'], x['kind'], x['name'][:50], '|', x.get('blocked') or 'free', x.get('group') or '')
    snd = [x['id'] for x in dev['pci'] if x['kind'] == 'audio' and not x.get('blocked')]
    usb = [x['id'] for x in dev['usb'] if not x.get('blocked')]
    bad = [x['id'] for x in dev['pci'] if x['kind'] == 'storage'][:1]
    print('upload:', api('PUT', '/isos/alpine.iso', raw=open(iso, 'rb').read()))
    vm = {'name': 'guest', 'os': 'linux', 'cpus': 1, 'memoryMB': 512, 'diskGB': 1, 'iso': 'alpine.iso', 'pci': snd, 'usb': usb}
    print('the NAS disk controller:', api('POST', '/vms', {**vm, 'pci': bad}))
    print('create VM:', api('POST', '/vms', vm))
    drv = f'basename $(readlink /sys/bus/pci/devices/{snd[0]}/driver)'
    print('audio driver before:', run(drv))
    print('start:', api('POST', '/vms/guest/start'))
    print('audio driver now:', run(drv), '| vfio node:', run('ls -la /dev/vfio | tail -1'))
    time.sleep(60)
    k = base64.b64encode(open('/root/k.py', 'rb').read()).decode()
    run('rm -f /tmp/k'); [run(f'printf %s {k[i:i+800]} >> /tmp/k') for i in range(0, len(k), 800)]; run('base64 -d /tmp/k > /root/k.py')
    run("python3 /root/k.py guest type 'root\\n'"); time.sleep(4)
    run("python3 /root/k.py guest type 'clear; lspci -k; lsusb; cat /proc/interrupts | grep -i hda\\n'", 40); time.sleep(6)
    run('python3 /root/k.py guest shot /run/freeraid/vms/guest/s.png')
    open(shot, 'wb').write(base64.b64decode(re.sub(r'\s', '', run('base64 -w0 /run/freeraid/vms/guest/s.png', 60))))
    print('stop:', api('POST', '/vms/guest/stop?force=1')); time.sleep(3)
    print('delete:', api('DELETE', '/vms/guest?disk=1'))
    time.sleep(2); print('audio driver after:', run(drv))
except Exception as e:
    print('ERROR', type(e).__name__, e); print(open(f'{D}/qemu.log').read()[-600:])
finally:
    q.kill(); q.wait(); sh(f'rm -rf {D}')
