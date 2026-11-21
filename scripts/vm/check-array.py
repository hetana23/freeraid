#!/usr/bin/env python3
"""Summarise /api/v1/array JSON from stdin (used by VM test runs)."""
import json, sys
a = json.load(sys.stdin)
s = a.get('snapshot') or {}
print(f"  state={a['state']} protected={a['protected']} data={a['dataDisks']} parity={a['parityDisks']}")
print(f"  checkedAt={s.get('checkedAt')} pending={s.get('pendingChanges')} changesUnavailable={s.get('changesUnavailable')!r}")
for p in a.get('problems') or []:
    print('  problem:', p)
