"""Runs on the NAS: type into a VM and look at its screen over QMP.
   guestkeys.py <vm> type 'text' | shot <file.png>   (\\n = Enter)"""
import json, socket, sys, time
vm, what, arg = sys.argv[1:4]
for _ in range(50):  # the daemon uses the same socket, one client at a time
    try:
        s = socket.socket(socket.AF_UNIX); s.settimeout(5); s.connect(f'/run/freeraid/vms/{vm}/qmp.sock')
        f = s.makefile('rw'); f.readline(); break
    except OSError:
        time.sleep(.2)
def q(cmd, **a):
    f.write(json.dumps({'execute': cmd, 'arguments': a}) + '\n'); f.flush()
    while True:
        r = json.loads(f.readline())
        if 'return' in r or 'error' in r:
            return r
q('qmp_capabilities')
if what == 'shot':
    print(q('screendump', filename=arg, format='png'))
else:
    M = {' ': 'spc', '\n': 'ret', '-': 'minus', '.': 'dot', '/': 'slash', ';': 'semicolon', '=': 'equal', ',': 'comma'}
    S = {':': 'semicolon', '>': 'dot', '&': '7', '|': 'backslash', '"': 'apostrophe', '_': 'minus'}
    for c in arg.replace('\\n', '\n'):
        k = [M.get(c, c)]
        if c in S: k = ['shift', S[c]]
        elif c.isupper(): k = ['shift', c.lower()]
        r = q('send-key', keys=[{'type': 'qcode', 'data': x} for x in k], **{'hold-time': 20})
        if 'error' in r: print(c, r)
        time.sleep(.05)
