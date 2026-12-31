# Changelog

## [0.1.0.16] - 2026-12-30 — controlplane

### Changed

- Updated desktop release artifact metadata to `0.1.0-14` to distribute the Windows elevated startup fix.

## [0.1.0-14] - 2026-12-30 — desktop

### Fixed

- Disabled Chromium's OS process sandbox on Windows so elevated administrator launches start GPU and renderer processes reliably.

## [0.1.0.15] - 2026-12-30 — controlplane

### Added

- Lead Agent project development mode with dedicated Lead Room workflow, task coordination, and schema support (`0039_project_lead_mode`).
- Direct model chat in workspace settings and topics, linking model presets and options to runtime capabilities (`0038_direct_model_chat`).
- Crush CLI runtime support across agent pools, machine capabilities, and usage tracking (`0037_add_crush_tool`).
- Topic message text search with isolated context-window navigation and one-click message quote reply with jump-to-original support.

### Changed

- Updated bundled Pi runtime version to `1.12.0`.

### Fixed

- Resolved release artifact tags using the controlplane version during installation.
- Hardened workflow and bot scheduling locks, active-run race isolation, locked transaction reuse, and late run report persistence after rollback.
- Improved HTTP lifecycle reliability by allowing slow uploads, cleaning up multipart spill files, and draining event streams before graceful shutdown.
- Hardened topic conversation synchronization, uncertain retry preservation, stream reset handling, and withdrawal receipt scoping.
- Bounded login throttling and enforced OAuth account link verification.

## [0.1.0.14] - 2026-12-30 — web

### Added

- Lead Agent project workbench with a compact header, resizable Lead Room splitter, and integrated task management.
- Direct model chat configuration in workspace settings and topic pickers linked to runtime capabilities and machine tool support.
- Crush CLI runtime branding, catalog entry, and documentation.
- Topic message search bar with contextual window navigation, one-click message quote reply with jump-to-original, and resume-from-first-unread reading progress tracking.

### Fixed

- Hardened composer draft isolation, IME composition guards, mention range mapping, local attachment handling, shared workspace SSE backoff, and unified clipboard copy behavior.
- Guarded against stale cross-topic sync, withdrawal restore, unread gate, and jump-to-latest cancellation races.
- Polished touch and tablet layouts, dark overlays, dynamic toast clearance, keyboard shortcut guards, and card unread states.

## [0.1.0.13] - 2026-12-30 — daemon

### Added

- Crush CLI runtime integration over ACP v1 with capability probing, permission flag filtering, thinking options, and stop-reason handling.
- Support for Lead Agent project development mode and direct model chat in daemon and CLI workflows.

### Fixed

- Drained oversized stdout/stderr lines without blocking child process pipes.
- Hardened cross-platform lifecycle management, pre-reap terminal process group cleanup, bounded post-exit terminal reads, failure tail redaction, attachment download commits, and config handling.

## [0.1.0-13] - 2026-12-30 — desktop

### Changed

- Bundled `podgents` daemon `0.1.0.13` and updated bundled Pi runtime to `1.12.0`.

### Fixed

- Hardened cross-platform desktop lifecycle, supervisor recovery, process cleanup, and config handling.

## [0.1.0.14] - 2026-12-21 — controlplane

### Changed

- Optimized HTTP hot paths, authentication caching, SSE fanout, and database queries across modularized control-plane domain packages.
- Deduplicated the bundled `podgents` daemon binary in the container image and streamlined release archive packaging.

### Fixed

- Resolved symlinks when indexing static web assets so symlinked web directories serve reliably.
- Ensured the async event publisher drains cleanly on server shutdown.
- Fixed bot virtual-desktop route middleware, observer lifecycle locking, cache invalidation races, regex validation, batch fallback handling, UUID lookup, and transaction error paths.

## [0.1.0.13] - 2026-12-21 — web

### Added

- Opened automation run topics directly inside the side topic drawer.
- Surfaced the runtime plan dock in free-mode topics.

### Changed

- Slimmed the web bundle with native Mermaid rendering and Lightbox viewing, dynamic locale loading, lazy console shell loading, and precompressed static assets.
- Added SSE event batching and modularized UI components, API clients, and stylesheets.

### Fixed

- Kept human message bubbles full width when rendering rich blocks and prevented rich form and key-value block overflow in narrow cards.
- Hardened native Mermaid sanitization, Lightbox gestures, async chunk handling, runtime platform filtering, stage batch ordering, and API edge cases.

## [0.1.0.12] - 2026-12-21 — daemon

### Changed

- Replaced `categraf` with a native metrics collection engine and pruned unused `categraf` and Prometheus transitive dependencies.
- Migrated CLI command handlers to a declarative spec engine with faster routing.

### Fixed

- Bounded RESP reads, preserved routing labels, guarded pooled body reuse, and fixed glob and ping edge cases in daemon metrics.
- Isolated CLI HTTP request bodies, preserved cancellation error details, and properly appended repeatable flags.

