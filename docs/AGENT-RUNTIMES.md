# Agent Runtimes

This file is the baseline for agent tool support: which runtimes PodGents integrates, the upstream
versions actually verified on a machine, and the interface surface each adapter depends on. When an
upstream release changes, locate the affected adapter here before following it.

Rules:

- All runtimes integrated in PodGents are verified. `Verified Version` records only specific version
  numbers confirmed by a real local run (release notes, help text and source code are clues, not
  evidence).
- Do not guess a version number when none is pinned yet; leave `Verified Version` as `-` until a
  specific release is recorded with its date.
- Adding or removing a tool, changing its protocol, or raising the minimum version updates this table
  in the same commit as the adapter change.

## 1. Baseline

| Tool | Binary | Protocol | Status | Verified Version | Date | Upstream |
| --- | --- | --- | --- | --- | --- | --- |
| Claude Code | `claude` | Claude stream-json | verified | 2.1.337 | 2026-12-07 | `@anthropic-ai/claude-code` |
| Codex | `codex` | Codex app-server | verified | 0.178.0 | 2026-12-31 | `@openai/codex` |
| Pi | `pi` | Pi RPC | verified | 1.12.0 | 2026-12-26 | `@earendil-works/pi-coding-agent` |
| Gemini CLI | `gemini` | ACP v1 | verified | 0.73.0 | 2026-12-09 | `@google/gemini-cli` |
| Qoder CLI | `qodercli` | Claude stream-json | verified | - | - | `@qoder-ai/qodercli` |
| Qoder CN CLI | `qoderclicn` | Claude stream-json | verified | - | - | vendor CLI |
| Cursor Agent | `cursor-agent` | Cursor stream-json | verified | - | - | Cursor CLI |
| Qwen Code | `qwen` | Claude stream-json | verified | - | - | `@qwen-code/qwen-code` |
| OpenCode | `opencode` | OpenCode NDJSON | verified | - | - | `opencode-ai` |
| DevEco Code | `deveco` | OpenCode NDJSON | verified | - | - | vendor CLI |
| CodeArts Agent | `codearts` | OpenCode NDJSON | verified | - | - | vendor CLI |
| Antigravity | `agy` | ACP v1 | verified | 1.6.0 | 2026-12-18 | vendor CLI |
| OpenClaw | `openclaw` | OpenClaw JSON | verified | - | - | `openclaw` |
| CodeBuddy Code | `codebuddy` | Claude stream-json | verified | - | - | `@tencent-ai/codebuddy-code` |
| Kimi Code CLI | `kimi` | ACP v1 | verified | - | - | `@moonshot-ai/kimi-code` |
| GitHub Copilot CLI | `copilot` | Copilot JSONL | verified | - | - | `@github/copilot` |
| Hermes | `hermes` | ACP v1 | verified | - | - | vendor CLI |
| Reasonix | `reasonix` | ACP v1 | verified | - | - | `reasonix` |
| Kiro CLI | `kiro-cli` | ACP v1 | verified | - | - | vendor CLI |
| TRAE CLI | `traecli` | ACP v1 | verified | - | - | vendor CLI |
| Grok Build CLI | `grok` | ACP v1 | verified | - | - | `@xai-official/grok` |
| QwenPaw | `qwenpaw` | ACP v1 | verified | - | - | vendor CLI |
| MiniMax Code | `mcode` | ACP v1 | verified | - | - | `@minimax-ai/code` |
| DSH | `dsh` | DSH stdio v2 | verified | - | - | vendor CLI |
| DimCode | `dim` | ACP v1 | verified | - | - | `dimcode` |
| ZeroClaw | `zeroclaw` | ACP v1 | verified | - | - | `zeroclaw` |
| Cline CLI | `cline` | ACP v1 | verified | - | - | `cline` |
| Kilo Code CLI | `kilo` | ACP v1 | verified | - | - | `@kilocode/cli` |
| Goose | `goose` | ACP v1 | verified | - | - | `aaif-goose/goose` |
| Command Code | `command-code` | ACP v1 | verified | - | - | `command-code` |
| Mistral Vibe | `vibe-acp` | ACP v1 | verified | - | - | `mistralai/mistral-vibe` |
| Crush | `crush` | ACP v1 | verified | - | - | `charmbracelet/crush` |

`Verified Version` is the last version confirmed by a real local run. The minimum supported version
is a separate compatibility floor, pinned in `daemon/configs/daemon.example.yaml` `min_versions`.
Today four tools have a floor: claude-code 2.1.270, codex 0.164.0, pi 1.4.0 and antigravity 1.5.12.
A passing new version only updates this table; do not raise `min_versions` without evidence that the
floor is incompatible. Raising a floor requires a real local run, passing adapter tests and a dated
row here.

