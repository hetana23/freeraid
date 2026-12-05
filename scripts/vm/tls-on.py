#!/usr/bin/env python3
"""Turn on HTTPS in a freeraid.yaml (VM tests): add tls_listen under server:
with the file's own indentation. No change when it is there already."""
import re, sys
p = sys.argv[1]
s = open(p).read()
if re.search(r'^\s+tls_listen:', s, re.M):
    sys.exit(0)
m = re.search(r'^server:\n( +)', s, re.M)
if not m:
    sys.exit('no server: section in ' + p)
s = s.replace('server:\n', 'server:\n' + m.group(1) + 'tls_listen: ":443"\n', 1)
open(p, 'w').write(s)
print('tls on')
