# freeRaid (working title)

An open-source NAS operating system for mixed-size disks with parity protection,
Docker apps and VMs — managed from a web browser.

> **Status: early development.** Nothing here is ready to store real data.
> Everything below has been tested in a virtual machine only; real-hardware
> testing is the next step. The name is a placeholder and will change before
> the first public release.

## What works today (in a VM)

- **Storage:** SnapRAID snapshot parity + mergerfs pool. Create an array or
  import existing disks without formatting, start with a single disk, add
  data/parity disks, replace a failed disk (automatic rebuild), move parity
  to a bigger disk, scheduled sync/scrub with a safety guard.
- **Migration:** copy files in from NTFS/exFAT/ext4/xfs/btrfs disks and from
  Synology SHR/Basic disk sets, read-only.
- **Shares:** SMB with share users, LAN-only, discoverable from Windows and macOS.
- **SSD cache pool:** one SSD or a two-SSD btrfs mirror at `/mnt/cache` for
  app/VM data and fast shares, SSD wear and writes-per-day with warnings,
  weekly TRIM.
- **Docker apps:** catalog, simple form or a pasted Compose file; checked for
  port conflicts and risky settings, data on the cache SSD, update check with
  rollback, weekly appdata backup, engine runs only while apps exist.
- **System:** runs from RAM off a USB stick, A/B updates with automatic
  fallback, web login with a recovery key, HTTPS, LAN-only firewall, SSH
  (keys or the admin password), notifications (email, Telegram, Discord).
- **VMs:** QEMU/KVM with a web console, LAN bridge, performance mode, PCI/USB devices (tested in a VM only).
- **Planned:** VM snapshots and backups, cache backups — see [docs/ROADMAP.md](docs/ROADMAP.md).

![Dashboard (mock data)](docs/screenshot-dashboard.png)

## Goals

- **Mix any disks.** Different sizes, add one at a time, each disk keeps its own
  filesystem, so losing more disks than you have parity never loses *everything*.
- **Choose your parity.** Realtime (NonRAID) or scheduled snapshot (SnapRAID).
- **Light and fast.** A small image that runs from RAM, one static Go daemon and a
  static web UI — no heavy runtimes, no background services that are not in use.
  Quick to boot, quick to respond, comfortable on modest hardware.
- **Safe by default.** Every destructive action shows a preview of exactly what
  will change (which disks are erased) and asks you to confirm it.
- **Config as code.** All settings live in one YAML file you can version and move.
- **API first.** The web UI, the `freeraid` CLI and your scripts use the same REST API.
- **Truly free.** GPL-3.0. No accounts, no subscriptions, no feature gates.

## Repository layout

```
cmd/freeraidd/      system daemon: REST API + serves the web UI
cmd/freeraid/       command-line client
cmd/frsign/         update signing keys and signatures
internal/api/       HTTP handlers (/api/v1/...)
internal/storage/   storage backends: snapraid/, host/ (no array), mock/
internal/…          config, auth, shares, notify, update, firewall, tlscert, …
web/                SvelteKit web UI (built to static files)
image/              Debian OS image (mkosi) and USB boot layout
scripts/            USB image, release, create-usb.sh, VM tests (scripts/vm/)
docs/               architecture, roadmap, development; design docs in docs/ko/
```

Installing on a real machine: [docs/ko/install.md](docs/ko/install.md) (Korean for now).
Contributing: [CONTRIBUTING.md](CONTRIBUTING.md).

## Quick start (development)

Requires Go 1.26+ and Node.js 22+. See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

```bash
make run          # build UI + binaries, start daemon with mock disks
# open http://localhost:8080
./bin/freeraid status
./bin/freeraid disks
```

## License

[GPL-3.0](LICENSE)
