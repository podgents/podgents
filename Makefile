# PodGents development and release entry point. Run every command from the repository root.
#
# Module boundaries:
#   contracts/go  cross-platform contracts (Go types) and the generator
#   server        Go control plane (modular monolith, REST + SSE)
#   daemon        machine-level Daemon (one instance, multiple workspace registrations)
#   cli           Go CLI and the single user entry point `podgents` (including `podgents daemon ...`)
#   web           React + TypeScript + Tailwind + shadcn/ui
#   desktop       Electron shell and desktop packaging
#   migrations    server/internal/migrations/sql (versioned, must be reversible)
#
# versions.env is the only version source. See docs/BUILD.md.

GO ?= go
export GO
BIN_DIR ?= bin
COMPONENT ?= controlplane
PART ?= patch
REBUILD ?= 0

.PHONY: help
help: ## Show available targets
	@grep -E '^[a-zA-Z0-9_.-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-22s\033[0m %s\n", $$1, $$2}'

.PHONY: version
version: ## Print version, commit and source, and verify every manifest agrees
	./scripts/version.sh check

.PHONY: version-bump
version-bump: ## Bump one artifact version (COMPONENT=controlplane|web|daemon|desktop)
	./scripts/version.sh bump $(COMPONENT)

.PHONY: product-bump
product-bump: ## Bump the release line and reset revision (PART=patch|minor|major)
	./scripts/version.sh bump product $(PART)

.PHONY: contracts
contracts: ## Generate JSON Schema / JSON / TS mappings from the Go contracts
	cd contracts/go && $(GO) run ./cmd/contractgen -out ../..

.PHONY: contracts-ts
contracts-ts: ## Generate TypeScript types from JSON Schema (needs npx and network)
	npx --yes json-schema-to-typescript@14.1.0 -i contracts/schema/v1/event-envelope.schema.json -o contracts/ts/v1/event-envelope.ts
	npx --yes json-schema-to-typescript@14.1.0 -i contracts/schema/v1/event-payloads.schema.json -o contracts/ts/v1/event-payloads.ts
	npx --yes json-schema-to-typescript@14.1.0 -i contracts/schema/v1/api-error.schema.json -o contracts/ts/v1/api-error.ts
	npx --yes json-schema-to-typescript@14.1.0 -i contracts/schema/v1/meta.schema.json -o contracts/ts/v1/meta.ts

.PHONY: fmt
fmt: ## gofmt all Go code
	cd contracts/go && $(GO) fmt ./...
	cd server && $(GO) fmt ./...
	cd daemon && $(GO) fmt ./...
	cd cli && $(GO) fmt ./...

.PHONY: vet
vet: ## go vet all Go modules
	cd contracts/go && $(GO) vet ./...
	cd server && $(GO) vet ./...
	cd daemon && $(GO) vet ./...
	cd cli && $(GO) vet ./...

.PHONY: test
test: ## Run contract and backend tests (PostgreSQL cases skip when unavailable)
	cd contracts/go && $(GO) test ./...
	cd server && $(GO) test ./...
	cd daemon && $(GO) test ./...
	cd cli && $(GO) test ./...
	@if [ -d web/node_modules ]; then cd web && npm test -- --run; fi
	@if [ -d desktop/node_modules ]; then cd desktop && npm test; fi

.PHONY: build
build: version ## Build the control plane and the podgents entry point (with daemon) into bin/
	BIN_DIR="$(BIN_DIR)" ./scripts/build.sh

.PHONY: web-install
web-install: ## Install web dependencies
	cd web && npm ci --no-audit --no-fund

.PHONY: web-build
web-build: ## Build the web bundle into web/dist
	cd web && npm run build

.PHONY: web-dev
web-dev: ## Start the web dev server
	cd web && npm run dev

.PHONY: site-deploy
site-deploy: web-build ## Deploy the official website to Cloudflare (needs CLOUDFLARE_API_TOKEN)
	cd deploy/cloudflare && npx wrangler@latest deploy

.PHONY: desktop-install
desktop-install: ## Install desktop dependencies (Node 22.12+)
	cd desktop && npm ci --no-audit --no-fund

.PHONY: desktop-runtime
desktop-runtime: build ## Prepare the bundled desktop runtime (daemon + Pi + agent-browser + agent-desktop)
	cd desktop && npm run runtime:prepare

.PHONY: desktop-dev
desktop-dev: ## Start the desktop app (set PODGENTS_DESKTOP_SERVER_URL or use the connect page)
	cd desktop && npm run dev

.PHONY: desktop-test
desktop-test: ## Run desktop tests
	cd desktop && npm test

.PHONY: desktop-dist
desktop-dist: ## Package the desktop app for this platform into desktop/release
	./scripts/package-desktop.sh

.PHONY: release
release: ## Build the self-hosted bundle into dist/<controlplane version> (REBUILD=1 forces rebuild)
	./scripts/release.sh $(if $(filter 1,$(REBUILD)),--rebuild,)

.PHONY: local-artifacts
local-artifacts: ## Build single-platform install artifacts for local integration
	./scripts/local-artifacts.sh

.PHONY: smoke
smoke: ## Run HTTP smoke checks against a live instance (BASE=http://localhost:18080)
	BASE="$(or $(BASE),http://localhost:18080)" ./scripts/smoke.sh

.PHONY: db-up
db-up: ## Start local PostgreSQL 16 (development; data lives in a container volume)
	docker compose -f deploy/dev/docker-compose.yml up -d
	@echo "waiting for postgres..."
	@for i in $$(seq 1 30); do docker compose -f deploy/dev/docker-compose.yml exec -T postgres pg_isready -U podgents >/dev/null 2>&1 && break; sleep 1; done
	@echo "postgres ready: postgres://podgents:podgents@localhost:5433/podgents"

.PHONY: db-down
db-down: ## Stop local PostgreSQL
	docker compose -f deploy/dev/docker-compose.yml down

.PHONY: migrate
migrate: build ## Apply database migrations (requires PODGENTS_DATABASE_URL)
	$(BIN_DIR)/podgents-controlplane migrate up

.PHONY: migrate-status
migrate-status: build ## Show migration status
	$(BIN_DIR)/podgents-controlplane migrate status

.PHONY: serve
serve: build ## Start the control plane (requires PODGENTS_DATABASE_URL; reads the example config by default)
	$(BIN_DIR)/podgents-controlplane serve -config $(or $(PODGENTS_CONFIG),server/configs/controlplane.example.yaml)

.PHONY: config-check
config-check: build ## Validate the control-plane config
	$(BIN_DIR)/podgents-controlplane config-check -config server/configs/controlplane.example.yaml

.PHONY: self-hosted-up
self-hosted-up: ## Start the self-hosted stack (deploy/self-hosted)
	./scripts/self-hosted.sh up

.PHONY: self-hosted-down
self-hosted-down: ## Stop the self-hosted stack
	./scripts/self-hosted.sh down

.PHONY: self-hosted-status
self-hosted-status: ## Show self-hosted stack status
	./scripts/self-hosted.sh status

.PHONY: self-hosted-logs
self-hosted-logs: ## Follow self-hosted stack logs
	./scripts/self-hosted.sh logs

.PHONY: self-hosted-backup
self-hosted-backup: ## Back up the self-hosted database and data volume
	./scripts/self-hosted.sh backup

.PHONY: clean
clean: ## Remove build artifacts
	rm -rf $(BIN_DIR) dist web/dist desktop/dist desktop/release desktop/runtime desktop/.runtime-cache
