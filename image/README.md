# OS image

Reproducible build of the bootable OpenRAID disk — see
[docs/ko/design-os-image.md](../docs/ko/design-os-image.md).

```bash
make image     # mkosi: Debian 13 rootfs tarball (image/mkosi.output/)
make usb-img   # dist/openraid-usb.img: GPT + FAT32 "OPENRAID", systemd-boot, slot A
make vhdx      # dist/openraid-usb.vhdx for a Hyper-V generation 2 VM
```

| Path | Purpose |
|---|---|
| `mkosi.conf` | distribution, packages, output format |
| `mkosi.postinst.chroot` | enable services, add Hyper-V/virtio drivers to the initrd, rebuild it with live-boot |
| `mkosi.extra/` | files copied into the image as-is (network, openraidd unit, built-in config) |
| `mkosi.stage/` | openraidd binaries and web UI, staged by `make image` (gitignored) |
| `usb/` | boot disk templates (systemd-boot loader.conf) |
| `../scripts/make-usb-image.sh` | tarball → kernel + initrd + rootfs.squashfs → disk image, no root needed |

Requirements on the build host: `mkosi`, `uidmap` (unprivileged builds),
`squashfs-tools` (sqfstar), `dosfstools`, `mtools`, `fdisk` (sfdisk),
`qemu-utils` (VHDX conversion).

**Development images only:** the console root password is `openraid`.