## 2. Interface surface

### Claude stream-json (Claude Code, CodeBuddy, Qoder, Qoder CN, Qwen)

- Start: `-p --input-format stream-json --output-format stream-json --verbose`. Qwen Code does not
  support `--input-format stream-json`; its prompt goes through stdin once and closes (no steering).
- Sessions: `--session-id` to start, `--resume` to continue; Qoder only supports `--resume`.
- Model and thinking: `--model`, `--effort` (CodeBuddy) or `--reasoning-effort` (Qoder).
- Non-interactive approval: Claude Code and CodeBuddy use `--permission-mode bypassPermissions`
  (CodeBuddy also disables `AskUserQuestion`, `EnterPlanMode` and `ExitPlanMode`), Qoder uses
  `--dangerously-skip-permissions`, Qwen uses `--yolo`. These flags belong to the adapter;
  duplicates in `launch_args` are filtered.
- Skills: `.claude/skills` in the worktree is discovered automatically; `--settings` writes
  `skillOverrides`.
- MCP: `--mcp-config`, `--strict-mcp-config`, `--allowedTools mcp__<name>`.
- Events: `system/init`, `assistant` (text / tool_use / thinking), `user` (tool_result),
  `result` (result / usage / is_error).

### Codex app-server

- Start: `codex app-server`, JSON-RPC over stdio; first frame is `initialize`.
- Methods: `thread/start`, `thread/resume`, `turn/start`, `turn/steer`.
- Resume: `thread/resume` always sends `excludeTurns: true` and keeps only the thread id; upstream
  deprecates replaying the transcript, and a run never reads the replayed turns.
- Notifications: `thread/started`, `turn/started`, `item/started`, `item/completed`,
  `thread/tokenUsage/updated`, `turn/completed`, `error`.
- Model catalog: `codex debug models`. Login state: `codex login status`.
- Non-interactive approval: `thread/start` and `thread/resume` always send `approvalPolicy: never` and
  `sandbox: danger-full-access` (matching other PodGents runtimes so shell tools can reach network
  APIs, host signing agents, and shared repo caches); approval requests from the server are answered
  with `-32601` so the upstream fails instead of hanging the turn.

### Pi RPC

- Start: `--mode rpc`, JSON Lines over stdio.
- Commands: `prompt`, `steer`, `get_state`, `get_available_models`.
- Events: `message_end`, `turn_end`, `agent_end`, `agent_settled`, `tool_execution_start`,
  `tool_execution_end`, `error`.
- Sessions: `--session-id` to start, `--session` to continue; thinking level via `--thinking`.
- Model catalog: `get_available_models` (fallback `--list-models`).
- Non-interactive approval: RPC mode has no approval prompt; `--approve` only trusts project files
  (such as `.pi/mcp.json`), it is not a tool allow switch.
- The desktop runtime uses the same adapter; Pi is bundled with the desktop app (pinned in
  `versions.env`, same version as the server image) and started with Electron's Node. It upgrades with
  desktop releases and never self-updates at runtime.

### Cursor stream-json

- Start: `-p --force --output-format stream-json`; the prompt is positional and cannot be appended.
  `--force` is the non-interactive approval.
- Session: `--resume <chatId>`; model via `--model`.
- MCP: connection is merged into `.cursor/mcp.json` for the run (with `${ENV}` placeholders, restored
  afterwards) and `--approve-mcps` is passed.
- Events: native `tool_call` / `tool_use` / `tool_result` / `thinking` / `step_finish`, plus
  Claude-shaped `system` / `assistant` / `user` / `result`.

### OpenCode NDJSON (OpenCode, DevEco, CodeArts)

- Start: `run --format json`; approval flags vary per tool (`--dangerously-skip-permissions` or
  `--auto`).
- OpenCode and DevEco read MCP configuration from `OPENCODE_CONFIG_CONTENT`, not from disk.
- Options: `--session`, `--model`.
- Events: `step_start`, `text`, `tool_use` (`part.callID`, falling back to `part.id` on v2), `step_finish`, `error` (`error.data.message`, falling back to `error.message` on v2).

### OpenClaw

