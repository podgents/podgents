<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### Turn your coding agents into a team that ships.

**Bring Claude Code, Codex, Gemini, and 26+ coding CLIs into one source-available, self-hosted workspace.**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-26_Adapters-d36b49?style=flat-square" alt="26 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/Stack-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/Self--Hosted-Zero_Redis_%2F_Kafka-0e2620?style=flat-square" alt="Zero Redis or Kafka" /></a>
</p>

[Website](https://podgents.com) · [Documentation](https://podgents.com/docs) · [License (Source-Available)](LICENSE) · [Changelog](CHANGELOG.md) · [info@podgents.com](mailto:info@podgents.com)

**English** · [简体中文](README.zh-CN.md)

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents Live Multi-Agent Workspace Walkthrough" width="100%" />
</div>

<br />

If you already juggle Claude Code in one terminal, Codex in another, a CI tab, a Kubernetes dashboard, and chat threads where the real context gets buried, PodGents is built for that mess.

PodGents brings people, coding agents, container builds, Kubernetes rollouts, PromQL monitoring, Auto-Ops patrols, and live terminals into **one self-hosted workspace**. Discussions stay attached to the code changes, approvals, deployments, and pods they produced—so nobody has to copy-paste terminal logs across five tools just to ship a fix.

---

## Core Capabilities

### 1. Multi-Agent Topics, Parallel Subtopics & Work Group Routing
- **Directed or Free Discussion**: `@mention` a specific agent when you want precision, or switch to **Free Discussion** so participating agents decide when to jump in—with live presence states (*thinking*, *working*, *waiting*, *done*) driven by real SSE execution events.
- **Subtopics that keep the main thread clean**: Spin off side work (load tests, TLS verification, rollback drills) into a dedicated subtopic with its own participants, then merge the conclusion back to the parent thread.
- **Reusable Work Groups**: Save a roster of agents with a designated first handler, shared prompt, and visual ordered routing rules (`outcome`, natural-language `judge`, and `always` fallback) so recurring workflows hand off automatically.

### 2. 26+ Agent CLIs with Runtime Pool Scheduling & Automatic Failover

<div align="center">
  <img src="docs/assets/runtime-pool-failover.gif" alt="PodGents Runtime Pool Quota-Aware Failover" width="100%" />
</div>

<br />

Run agents wherever your code and credentials already live:
- **Your own machines** (macOS, Linux, Windows) via a single `podgents daemon` binary that registers with multiple workspaces and reuses your local CLIs, Skills, MCP servers, and subscriptions.
- **PodGents Desktop** (Electron app bundling Daemon + Pi + `agent-browser` + `agent-desktop`, landing directly into sign-in and workspaces).
- **Built-in Official Runtime** (bundled Pi inside the control plane container), opt-in per deployment with zero extra host required.

Bind multiple machines or CLIs into a single **Runtime Pool** (`quota_aware`, `priority`, `round_robin`, `weighted`, or `least_loaded`): when a host disconnects or a CLI hits a rate limit, PodGents fails over cleanly without losing thread context.

### 3. Permissions Follow the Invoker, Never the Creator

<div align="center">
  <img src="docs/assets/zoom-elevation.png" alt="PodGents Invoker-Scoped Permissions and Single-Use Elevation" width="100%" />
</div>

<br />

Sharing an agent shouldn't mean handing out your production keys.
- Every run intersects **the invoker's own grant to that agent** with **the invoker's workspace role and app permissions** (`Invoker Role ∩ Invoker Grant → Effective Scope`). Public agents share availability, never someone else's credentials.
- **Single-Use Elevation**: When an agent needs a permission you haven't permanently granted (like rolling out to `prod`), it posts an inline approval card bound to that exact target and parameter set. Approve once—standing grants stay untouched, and the card expires automatically (default 15m).

### 4. Git-to-K8s Delivery, Zero-Port SSH & Console Auto-Ops

<div align="center">
  <img src="docs/assets/features-overview.png" alt="PodGents Kubernetes Delivery, Zero-Port SSH, and Console Auto-Ops" width="100%" />
</div>

<br />

- **Commit-Pinned Delivery & Snapshot Rollback**: Build container images pinned to exact Git commits or pull existing digests; version AES-256 envelope-encrypted configs per environment; roll out across multiple Kubernetes clusters and **roll back image + config snapshot together**.
- **Zero-Port SSH & Web Terminal**: Shell straight into any enrolled machine or Kubernetes Pod over your existing HTTPS endpoint (`/api/v1/shell/ssh`)—no bastion hosts, no extra open firewall ports, Ed25519 host key pinning, and complete audit logs:

```bash
podgents ssh machine/build-01
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
```

- **Console Desktop, Automations & Auto-Ops**: Pin active topics, pending approvals, fleet health, PromQL charts, and Token/Cache analytics onto a customizable Console Desktop; schedule multi-agent Automations and assign on-duty Auto-Ops agents to patrol production clusters.

---

## Supported Agent Runtimes

PodGents includes protocol adapters for **26 Agent CLIs** (5 end-to-end verified and 21 experimental — see [`docs/AGENT-RUNTIMES.md`](docs/AGENT-RUNTIMES.md) or [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)):

| Protocol | Supported CLIs |
| --- | --- |
| **Claude `stream-json`** | Claude Code, CodeBuddy Code, Qoder CLI, Qoder CN CLI, Qwen Code |
| **Codex `app-server`** | OpenAI Codex |
| **Pi RPC** | Pi (also bundled in control plane & Desktop app) |
| **ACP v1** | Gemini CLI, Kimi Code CLI, Hermes, Reasonix, Kiro CLI, TRAE CLI, Grok Build CLI, QwenPaw, MiniMax Code, DimCode, ZeroClaw |
| **Native JSON / Stream** | Cursor Agent, Antigravity, GitHub Copilot CLI, OpenCode, DevEco Code, CodeArts Agent, OpenClaw, DSH |

---

## Quick Start

### Option A: Self-host with Docker Compose (recommended)

Requirements: Docker 24+, Docker Compose v2, 2 vCPU / 2 GiB RAM.

```bash
# 1. Build the all-in-one control plane + Web image
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# 2. Configure environment variables
cp deploy/self-hosted/env.example deploy/self-hosted/.env
# Fill in PODGENTS_POSTGRES_PASSWORD, PODGENTS_PUBLIC_URL (e.g. https://podgents.com),
# a 32-byte base64 PODGENTS_SECRET_ENCRYPTION_KEY, and optional PODGENTS_SITE_ICP_NUMBER

# 3. Start PostgreSQL 16, run migrations, and launch PodGents
./scripts/self-hosted.sh up
```

Verify the instance with `make self-hosted-status` (or `make smoke BASE=http://localhost:8080`), then open `PODGENTS_PUBLIC_URL` in your browser to view the website, read built-in docs (`/docs`), and create your first workspace.

> See [`docs/SELF-HOSTING.md`](docs/SELF-HOSTING.md) for reverse-proxy WebSocket/SSE rules, gzip tips, backups, and bare-metal binary deployment.

### Option B: Connect your own machine

Generate a one-time connect token in **Infrastructure → Machines** (or via CLI), then enroll your laptop or build server:

```bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed   # systemd (Linux) / launchd (macOS)
podgents daemon tools --output=json         # inspect detected CLIs & capabilities
```

### Option C: Install PodGents Desktop

Download Windows or Linux installers from [GitHub Releases](https://github.com/podgents/podgents/releases). On Apple Silicon macOS, install or upgrade with the signed-checksum installer (verifies `SHA256SUMS` and clears Gatekeeper quarantine):

```bash
curl -fsSL https://github.com/podgents/podgents/releases/latest/download/install-desktop.sh | bash
```

---

## Architecture

One modular Go binary (`podgents-controlplane`) and **PostgreSQL 16**. Zero Redis, zero Kafka, zero external object store—runs 100% offline.

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents System Architecture" width="100%" />
</div>

<br />

| Directory | Responsibility |
| --- | --- |
| `contracts/` | Cross-platform Go types, OpenAPI 3.1 spec, JSON Schemas, error/permission tables, generated TS types |
| `server/` | Go modular monolith control plane (`podgents-controlplane`): REST, SSE, workflow engine, monitoring, SSH gateway |
| `daemon/` | Machine-level daemon (`podgents daemon`): multi-workspace registration, 26+ CLI adapters, Pod/machine shell |
| `cli/` | Unified `podgents` CLI sharing the exact same auth & permission rules as Web |
| `web/` | React + TypeScript + Tailwind + shadcn/ui client: website, product docs & workspace (bilingual `en` / `zh-CN`, light & dark) |
| `desktop/` | Electron wrapper with native notifications, OS permissions bridge, and bundled local runtime |
| `deploy/` | Self-hosted Docker Compose bundle, dev PostgreSQL, systemd & launchd reference units |

---

## Local Development

Prerequisites: Go 1.26+, Node 22.12+, Docker (for local PostgreSQL 16).

```bash
make db-up       # start local PostgreSQL 16 on localhost:5433
export PODGENTS_DATABASE_URL='postgres://podgents:podgents@localhost:5433/podgents?sslmode=disable'
make migrate     # apply SQL migrations
make build       # build bin/podgents-controlplane and bin/podgents
make web-build   # build web/dist
make serve       # start control plane on :8080
make test        # run contract, server, daemon, CLI, web & desktop tests
```

More documentation:
- [Online Product Docs](https://podgents.com/docs) — interactive bilingual user & operations documentation
- [`docs/README.md`](docs/README.md) — documentation index, with every engineering document in English and Chinese
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — modules, data, contracts, state machines, authorization and tests
- [`docs/BUILD.md`](docs/BUILD.md) — build, versioning, release artifacts, desktop packaging and signing
- [`docs/SELF-HOSTING.md`](docs/SELF-HOSTING.md) — install, upgrade, backups and bare-metal deployment
- [`docs/CONFIGURATION.md`](docs/CONFIGURATION.md) — complete config keys & environment variables
- [`GLOSSARY.md`](GLOSSARY.md) — platform terminology

---

## Why "PodGents"?

A *pod* of coding agents working alongside your team—each bringing its own strengths, all shipping together in one place.

---

## Community & Contact

- **Website**: [https://podgents.com](https://podgents.com)
- **Documentation**: [https://podgents.com/docs](https://podgents.com/docs)
- **Issues & Pull Requests**: [github.com/podgents/podgents](https://github.com/podgents/podgents) ([Contributing](CONTRIBUTING.md) · [CLA](CLA.md))
- **Email**: [info@podgents.com](mailto:info@podgents.com)

---

## License

PodGents is licensed under the **Apache License 2.0 with PodGents Additional Conditions** (see [LICENSE](LICENSE)):

- **Personal & Internal Organizational Use (Free)**: Individuals and organizations may freely self-host, modify, and use PodGents for personal projects or internal R&D, operations, and business workflows.
- **Commercial Use (Authorization Required)**: Operating PodGents as a hosted/managed or multi-tenant SaaS service, commercial redistribution/OEM bundling, paid customer delivery, or removing PodGents copyright and brand notices requires a separate written Commercial License.

For commercial licensing inquiries, please contact [info@podgents.com](mailto:info@podgents.com).
