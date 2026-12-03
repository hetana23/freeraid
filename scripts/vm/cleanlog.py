"""Print a VM test log without terminal escapes and padding."""
import re, sys
t = open(sys.argv[1], encoding='utf-8', errors='replace').read()
t = re.sub(r'\x1b\[[0-9;?]*[A-Za-z]', '', t).replace('\r', '\n')
for l in t.split('\n'):
    l = re.sub(r' {3,}', '  ', l).rstrip()
    if l.strip():
        print(l[:260])