- Start: `agent --local --json --session-id <id> [--agent <model>] --message <prompt>`.
- Output is one JSON result with `sessionId`, `text`/`reply` and `usage`.
- `--local` runs the agent on this machine instead of the gateway; model catalog: `agents list --json`.
- Non-interactive approval: there is no per-run switch; `agent --local` intersects local
  `tools.exec.*` with `$OPENCLAW_STATE_DIR/exec-approvals.json`. The upstream default is
  `security=full` / `ask=off`, but a hardened approvals file silently rejects unattended runs.
  Before starting, check `exec-policy show --json`; anything other than full/off is refused with the
  fix command. The adapter never edits this machine-level configuration (it affects other OpenClaw
  channels); the result is cached for 30 seconds.

### Copilot JSONL

- Start: `--output-format json --allow-all --no-ask-user --no-auto-update [--resume <id>] [--model <m>]`;
  the prompt goes through stdin once and closes.
- Approval: `--allow-all` allows every tool and `--no-ask-user` forbids questions; without either a
  headless run hangs.
- MCP: `--additional-mcp-config @<file>`.
- Events: JSONL with `type` such as `session.start`, `assistant.message`, `tool.*`, `result`;
  `sessionId` is carried on every frame.

### DSH stdio v2

- Start: `--profile podgents --stdio`; first stdin frame is
  `{"v":2,"type":"execute","request_id","cwd","prompt"}`.
- Events: `ready` / `session_started`, `thinking_delta`, `text_delta`, `tool_use`, `tool_result`,
  `usage`, `turn_completed`, `error` (frames carry `session_id` and `status`).
- Model catalog: `--profile podgents --list-models` (same shape), fallback `--probe`.
- No steering during a run.

### ACP v1

- Requests: `initialize` (protocolVersion 1), `session/new`, `session/load`, `session/resume`,
  `session/set_mode`, `session/set_model`, `session/set_config_option`, `session/prompt`, `session/cancel`.
- Notifications: `session/update` with `sessionUpdate` set to `agent_message_chunk`,
  `agent_thought_chunk`, `tool_call`, `tool_call_update`, `usage_update`.
- Non-interactive approval: `session/request_permission` is answered automatically (prefer a
  session-level allow, then `allow_once` / `allow*`, then the first option). Gemini, TRAE, Kiro,
  Grok and Antigravity also disable approval through launch flags; Cline passes `--acp --auto-approve true`;
  Command Code switches to `bypass` and Mistral Vibe switches to `auto-approve` via `session/set_mode` before the first prompt.
- Steering / append: unsupported in base ACP; Kiro (`_session/steer`), Grok (`_x.ai/interject`) and
  Antigravity (concurrent `session/prompt`) support mid-run append. Continuation tries `session/load`
  first, then `session/resume` (Kimi, Hermes, Reasonix, ZeroClaw, Antigravity, Command Code, Mistral Vibe and Crush prefer `session/resume`).
- Model catalog & switching: probes both `models.availableModels` and `configOptions`
  (`category: "model"` / `"thought_level"`). At runtime `session/set_config_option` is preferred when
  `session/new` advertises a `model` config option (used by Goose, Kimi 2.x, Cline, Kilo,
  Antigravity, Command Code and Crush), falling back to `session/set_model`. Configuration failures do not stop the session
  (QwenPaw, MiniMax, ZeroClaw and Mistral Vibe do not support isolated per-session model switching, so no catalog is probed).
- Antigravity: `agy acp --dangerously-skip-permissions` (plus `--add-dir <cwd>`); supports
  `session/resume`, concurrent `session/prompt` mid-run append, HTTP `mcpServers` injection,
  `session/set_config_option` (`model` and `thought_level`), `PromptResponse.usage` + `usage_update`,
  and skills in `.agents/skills` / `~/.gemini/antigravity-cli/skills`. Model catalog and login state
  come from `agy models` (a non-empty list means signed in; model IDs carry a thinking suffix).
- Gemini CLI: `--acp --approval-mode yolo --skip-trust`. `initialize` declares protocolVersion 1,
  `loadSession` and authMethods; `session/new` returns `sessionId`, `modes` and
  `models.availableModels`, and `session/set_model` takes effect. Skills come from project
  `.gemini/skills` and global `~/.gemini/skills`; the catalog uses `gemini --list-models`. An
  unauthenticated `session/prompt` returns 400.
- Cline CLI: `--acp --auto-approve true`; supports `loadSession`, `session/set_model` and
  `session/set_config_option`; discovers skills in `.cline/skills` / `~/.cline/skills`. Upstream ACP
  currently does not wire `mcpServers` into `ClineCore` and drops `usage` events, so `mcp` and
  `usage_report` are marked unsupported.
