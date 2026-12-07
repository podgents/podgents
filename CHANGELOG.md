# Changelog

## [0.1.0.2] - 2026-12-07 — controlplane

### Added

- Always-on Bot backend (`0007_agent_bots`), including persistent `MEMORY.md` with optimistic locking, `Open Work` todos, delayed one-time follow-ups, periodic heartbeats, dedicated `bot_home` topics, and Bot-bound scheduled workflows.
- Zero-token Bot change watchers (`http`, `command`, `file`) and signed inbound webhooks (`/api/v1/webhooks/bot/{path_token}`) with replay deduplication, event/payload filters, and encrypted `whsec_` secrets (`0009_bot_watchers_webhooks`).
- Non-blocking Bot human takeover cards (`0010_bot_takeovers`) and on-demand remote stage WebSocket relay with short-lived tickets, single-controller mutex, private `no-store` screenshot capture, and audit logging.
- Standalone Daemon detection (`standalone_machine`) on `GET /workspaces/{workspace_id}/machines/local-runtime` matching the caller's hardware `device_id`.
- Avatar fields on `TopicParticipant` and `TopicOwner` responses, plus `GET /agents?bot=true`, `GET /topics?kind=`, and `GET /automations?bot_agent_id=` filters.

### Changed

- Deferred quiet-hours one-shot follow-ups to the end of the quiet window, reconciled stale `queued` and `running` wakeups on startup and scheduler scans, and enforced daily wake, token, and cooldown guardrails on agent-initiated wakes (`0008_bot_wakeup_hardening`).
- Resolved inline body `@mentions` and preserved agent actor identity on agent-posted messages and agent-created topics and subtopics while allowing agents to start visible delegated private subtopics.

### Security

- Enforced wakeup origin attribution (failing closed if the originating user is removed), restricted public Bot `MEMORY.md` writes to managers, creators, or `delegated_by`, and isolated external `watcher` and `webhook` provenance across takeover resumes from privileged agent, Bot, watcher, and webhook mutations.
- Added SSRF protections for HTTP watchers, Standard Webhooks HMAC signature verification with `no-store` one-time secret responses, `official` runtime exclusions for remote stage relay, and owner-only stage access for `desktop` machines.

## [0.1.0.2] - 2026-12-07 — web

### Added

- Live interactive vector PodGents workspace demos (`LiveWorkspaceChrome`, `LiveConsoleDemo`, `LiveTopicsDemo`, `LiveDeliveryOpsDemo`, `LiveWorkGroupAgentsDemo`) on the official website.
- Dedicated Bot workbench (`#/agents/{id}/bot`) with persistent home conversation, empty-state starter prompts, Bot configuration pane, agent list filtering and live status indicators, and **Routines**, **To-do**, **Memory**, and **Desktop** tabs.
- Zero-token watcher and signed webhook dialogs, one-time `whsec_` secret reveal, test delivery triggers, and `0 Token` skip counters inside the Bot **Routines** tab.
- Inline `BotTakeoverCard` workflow controls and on-demand remote live viewport streaming, screenshot download, and full-window `BotStageDialog` in the Bot **Desktop** tab.
- Confirmation modal and Desktop Settings controls before replacing a same-workspace standalone Daemon with the bundled desktop runtime.

### Changed

- Redesigned the automation editor into a split-pane workbench with flattened color-coded step outlines, inline step insertion, drag-and-drop relocation, sibling reordering, searchable agent selection, and jump-to-error validation.
- Adopted a unified vertical timeline component across Ops incidents, alerts, project topics, agent versions, app config versions, and homepage demos, with Markdown rendering and distinct `denied` vs `failed` action states in incident drawers.
- Rendered all 32 built-in single-Gent presets and custom avatars inside presence rings across topic views, `@` mention pickers, cards, and Console widgets.

### Fixed

- Fixed `OpsIncidentDrawer` hero card vertical clipping and timeline indicator alignment.
- Added localized `en` and `zh-CN` messages for Bot memory, follow-up, wakeup conflict, and cooldown error reasons.

### Removed

- Removed static `web/public/showcase/*.webp` assets replaced by interactive vector workspace demos.

## [0.1.0.2] - 2026-12-07 — daemon

### Added

- `podgents bot` CLI commands (`get`, `enable`, `disable`, `pause`, `resume`, `wake`, `wakeups`, `memory`, `todo`, `followup`, `watcher`, `webhook`, `takeover`), `automation` Bot flags (`--bot`, `--target-topic`, `--slot`, `--silent-on-no-reply`), and `topic list --kind`.
- Repeatable `--mention` flags on `podgents topic create` and `podgents topic subtopic create`.
- Independent `watcherLoop` polling for local `command` and `file` Bot watchers (excluded on `official` hosts) with SHA-256 digests, bounded diffs, and process-group timeout cleanup.
- On-demand `botstage` remote browser session discovery, frame streaming and downscaling, and CLI screenshot/input fallback (excluded on `official` hosts and automatically stopped when no viewers remain connected).