## [0.1.0-12] - 2026-12-21 — desktop

### Added

- Added close-to-background behavior for the main window with system tray support.
- Configured the Windows desktop app to launch with administrator privileges by default.

### Changed

- Modularized desktop main and renderer code, trimmed runtime packaging, and bundled `podgents` daemon `0.1.0.12`.

### Fixed

- Hardened runtime platform filtering and stage batch ordering edge cases.

## [0.1.0.13] - 2026-12-16 — controlplane

### Changed

- Updated desktop release artifact metadata to `0.1.0-11` to distribute the bundled `0.1.0.11` daemon runtime.

## [0.1.0-11] - 2026-12-16 — desktop

### Changed

- Bundled `podgents` daemon `0.1.0.11` with Mistral Vibe ACP v1 integration, runtime plan checklist parsing, and CLI automation human approval support.

## [0.1.0.12] - 2026-12-16 — controlplane

### Added

- Durable human approval gates for automations, suspending workflow runs for topic decisions and resuming reliably across lease handoffs.
- Needs You triage inbox API aggregating actionable topic, run, automation, agent, and bot items, with version-guarded dismissal of failed runs and automations (`0035_triage_failure_dismissal`).
- Mistral Vibe runtime support across agent pools, machine capabilities, and usage tracking (`0034_add_mistral_vibe_tool`).

### Fixed

- Synchronized workflow run summaries with run history and paused human gate budgets across lease reclaims while isolating handoff notes and receipts.

## [0.1.0.12] - 2026-12-16 — web

### Added

- Needs You triage inbox (`TriageFeed`, `TriageCard`) integrated into the notification center, with dismissal controls for failed runs and automations.
- Durable human approval gate editor (`GateEditor`) and consistent human-approval states across automation editors, shadow runs, and run history.
- Runtime plan checklist rendering (`Plan`) inside run activity and run log views.
- Mistral Vibe runtime branding, catalog entry, and documentation, plus official Discord and X community links in website chrome.

### Changed

- Unified topic popups onto the global `TopicDrawer`, replacing `PlazaPeekSheet`, and opened the automation run panel directly from list and card views.

### Fixed

- Mounted the image lightbox dialog layer immediately while images load and kept the underlying topic drawer open when closing the lightbox.
- Gated topic status editing, locked in-flight status syncs, preserved split-view queries across run detail routes, and preserved layout on full-page expand.
- Froze automation editor snapshots during polling and guarded `RunPanel` against stale out-of-order responses.

## [0.1.0.11] - 2026-12-16 — daemon

### Added

- Mistral Vibe runtime integration over ACP v1 with capability detection, auth status probing, and safe configuration handling.
- Runtime plan checklist parsing in the executor log stream and toolchain adapters (ACP, Codex, Cursor, and CLI runners).
- CLI support for automation human approval gates.

## [0.1.0.11] - 2026-12-14 — controlplane

### Added

- Topic decision ledger with message provenance, redaction, and history linking (`0033_topic_decisions`).
- Post-release health receipts and guarded rollback endpoints with atomic stale-rollback protection.
- Automation shadow runs for previewing saved and draft workflow paths against recorded run outputs without dispatching work.
- ACME TLS certificate issuance, automated renewal leases, and atomic ingress gateway synchronization (`0032_certificate_acme`).

### Fixed

- Fenced workflow step dispatch across lease takeovers and rejected expired lease writes before takeover.
- Tracked runs consuming step work items via `run_inputs` and scoped absorbed run handoffs by input watermark.
- Closed the topic SSE subscription gap and preserved pending topic syncs during reconnects.
- Woke idle desktop and shell claims on demand and serialized registration updates.
- Prevented HTTP panic `200` responses, nil lease dereferences, and idempotency lockouts on run start and completion failures.

## [0.1.0.11] - 2026-12-14 — web

### Added

- Topic decision ledger UI (`TopicDecisions`) with message provenance, history navigation, and scoped editing.
- Incremental change review panel, tool latency waterfall (`RunToolWaterfall`), and draft message citations in topics.
- Post-release health receipts and guarded rollback controls in topics and release details.
- Automation shadow-run preview for comparing draft workflow paths against historical runs.
- ACME TLS certificate issuance, renewal status, and gateway sync controls in infrastructure certificates.

### Changed

- Compact topbar live-stage indicator, drawer routing, and active run lifecycle handling for browser and desktop stages.
- Exposed Tailwind RGB alpha channels, polished dark-mode contrast, and aligned switch, markdown checkbox, and accent surfaces to solid tokens.
- Refined automation step flowchart visual hierarchy, density, lane stems, and dark-mode loop error states.
- Loaded the prebuilt Mermaid bundle on demand to reduce build memory usage.

### Fixed

- Polished touch interactions, mobile overflow, tablet sidebar rail triggers, header clipping, and stage drag clamping.
- Closed the topic SSE subscription gap and preserved pending topic syncs.

