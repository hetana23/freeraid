# freeRaid (working title)

An open-source NAS operating system for mixed-size disks with parity protection,
Docker apps and VMs — managed from a web browser.

> **Status: early development.** Nothing here is ready to store real data.
> The name is a placeholder and will change before the first public release.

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
internal/api/       HTTP handlers (/api/v1/...)
internal/config/    freeraid.yaml loading and validation
internal/storage/   storage backend interface (+ mock/ for development)
web/                SvelteKit web UI (built to static files)
configs/            example and development configs
docs/               architecture, roadmap, development guide
image/              OS image build (planned)
```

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
