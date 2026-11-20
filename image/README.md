# OS image (planned)

This directory will hold the reproducible build of the bootable freeRaid image:

- Debian 13 base built with [mkosi](https://github.com/systemd/mkosi)
- `freeraidd` and the web UI installed under `/usr`
- Boots from USB into RAM; persistent settings on a separate USB partition
- Test boot in QEMU with several virtual disks of different sizes

Nothing is implemented yet — see [docs/ROADMAP.md](../docs/ROADMAP.md), Phase 2.