## [0.1.0.10] - 2026-12-14 — daemon

### Added

- CLI support for ACME TLS certificate management and gateway synchronization.

### Changed

- Inherited user login shell `PATH` for desktop daemon and executors while preserving `PATH` ordering and shell probe guards.

### Fixed

- Preserved long-running active stage metadata for the current daemon PID and hardened stage session attribution.
- Decoded float screencast metadata and tab URLs from `agent-browser`, and included URL in frame deduplication checks.
- Reloaded daemon worker bindings, resumed probes after re-enrollment, and woke idle desktop and shell claims.
- Failed ACP runs cleanly on model initialization or selection errors and hardened fallback checks.

## [0.1.0-10] - 2026-12-14 — desktop

### Changed

- Compact topbar live-stage indicator, drawer routing, and active run lifecycle integration in `stage-watcher` and `stage-window`.
- Inherited user login shell `PATH` for the local desktop runtime and executors.

### Fixed

- Woke idle desktop claims and resumed probes reliably after daemon re-enrollment.

## [0.1.0.10] - 2026-12-13 — controlplane

### Changed

- Updated bundled Pi runtime version to `1.10.0` and refreshed runtime baseline documentation.

## [0.1.0.10] - 2026-12-13 — web

### Changed

- Eliminated per-message geometry reads on topic scroll and reused parsed message bodies across `MessageStream`, `HistoryRail`, `Markdown`, and `MessageItem`.

## [0.1.0.9] - 2026-12-13 — daemon

### Changed

- Reduced Windows background probes across tool detection, runtime management, and virtual desktop pools.

### Fixed

- Configured the managed Pi shell to use bundled Git Bash on Windows.
- Bounded launcher probes with Windows job-object cleanup and refreshed Docker discovery on each heartbeat cycle.

## [0.1.0-9] - 2026-12-13 — desktop

### Changed

- Updated bundled Pi runtime version to `1.10.0`.
- Reduced live stage file-watching churn in `stage-watcher`.

### Fixed

- Bundled PortableGit (`2.56.1.2`) Bash for the Windows local runtime.

## [0.1.0.9] - 2026-12-11 — controlplane

### Changed

- Improved Bot memory recall, mental-model prompting, and distillation quality, preserving tail-ranked pinned memories, isolated distillation windows, and async episodic cooldowns.

### Fixed

- Hardened Feishu WebSocket lifecycle, token refresh, card rendering, and message parsing.
- Removed the reply card action button and cleared pending `THINKING` reactions on Feishu messages (`0031_feishu_pending_reactions`).
- Stabilized Feishu QR provisioning polling and deduplicated app creation.

## [0.1.0.9] - 2026-12-11 — web

### Added

- Pagination for workspace audit logs in `AuditLogsPane`.

### Changed

- Refined participant chip styling in the topic detail panel (`TopicDetail`).

### Fixed

- Displayed a restricted-access state instead of an error for inaccessible Bots in `BotWorkbench`, and delegated settings drawer reload handling to `BotConfigPane`.
- Restored scroll overflow on the workspace settings page (`SettingsPage`).
- Stabilized Feishu QR provisioning polling, deduplicated app creation, and improved Feishu integration test feedback in `AgentIntegrationsPane`, `FeishuIntegrationModal`, and `FeishuPushCard`.

## [0.1.0.8] - 2026-12-11 — controlplane

### Added

- Rich message blocks (`0025_message_rich_blocks`) supporting structured console cards, interactive forms, confirmations, quick actions, metrics, charts, timelines, diffs, and block summaries in pending inputs.
- Unified Bot identity, core hub, and topic capabilities (`0026_bot_private_only`).
- Host desktop relay support for streaming and interacting with local desktop stages directly inside the sidebar.
- Desktop release resolver endpoint and `artifacts.base_url` configuration with default desktop download mirror switched to `dl.podgents.com`.

### Changed

- Updated bundled Pi runtime version to `1.9.1` and refreshed runtime baseline documentation.

### Fixed

- Hardened global authorization, project governance, and audit log queries (`0030_ops_observe_and_audit_index`).
- Hardened infrastructure authorization, cluster and environment lifecycles, ingress gateway targets, and Kube Workbench (`0027_infra_lifecycle_and_gateway_targets`).
- Hardened monitoring, logs, alerting, auto-ops, shell, email partial delivery, and OpenAPI schemas (`0028_observability_alert_email_and_ops_kinds`).
- Hardened app secret scoping, build/release pipelines, and deploy platform tracking (`0029_app_secrets_scope_and_deploy_platform`).
- Cleaned up pending topic stage takeover state and detached singleflight fetch context in desktop release resolution.

### Security

- Upgraded Go toolchain to `1.26.12` and `golang.org/x/net` to `v0.64.0`.

## [0.1.0.8] - 2026-12-11 — web

### Added

