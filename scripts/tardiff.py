#!/usr/bin/env python3
"""tardiff.py A.tar B.tar: list members whose metadata or content differ
(the CI reproducibility check prints this when two image builds differ)."""
import hashlib
import sys
import tarfile


def load(path):
    out = {}
    with tarfile.open(path) as t:
        for m in t:
            digest = ""
            if m.isfile():
                digest = hashlib.sha256(t.extractfile(m).read()).hexdigest()[:16]
            out[m.name] = (oct(m.mode), m.uid, m.gid, m.mtime, m.size, digest, m.linkname,
                           sorted((m.pax_headers or {}).items()))
    return out


a, b = load(sys.argv[1]), load(sys.argv[2])
for name in sorted(set(a) | set(b)):
    if a.get(name) != b.get(name):
        print(name)
        print("  1:", a.get(name))
        print("  2:", b.get(name))
