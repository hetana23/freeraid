Real SnapRAID 12.4 output captured from the Hyper-V test VM (serial console,
blank lines dropped, ANSI codes stripped). Used by parse_test.go.

| file | situation |
|---|---|
| status-synced.txt | right after the first `snapraid sync`, never scrubbed |
| status-scrubbed.txt | after `snapraid -p 100 -o 0 scrub` |
| diff-clean.txt | `snapraid diff` with no changes (exit 0) |
| diff-changes.txt | add + remove + update + move, plus the "all files rewritten" warning (exit 2) |
| progress-sync.txt | progress lines of `snapraid sync` ("\r" turned into newlines). The VM disks are fast, so SnapRAID never printed the speed/ETA suffix; that format is covered by synthetic lines in parse_test.go until captured on real disks |
| status-interrupted.txt | after cancelling a sync at 19% (SIGINT): "WARNING! The array is NOT fully synced." / "You have a sync in progress at 79%." (histogram lines filtered out) |
| status-content-mismatch.txt | status-synced.txt plus the two warning lines SnapRAID printed after the VM was hard-reset right after a sync (content files of different size) |
| status-missing-disk.txt | `snapraid status` with disk3 removed from the VM: still works (exit 0) and still lists disk3's files (histogram filtered) |
| diff-missing-disk.txt | `snapraid diff` with disk3 removed: exit 1, "Error accessing 'disk' '/mnt/disk3/' ..." |
| status-fresh.txt | `snapraid status` on a freshly created (never synced) array: "No content file found. Assuming empty." plus two expected WARNING lines |
| diff-fresh.txt | `snapraid diff` on the same fresh array |