- Rich message blocks rendering in topic streams, including console cards, interactive forms, confirmations, quick actions, KPI metrics, charts, timelines, and code diffs.
- OS-aware direct desktop download dialog and release resolver using `dl.podgents.com` as the default mirror.
- Unified local desktop stage in the embedded sidebar with host desktop relay and text input handling.
- Unified Bot identity, core hub, and topic capabilities in the web console.

### Changed

- Redesigned automation configuration and visual flowchart presentation, with simplified step node card surfaces and padding.

### Fixed

- Hardened project governance, audit log views, infrastructure cluster/environment/ingress modals, and Kube Workbench permission handling.
- Hardened monitoring, logs, alerting, auto-ops, and shell views, including restart hydration resets and ops alert scope enforcement.
- Hardened app delivery, secret scoping, build/release, and logs UI, including hook ordering in `ConfigModule` and `livePods` initialization.
- Cleaned up pending topic stage takeover state and redirect mounts, and hardened rich block rendering.

## [0.1.0.8] - 2026-12-11 — daemon

### Added

- Host desktop relay for streaming local desktop stages to the embedded sidebar, including `keyDown` text input handling and pool-only desktop ownership checks.
- CLI support for rich message blocks (`--blocks-file`, `--form-file`, `--card`), unified Bot capabilities, and updated infrastructure, observability, and app delivery workflows.

### Changed

- Refined agent cursor artwork, sizing, and motion telemetry during desktop automation.

### Fixed

- Hardened infrastructure, observability, shell, and app build/release execution paths in the daemon and CLI.

### Security

- Upgraded Go toolchain to `1.26.12` and `golang.org/x/net` to `v0.64.0`.

## [0.1.0-8] - 2026-12-11 — desktop

### Changed

- Unified local desktop stage into the embedded sidebar with host desktop relay.
- Shrunk desktop installer bundle size through compression, locale pruning, and runtime trimming.
- Refined agent cursor artwork, sizing, and motion in the desktop overlay.
- Updated bundled Pi runtime version to `1.9.1`.

## [0.1.0.7] - 2026-12-10 — controlplane

### Added

- Extensible Agent Integrations Hub (`0024_feishu_and_agent_integrations`) with vault-encrypted credentials, provider catalog, CRUD/test/reconnect/send/thread management endpoints, `Agent.Integrations` hydration, and `agent.integration.updated` events.
- Bidirectional Feishu (Lark) integration supporting WebSocket long connections, HTTP Event/Card Callbacks, QR device provisioning, DM and group `@mention` topic routing, slash commands (`/help`, `/new`, `/status`, `/bind`), external identity binding, interactive approval cards, and proactive outbound messaging.
- Feishu alerting channel provider (Custom Bot Webhook and App Bot push) and personal Feishu notification push channels for workspace members.
- Virtual desktop image version catalog in `/api/v1/meta` (`repository`, `recommended_tag`, `recommended_image`, `available_tags`) and in-place pooled instance upgrade endpoint (`POST /api/v1/workspaces/{workspace_id}/virtual-desktops/{desktop_id}/upgrade`).

## [0.1.0.7] - 2026-12-10 — web

### Added

- Agent Integrations Hub UI (`AgentIntegrationsPane`, `FeishuIntegrationModal`, `QrCodeSvg`, `IntegrationBindPage`) supporting Feishu QR provisioning, App Bot (WebSocket/Webhook), Group Webhook setup, thread management, external identity binding, and connected provider badges on console Agent widgets.
- Workspace alerting Feishu channel configuration (`AlertChannelDialog`, `AlertsView`) and personal Feishu notification push settings (`FeishuPushCard` in `NotificationsPane`).
- Virtual desktop image update prompts, official version picker, custom image/tag input, same-tag force pull, and per-instance or batch pool upgrade controls across `VirtualDesktopCard`, `VirtualDesktopPoolCard`, and `MachineDetail`.
- Inline `ForegroundRequestCard` in `MessageStream` for desktop and browser foreground approvals and active takeover notices across Topics, Console cards, Bot workbench, and Bot drawer, with non-duplicate fallback toasts.

### Fixed

- Kept embedded Live Stage views docked in their inline sidebars instead of popping open collapsed panels or floating windows on foreground activity.

## [0.1.0.7] - 2026-12-10 — daemon

### Added

- `podgents integration` CLI commands (`catalog`, `list`, `get`, `create`, `update`, `delete`, `test`, `reconnect`, `send`, `threads`, `unbind-thread`) and `podgents alert channel` management (`create`, `delete`, `test`, `--secrets-file`, `--clear-secrets`).
- Virtual desktop `running_image` / `image_digest` tracking and `ForcePull` / `--pull` support across local and pooled Docker backends (`vdesktop prepare/start/restart`), pulling target images before recreating containers while preserving `/home/podgents` volumes.
- Headed `agent-browser` (`--headed`, `AGENT_BROWSER_HEADED`) foreground gate interception and `agent_id` / `topic_id` / `topic_title` attribution propagation.

