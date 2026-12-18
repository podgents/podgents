# PodGents Agent Engineering Map

Machine-readable index: [ARCHITECTURE_MAP.json](./ARCHITECTURE_MAP.json)
Architecture guardrail: `node scripts/arch-check.mjs`

## Module Dependency DAG

```text
contracts/go  -> stdlib + schema/yaml only
server        -> contracts/go + PostgreSQL
daemon        -> contracts/go + server HTTP API
cli           -> contracts/go + daemon + server HTTP API (never server internals)
web           -> contracts/schema + contracts/ts (generated artifacts only)
desktop       -> control plane / web assets + bundled daemon runtime
```

## Fast Targeted Verification

Run only the module you touched before running full verification:

- Contracts: `cd contracts/go && go test ./...`
- Server: `cd server && go vet ./... && go test ./internal/<domain>/... ./internal/httpapi/...`
- Daemon: `cd daemon && go vet ./... && go test ./...`
- CLI: `cd cli && go vet ./... && go test ./...`
- Web: `cd web && npm run typecheck && npm run build && npx vitest run <test-file>`
- Desktop: `cd desktop && npm run typecheck && npm test`
- Architecture check: `node scripts/arch-check.mjs`
- Version check: `./scripts/version.sh check`

## Engineering Invariants

1. **Contracts are single source of truth**: regenerate contract artifacts via `make contracts` when editing `contracts/go/v1/`. Never mutate released SQL migrations (`0001` through latest); new migrations increment from the highest existing number and include reversible `.down.sql`.
2. **Server owns business rules**: `cli`, `daemon`, and `web` never duplicate server authorization or state-machine transitions.
3. **File cohesion budget**: keep new and refactored non-test source files focused and under 400 lines whenever practical, organized by cohesive vertical domain slice so agents can locate and edit a feature in 1-2 targeted reads.
4. **Performance & bundle hygiene**:
   - Pool heavy writers/buffers (`sync.Pool`), pre-encode broadcast frames once, avoid per-request DB lookups on cached/static paths, and serve pre-compressed `.br`/`.gz` web assets.
   - Keep initial web entry chunk minimal via lazy locale loading, lazy authenticated shell, and lazy feature chunks.
   - Avoid heavy transitive Go dependencies in `daemon`/`cli` (no embedded multi-service server frameworks).
5. **Visual & behavioral parity**: `web/src/styles/tokens.css` is the single visual token source; keep `zh-CN` and `en` message catalogs complete.
