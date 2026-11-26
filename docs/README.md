# Documentation

Engineering and operations documentation for PodGents. Every document has an English original and a
Simplified Chinese translation (`*.zh-CN.md`).

## Start here

| Document | Audience | Contents |
| --- | --- | --- |
| [SELF-HOSTING.md](SELF-HOSTING.md) | operators | install with Docker Compose, reverse proxy, secrets, upgrades, backups, the no-container archive |
| [CONFIGURATION.md](CONFIGURATION.md) | operators, integrators | every control-plane, daemon, CLI and Compose key, plus precedence and secret handling |
| [ARCHITECTURE.md](ARCHITECTURE.md) | contributors | module boundaries, persistence, contracts, state machines, authorization, tests |
| [BUILD.md](BUILD.md) | contributors, maintainers | prerequisites, build targets, versioning, artifacts, packaging, signing, release and rollback |
| [AGENT-RUNTIMES.md](AGENT-RUNTIMES.md) | contributors | supported agent CLIs, verified upstream versions, protocol surfaces, admission criteria |

Product documentation (how to use topics, agents, apps, permissions and delivery from the UI) lives at
[podgents.com/docs](https://podgents.com/docs) and ships inside the web client as bilingual pages.
The files here describe how the software is built, operated and extended.

## Languages

- `README.md` (this index), `ARCHITECTURE.md`, `SELF-HOSTING.md`, `CONFIGURATION.md`, `BUILD.md` and
  `AGENT-RUNTIMES.md` are English originals; each has a `*.zh-CN.md` translation next to it.
- The repository root follows the same convention: `README.md` / `README.zh-CN.md`,
  `CONTRIBUTING.md` / `CONTRIBUTING.zh-CN.md`, `GLOSSARY.md` / `GLOSSARY.zh-CN.md`.
- `LICENSE`, `CLA.md` and `CHANGELOG.md` are single-language: legal terms and the release log are kept
  in one authoritative version.

## Repository map

| Path | Contents |
| --- | --- |
| `contracts/` | cross-component contracts, OpenAPI, generated schemas and TypeScript types |
| `server/` | Go control plane, including the embedded SQL migrations |
| `daemon/` | machine-level daemon (tools, runs, terminal sessions) |
| `cli/` | `podgents` CLI entry point |
| `web/` | React + TypeScript + Tailwind + shadcn/ui client |
| `desktop/` | Electron shell and packaging |
| `deploy/` | self-hosted Compose bundle, dev PostgreSQL, systemd/launchd samples |
| `scripts/` | versioning, build, packaging, install and release scripts |
| `docs/` | this documentation and the images used by the root README |
