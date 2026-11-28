# freeRaid build entry points. Run `make help` for a list.

GO      ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w \
	-X github.com/freeraid/freeraid/internal/version.Version=$(VERSION) \
	-X github.com/freeraid/freeraid/internal/version.Commit=$(COMMIT)

.PHONY: help build build-go build-web run run-host dev-api dev-web test test-go test-web fmt clean image usb-img vhdx

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  %-12s %s\n", $$1, $$2}'

build: build-web build-go ## Build web UI and Go binaries into bin/

build-go: ## Build freeraidd and freeraid CLI
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/ ./cmd/...

build-web: web/node_modules ## Build the static web UI into web/build
	cd web && npm run build

web/node_modules: web/package-lock.json
	cd web && npm ci
	@touch $@

run: build ## Build everything and run the daemon with the mock backend
	./bin/freeraidd -config configs/freeraid.dev.yaml

run-host: build ## Build everything and run the daemon against this machine's real disks (read-only)
	./bin/freeraidd -config configs/freeraid.host.yaml

dev-api: ## Run the API daemon from source (pair with `make dev-web`)
	$(GO) run ./cmd/freeraidd -config configs/freeraid.dev.yaml -debug

dev-web: web/node_modules ## Run the Vite dev server with hot reload (proxies /api to :8080)
	cd web && npm run dev

test: test-go test-web ## Run all checks

test-go: ## Go vet + unit tests
	$(GO) vet ./...
	$(GO) test ./...

test-web: web/node_modules ## Svelte type check
	cd web && npm run check

fmt: ## Format Go code
	$(GO) fmt ./...

# --- OS image (docs/ko/design-os-image.md) ------------------------------------
# Static binaries for the image: linux/amd64 regardless of the build host.
# DEV=1 (or `make image-dev`) adds the dev profile: console login root/freeraid
# for the VM test scripts. Never ship a dev image.
image: build-web ## Build the Debian root filesystem tarball with mkosi (release: no root login)
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o image/mkosi.stage/usr/bin/ ./cmd/...
	rm -rf image/mkosi.stage/usr/share/freeraid/web
	mkdir -p image/mkosi.stage/usr/share/freeraid
	cp -r web/build image/mkosi.stage/usr/share/freeraid/web
	cd image && mkosi $(if $(DEV),--profile dev) --force build

image-dev: ## Like image, plus the dev console login (root/freeraid) for VM tests
	$(MAKE) image DEV=1

usb-img: ## Turn the rootfs tarball into a bootable FREERAID disk image (dist/freeraid-usb.img)
	@test -f image/mkosi.output/freeraid-rootfs.tar || { echo "run 'make image' first"; exit 1; }
	mkdir -p dist
	VERSION=$(VERSION) scripts/make-usb-image.sh image/mkosi.output/freeraid-rootfs.tar dist/freeraid-usb.img

vhdx: usb-img ## Convert the disk image to VHDX for Hyper-V (dist/freeraid-usb.vhdx)
	qemu-img convert -f raw -O vhdx -o subformat=dynamic dist/freeraid-usb.img dist/freeraid-usb.vhdx

clean: ## Remove build outputs
	rm -rf bin web/build web/.svelte-kit dist image/mkosi.stage image/mkosi.output
