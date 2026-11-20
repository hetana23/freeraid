# Architecture

```
 Web UI (SvelteKit)     CLI (freeraid)     your scripts
          └──────────────────┼──────────────────┘
                REST API (/api/v1) + WebSocket (planned)
                             │
                 freeraidd (single Go binary)
   ┌──────────┬──────────────┼─────────────┬───────────┐
 storage    shares          apps          VMs        system
 backends   Samba/NFS       Docker        libvirt    notify/update
 ├ mock
 ├ snapraid (+ mergerfs)
 └ nonraid
                             │
               /boot/config/freeraid.yaml  ← all settings
```

## Principles

1. **One daemon, one API.** `freeraidd` owns all system state. The UI and CLI are
   thin clients; nothing talks to system tools behind the API's back.
2. **Pluggable storage.** `storage.Backend` hides the parity technology. The UI
   only knows disks, roles, states and an array summary.
3. **Single config file.** Desired state lives in `freeraid.yaml` on the boot
   USB. The daemon applies it; the OS image itself stays read-only.
4. **No Node.js on the NAS.** The UI is built to static files and served by
   `freeraidd`.
5. **Safety over convenience.** Destructive operations will be modeled as
   *plan → preview → confirm → apply*, so the UI can always show what will happen.

## Target system (planned)

- Debian 13 base, built reproducibly (mkosi), boots from USB into RAM.
- Persistent partition on the USB holds `/boot/config`.
- A/B system images for safe updates and rollback.

Design documents (Korean): [OS image and RAM boot](ko/design-os-image.md),
[SnapRAID + mergerfs backend](ko/design-snapraid-backend.md).
