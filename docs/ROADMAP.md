# Roadmap

Status as of 2026-11-21. "VM" means verified in the Hyper-V test VM only —
real hardware is checked separately before the first public release
(design-os-image.md §9.2).

Design documents (Korean): [OS image](ko/design-os-image.md) ·
[SnapRAID backend](ko/design-snapraid-backend.md)

## Phase 0 — foundations ✅
- [x] Repository skeleton, Go daemon + CLI, SvelteKit UI
- [x] Storage backend interface and mock backend
- [x] Design tokens, component library and /components gallery
- [x] Dashboard and disk pages
- [x] SnapRAID + mergerfs array built by hand in a VM (`scripts/vm/prepare-test-array.sh`)
- [x] Decide the final project name: OpenRAID (2026-12-17; was "freeRaid", too close to the existing FreeRAID). Installs made before keep their names on the boot USB

## Phase 1 — real storage (private)
- [x] Disk discovery (lsblk, by-id, SMART via `smartctl -n standby`), boot disk detection by label
- [x] Read-only `host` backend
- [x] SnapRAID step 1: config, generated snapraid.conf + systemd mount units, autostart, degraded start, status/diff parsing (VM)
- [x] SnapRAID step 2: sync/scrub jobs with progress and cancel (SIGINT), cron schedules, sync guard, local-only write API (VM)
- [x] Missing data disk: keep `status` (still works), skip `diff`, report what a rebuild would restore (VM)
- [x] Planned stop/start of the array (VM); stopping Docker/VMs first comes with those features
- [x] Plan → preview → confirm → apply (explicit erase acknowledgement, state fingerprint, expiry), forced sync only via a plan (VM)
- [x] Warn when a disk holding a SnapRAID content file is nearly full (a full one makes sync fail — seen in the VM)
- [x] Pool placement policy `mspmfs`: a folder on a full disk continues on another disk instead of failing (`epmfs` did)
- [x] Import existing disks without formatting: checks, safe config save, restart into the snapraid backend (VM)
- [x] Create a new array: by-id wipefs/sgdisk/mkfs, re-check right before erasing, erase acknowledgement, restart into snapraid (VM)
- [ ] Hide SnapRAID's `.snapraid.content.lock` from the pool root (cosmetic)
- [x] Disk replacement: replace plan (format, rebind slot, rebuild mark on the USB), automatic rebuild job (`fix -d`, `check -d`), resumes after restart; disk stays out of the pool and sync is refused until done (VM: 300 MB + 50 files restored byte-identical, then sync)
- [x] Warn when the last sync is 7+ days old or automatic sync is off; explain that changes since the last sync can spoil recovery of other disks
- [x] Keep OpenRAID's `system/` directory out of parity (its rewrites broke recovery of another disk's file in the VM)
- [ ] Upgrade a healthy disk to a bigger one (copy instead of rebuild from parity)
- [x] Parity swap: copy the parity file to a bigger new disk (array stays protected), optionally reuse the old parity disk as data; add-disk points to it when a disk is larger than parity (VM: hot-added 10 GB disk, parity file identical, full `snapraid check` OK)
- [x] Migration assistant step 1: copy files in from a non-array disk (NTFS, exFAT, FAT, ext4, xfs, btrfs) mounted read-only without journal replay, rsync with progress, resumable (VM: FAT32 and NTFS sources; the NTFS disk was made with Linux tools, not by Windows)
- [x] Migration assistant step 2: Synology SHR/Basic and mdadm disk sets — read-only md assembly, read-only LVM, copy every volume; md/LVM auto-assembly disabled in the image and initrd (VM: SHR-like 3-disk RAID5+RAID1+LVM+btrfs built in the VM, also degraded with one disk gone; files identical, md superblock event counts unchanged, nothing assembles on hotplug or at boot — real Synology disks not yet tried)
- [ ] Migration from a running NAS over the network (SMB)
- [x] Add data/parity disk: checks (size vs parity, not mounted, not a member), format, save, restart; pool remounts with the new disk (VM)
- [x] Start with a single data disk (unprotected), add parity later; content copy on the parity disk when data disks are too few (VM)
- [x] Report when the pool cannot take new files (every data disk below `min_free`; default lowered from 50G to 4G after the VM run)
- [ ] Spin-down settings
- [ ] Disk detail page; mark virtual disks (their SMART data is meaningless)

## Phase 2 — first public release
### OS image
- [x] mkosi image, live-boot `toram`, FAT32 "OPENRAID" boot disk with systemd-boot (VM)
- [x] Settings on the boot USB with `.bak`/built-in fallback, persistent SSH host keys, stable DHCP (VM)
- [ ] Boot ordering: array → Docker → VMs
- [x] A/B updates: signed index (ed25519), staging into the spare slot with SHA-256 checks, systemd-boot boot counting by version, confirmation after a healthy start, `panic=30` so broken images fall back, manual rollback, update card (release images have no signing key yet — Q4)
- [ ] Security update pipeline (daily CI rebuild, signing, update check, staged A/B image); non-kernel fixes applied live without reboot, kexec fast reboot for kernel fixes — Q7 decided, Q8 open
- [x] Safe config writes (temp → fsync → .bak → replace), used by the import
- [x] Detect a removed boot USB at runtime (dashboard + notification)
- [x] Reproducible builds: SOURCE_DATE_EPOCH (commit time) + `SNAPSHOT=` Debian snapshot → identical kernel, initrd and squashfs in two builds on one machine; CI double build still to do
- [x] `create-usb.sh` for real USB sticks: USB/removable whole disks only, never the running system, preview + confirm, verify after writing, backs up an existing OpenRAID config (not yet run on a real stick); docs/ko/install.md
- [x] Host name, time zone (taken from the browser at first setup; schedules follow it), NTP servers + sync status; systemd-timesyncd
- [x] Release images have no root login (account locked); the console shows the web UI address; `make image-dev` adds root/openraid for VM tests
- [x] CPU microcode and wired network firmware in the image (boots in the VM; cards not tried on real PCs)
- [ ] Secure Boot
- [x] Measure image size and RAM use in the VM (squashfs 253 MiB, 685 MB used after boot, 4.8 s kernel+userspace); real-hardware numbers still to come

