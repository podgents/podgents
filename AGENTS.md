# PodGents Agent Development Constraints

Machine-readable architecture index: [ARCHITECTURE_MAP.json](./ARCHITECTURE_MAP.json)
Local architecture and boundary check: `node scripts/arch-check.mjs`

Every subsequent change to this repository must uphold these principles while preserving **100% functional, UX, contract, and visual parity**.

## 1. Minimal Code & Zero Redundancy

- **Extend declarative engines and shared primitives instead of duplicating boilerplate**:
  - **CLI** (`cli/cmd/podgents/`): register commands via `engine*.go` + domain `spec_*.go` files rather than writing repetitive per-endpoint handlers.
  - **HTTP API** (`server/internal/httpapi/`): use `handler_kit.go` helpers and domain `routes_*.go` registration rather than repeating decode/auth/service-guard/response wiring.
  - **Server domains** (`server/internal/`): use `server/internal/sqlkit` for generic row scans, cursor pagination, transactions, batches, and dynamic updates.
  - **Web data layer** (`web/src/lib/`): use `web/src/lib/api` helpers (`sendRequest`, `workspacePath`, `createWorkspaceResourceClient`) and domain subdirectories with barrel re-exports.
- **Delete cleanly**: remove dead code, unused i18n keys, duplicate CSS rules, and superseded shims immediately. Leave no TODO stubs, compatibility layers, or speculative abstractions.

## 2. Agent-Friendly Architecture

- **Cohesion & file-size budget**:
  - Keep new and refactored non-test source files focused on one cohesive responsibility and **≤400 lines** (warn threshold: **500 lines**; avoid introducing files over **1,000 lines**, and split oversized legacy files when modifying them).
  - Organize by vertical domain slice so an agent can locate and edit a feature in 1–2 targeted reads without loading giant multi-thousand-line files.
- **One-way module dependency DAG**:
  ```text
  contracts/go  -> stdlib + schema/yaml only
  server        -> contracts/go + PostgreSQL
  daemon        -> contracts/go + server HTTP API (never server/cli)
  cli           -> contracts/go + daemon + server HTTP API (never server)
  web           -> contracts/schema + contracts/ts (generated artifacts only)
  desktop       -> control plane / web assets + bundled daemon runtime
  ```
- **Server owns all business rules**: `cli`, `daemon`, and `web` never duplicate server authorization, state transitions, or retry semantics.
- **Single source of truth for contracts & migrations**:
  - Edit `contracts/go/v1/` and regenerate artifacts with `make contracts`; keep `contracts/api/v1/openapi.yaml` synchronized (every mutating endpoint must declare `Idempotency-Key`).
  - Never modify released SQL migrations (`0001` through latest). New migrations must increment from the highest existing number and ship reversible `.down.sql`.
- **Keep the index current**: whenever adding, removing, or moving top-level modules or vertical slices, update `ARCHITECTURE_MAP.json` and run `node scripts/arch-check.mjs`.

## 3. Runtime Efficiency First

- **Server hot paths**:
  - Pool heavy writers and buffers (`sync.Pool`, e.g., `httpapi/compress.go`).
  - Pre-encode broadcast frames once per event (`events.Hub`) instead of marshaling per subscriber.
  - Avoid per-request DB round-trips on hot auth/read paths: use bounded short-TTL caches with **synchronous write-path invalidation** on logout, revocation, password reset, membership, and role mutations so revocation stays immediate.
  - Eliminate N+1 SQL queries with `JOIN`, `ANY($1)`, or `pgx.Batch`, backed by targeted composite/partial indexes.
  - Dispatch non-critical event observers asynchronously with bounded queues and always drain/close them on shutdown (`publisher.Close`), even if HTTP shutdown errors.
  - Serve pre-compressed static assets (`.br`/`.gz`) from in-memory metadata caches with variant-aware `ETag`/`304`.
- **Web runtime**:
  - Keep initial entry JS minimal: lazy-load locales (`zh-CN` / `en` split chunks), authenticated shell, command palette, drawers, overlays, and non-entry routes.
  - Memoize high-frequency list/table/card rows (`React.memo`, `useMemo`, stable callbacks).
  - Coalesce burst SSE and stream events through `web/src/hooks/sseBatcher.ts` to avoid per-event full-tree re-renders.
- **Daemon & CLI**:
  - Keep O(1) command dispatch (`cli`), parallelize independent runtime probes (`daemon`), reuse HTTP transports and buffers (`sync.Pool`), and avoid unrelated work on cold start.
- **Prove hot-path changes**: attach reproducible Go benchmarks (`go test -bench -benchmem`) or Vitest timing checks when modifying performance-sensitive code.

## 4. Minimal Build Artifacts & Dependency Hygiene

- **No monolithic dependency bloat**:
  - `daemon` / `cli`: do not add multi-service collector/server trees (`flashcat.cloud/categraf`, `github.com/prometheus/prometheus`, etc.); prefer Go stdlib and focused native implementations.
  - `web`: do not add multi-megabyte client black-box bundles (`mermaid`, `yet-another-react-lightbox`, etc.); extend the native SVG Mermaid engine (`web/src/components/topics/blocks/mermaid/`) and native lightbox instead.
- **Compact static & packaged artifacts**:
  - Keep `web/vite.config.ts` vendor/route/locale chunking and `.br` (Brotli-11) / `.gz` (Gzip-9) precompression intact; optimize any new SVGs/PNGs under `web/public/`.
  - Keep `Dockerfile` free of duplicate Go binaries (reuse the single `podgents` binary via the `podgents-daemon` wrapper) and strip non-runtime files (`*.map`, `*.d.ts`, docs, tests, examples) from bundled runtimes in both `Dockerfile` and `desktop/scripts/prepare-runtime.mjs`.

## 5. Visual Parity & Verification Gate

- `web/src/styles/tokens.css` is the single visual token source; keep `zh-CN` and `en` message catalogs complete without unused keys.
- Avoid unnecessary secondary labels and descriptions in UI; let the layout explain itself.
- Run targeted verification for touched modules before pushing:
  - Architecture check: `node scripts/arch-check.mjs`
  - Version check: `./scripts/version.sh check`
  - Contracts: `cd contracts/go && go test -count=1 ./...`
  - Server: `cd server && go vet ./... && go test -count=1 ./internal/<domain>/... ./internal/httpapi/...`
  - Daemon: `cd daemon && go vet ./... && go test -count=1 ./...`
  - CLI: `cd cli && go vet ./... && go test -count=1 ./...`
  - Web: `cd web && npm run typecheck && npm run build && npx vitest run <test-file>`
  - Desktop: `cd desktop && npm run typecheck && npm test`
