Real SnapRAID 12.4 output captured from the Hyper-V test VM (serial console,
blank lines dropped, ANSI codes stripped). Used by parse_test.go.

| file | situation |
|---|---|
| status-synced.txt | right after the first `snapraid sync`, never scrubbed |
| status-scrubbed.txt | after `snapraid -p 100 -o 0 scrub` |
| diff-clean.txt | `snapraid diff` with no changes (exit 0) |
| diff-changes.txt | add + remove + update + move, plus the "all files rewritten" warning (exit 2) |