### Security
- [x] Web UI login: first admin password from the LAN, argon2id hash + signed 7-day session cookies on the USB (survive daemon restarts), throttling, CSRF check, password change ends other sessions (VM: from the Windows host)
- [x] HTTPS with a self-signed certificate on the USB (renewed for new names/addresses/expiry, fingerprint on the system page); HTTP redirects except for the NAS itself
- [x] Firewall (nftables): services reachable from private networks only; `firewall_allow` / `firewall: off` for unusual LANs
- [x] SSH toggle (off by default): public keys for root, and optionally the admin's web UI password for `ssh <admin>@nas` + sudo, LAN only; root never by password (VM)
- [x] Admin account with a user name; recovery key shown once at setup, "forgot password" on the login page resets with it (VM)
- [x] An invalid shares section no longer stops the array (shares stay off, dashboard warning)
- [x] Least-privilege: openraidd sandbox options it never needs (no new privileges, private /tmp, read-only cgroups, …); VM-checked

### Features
- [x] SMB shares and share users: private (default) / public-read / public, nobody:users file ownership, LAN-only, SMB2+, passwords as Samba hashes on the USB, services follow the array, wsdd2 + avahi discovery (VM: Windows `net use` read/write, wrong password refused, guest blocked by Windows as expected, survives reboot)
- [ ] Share usage per folder, Time Machine, NFS, recycle bin
- [x] Notifications: email, Telegram, Discord; new problems, job failures/refusals, long jobs done; test button; secrets in a separate 0600 file (docs/ko/design-notify.md)
- [x] Real network information (link, speed, addresses, throughput)
- [ ] Settings page

### Release readiness
- [ ] Real-hardware checklist (design-os-image.md §9.2)
- [x] VM test scripts in the repo (`scripts/vm/e2e-*.sh`) + `make test-vm` (runs them in order, logs to dist/vm-logs, summary)
- [x] Frontend unit tests (Vitest: health, formatting)
- [ ] Generated Go ↔ TypeScript API types
- [ ] GitHub repository, CONTRIBUTING.md, issue templates, project website
- [ ] English versions of the design documents; drop references to the local design guide

## Phase 3 — community
- [x] Cache pool (SSD): 1 SSD (XFS/ext4/btrfs) or 2 SSD btrfs RAID1 at /mnt/cache, cache-only shares on the direct path, default folders (appdata, domains, isos, system), OpenRAID's system data moved to the cache, SSD wear / writes per day / years left with warnings at 80 % and 90 %, weekly fstrim (docs/ko/design-cache-pool.md §9 steps 1–3)
- [ ] Cache backups to the array (with Docker/VMs), btrfs mirror replace wizard, mover (cache → array, opt-in)
- [x] Docker apps (engine + Compose): every app is a Compose project (compose.yaml on the USB, project dir = appdata), engine runs only while apps exist and the array is up, data-root on the cache or disk1/system, port-conflict and risky-setting checks, start/stop/edit/delete/logs, published ports LAN-only (docs/ko/design-docker.md)
- [x] Docker: simple single-container form, built-in catalog, image update check/apply with rollback, CPU/memory per app, weekly appdata backup to the array
- [ ] Docker: host-network apps through the firewall, community catalog / Unraid templates, appdata move to a new cache, restore from backup, Docker as a sysext
- [x] OS settings in the web UI (control panel): network (DHCP/static with confirm-or-revert), firewall and open ports per running service, web UI ports/HTTPS, storage behaviour (schedules, safety, disk spin down), app settings, shutdown, config backup/restore (docs/ko/design-settings.md)
- [x] Settings: log viewer, Wake-on-LAN, domain name with a Let's Encrypt certificate (DNS-01; tested against Pebble, not yet with a real DuckDNS/Cloudflare account)
- [x] Join network ports (active-backup): either cable may be unplugged (VM)
- [x] UPS on USB and scheduled power (VM, simulated UPS)
- [ ] Settings later: 802.3ad, reverse proxy (VLAN: decided against)
- [x] VMs: QEMU/KVM without libvirt, noVNC console, NAT and LAN bridge, performance mode (CPU pinning), PCI/USB devices (VM; no Windows guest or real GPU yet) — docs/ko/design-vms.md
- [ ] VM clones, templates, snapshots, scheduled backups, virtiofs, evdev
- [ ] LXC/Incus: to be considered if users ask
- [ ] NonRAID realtime parity backend
- [ ] Remove a data disk
- [ ] WebSocket push instead of polling
- [ ] i18n beyond Korean/English (backend messages as codes)
