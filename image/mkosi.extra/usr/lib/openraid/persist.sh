#!/bin/sh
# Restore state that must survive reboots from the boot USB (/boot/config).
# The OS runs from a fresh RAM copy on every boot, so anything not restored
# here is lost. docs/ko/design-os-image.md §4.
set -u
CONF=/boot/config

if ! mountpoint -q /boot; then
	echo "boot USB not mounted: running on built-in settings, changes will not persist" >&2
	exit 0
fi
mkdir -p "$CONF/ssh"

# First boot: seed the settings file from the image's defaults. A stick from
# before the rename has freeraid.yaml instead and keeps using it.
if [ ! -e "$CONF/openraid.yaml" ] && [ ! -e "$CONF/freeraid.yaml" ]; then
	cp /usr/share/openraid/openraid.yaml "$CONF/openraid.yaml"
	echo "created $CONF/openraid.yaml from built-in defaults"
fi

# SSH host keys: keep them stable across reboots and image updates, so
# clients don't see "host key changed". Generated once, then reused.
if ls "$CONF"/ssh/ssh_host_*_key >/dev/null 2>&1; then
	cp "$CONF"/ssh/ssh_host_* /etc/ssh/
	echo "restored SSH host keys"
else
	rm -f /etc/ssh/ssh_host_*
	ssh-keygen -A >/dev/null
	cp /etc/ssh/ssh_host_* "$CONF/ssh/"
	echo "generated SSH host keys and saved them to the boot USB"
fi
chmod 600 /etc/ssh/ssh_host_*_key
chmod 644 /etc/ssh/ssh_host_*_key.pub

sync