## [0.1.0-2] - 2026-12-07 — desktop

### Added

- Per-workspace `keepStandalone` preference persistence and `stopStandaloneDaemon` cleanup via IPC so switching a workspace to the desktop runtime cleanly unenrolls and stops a same-workspace standalone Daemon when no other workspaces depend on it.

## [0.1.0.1] - 2026-12-07 — controlplane

### Changed

- Updated bundled runtime version pins to Pi `1.8.0`, `agent-browser` `0.45.0`, and `agent-desktop` `1.4.0`.

### Fixed

- Updated the built-in `agent-browser` skill instructions to reference the renamed `vercel` skill.

## [0.1.0.1] - 2026-12-07 — web

### Added

- Clickable entity navigation across Topics, Topic Plaza, Console widgets, Agents, Apps, Projects, Work Groups, Automations, Infrastructure, Monitoring, Alerts, Auto-Ops, Stats, and Settings.
- Authentic product UI showcases on the official website and README with light/dark theme captures, bilingual support, chapter tabs, and lightbox inspection.
- Desktop Live Stage settings controls and localized copy.

### Changed

- Unified Console tiled topic cards onto the interactive `TopicCard` surface with `3x4` default sizing, balanced Focus bento packing, active-zone framing, dock activity pulses, undo toast on widget removal, and keyboard shortcuts.
- Overhauled mobile layout, responsive form editors, safe-area insets, touch chart tooltips, and mobile terminal shortcut bar across console routes.

### Fixed

- Kept Console custom-zone pinning state updates pure, deduplicated pinned entries, and guarded unknown entity kind icons.
- Polished hero CTA button proportions, concentric chapter tabs, and lightbox scroll locking.

## [0.1.0.1] - 2026-12-07 — daemon

### Changed

- Updated default bundled `agent-browser` (`0.45.0`) and `agent-desktop` (`1.4.0`) versions.
- Added live cursor-overlay preference checking so the desktop shell can toggle the system-wide cursor overlay without restarting the daemon.

### Fixed

- Sent `excludeTurns: true` on Codex `thread/resume` requests to resume threads from metadata without replaying turn history.

## [0.1.0-1] - 2026-12-07 — desktop

### Added

- Cross-platform floating Live Stage window with mini PiP, collapsed pill, and resizable expanded modes for live `agent-browser` viewport streaming and traced `agent-desktop` window mirroring.
- Frameless window controls (`titleBarOverlay`) and dynamic drag-region clearance on Windows and Linux for the main window and setup dialog.
- Desktop settings and View menu (`CmdOrCtrl+Shift+L`) toggles for the floating Live Stage and optional system-wide cursor overlay.

### Changed

- Updated bundled runtimes to Pi `1.8.0`, `agent-browser` `0.45.0`, and `agent-desktop` `1.4.0`.
- Rendered the virtual agent cursor inside the floating Live Stage by default instead of the system-wide overlay.

### Fixed

- Isolated Live Stage capture sessions, cleaned up shutdown lifecycle hooks, suspended hidden streams, and raised the window drag strip above sticky headers.

## [0.1.0.0] - 2026-12-02 — controlplane

### Added

- Modular Go control plane (`podgents-controlplane`) backed by PostgreSQL 16 with REST, SSE, and WebSocket SSH gateway.
- Multi-agent topics, subtopics, reusable work groups, and scheduled or event-driven workflows.
- Invoker-scoped permissions and single-use elevation approvals bound to target and parameters.
- Git-to-Kubernetes delivery, environment config snapshots with AES-256 envelope encryption, Categraf monitoring, alerting, and Auto-Ops.
- Built-in `agent-browser` and `agent-desktop` system skills and instance meta reporting.

## [0.1.0.0] - 2026-12-02 — web

### Added

- Bilingual (`en` / `zh-CN`) web console, product documentation (`/docs`), and official homepage with light and dark themes.
- Live topic workspace, approval cards, terminal, monitoring explorer, and Console Desktop.

## [0.1.0.0] - 2026-12-02 — daemon

### Added

- Machine-level `podgents daemon` and unified `podgents` CLI with multi-workspace registration and 26 CLI runtime adapters.
- Host Categraf metrics reporting, interactive terminal sessions, and controlled self-update.

## [0.1.0-0] - 2026-12-02 — desktop

### Added

- Electron desktop shell with native notifications, OS permission onboarding, and bundled local runtime.
