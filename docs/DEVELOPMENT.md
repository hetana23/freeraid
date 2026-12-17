# Development guide

> **Handoff log (required reading, keep it updated):** [docs/ko/handoff.md](ko/handoff.md) —
> what was done, what the user asked for and decided, and what is next. Update it with every piece of work.

## Environment

Develop inside **WSL2 (Ubuntu)** or any Linux machine. Keep the repository on the
Linux filesystem (e.g. `~/projects/openraid`), not under `/mnt/c`, or builds get
much slower.

| Tool | Version | Used for |
|---|---|---|
| Go | 1.26+ | daemon and CLI |
| Node.js + npm | 22+ | web UI |
| Docker | any recent | app features (later) |
| mkosi, qemu-img, mtools | — | building the OS image (`make image-dev usb-img vhdx`) |
| Hyper-V (Windows host) | — | the test VM that the `scripts/vm/` end-to-end tests drive |

If Go is installed in `~/.local/go`, add it to your shell:

```bash
export PATH="$HOME/.local/go/bin:$HOME/go/bin:$PATH"
```

## Everyday workflow

Two terminals, hot reload for the UI:

```bash
make dev-api      # terminal 1: Go daemon on :8080 with mock disks
make dev-web      # terminal 2: Vite dev server on :5173, proxies /api to :8080
```

Open http://localhost:5173.

Production-like run (daemon serves the built UI itself):

```bash
make run          # http://localhost:8080
```

Against this machine's real disks (read-only, nothing is written):

```bash
make run-host     # storage.backend: host, real CPU/memory metrics
```

All disks show as unassigned and the disk holding the OS is marked as a
system disk. SMART health needs `smartctl` (package `smartmontools`) and
usually root; without it the health column shows "Unknown". Apps and VMs
are still mock data; network information is real.

## Checks

```bash
make test         # go vet, go test, svelte-check
```

CI runs the same checks on every push and pull request.

## The mock backend

`internal/storage/mock` simulates one 8 TB parity disk, three data disks
(8/4/6 TB, one with a SMART warning and one spun down) and an NVMe cache.
Everything in the UI and API can be built against it without real disks.
Real backends (SnapRAID, NonRAID) implement the same `storage.Backend`
interface and are tested in VMs.

## Adding an API endpoint

1. Add the data to the `storage.Backend` interface (or a new package).
2. Register the route in `internal/api/server.go` and add a test.
3. Mirror the response type in `web/src/lib/api.ts`.
4. Use it from a page via `poll(api.yourCall)`.

## Conventions

- Commit messages, code comments and issues in English; Korean docs welcome under `docs/ko/`.
- `gofmt` for Go; tabs for TS/Svelte (see `.editorconfig`).
- Imports from `web/src/lib` use the `#lib/...` alias **with** the `.ts` extension
  (e.g. `#lib/api.ts`), as required by SvelteKit 3's TypeScript setup.
