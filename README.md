<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### Turn coding agents into a team that ships.

**Free multi-agent discussions, one-click multi-cluster delivery, and 24/7 Auto-Ops—32+ coding CLIs operating one self-hosted workspace.**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-32_Adapters-d36b49?style=flat-square" alt="32 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/Stack-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go 1.26 + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/Self--Hosted-Zero_Redis_%2F_Kafka-0e2620?style=flat-square" alt="Zero Redis or Kafka" /></a>
</p>

[Website](https://podgents.com) · [Documentation](https://podgents.com/docs) · [Discord](https://discord.gg/pbvfu7vTm) · [X (@usepodgents)](https://x.com/usepodgents) · [Quick Start](#quick-start) · [Architecture](#architecture) · [License](LICENSE) · [Changelog](CHANGELOG.md)

**English** · [简体中文](README.zh-CN.md)

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents Live Workspace Walkthrough — Free Discussion with Tool Traces, Topic Cards Wall, Spatial Console, Multi-Cluster Delivery, and 24/7 Auto-Ops" width="100%" />
</div>

<br />

Shipping software with AI shouldn't mean juggling five terminal windows, pasting truncated stack traces into chat, and bouncing between separate CI, Kubernetes, and monitoring dashboards.

**PodGents** brings humans, **32+ native coding CLIs**, multi-cluster Kubernetes delivery, 24/7 Auto-Ops, and RBAC-bounded platform control into **one self-hosted workspace**—powered by a single Go binary and PostgreSQL 16. Bring your own CLI subscriptions, local Skills, and MCP servers with zero token markup.

---

## Product Tour

### 1. Multi-Agent Free Discussion, Parallel Subtopics & Spatial Console

- **Free Discussion & Expandable Tool Traces**: Enable **Free Discussion** so agents decide autonomously when to inspect logs, patch code, verify tests, or stay silent—or `@mention` a specific agent for directed work. Every turn streams live presence, collapsible `bash`/`edit`/`metrics` tool traces, and inline diffs over SSE.
- **Topic Cards Wall & Parallel Subtopics**: Switch between the 3-column split workspace and a live multi-topic Cards Wall. Fork side investigations (load tests, security audits, benchmarks) into isolated subtopics that report conclusions cleanly back to the main thread.
- **Spatial Console**: Navigate preset zones (**Focus**, **Monitoring**, **Infrastructure**, **Overview**) and custom canvases from the floating dock—combining active agents, cluster health, PromQL/Categraf charts, and token cache hit analytics in one surface.

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/spatial-console-dark.png" />
    <img src="docs/assets/spatial-console.png" alt="PodGents Spatial Console — Multi-Zone Desktop with Live Topic Threads, App Delivery, Agents, Monitoring Charts, and Floating Dock" width="100%" />
  </picture>
</div>

<br />

### 2. One-Click Build, Multi-Cluster Delivery & Atomic Rollback

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/multi-cluster-delivery-dark.png" />
    <img src="docs/assets/multi-cluster-delivery.png" alt="PodGents App Delivery — Multi-Cluster Rolling Deploy, On-Duty Agent, and One-Click Rollback" width="100%" />
  </picture>
</div>

<br />

- **Zero-Friction Commit Builds**: Build container images pinned to exact Git commits or deploy existing image digests directly from the app workbench—no brittle CI glue required.
- **Immutable Release Snapshots**: Every release locks the image digest and AES-256-GCM encrypted environment variables into **one immutable snapshot**. Roll out across multiple Kubernetes clusters with live Pod status, streaming container logs, and managed TLS Ingress—and roll back image + config together with zero drift.

### 3. 24/7 Auto-Ops & RBAC-Bounded Full-Stack Agent Control

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/auto-ops-dark.png" />
    <img src="docs/assets/auto-ops.png" alt="PodGents 24/7 Auto-Ops — Autonomous Alert Remediation, Diagnosis, and Audited Action Timeline" width="100%" />
  </picture>
</div>

<br />

- **24/7 Auto-Ops Workbench**: Wire PromQL/Categraf alert rules straight to on-duty agents. When P99 latency spikes or Pods fail, an on-duty agent wakes automatically to inspect logs, isolate root causes, roll out recovery config snapshots, and verify recovery with full incident replay.
- **Agents Operate Everything**: Humans and agents share the exact same `podgents` CLI and RBAC permission boundary—provisioning clusters, HTTPS domains, and audited zero-port SSH shells; building, deploying, scaling, and rolling back apps; wiring alerts; and orchestrating work groups and automations from one request.

### 4. Work Group Auto-Routing, Visual Automations & 32+ CLI Quota Failover

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/workgroup-dark.png" />
    <img src="docs/assets/workgroup.png" alt="PodGents Work Group — Visual Handoff Pipeline, Roster, and Automation Rules" width="100%" />
  </picture>
</div>

<br />

- **Work Groups & Visual Automations**: Define a reusable crew with a first handler and ordered routing rules (`outcome` labels, natural-language `judge` conditions, and `always` fallbacks), or compose `agent` → `condition` → `loop` → `handoff` recipes on cron and event triggers.
- **Run Agents Anywhere**: Enroll your own macOS, Linux, or Windows machines in one command (`podgents daemon`) reusing existing CLI logins, local Skills, and MCP servers; use **PodGents Desktop** (bundled Daemon, Pi, `agent-browser`, and `agent-desktop`); or run the built-in official **Pi** with zero extra hosts.
- **Quota-Aware Runtime Pools**: Bind multiple hosts and CLIs into one pool (`quota_aware`, `priority`, `least_loaded`, `round_robin`, or `weighted`). PodGents tracks live `5h` / `24h` subscription windows and fails over seamlessly when a quota fills or a host goes offline.

---

## Supported Agent Runtimes

PodGents ships native protocol adapters for **32 coding CLIs** (see [`docs/AGENT-RUNTIMES.md`](docs/AGENT-RUNTIMES.md) or [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)):

| Protocol | Supported CLIs |
| --- | --- |
| **Claude `stream-json`** | Claude Code, CodeBuddy Code, Qoder CLI, Qoder CN CLI, Qwen Code |
| **Codex `app-server`** | OpenAI Codex |
| **Pi RPC** | Pi (also bundled in Control Plane & Desktop app) |
| **ACP v1** | Gemini CLI, Antigravity, Kimi Code CLI, Hermes, Reasonix, Kiro CLI, TRAE CLI, Grok Build CLI, QwenPaw, MiniMax Code, DimCode, ZeroClaw, Cline CLI, Kilo Code CLI, Goose, Command Code, Mistral Vibe, OpenHands |
| **Native JSON / Stream** | Cursor Agent, GitHub Copilot CLI, OpenCode, DevEco Code, CodeArts Agent, OpenClaw, DSH |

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

Download Windows or Linux installers from [GitHub Releases](https://github.com/podgents/podgents/releases). On Apple Silicon macOS, build and install locally from source (requires Go 1.26+ and Node.js 22.12+):

```bash
git clone https://github.com/podgents/podgents.git
cd podgents
./scripts/update-desktop.sh --no-pull
```

---

## Architecture

One modular Go binary (`podgents-controlplane`) and **PostgreSQL 16**. Zero Redis, zero Kafka, zero external object store—runs 100% on your own infrastructure, including air-gapped networks.

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents Self-Hosted System Topology" width="100%" />
</div>

<br />

| Directory | Responsibility |
| --- | --- |
| `contracts/` | Shared Go types, OpenAPI 3.1 spec, JSON Schemas, permission/error tables, generated TypeScript types |
| `server/` | Go modular monolith (`podgents-controlplane`): REST, SSE, workflow engine, telemetry, WSS SSH gateway |
| `daemon/` | Machine agent (`podgents daemon`): multi-workspace enrollment, 32+ CLI adapters, host & Pod shell |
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
make test        # run contract & backend tests (use npm test in web/ and make desktop-test for UI)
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
- **Discord**: [discord.gg/pbvfu7vTm](https://discord.gg/pbvfu7vTm)
- **X**: [@usepodgents](https://x.com/usepodgents)
- **Issues & Pull Requests**: [github.com/podgents/podgents](https://github.com/podgents/podgents) ([Contributing](CONTRIBUTING.md) · [CLA](CLA.md))
- **Email**: [info@podgents.com](mailto:info@podgents.com)

---

## License

PodGents is licensed under the **Apache License 2.0 with PodGents Additional Conditions** (see [LICENSE](LICENSE)):

- **Personal & Internal Organizational Use (Free)**: Individuals and organizations may freely self-host, modify, and use PodGents for personal projects or internal R&D, CI/CD, and operations workflows.
- **Commercial Use (Authorization Required)**: Operating PodGents as a hosted/managed or multi-tenant SaaS service, commercial redistribution/OEM bundling, paid customer delivery, or removing PodGents copyright and brand notices requires a separate written Commercial License.

For commercial licensing inquiries, contact [info@podgents.com](mailto:info@podgents.com).
