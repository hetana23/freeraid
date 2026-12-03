#!/usr/bin/env bash
# Copy-in from an NTFS disk (a Windows PC's data disk).
FS=ntfs exec "$(dirname "$0")/e2e-copyin-vfat.sh"
