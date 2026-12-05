#!/usr/bin/env bash
# Build the install image for real PCs: dist/freeraid-<version>.img
# Stops when anything of a development image is inside.
set -euo pipefail
cd "$(dirname "$0")/.."
V=$(git describe --tags --always --dirty)
case $V in *-dirty) echo "FAIL: uncommitted changes"; exit 1 ;; esac
make image usb-img
TAR=image/mkosi.output/freeraid-rootfs.tar
LIST=$(tar -tf $TAR)
bad() { echo "FAIL: $1"; exit 1; }
tar -xOf $TAR ./etc/shadow | grep -q '^root:[!*]' || bad "root can log in"
grep -q 'ssh_host_' <<<"$LIST" && bad "SSH host keys inside"
# Exactly the public keys of image/update-keys (dev + release), nothing else.
[ "$(grep -o 'update-keys/[^/]*\.pub$' <<<"$LIST" | sort | tr '\n' ' ')" = "$(cd image && ls update-keys/*.pub | sort | tr '\n' ' ')" ] || bad "update keys differ from image/update-keys"
grep -q 'dummy-ups' <<<"$LIST" && bad "test tools inside"
tar -xOf $TAR ./usr/share/freeraid/freeraid.yaml | grep -q 'allow_remote_changes: *true' && bad "login switched off"
# The stick must hold no settings of this machine.
mdir -b -i "dist/freeraid-usb.img@@$((2048 * 512))" ::/config | grep -v README.txt | grep . && bad "settings inside"
cp --sparse=always dist/freeraid-usb.img "dist/freeraid-$V.img"
(cd dist && sha256sum "freeraid-$V.img" | tee "freeraid-$V.img.sha256")
echo "ok: dist/freeraid-$V.img"
