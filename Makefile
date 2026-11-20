# freeRaid build entry points. Run `make help` for a list.

GO      ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
LDFLAGS := -s -w \
	-X github.com/freeraid/freeraid/internal/version.Version=$(VERSION) \
	-X github.com/freeraid/freeraid/internal/version.Commit=$(COMMIT)

.PHONY: help build build-go build-web run run-host dev-api dev-web test test-go test-web fmt clean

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

clean: ## Remove build outputs
	rm -rf bin web/build web/.svelte-kit