### Fixed

- Hardened `agent-desktop` foreground gate inspection (nested `batch` args, `open-system-surface`, `key-down`/`key-up`, `restore`/`maximize`, untargeted `press`, `launch --no-attach|--arg`, `permissions --guide`, `AGENT_DESKTOP_HEADED`, `@<snapshot>:eN` ref resolution, and stricter window/app matching).
- Stopped freezing the default virtual desktop image tag into `daemon.yaml` when patching unrelated settings, and rejected failed streaming image pulls with config rollback.

## [0.1.0-7] - 2026-12-10 — desktop

### Changed

- Redesigned the foreground takeover shield (`shield.html`, `shield-bar.html`) with a click-through prismatic aurora frame, optical HUD corners, live action pulse sweeps, animated PodGents mascot capsule, aurora agent cursor, and real-time localized action telemetry.

### Fixed

- Prevented `StageWindowController` from auto-opening floating or docked mini-windows when Live Stage presentation is set to `embedded`, and added OS notification fallback when the main window is hidden during foreground requests.
- Aligned foreground state contracts and guarded against stale shield telemetry.

## [0.1.0.6] - 2026-12-10 — controlplane

### Added

- Support for pinning a Bot's remote virtual desktop to a fixed host machine (`0023_bot_desktop_machine`), including contract updates, pool leasing, and unified remote mode resolution across Bot configuration, execution context, and takeover.

### Changed

- Updated bundled Pi runtime version to `1.9.0`.

## [0.1.0.6] - 2026-12-10 — web

### Added

- Support for pinning a Bot's remote virtual desktop to a fixed host in `BotConfigPane` and `BotDesktopTab`, with corresponding status and error messaging.
- Thinking level selection on backup runtime slots in `RuntimePoolEditor`.

### Changed

- Refined runtime form layout across `RuntimePoolEditor`, `AgentBasicFields`, and `ModelPicker`.

### Fixed

- Preserved explicit default thinking level selection when switching machines in `RuntimePoolEditor`.

## [0.1.0.6] - 2026-12-10 — daemon

### Added

- Enabled codemode by default for bundled Pi runtimes in the executor.
- CLI support for pinning a Bot's remote virtual desktop to a fixed host (`podgents bot`).

### Fixed

- Debounced tool probe failures, isolated probe timeouts, and logged capability state transitions in the daemon runtime tool cache.
- Disabled Docker swap and reserved host CPU headroom for Docker-backed virtual desktop containers.

## [0.1.0-6] - 2026-12-10 — desktop

### Changed

- Updated bundled Pi runtime version to `1.9.0`.

## [0.1.0.5] - 2026-12-10 — controlplane

### Added

- `command-code` runtime support (`0022_add_command_code_tool`) across agent pools, machine capabilities, usage analytics, and OpenAPI/Go contracts.
- Topic-level Live Stage endpoints (`server/internal/httpapi/topic_stage.go`) and run attribution metadata on leases and execution context for embedded and window topic stages.
- Topic summary and subtopic metadata support for tiled topic decks.

### Fixed

- Cached GitHub release artifacts in the install source with separate metadata and download timeouts, and mapped canceled caller waits to upstream API errors.
- Repaired remote virtual desktop stage connection, origin validation, and takeover routing, and guarded stage takeover against soft-deleted topics.

## [0.1.0.5] - 2026-12-10 — web

### Added

- Composer slash menu (`SlashMenu`) for quickly inserting skills, MCP servers, and workspace files across topic and Bot composers.
- Embedded (`TopicStagePanel`) and floating window (`TopicStageWindow`) Live Stage modes with run attribution for topics.
- Refactored tiled topic view (`TopicCardsView`, `TopicCard`) with a discrete snap grid, drag-to-pin, and expandable subtopic decks.
- `command-code` runtime icon, catalog entries, usage stats filter, and updated runtime showcase and documentation baselines (including Antigravity ACP classification).

### Changed

- Reduced renderer and GPU resource usage across remote stage viewports, floating stage windows, Bot polling, run logs, and message rendering, and eliminated drag, resize, and hover jank on the tiled topic card grid.

### Fixed

- Repaired remote virtual desktop stage panel routing and dialog/workbench integration, and synced remote stage metadata cache on errors.
- Guarded against native desktop stage overlap and compact drawer restore issues on topic views.
- Preserved live drag transforms, header drag space, resize preview parity, and unfold timers in the tiled topic grid.
- Kept attached image preview URLs alive and prevented duplicate slash insertion when clicking the composer toolbar trigger.

## [0.1.0.5] - 2026-12-10 — daemon

### Added

- Command Code CLI (`command-code`) runtime integration via ACP v1 with capability detection, auth probing, and MCP support.
- Topic and run stage attribution metadata propagation across `executor`, `desktopgate`, and `vdesktop`.

