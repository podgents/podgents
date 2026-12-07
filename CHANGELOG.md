# Changelog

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
