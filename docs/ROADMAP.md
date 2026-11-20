# Roadmap

## Phase 0 — foundations (current)
- [x] Repository skeleton, Go daemon + CLI, SvelteKit UI
- [x] Storage backend interface and mock backend
- [x] Dashboard and storage pages against the mock
- [x] Design tokens, component library and /components gallery
- [ ] Manually build a SnapRAID + mergerfs array in a VM to learn the moving parts
- [ ] Decide the final project name

## Phase 1 — real storage (private)
- [x] Disk discovery (lsblk, /dev/disk/by-id) and SMART (smartctl JSON, never wakes spun-down disks)
- [x] Read-only `host` backend: real disks, all unassigned, OS disk flagged
- [ ] SnapRAID + mergerfs backend: create array, status, sync, scrub — design: [docs/ko/design-snapraid-backend.md](ko/design-snapraid-backend.md)
- [ ] Parity check scheduling and progress
- [ ] Spin-down settings
- [ ] Plan/preview/confirm flow for destructive operations
- [ ] Disk replacement wizard

## Phase 2 — first public release
- [ ] SMB/NFS shares and users
- [ ] Bootable USB image (mkosi), runs from RAM, persistent config on USB — design: [docs/ko/design-os-image.md](ko/design-os-image.md)
- [ ] Notifications (email, Discord, Telegram, ntfy)
- [ ] Authentication for the web UI
- [ ] CONTRIBUTING.md, issue templates, project website

## Phase 3 — community
- [ ] Docker Compose app management and catalog
- [ ] Cache pool + mover
- [ ] NonRAID realtime parity backend
- [ ] VMs (libvirt), later GPU/USB passthrough
- [ ] A/B updates, i18n beyond Korean/English