### Changed

- Reduced daemon and virtual desktop (`x11stage`, image `0.1.0.1`) CPU and memory usage via raw-pixel frame deduplication, `maphash` change detection, static-screen capture backoff, reusable JPEG encoder buffers, and lighter metrics, quota, and control-plane polling.

### Fixed

- Repaired `botstage` remote virtual desktop worker connection and routing.
- Hardened self-update artifact downloading with separate request and download timeouts.
- Decoded leading JSON and guarded unauthenticated fallback in the `command-code` auth probe.

## [0.1.0-5] - 2026-12-10 — desktop

### Added

- Topic Live Stage attribution and embedded/window stage controller integration across `stage-watcher`, `stage-window`, `foreground-gate`, and `stage.html`.

### Changed

- Reduced Electron main-process and stage renderer resource usage across window capture, permissions checks, and foreground gate handling.

### Fixed

- Guarded the embedded stage capture loop against redundant work and stale state on errors.

## [0.1.0.4] - 2026-12-09 — controlplane

### Added

- Remote dynamic virtual desktop pool backend (`0021_virtual_desktop_pool`), including least-loaded multi-instance machine leasing, in-memory long-poll command and payload relay, idle instance reaper respecting active runs, takeovers, and stage viewers, pool configuration and lifecycle HTTP endpoints, `infra.machine.vdesktop.configure` permission, Bot `desktop_source` (`auto`, `local`, `pool`) preference, and cross-machine `vdesktop-<id>` remote stage routing (including Official Runtime Bots).
- Cache-aware `bot_home` session rotation and invisible session archives (`0020_bot_cache_aware_context`), featuring three-layer provider cache TTL sensing (`agent_cache_ttl_profiles`), automatic epoch archiving (`agent_bot_session_archives`) with deterministic extractive summaries and optional async LLM upgrade, slimmed post-rotation bootstrap handoffs with bounded anchor tails, and read-only traceback endpoints (`GET /agents/{agent_id}/bot/archives`, `GET /agents/{agent_id}/bot/archives/{epoch}/messages`, plus `to_sequence` and `query` filters on topic messages).

### Changed

- Increased the default Bot `MEMORY.md` capacity limit from 16 KiB to 32 KiB (`0019_bot_memory_max_bytes`).

### Fixed

- Enforced the archive anchor token budget when pending inputs exist during post-rotation `bot_home` context assembly.
- Hardened remote virtual desktop pool leasing and reaping with transactional `FOR UPDATE` state transitions and idle-eligibility re-verification before instance removal.

## [0.1.0.4] - 2026-12-09 — web

### Added

- Redesigned Live Stage with selectable **Embedded** (default) and **Floating** presentation modes across Electron desktop (`DesktopLiveStageHost`) and remote Bot stages, including a draggable corner-snapping floating PiP mini-window (`BotFloatingStageWindow`), redesigned embedded preview and expanded focus studio modal (`BotStageDialog`), topbar kinetic activity pill, and mode switchers in stage chrome, Bot Desktop tab, and Desktop Settings.
- Remote virtual desktop pool management (`VirtualDesktopPoolCard` in `MachineDetail`), Bot `desktop_source` (`auto`/`local`/`pool`) selector in `BotConfigPane`, and remote virtual desktop preview and lifecycle controls (including wake/start for sleeping or errored leases and Official Runtime Bot support) in `BotDesktopTab`.

### Changed

- Updated Bot `MEMORY.md` capacity limit handling to 32 KiB.

### Fixed

- Kept shimmer text labels visible with a continuous sweep animation (`shimmer.tsx`).
- Restored embedded Live Stage view after foreground approval prompts, fixed remote PiP state synchronization, and refined stage header spacing.
- Preserved unsaved draft edits in `VirtualDesktopPoolCard` across periodic machine config polling.

## [0.1.0.4] - 2026-12-09 — daemon

### Added

- Multi-instance Docker virtual desktop pool worker (`PoolManager`, `PoolWorker`) with isolated per-instance state, loopback-only stream binding, `capacity=0` dedicated desktop host mode, cross-machine `botstage` `vdesktop` routing, Official Runtime remote `vdesktop` shim and skill injection, and remote `vdesktop` CLI mode.
- Per-step live context and cache telemetry (`context_tokens`, `context_window`, `initial_input_tokens`, `initial_cache_read_tokens`, `cache_ttl_seconds`) on run `Usage` payloads.
- Read-only Bot archive and message traceback CLI commands (`podgents bot archive list|search|messages`, plus `--to-sequence` and `--query` on `podgents topic message list`).

### Fixed

- Fixed BoxLite virtual desktop container startup, port publishing, and bearer-token file mounting on Apple Silicon macOS.
- Rejected non-regular files (including symlinks and directories) in `PoolManager.CopyOut` to prevent host file reads via container symlinks.

## [0.1.0-4] - 2026-12-09 — desktop

### Added

