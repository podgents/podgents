# Architecture

PodGents is a modular monolith: one Go control plane, one PostgreSQL database, one web client, and
an optional daemon on every machine that runs agents. This document describes the module layout,
the data and contract boundaries, and the state machines every implementation must follow.

## 1. Modules

```text
contracts/
  go/            Go contract module: events, errors, states, permissions, animation mapping + contractgen
  api/v1/        OpenAPI 3.1 (hand-written: auth, idempotency, cursors, errors)
  schema/v1/     generated JSON Schema and state transition tables
  errors/v1/     generated error codes
  permissions/v1/generated permission points
  animation/v1/  generated animation parameters and agent presence mapping
  ts/v1/         generated TypeScript types
  fixtures/      contract fixtures (events, authorization cases)
server/          Go control plane: cmd/podgents-controlplane + internal/{config,auth,httpapi,events,store,...}
daemon/          machine-level daemon: one process, multiple workspace registrations
cli/             Go CLI and the single user entry point `podgents` (including `podgents daemon ...`)
web/             React + TypeScript + Tailwind + shadcn/ui
desktop/         Electron shell: loads the web client shipped by the control plane
deploy/          self-hosted Compose bundle, dev PostgreSQL, systemd/launchd reference units
scripts/         version, build, packaging, install and release scripts
docs/            architecture, build, configuration, self-hosting, runtime baseline
```

Dependency direction is one-way; reverse or circular imports are not allowed:

```text
web     -> contracts/schema + contracts/ts      (generated artifacts only)
desktop -> control plane / web assets           (same UI; window, connection and updates only)
cli     -> contracts/go + server HTTP API       (never the database)
daemon  -> contracts/go + server HTTP API
server  -> contracts/go + PostgreSQL
contracts/go -> standard library
```

Rules:

- Business rules live in `server` only. `cli` and `daemon` never implement their own authorization,
  state or retry rules; they call the same server-side checks.
- `web` reads data through the API and the event stream. It mirrors no server state machine; presence
  and progress are derived from events.
- `contracts/go/v1` touches no filesystem, network or database; it describes contracts and pure
  derivations.
- The first version ships without Redis, a message queue or microservices. Durable queues and leases
  use PostgreSQL transactions and row locks.

### Frontend conventions

- `web/src/styles/tokens.css` is the only visual source; `tailwind.config.ts` maps colors, radii,
  shadows, fonts and easing to those variables, and shadcn semantic names alias the same tokens.
- One `PageScaffold` and one `AppShell` own the header, tabs, scrolling and navigation for every
  signed-in page; pages never build a second shell. The topic conversation is the only full-height
  three-column exception.
- UI copy lives in `web/src/lib/messages/` (aggregated by `messages.ts`) as stable keys, with `zh-CN` and `en` required by the
  type. Dates and numbers go through `Intl` using the user's language and time zone.
- The client consumes only generated contract artifacts; it mirrors no server state machine.
- Reduced motion has two independent sources (system preference and product setting); when either is
  active, components do not attach animation classes at all.

## 2. Runtime topology

- **Control plane** serves the REST API, the SSE event stream and the built web assets from one
  binary. It owns authorization, persistence, scheduling and audit.
- **Daemon** runs on machines that host tools. It registers with one or more workspaces, claims runs,
  starts tool processes, reports logs and results, and serves terminal sessions.
- **Official runtime** is a daemon bundled in the control-plane image. It is opt-in
  (`official_runtime.enabled`), registers as a machine per workspace, and runs through the same
  claim/lease path as any other machine.
- **Desktop** wraps the same web client; its bundled runtime is a local daemon that registers as a
  machine of the signed-in user.

## 3. Persistence

| Data | Location | Rules |
| --- | --- | --- |
| Business data | PostgreSQL 16 | every business table carries `workspace_id`; queries must filter by it |
| Event journal | `event_journal` | primary key `(workspace_id, sequence)`; the only resume cursor for clients |
| Idempotency keys | `idempotency_keys` | primary key `(workspace_id, idempotency_key)`; same key with a different body is rejected |
| Operations and elevation | `operation_journal` | `operation_id` binds target, parameter digest, expiry and external evidence |
| Uploaded files | `storage.files_dir` | downloads re-check topic visibility on every request |
| Daemon data | `data_dir` (0700) | registrations, run ledger, tool logs, workspaces, version selector |
| CLI config | `cli.json` (0600) | control plane URL, token, language |