- Kilo Code CLI: `acp`; supports `loadSession`, `mcpServers` (HTTP/SSE), `configOptions`
  (`model` and `effort`), `usage_update` + `PromptResponse` usage, and skills in `.kilo/skills` /
  `~/.kilo/skills`.
- Goose: `acp`; supports `loadSession`, `mcpServers` (HTTP), `PromptResponse.usage`, `configOptions`
  (`model` and `thinking_effort` via `session/set_config_option`), and skills in `.agents/skills` /
  `~/.agents/skills`.
- Command Code: `command-code acp` (falls back to `cmdc` / `commandcode`; omits `cmd` to avoid
  colliding with Windows `cmd.exe`); supports `session/resume`, serialized `session/set_mode`
  (`bypass`) and `session/set_config_option` (`model` and `effort`), HTTP `mcpServers` injection,
  `PromptResponse.usage` + `usage_update`, user MCP discovery in `~/.commandcode/mcp.json`, and
  skills in `.commandcode/skills` / `~/.commandcode/skills`. Login state uses `status --json`; model
  catalog probes ACP `session/new` first and falls back to `--no-auto-update --list-models`.
- Mistral Vibe: dedicated `vibe-acp` ACP v1 stdio binary; supports `session/resume` (with
  `session/load` fallback), serialized `session/set_mode` (`auto-approve`), HTTP `mcpServers`
  injection, `PromptResponse.usage` + `usage_update`, and skills in `.vibe/skills` / `~/.vibe/skills`.
  Login state is probed via ACP `_auth/status`; dynamic model and thinking switching is disabled
  because upstream `session/set_config_option` persists to the user's global Vibe config.
- Crush: `crush acp --yolo` (v1.2.0+); supports `session/resume` (with `session/load` fallback),
  serialized `session/set_config_option` (`model` and `reasoning_effort`), HTTP `mcpServers`
  injection, `usage_update` context occupancy, user MCP discovery in `~/.config/crush/crush.json`,
  and skills in `.crush/skills` / `~/.config/crush/skills`. Login state is probed via ACP
  `initialize` (`authMethods` omits `crush-login` once a provider is configured); model catalog
  comes from ACP `session/new` `configOptions`.

### Probing

- Every tool: `--version`.
- Claude Code: `auth status`; Codex: `login status`; Pi: `auth check --provider <p> --json --no-refresh`;
  Qoder: `--list-models`; Cursor: `status`; Command Code: `status --json`; Mistral Vibe: ACP `_auth/status`;
  Crush: ACP `initialize` (`authMethods`).
- Capability detection only reads flags that actually exist in `--help`. When help cannot be read or a
  mechanism cannot be confirmed, mark the capability unsupported.

## 3. Change locations

| Content | Location |
| --- | --- |
| Tool identity, binary, skill directories, protocol and launch flags | `daemon/internal/tools/registry.go` |
| Version, login state and `--help` capability probes | `daemon/internal/tools/detect.go` |
| Model catalog and thinking levels | `daemon/internal/tools/catalog.go` |
| Structured protocol adapters | `daemon/internal/toolchain/` |
| Minimum supported versions | `daemon/configs/daemon.example.yaml` |
| Bundled Pi (server and desktop) and desktop tool versions | `versions.env` |
| This baseline | `docs/AGENT-RUNTIMES.md` |

## 4. Adding a runtime

Answer these before implementing an adapter:

- Is there a non-interactive entry point that reliably returns the final result and tool events?
- Can it resume a session, or does it explicitly accept rebuilding context every run?
- Do login and approval need a human? Can login state be checked without a TTY?
- How is the binary distributed (npm, install script, vendor package manager), and can it be pinned?
- Are release notes or source available upstream so protocol changes can be diagnosed?

Four or more "no" answers means do not integrate yet; record it as a candidate with the gaps.

### Candidate watchlist

| Candidate | Upstream | Status | Primary gap / note |
| --- | --- | --- | --- |
| Continue CLI | `continuedev/continue` (`@continuedev/cli`) | Candidate | Supports `--headless --format json --resume --auto`; JSON event schema unverified |
| OpenHands | `OpenHands/OpenHands` (`v1.60.0`) | Candidate | Supports `--headless --json` and `openhands acp`; ACP frame shape and lightweight local install footprint unverified |
| Aider | `Aider-AI/aider` | Deferred | Interactive/batch text workflow without structured JSON/ACP tool events |
| Factory Droid / Auggie / Amp | Proprietary CLIs | Deferred | Closed-source CLIs without local runtime or published protocol verification |
