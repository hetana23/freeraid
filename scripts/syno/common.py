"""Shared pieces of the Synology migration tests (see README.md)."""
import hashlib, json, os, subprocess, sys, time
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
WORK = Path(os.environ.get('SYNO_WORK', REPO / 'dist/syno'))


def run(*a, **k):
    return subprocess.run([str(x) for x in a], check=True, **k)


def sha(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        while b := f.read(1 << 20):
            h.update(b)
    return h.hexdigest()


def free_cache():
    """Gives back the memory Linux keeps our big files in: Hyper-V needs it."""
    for p in list((REPO / 'dist').rglob('*')) + list((REPO / 'image/mkosi.output').glob('*')):
        if p.is_file() and p.stat().st_size > 50 << 20:
            fd = os.open(p, os.O_RDONLY)
            os.fdatasync(fd)
            os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)
            os.close(fd)