### Migrations

- Location: `server/internal/migrations/sql/<version>_<name>.{up,down}.sql`, embedded in the binary.
- `0001_baseline` is the consolidated schema; new migrations start at `0002` and only extend it.
  Editing the baseline or any released migration changes its checksum, and the runner refuses to
  start.
- Every migration runs in one transaction and must provide a reversible `down`. Destructive downs
  document their data impact in the file.
- The release flow runs `podgents-controlplane migrate up` explicitly; `database.auto_migrate` is for
  local development only.
- A database migrated by the pre-consolidation chain is adopted in place: the runner rewrites its
  `schema_migrations` record to the baseline instead of replaying DDL. See
  [SELF-HOSTING.md](SELF-HOSTING.md#5-upgrade).

### SSH gateway and terminals

- The SSH gateway is optional and rides the existing HTTPS port as WebSockets
  (`/api/v1/shell/ssh`, `/api/v1/shell/web`); live remote desktop/browser stage streaming and
  takeover shares the same HTTPS port over WebSocket (`/api/v1/bot/stage/web`), so no extra port is
  opened. A reverse proxy must forward the upgrade headers for all three endpoints (see
  [SELF-HOSTING.md](SELF-HOSTING.md#reverse-proxy-and-websockets)).
- The SSH username carries the target (`machine/<id>` or `pod/<cluster>/<namespace>/<pod>`), the password
  is the platform token, and permissions are re-checked whenever a channel opens. Machine terminals
  need `infra.machine.shell`, pod terminals need `infra.cluster.pod_exec`; both are administrator-only
  and cannot be elevated.
- The host key is derived from `secrets.encryption_key` with Ed25519, so it survives restarts;
  `GET /api/v1/shell/gateway` publishes the WebSocket path and public key.
- A machine terminal starts the login shell of the daemon account (falling back to `/bin/sh`). A pod
  terminal is proxied directly by the control plane over the Kubernetes `pods/exec` WebSocket;
  platform-created clusters use a short-lived `podgents-shell` identity, adopted clusters use the
  operator's credential, which must allow `pods/exec`.
- Session records (who, target, start, exit code) are audited. Terminal output is short-lived frames,
  deleted once read and cleared when the session closes; the platform keeps no command output.
- Each machine runs at most four concurrent terminals, and each cluster at most four concurrent pod
  terminals. A claimed session with no runner contact for 60 seconds closes as `daemon_lost` for
  machines and `pod_exec_lost` for pods. The official runtime is never a terminal target.

## 4. Contracts

`contracts/` is the single source for everything the control plane, daemon, CLI and web must agree on.
Generated artifacts are committed and verified by `contracts/go/v1/contract_test.go`, which regenerates
them and compares bytes.

| Content | Source | Generated artifact | Consumers |
| --- | --- | --- | --- |
| Event envelope and payloads | `go/v1/envelope.go`, `go/v1/events.go` | `schema/v1/event-*.json`, `ts/v1/event-*.ts` | server, daemon, CLI, web |
| Error codes | `go/v1/errors.go` | `schema/v1/api-error.schema.json`, `errors/v1/codes.json`, `ts/v1/api-error.ts` | server, CLI, web |
| Instance metadata | `go/v1/meta.go` | `schema/v1/meta.schema.json`, `ts/v1/meta.ts` | server, web |
| State machines | `go/v1/states.go` | `schema/v1/state-transitions.json` | server, web |
| Permission points and roles | `go/v1/permissions.go`, `go/v1/authz/` | `permissions/v1/permissions.json` | server, CLI, web |
| Presence and animation | `go/v1/animation.go`, `go/v1/presence.go` | `animation/v1/*.json` | web |
| HTTP API | `api/v1/openapi.yaml` (hand-written) | - | server, web, CLI |
| Fixtures | `fixtures/` | - | contract tests, local development |

Versioning rules:

- v1 only accepts additive changes: new optional fields, event types, error codes and permission
  points.
- Renaming or deleting fields, changing enum meaning, requiredness or transition direction requires a
  new `/api/v2` (events use `schema_version: v2` and are dual-written for one release).
- A new event type requires its payload, `requiredSubject`, fixtures, and a state or presence mapping
  in the same change.

Event semantics:

- `sequence` is the per-workspace ordering cursor. Clients resume from `sequence + 1`; arrival order is
  irrelevant.
- Events describe facts that already happened and are named in the past tense. UI state is derived;
  timers never invent progress.
- `message.delivered` means handed to the target or its queue; `message.processed` means the target
  consumed it. Neither implies the topic is complete.
- `run.failed` carries `failure_stage` and `retryable`. Unknown results use `run.result_unknown`;
  never report success without evidence.
- An elevation approval is valid only for one `operation_id` (target, parameter digest, expiry), and a
  late approval can never revive an expired request.

## 5. State machines

Executable definitions live in `contracts/go/v1/states.go`; the server validates every transition
before writing. The generated `schema/v1/state-transitions.json` is compared with the Go source by
`go test ./contracts/go/...`.

### Run

| State | Meaning | Allowed next |
| --- | --- | --- |
| `queued` | waiting for capacity or a serial slot | `leased`, `waiting`, `failed`, `cancelled` |
| `leased` | claimed by a daemon, lease valid | `running`, `queued` (lease expired), `waiting`, `failed`, `cancelled` |
| `running` | executing | `succeeded`, `failed`, `unknown`, `waiting`, `cancelled` |
| `waiting` | needs an external condition (offline machine, tool not signed in, reconciliation, capacity) | `queued`, `failed`, `unknown`, `cancelled` |
| `failed` | failed with `failure_stage` and `retryable` | `queued` on an explicit user retry |
| `unknown` | result unknown, verify first | `queued` on an explicit user retry |
| `succeeded` / `cancelled` | terminal | - |

- One topic and agent has at most one non-terminal run; the scheduler enforces serialization, not the
  client.
- Retries create a new `attempt_id` with the same logical work and input watermark. Late reports from
  superseded attempts are rejected (`attempt_superseded`).
- Cancellation writes `cancel_requested_at` first; the executing daemon reads the control endpoint,
  stops the process and reports `cancelled`. Queued or expired leases are settled by the control plane.
- A heartbeat timeout moves the run to `waiting/reconciling`; it never fails or re-runs it. A machine
  that stays offline closes as `unknown` with `stage=reconcile` and keeps the manual retry entry.

### Attempt

`leased` -> `running` -> `succeeded | failed | unknown | cancelled`; `leased` may become `abandoned`
when the lease expires before the attempt starts. At most one attempt per run is `leased` or
`running`. Results are idempotent per `attempt_id`.

### Message

`pending` -> `delivered` -> `processed`, with `pending`/`delivered` -> `failed` and `failed` ->
`pending` on retry. Delivery is not completion, and processing a message does not complete the topic.

### Discussion round

`open` -> `ended`. Ending a round stops free replies that have not started, lets in-flight runs finish,
and does not change topic state, cancel external actions or affect subtopics. Round silence is derived
(`RoundSilence`), not a state: it requires all participants to have processed the current watermark with
no active or queued runs.

### Elevation operation

`requested` -> `approved | rejected | expired | voided`; `approved` -> `applied | failed | unknown |
expired | voided`; `unknown` -> `applied | failed`. Requests expire on timeout, run completion, target or
parameter change, or permission revocation. Approver eligibility is re-checked at approval time.

### Release and target

Release: `created` -> `deploying` -> `succeeded | partial | failed`; retries keep it `deploying`.
Target: `pending` -> `deploying` -> `verifying` -> `succeeded | failed | unknown`, plus `exited` when a
target is removed. Health, ingress and state are separate fields; an app without ingress reports
`ingress: not_configured` instead of failing. Partial success is never displayed as success.

### Topic work item

`pending` -> `claimed` -> `completed`, or `pending` -> `cancelled`. A partial unique index keeps one
`claimed` item per topic and agent; `pending` items may queue. Ending a round cancels only pending
items without an explicit trigger (`mention`, `group_first`, `group_handoff`, `direct`). A completed
item records `outcome=replied|no_reply|failed`; `no_reply` never enters the chat or triggers other
agents. The same source event and agent produce one item, with all trigger paths merged. New input
delivered to an in-flight run keeps the item `pending` until the run consumes it.

### Cluster, node, infrastructure and build

Cluster: `pending`, `installing`, `ready`, `degraded`, `unreachable`, `failed`, `detaching`,
`detached`, `destroying`, `destroyed`. Connection failures (`connect_failed`) and cluster faults
(`cluster_fault`) are separate categories. Detaching keeps nodes and workloads; destroying is allowed
only for clusters the platform created.

Node: `joining` -> `ready | not_ready` -> `draining` -> `drained` -> `removing` -> `removed`, with
`drain_failed` returning to `draining` on retry. A node must be drained before removal.

Infrastructure operation: `queued` -> `running` -> `succeeded | failed | unknown | blocked`; retry
runs only steps that did not succeed; an expired lease becomes `blocked` instead of re-running.

Build: `queued` -> `running` -> `succeeded | failed | unknown | cancelled`, stages
`queued -> preparing -> resolving -> building -> pushing -> succeeded | failed`. Retries create a new
build record (`retry_of_build_id` + `attempt`); a successful build must carry a `sha256:` digest.

## 6. Authorization

The executable model is `contracts/go/v1/permissions.go` plus the reference implementation in
`contracts/go/v1/authz`; fixtures in `contracts/fixtures/authz/cases.json` are executed against every
entry point.

```text
user action:   same workspace as the resource
               and role permission set contains the point
               and (app-scoped ? the user holds the app grant : true)

agent usage:   agent belongs to the request workspace
               and (public, or requester is the creator, or the creator assigned the work)

agent run:     same workspace as the resource
               and ((invoker's personal grant contains the point
                     and invoker's role set contains the point
                     and (app-scoped ? invoker holds the app grant : true))
                    or a valid single-use elevation)
```

- Grants follow the invoker, not the creator: `agent_permission_grants` stores one row per (agent,
  user) and runs use the invoker's row. A public agent shares availability only; other users grant it
  themselves on first use. A grant can never exceed the user's own role, so a public agent cannot be
  used to escalate.
- Administrator rights over agent configuration do not imply permission to use a private agent or to
  edit someone else's grant.
- Points are grouped by capability (`collab`, `app_delivery`, `app_ops`, `infrastructure`,
  `workspace_admin`). The full point table is generated to `contracts/permissions/v1/permissions.json`.
- Points that open arbitrary command execution (`infra.machine.shell`, `infra.cluster.pod_exec`) are
  administrator-only and cannot be elevated: an SSH session cannot wait for an approval.
- Read points and basic collaboration points (logs, metrics, topic messages, file access) cannot be
  elevated; a missing grant returns `forbidden` instead of pretending approval would help.
- Agent execution uses the same `podgents` CLI entry point as people. The control plane issues a run
  token to the executor, which places it in the tool's environment. One token works for every command;
  what it can do is decided by the points above.
- Actions that change who can do what are human-only: elevation decisions, editing personal grants,
  restoring historical versions, superadmin transfer, delegated credential management, login/session/
  profile changes, workspace creation/listing, and deletion history.
- Error order: `workspace_scope_mismatch`, `invalid_argument` (unknown point), `role_required`,
  `app_not_authorized`, `forbidden`, `elevation_expired`, `elevation_required`, then allow. A valid
  elevation is bound to `operation_id`, point, workspace, target, parameter digest and expiry.

## 7. Testing

- Contract tests regenerate schemas and compare bytes, validate fixtures, state transitions, animation
  parameters and the authorization cases.
- Server tests cover authentication, workspace boundaries, errors, cursors and SSE replay/reset.
- Tests that need PostgreSQL skip when `PODGENTS_TEST_DATABASE_URL` is unset. Each test namespace gets
  its own database named `<admin database>__<namespace>`, rebuilt on first use, so `go test ./...` can
  run repeatedly. The role must be able to create and drop databases.
- Daemon tests cover the single-instance lock, directory permissions, path traversal, tool probing
  ("unconfirmed is unsupported") and contract error decoding.
- Frontend tests cover contract consumption, presence derivation, SSE parsing, forms and keyboard
  behavior. Desktop tests cover packaging metadata and update paths.

## 8. Delivery conventions

- Each change uses its own branch: `feat/<feature>`.
- Commit messages are English and contain no task numbers. One commit does one thing.
- `make version` and `make test` must pass before merging to `main`. When a change includes a database
  migration, check the highest existing version and increment from it.
- Merge to `main` normally; do not force-push or bypass branch protection.