- Embedded Live Stage mode inside the main Electron window via an isolated `WebContentsView` with 16:10 proportions, left-edge resize handle, modal occlusion guard, and automatic floating fallback for pending foreground approvals when the main window is minimized or hidden.
- Frameless transparent obsidian-glass floating Live Stage chassis with magnetic edge snapping, Dynamic-Island collapsed capsule, edge-to-edge mini viewport, optical corner reticles during interactive takeover, and harmonized foreground shield visuals.

### Fixed

- Prevented macOS titlebar drag regions from blocking overlay header buttons.
- Restored embedded Live Stage view after foreground prompts and refined stage header spacing.

## [0.1.0.3] - 2026-12-08 — controlplane

### Added

- Structured Bot long-term memory (`0013_bot_memory_entries`) with cognitive kinds (`semantic`, `episodic`, `procedural`), importance ratings, pins, supersede chains, PostgreSQL `tsvector` + `pg_trgm` GIN indexes, optional float32 embedding storage, hybrid lexical and cosine-similarity recall with Ebbinghaus decay, spacing-effect reinforcement, MMR diversification, duplicate consolidation, and optional helper-LLM episode distillation.
- Automatic associative top-K memory recall injected into Bot dynamic context within a bounded token budget while keeping `PrefixHash` cache-stable.
- Bot memory endpoints (`/bot/memory/entries`, `/bot/memory/entries/{entry_id}`, `/bot/memory/recall`, `/bot/memory/consolidate`), `bot.memory_entry.updated` SSE event, and `memory_entry_count` on Bot status responses.
- Universal message withdrawal and interrupt delivery controls (`0017_message_withdrawal`), including `POST /api/v1/workspaces/{workspace_id}/topics/{topic_id}/messages/{message_id}/withdraw` (`message.withdrawn` event) with transactional locking (`409 message_already_read` after consumption), `delivery_mode` (`queue` | `interrupt`) on message creation, and bulk-loaded `run.inputs` on `ListTopicRuns`.
- Virtual desktop metadata and Bot preference support (`0016_virtual_desktop`), adding `machines.virtual_desktop_status` (covering multi-backend and Windows Docker diagnostic states), `agent_bots.desktop_preference` (`host_first`, `virtual_first`, `virtual_only`), and `vdesktop` remote stage session routing.
- `cline`, `kilo`, and `goose` runtime support (`0012_add_cline_kilo_goose_tools`) across agent pools, machine capabilities, usage analytics, and OpenAPI/Go contracts.

### Changed

- Generalized zero-config session continuity and incremental topic resume (`0015_bot_session_continuity`, `0018_topic_session_resume`) across Bot home, standard, and work-group topics using compact delta `ResumePrompt` payloads, isolated delta omission tracking, `topic_state_hash` diffs, cleared-field disclosures, automatic session rotation on `config_drift`, `overflow_recovery`, or `stale_session_recovery`, lossless permission summaries, and native system prompt channel routing (`SystemPrompt` on leases).
- Updated built-in `agent-desktop` skill instructions with `podgents desktop foreground request|release` guidance for multi-step foreground sequences.
- Locked message rows in `attachInputsTx` and excluded withdrawn messages from topic lists, run context, work claiming, topic resources, and Bot memory distillation.

### Security

- Enforced public-bot write guards on structured long-term memory entries and isolated external `watcher` and `webhook` provenance from modifying distilled long-term memory.
- Redacted virtual desktop stream tokens and host paths from sanitized `machines.virtual_desktop_status` responses.

## [0.1.0.3] - 2026-12-08 — web

### Added

- Persistent Topbar Bot Dock (`BotDock`) with single-Bot and multi-Bot kinetic capsules, orbital activity arcs, attention pulse ripples, `+N` overflow popover, Console bottom dock integration, `Cmd/Ctrl+.` and `CommandPalette` shortcuts, and a floating non-disruptive right-hand `BotDrawer` reusing the code-split `BotWorkbench`.
- Unified Bot long-term memory workspace in `BotMemoryTab` with collapsible `MEMORY.md` core anchor, live non-reinforcing recall search, mode and score indicators, kind/history filters, retention strength bars, inline create/edit, pin/archive/delete actions, and one-click consolidation.
- `VirtualDesktopCard` in Desktop Settings with toggle, inline preparation progress bar, backend selection, restart/reset controls, guided Docker diagnostics, and one-click Windows setup actions with elevated-operation confirmation dialogs and focus-triggered rechecks.
- `Browser | Virtual` stage switcher in `BotDesktopTab` and `BotStageDialog`, `Desktop` preference selector in `BotConfigPane`, and virtual desktop status badge in `MachineDetail`.
- Inline message delivery status indicators, **Interrupt** and **Withdraw** controls (restoring empty drafts) across topic views and Bot Workbench, and **Interrupt & Send** action in `Composer` when targeting active non-appendable runtimes.
- `Ask before focusing apps` setting toggle in `DesktopPane` and `BotDesktopTab`.
- `cline`, `kilo`, and `goose` runtime icons, catalog filters, showcase cards, and updated `29+` CLI documentation copy.

