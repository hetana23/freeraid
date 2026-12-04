# Tests for moving from a Synology

| file | what it does |
|---|---|
| `disks.py` | builds disks the way DSM lays them out: Basic, SHR, JBOD, RAID 0/1/5/6/10, encrypted volumes, power cuts... |
| `migrate.py` | copies each of them into freeRaid in the Hyper-V VM and compares every file and every byte of the disks |
| `keep.py` | keeps using one-disk volumes without formatting, cuts the power, and opens them the DSM way again |

`disks.py` needs QEMU and WSL (its kernel still has the JBOD driver). The disks
are imitations: real ones come from DSM itself. Results go to `dist/syno`.
