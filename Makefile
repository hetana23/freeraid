# freeRaid build entry points. Run `make help` for a list.

GO      ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
# Reproducible builds (docs/ko/design-os-image.md §7): SOURCE_DATE_EPOCH pins
# every timestamp (default: the last commit's time, when the tree is clean);
# SNAPSHOT pins the Debian packages, e.g. SNAPSHOT=20261201T000000Z
# (snapshot.debian.org). Same commit + same snapshot = same slot files.
SOURCE_DATE_EPOCH ?= $(shell git diff --quiet HEAD 2>/dev/null && git log -1 --format=%ct 2>/dev/null)
SNAPSHOT ?=
# Export only a real value: tools such as mkfs.vfat reject an empty one.
ifneq ($(strip $(SOURCE_DATE_EPOCH)),)
export SOURCE_DATE_EPOCH
else
unexport SOURCE_DATE_EPOCH
endif
# Update-signing private keys (never in the repo; their public halves are
# image/update-keys/*.pub): make release-dev, make release-sign.
DEV_KEY_DIR ?= $(HOME)/.config/freeraid/dev-signing
RELEASE_KEY_DIR ?= $(HOME)/.config/freeraid/release-signing
LDFLAGS := -s -w \
	-X github.com/freeraid/freeraid/internal/version.Version=$(VERSION) \
	-X github.com/freeraid/freeraid/internal/version.Commit=$(COMMIT)

.PHONY: release-img help build build-go build-web run run-host dev-api dev-web test test-go test-web fmt clean image image-dev usb-img vhdx release-dev release-sign test-vm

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

test-web: web/node_modules ## Svelte type check + frontend unit tests
	cd web && npm run check && npm test

fmt: ## Format Go code
	$(GO) fmt ./...

# --- OS image (docs/ko/design-os-image.md) ------------------------------------
# Static binaries for the image: linux/amd64 regardless of the build host.
# DEV=1 (or `make image-dev`) adds the dev profile: console login root/freeraid
# for the VM test scripts. Never ship a dev image.
image: build-web ## Build the Debian root filesystem tarball with mkosi (release: no root login)
	GOOS=linux GOARCH=amd64 CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o image/mkosi.stage/usr/bin/ ./cmd/freeraidd ./cmd/freeraid
	@# Release identity: the serial decides which A/B slot is newer.
	mkdir -p image/mkosi.stage/usr/lib/freeraid
	printf '{"version":"%s","serial":%s}\n' "$(VERSION)" "$${SOURCE_DATE_EPOCH:-$$(date +%s)}" > image/mkosi.stage/usr/lib/freeraid/release.json
	@# Update signing keys (Q4, 2026-12-05): every image trusts the public
	@# keys in image/update-keys — the dev key and the release key. The
	@# private keys stay outside the repo ($(DEV_KEY_DIR), $(RELEASE_KEY_DIR)).
	mkdir -p image/mkosi.stage/usr/share/freeraid/update-keys
	find image/mkosi.stage/usr/share/freeraid/update-keys -name '*.pub' -delete
	cp image/update-keys/*.pub image/mkosi.stage/usr/share/freeraid/update-keys/
	rm -rf image/mkosi.stage/usr/share/freeraid/web
	mkdir -p image/mkosi.stage/usr/share/freeraid
	cp -r web/build image/mkosi.stage/usr/share/freeraid/web
	cd image && mkosi $(if $(DEV),--profile dev) $(if $(SOURCE_DATE_EPOCH),--source-date-epoch $(SOURCE_DATE_EPOCH)) $(if $(SNAPSHOT),--snapshot $(SNAPSHOT)) --force build

image-dev: ## Like image, plus the dev console login (root/freeraid) for VM tests
	$(MAKE) image DEV=1

usb-img: ## Turn the rootfs tarball into a bootable FREERAID disk image (dist/freeraid-usb.img)
	@test -f image/mkosi.output/freeraid-rootfs.tar || { echo "run 'make image' first"; exit 1; }
	mkdir -p dist
	VERSION=$(VERSION) scripts/make-usb-image.sh image/mkosi.output/freeraid-rootfs.tar dist/freeraid-usb.img

release-img: ## Build and check the install image for real PCs (dist/freeraid-<version>.img)
	scripts/release-img.sh

test-vm: ## Run the VM end-to-end tests (DESTROYS the test VM's disks); TESTS="shares auth" for a subset
	scripts/vm/run-all.sh $(TESTS)

release-dev: ## Sign the last usb-img's slot as an update (dist/release/), with the dev key
	@test -d dist/slot || { echo "run 'make image-dev usb-img' first"; exit 1; }
	scripts/make-release.sh dist/slot dist/release $(DEV_KEY_DIR)/signing.key

release-sign: ## Sign the last usb-img's slot as an update (dist/release/), with the release key
	test -f $(RELEASE_KEY_DIR)/signing.key || { echo "release key missing: $(RELEASE_KEY_DIR)/signing.key"; exit 1; }
	scripts/make-release.sh dist/slot dist/release $(RELEASE_KEY_DIR)/signing.key

vhdx: usb-img ## Convert the disk image to VHDX for Hyper-V (dist/freeraid-usb.vhdx)
	qemu-img convert -f raw -O vhdx -o subformat=dynamic dist/freeraid-usb.img dist/freeraid-usb.vhdx

clean: ## Remove build outputs
	rm -rf bin web/build web/.svelte-kit dist image/mkosi.stage image/mkosi.output
