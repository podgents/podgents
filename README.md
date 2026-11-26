<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### Turn coding agents into a team that ships.

**Bring Claude Code, Codex, Gemini, and 26+ coding CLIs into one self-hosted workspace—threads, work-group routing, Kubernetes rollouts, and live ops in sync.**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-26_Adapters-d36b49?style=flat-square" alt="26 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/Stack-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go 1.26 + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/Self--Hosted-Zero_Redis_%2F_Kafka-0e2620?style=flat-square" alt="Zero Redis or Kafka" /></a>
</p>

[Website](https://podgents.com) · [Documentation](https://podgents.com/docs) · [Quick Start](#quick-start) · [Architecture](#architecture) · [License](LICENSE) · [Changelog](CHANGELOG.md)

**English** · [简体中文](README.zh-CN.md)

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents Live Workspace — Multi-Agent Topics, Spatial Console, Work Groups, and Multi-Cluster Delivery" width="100%" />
</div>

<br />

Modern engineering with AI shouldn't mean babysitting five terminal tabs, pasting truncated stack traces into chat, and switching across separate CI and Kubernetes dashboards.

**PodGents** unites humans, 26+ coding CLIs, automated workflows, container builds, multi-cluster Kubernetes rollouts, PromQL telemetry, and zero-port SSH terminals inside **one self-hosted workspace**—backed by a single Go binary and PostgreSQL 16.

---

## Highlights

### 1. Multi-Agent Topics, Parallel Subtopics & Work Group Auto-Routing

<div align="center">
  <img src="docs/assets/workgroup-and-automations.png" alt="PodGents Work Group Routing Graph and Visual Automation Steps" width="100%" />
</div>

<br />

- **Directed or Free Discussion**: `@mention` a specific agent for targeted work, or enable **Free Discussion** so participating agents decide when to contribute—complete with live SSE presence and expandable tool-call execution traces right beneath each message.
- **Parallel Subtopics**: Spin off isolated side tasks (burst load tests, TLS checks, deep benchmarks) into subtopics with their own participants; conclusions report back cleanly without cluttering the main thread.
- **Work Groups & Visual Automations**: Define a reusable crew with a first handler and ordered routing rules (`outcome` labels, natural-language `judge` conditions, and `always` fallbacks), or chain multi-step recipes (`agent` → `condition` → `loop` → `handoff`) on cron and event triggers.

### 2. 26+ Coding CLIs & Quota-Aware Runtime Pools

<div align="center">
  <img src="docs/assets/runtime-pool-failover.gif" alt="PodGents Quota-Aware Runtime Pool Automatic Cross-Tool Failover" width="100%" />
</div>

<br />

Run agents wherever your code, toolchains, and subscriptions already live:
- **Your Own Machines** (macOS, Linux, Windows): Enroll in one command via `podgents daemon`—reusing existing CLI logins, local Skills, and MCP servers across multiple workspaces.
- **PodGents Desktop**: All-in-one desktop app bundling a local Daemon, Pi, `agent-browser`, and `agent-desktop`.
- **Built-in Official Pi**: Embedded directly inside the control plane container—connect a workspace model endpoint and run with zero extra hosts.

Combine multiple hosts and CLIs into one **Runtime Pool** (`quota_aware`, `priority`, `least_loaded`, `round_robin`, or `weighted`). PodGents tracks live subscription windows (`5h` / `24h`) and fails over seamlessly when a quota window fills up or a machine goes offline.

### 3. Immutable K8s Release Snapshots & Zero-Port HTTPS SSH

<div align="center">
  <img src="docs/assets/delivery-and-ssh.png" alt="PodGents Multi-Cluster Snapshot Delivery and Zero-Port WSS SSH Terminal" width="100%" />
</div>

<br />

- **Commit-Pinned Builds & Atomic Rollback**: Build container images pinned to exact Git commits or deploy existing digests. Every release locks the image digest and AES-256 envelope-encrypted environment variables into **one immutable snapshot**—roll out across Kubernetes clusters and restore image + config together with zero drift.
- **Zero-Port SSH (Web & CLI)**: Open an interactive shell into any enrolled machine or Kubernetes Pod over your existing HTTPS `:443` endpoint (`/api/v1/shell/ssh`)—no bastion hosts, no extra firewall ports, Ed25519 host key pinning, and full session audit records:

```bash
podgents ssh machine/mac-studio-m4
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
```

### 4. Spatial Console Desktop & On-Call Auto-Ops

- **Customizable Spatial Console**: Organize multi-zone desktops combining active topics, running agent cards, cluster health, interactive PromQL/Categraf telemetry charts, and token cache hit analytics in one glanceable canvas.
- **Auto-Ops Patrol**: Wire monitoring alert rules straight to on-call agents so latency spikes or failing Pods automatically wake an agent to inspect logs, isolate root causes, and post findings.

---

## Supported Agent Runtimes

PodGents ships native protocol adapters for **26 coding CLIs** (see [`docs/AGENT-RUNTIMES.md`](docs/AGENT-RUNTIMES.md) or [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)):

| Protocol | Supported CLIs |
| --- | --- |
| **Claude `stream-json`** | Claude Code, CodeBuddy Code, Qoder CLI, Qoder CN CLI, Qwen Code |
| **Codex `app-server`** | OpenAI Codex |
| **Pi RPC** | Pi (also bundled in Control Plane & Desktop app) |
| **ACP v1** | Gemini CLI, Kimi Code CLI, Hermes, Reasonix, Kiro CLI, TRAE CLI, Grok Build CLI, QwenPaw, MiniMax Code, DimCode, ZeroClaw |
| **Native JSON / Stream** | Cursor Agent, Antigravity, GitHub Copilot CLI, OpenCode, DevEco Code, CodeArts Agent, OpenClaw, DSH |

---

## Quick Start

### Option A: Self-Host with Docker Compose (Recommended)

Requirements: Docker 24+, Docker Compose v2, 2 vCPU / 2 GiB RAM.

```bash
# 1. Build the all-in-one control plane + Web image
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# 2. Configure environment variables
cp deploy/self-hosted/env.example deploy/self-hosted/.env
# Set PODGENTS_POSTGRES_PASSWORD, PODGENTS_PUBLIC_URL (e.g. https://podgents.com),
# and a 32-byte base64 PODGENTS_SECRET_ENCRYPTION_KEY

# 3. Launch PostgreSQL 16, apply migrations, and start PodGents
./scripts/self-hosted.sh up
```

Verify readiness with `make self-hosted-status` (or `make smoke BASE=http://localhost:8080`), then open `PODGENTS_PUBLIC_URL` to explore the live site, built-in docs (`/docs`), and your first workspace.

> Reverse-proxy WebSocket/SSE headers, gzip settings, backups, and bare-metal binary setup are covered in [`docs/SELF-HOSTING.md`](docs/SELF-HOSTING.md).

### Option B: Enroll Your Own Machine

Generate a one-time connect token in **Infrastructure → Machines** (or via CLI), then enroll your workstation or build host:

```bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed   # macOS launchd / Linux systemd
podgents daemon tools --output=json         # inspect detected CLIs & quota support
```

### Option C: Install PodGents Desktop

Download Windows or Linux installers from [GitHub Releases](https://github.com/podgents/podgents/releases). On Apple Silicon macOS, install or upgrade with the signed-checksum installer (verifies `SHA256SUMS` and clears Gatekeeper quarantine):

```bash
curl -fsSL https://github.com/podgents/podgents/releases/latest/download/install-desktop.sh | bash
```

---

## Architecture

One modular Go binary (`podgents-controlplane`) and **PostgreSQL 16**. Zero Redis, zero Kafka, zero external object store—runs 100% on your own infrastructure, including air-gapped networks.

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents Self-Hosted System Architecture" width="100%" />
</div>

<br />

| Directory | Responsibility |
| --- | --- |
| `contracts/` | Shared Go types, OpenAPI 3.1 spec, JSON Schemas, permission/error tables, generated TypeScript types |
| `server/` | Go modular monolith (`podgents-controlplane`): REST, SSE, workflow engine, telemetry, WSS SSH gateway |
| `daemon/` | Machine agent (`podgents daemon`): multi-workspace enrollment, 26+ CLI adapters, host & Pod shell |
| `cli/` | Unified `podgents` CLI sharing the exact same auth and permission model as Web |
| `web/` | React + TypeScript + Tailwind + shadcn/ui client: website, bilingual `/docs`, and workspace |
| `desktop/` | Electron desktop app with native notifications, OS permissions bridge, and bundled local runtime |
| `deploy/` | Self-hosted Docker Compose stack, local dev PostgreSQL, and systemd/launchd templates |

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

Engineering & product documentation:
- [Online Product Docs](https://podgents.com/docs) — interactive bilingual user & operations guide
- [`docs/README.md`](docs/README.md) — engineering documentation index (English & Chinese)
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — modules, contracts, state machines, and storage
- [`docs/BUILD.md`](docs/BUILD.md) — build pipeline, versioning, release artifacts, and desktop packaging
- [`docs/SELF-HOSTING.md`](docs/SELF-HOSTING.md) — deployment, reverse proxies, upgrades, and backups
- [`docs/CONFIGURATION.md`](docs/CONFIGURATION.md) — full configuration & environment variable reference
- [`GLOSSARY.md`](GLOSSARY.md) — domain glossary

---

## Community & Contact

- **Website**: [https://podgents.com](https://podgents.com)
- **Documentation**: [https://podgents.com/docs](https://podgents.com/docs)
- **Issues & Pull Requests**: [github.com/podgents/podgents](https://github.com/podgents/podgents) ([Contributing](CONTRIBUTING.md) · [CLA](CLA.md))
- **Email**: [info@podgents.com](mailto:info@podgents.com)

---

## License

PodGents is licensed under the **Apache License 2.0 with PodGents Additional Conditions** (see [LICENSE](LICENSE)):

- **Personal & Internal Organizational Use (Free)**: Individuals and organizations may freely self-host, modify, and use PodGents for personal projects or internal R&D, CI/CD, and operations workflows.
- **Commercial Use (Authorization Required)**: Operating PodGents as a hosted/managed or multi-tenant SaaS service, commercial redistribution/OEM bundling, paid customer delivery, or removing PodGents copyright and brand notices requires a separate written Commercial License.

For commercial licensing inquiries, contact [info@podgents.com](mailto:info@podgents.com).
