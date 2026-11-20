# Roadmap

## Phase 0 — foundations (current)
- [x] Repository skeleton, Go daemon + CLI, SvelteKit UI
- [x] Storage backend interface and mock backend
- [x] Dashboard and storage pages against the mock
- [ ] Manually build a SnapRAID + mergerfs array in a VM to learn the moving parts
- [ ] Decide the final project name

## Phase 1 — real storage (private)
- [ ] Disk discovery (lsblk, /dev/disk/by-id) and SMART (smartctl JSON)
- [ ] SnapRAID + mergerfs backend: create array, status, sync, scrub
- [ ] Parity check scheduling and progress
- [ ] Spin-down settings
- [ ] Plan/preview/confirm flow for destructive operations
- [ ] Disk replacement wizard

## Phase 2 — first public release
- [ ] SMB/NFS shares and users
- [ ] Bootable USB image (mkosi), persistent config partition
- [ ] Notifications (email, Discord, Telegram, ntfy)
- [ ] Authentication for the web UI
- [ ] CONTRIBUTING.md, issue templates, project website

## Phase 3 — community
- [ ] Docker Compose app management and catalog
- [ ] Cache pool + mover
- [ ] NonRAID realtime parity backend
- [ ] VMs (libvirt), later GPU/USB passthrough
- [ ] A/B updates, i18n beyond Korean/English