### Changed

- Polled pending permissions every 1.5s while `DesktopPermissionsPanel` is active, hid redundant Authorize buttons on already-granted Accessibility/Screen Recording cards, and tightened step guidance copy.

### Fixed

- Anchored settled runs in `MessageStream` chronologically by `trigger_message_id` or `input_watermark` (sorted ascending by `created_at`) so cancelled or silent runs stay at their historical timeline position instead of sticking at the bottom.

## [0.1.0.3] - 2026-12-08 — daemon

### Added

- Optional isolated Linux virtual desktop subsystem (`daemon/internal/vdesktop`, `deploy/vdesktop/`) featuring pure-Go X11 screen capture and `XTEST` input injection (`daemon/internal/x11stage`, `daemon/cmd/x11stage`), multi-backend orchestration (`xvfb` on Linux, SHA-256-verified `boxlite-cli` on Apple Silicon macOS, `docker` on Intel macOS and Windows) with idle auto-sleep, `vdesktop` PATH shim (`desktop`, `browser`, `run`, `status`, `copy-in`, `copy-out`), `podgents daemon vdesktop` management subcommands, and `botstage` `vdesktop` routing.
- Guided Docker diagnostics and idempotent one-click Windows setup (`vdesktop setup [--stream]`) automating WSL 2 enablement, Authenticode-verified Docker Desktop installation/upgrade fallback, Linux container switching, `daemon.json` and active context recovery, UAC cancellation recovery, and `daemon.json`/`daemon.yaml` resilience.
- `daemon/desktopgate` `agent-desktop` PATH shim intercepting foreground commands (`--headed`, `focus-window`, `launch --activate`, physical pointer inputs, and foreground `batch` actions) with automatic lease cleanup on run exit, plus `podgents desktop foreground request|release|status` CLI commands.
- `cline` (`--acp`), `kilo` (`acp`), and `goose` (`acp`) runtime support with ACP `configOptions` (`model`, `thought_level`, `effort`, `thinking_effort`) parsing, `session/set_config_option` negotiation, Goose global user skills discovery, and OpenCode v2 JSON stream fallbacks.
- `podgents bot memory` CLI subcommands (`list`, `remember`, `recall`, `update`, `forget`, `consolidate`).
- Native system prompt channel delivery (`--append-system-prompt`) for supported runtimes (`claude-code`, `pi`).

### Changed

- Upgraded Antigravity (`agy`) runtime from print mode to ACP (`agy acp --dangerously-skip-permissions`) with `--add-dir` workspace scoping, concurrent mid-turn `append_input` steering, dynamic HTTP MCP injection, user-level `~/.gemini/config/mcp_config.json` discovery, serialized `session/set_config_option` updates, and `session/resume`/`session/load` support.
- Added daemon support for incremental `ResumePrompt` execution, `ForceNewSession` rotation handling, per-step `context_tokens` telemetry, and `context_overflow`/`stale_session` failure classification with local session cache clearing.

## [0.1.0-3] - 2026-12-08 — desktop

### Added

- `desktop/scripts/after-sign-mac.cjs` (and `scripts/install-desktop.sh` fallback) to bind ad-hoc bundle signatures (`ai.podgents.desktop` and `Info.plist`) on unsigned macOS builds for TCC and `usernotificationsd` permission attribution.
- Loopback `ForegroundGate` (`desktop/src/foreground-gate.ts`) with FIFO approval queueing, per-run lease reuse, automatic previous-window focus restoration, non-intrusive Live Stage approval sheet, and active return pill.
- Multi-display click-through `ForegroundShieldController` (`desktop/src/foreground-shield.ts`) rendering a breathing perimeter veil and clickable top-center stop pill during active foreground leases while excluding shield windows from OS capture and `desktopCapturer` matching.
- Electron virtual desktop orchestration (`desktop/src/virtual-desktop.ts`), Windows Docker setup IPC (`setup`, `openDockerDownload`) with focus-triggered rechecks, and a `Virtual` Live Stage tab with direct expanded takeover and loopback bearer-token header injection.

### Changed

- Replaced `agent-desktop permissions --guide` with per-permission macOS prompts, ExtensionKit System Settings deep links, foreground System Settings activation, and `defaults export com.apple.ncprefs` notification state detection.
- Updated bundled `agent-desktop` skill instructions with foreground lease commands.

### Fixed

- Fixed Live Stage capture with `agent-desktop` `1.4.0` by parsing commandless `snapshot.saved` trace events, reading `refmap.json` window metadata, resolving handles via session-less `list-windows`, falling back to screen capture when needed, stripping opaque `Origin: null` headers on isolated loopback WebSocket streams, and fixing hidden CTA and video aspect layout bugs.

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
