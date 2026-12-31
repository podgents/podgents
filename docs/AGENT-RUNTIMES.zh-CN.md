# Agent 运行时基线

本文件是 Agent 工具的支持基线：记录 PodGents 已接入的运行时、在真实机器上核验过的上游版本，
以及适配器依赖的接口面。上游版本变化时，先按本文件定位影响面，再决定是否跟随修改。

规则：

- 当前接入 PodGents 的运行时均已验证；`已核验版本` 仅记录在本机真实运行确认过的具体版本号，
  release notes、帮助文本和源码只能作为判断线索。
- 未记录具体版本号时保持 `—`，不因为“看起来兼容”而臆测版本号。
- 工具的增删、协议变化、最低支持版本变化都要同步更新本表，并与适配器改动放在同一次提交里。

## 1. 基线

| 工具 | 二进制 | 执行协议 | 状态 | 已核验版本 | 核验日期 | 上游 |
| --- | --- | --- | --- | --- | --- | --- |
| Claude Code | `claude` | Claude stream-json | 已验证 | 2.1.337 | 2026-12-07 | `@anthropic-ai/claude-code` |
| Codex | `codex` | Codex app-server | 已验证 | 0.178.0 | 2026-12-31 | `@openai/codex` |
| Pi | `pi` | Pi RPC | 已验证 | 1.12.0 | 2026-12-26 | `@earendil-works/pi-coding-agent` |
| Gemini CLI | `gemini` | ACP v1 | 已验证 | 0.73.0 | 2026-12-09 | `@google/gemini-cli` |
| Qoder CLI | `qodercli` | Claude stream-json | 已验证 | — | — | `@qoder-ai/qodercli` |
| Qoder CN CLI | `qoderclicn` | Claude stream-json | 已验证 | — | — | 厂商 CLI |
| Cursor Agent | `cursor-agent` | Cursor stream-json | 已验证 | — | — | Cursor CLI |
| Qwen Code | `qwen` | Claude stream-json | 已验证 | — | — | `@qwen-code/qwen-code` |
| OpenCode | `opencode` | OpenCode NDJSON | 已验证 | — | — | `opencode-ai` |
| DevEco Code | `deveco` | OpenCode NDJSON | 已验证 | — | — | 厂商 CLI |
| CodeArts Agent | `codearts` | OpenCode NDJSON | 已验证 | — | — | 厂商 CLI |
| Antigravity | `agy` | ACP v1 | 已验证 | 1.6.0 | 2026-12-18 | 厂商 CLI |
| OpenClaw | `openclaw` | OpenClaw JSON | 已验证 | — | — | `openclaw` |
| CodeBuddy Code | `codebuddy` | Claude stream-json | 已验证 | — | — | `@tencent-ai/codebuddy-code` |
| Kimi Code CLI | `kimi` | ACP v1 | 已验证 | — | — | `@moonshot-ai/kimi-code` |
| GitHub Copilot CLI | `copilot` | Copilot JSONL | 已验证 | — | — | `@github/copilot` |
| Hermes | `hermes` | ACP v1 | 已验证 | — | — | 厂商 CLI |
| Reasonix | `reasonix` | ACP v1 | 已验证 | — | — | `reasonix` |
| Kiro CLI | `kiro-cli` | ACP v1 | 已验证 | — | — | 厂商 CLI |
| TRAE CLI | `traecli` | ACP v1 | 已验证 | — | — | 厂商 CLI |
| Grok Build CLI | `grok` | ACP v1 | 已验证 | — | — | `@xai-official/grok` |
| QwenPaw | `qwenpaw` | ACP v1 | 已验证 | — | — | 厂商 CLI |
| MiniMax Code | `mcode` | ACP v1 | 已验证 | — | — | `@minimax-ai/code` |
| DSH | `dsh` | DSH stdio v2 | 已验证 | — | — | 厂商 CLI |
| DimCode | `dim` | ACP v1 | 已验证 | — | — | `dimcode` |
| ZeroClaw | `zeroclaw` | ACP v1 | 已验证 | — | — | `zeroclaw` |
| Cline CLI | `cline` | ACP v1 | 已验证 | — | — | `cline` |
| Kilo Code CLI | `kilo` | ACP v1 | 已验证 | — | — | `@kilocode/cli` |
| Goose | `goose` | ACP v1 | 已验证 | — | — | `aaif-goose/goose` |
| Command Code | `command-code` | ACP v1 | 已验证 | — | — | `command-code` |
| Mistral Vibe | `vibe-acp` | ACP v1 | 已验证 | — | — | `mistralai/mistral-vibe` |
| Crush | `crush` | ACP v1 | 已验证 | — | — | `charmbracelet/crush` |

“已核验版本”是最近一次在本机真实运行确认过的版本号；最低支持版本是兼容下界，由
`daemon/configs/daemon.example.yaml` 的 `min_versions` 固化，当前对四个工具设门
（claude-code 2.1.270、codex 0.164.0、pi 1.4.0、antigravity 1.5.12）。两者分开维护：
新版本核验通过只更新本表，没有证据表明下界版本不兼容时不上调 `min_versions`；新增或上调
最低版本门必须同时满足本机真实运行、适配器测试通过、基线表记录日期。

## 2. 依赖的接口面

### Claude stream-json（Claude Code / CodeBuddy / Qoder / Qoder CN / Qwen）

- 启动：`-p --input-format stream-json --output-format stream-json --verbose`；Qwen Code 不支持
  `--input-format stream-json`，提示词走一次性 stdin 并立即关闭（不能运行中追加）。
- 会话：`--session-id` 新建，`--resume` 续接；Qoder 只用 `--resume`。
- 模型与思考：`--model`、`--effort`（CodeBuddy）/ `--reasoning-effort`（Qoder）。
- 非交互授权（各上游参数不同，全部不开审批）：Claude Code 传 `--permission-mode bypassPermissions`，
  CodeBuddy 传 `--permission-mode bypassPermissions` 并禁用 `AskUserQuestion`/`EnterPlanMode`/`ExitPlanMode`，
  Qoder 传 `--dangerously-skip-permissions`，Qwen 传 `--yolo`。这些参数归适配器所有，
  `launch_args` 里重复传入会被过滤。
- Skills：工作目录 `.claude/skills` 自动发现；`--settings` 写入 `skillOverrides`。
- MCP：`--mcp-config`、`--strict-mcp-config`、`--allowedTools mcp__<name>`。
- 事件：`system/init`、`assistant`（text / tool_use / thinking）、`user`（tool_result）、
  `result`（result / usage / is_error）。

### Codex app-server

- 启动：`codex app-server`，JSON-RPC over stdio；首帧 `initialize`。
- 方法：`thread/start`、`thread/resume`、`turn/start`、`turn/steer`。
- 续接：`thread/resume` 固定带 `excludeTurns: true`，只取线程标识；上游已弃用整段会话回放，
  而一轮执行并不使用回放内容。
- 通知：`thread/started`、`turn/started`、`item/started`、`item/completed`、
  `thread/tokenUsage/updated`、`turn/completed`、`error`。
- 模型目录：`codex debug models`。
- 登录状态：`codex login status`。
- 非交互授权：`thread/start` 与 `thread/resume` 固定带 `approvalPolicy: never` 与
  `sandbox: danger-full-access`（与其余运行时一致，避免沙箱阻断网络、GPG/SSH 签名代理与共享仓库缓存）；
  服务端发起的审批类请求一律回 `-32601`，让上游走失败路径而不是把整轮挂住。

### Pi RPC

- 启动：`--mode rpc`，JSON Lines over stdio。
- 命令：`prompt`、`steer`、`get_state`、`get_available_models`。
- 事件：`message_end`、`turn_end`、`agent_end`、`agent_settled`、`tool_execution_start`、
  `tool_execution_end`、`error`。
- 会话：`--session-id` 新建，`--session` 续接；思考等级 `--thinking`。
- 模型目录：`get_available_models`（回退 `--list-models`）。
- 非交互授权：RPC 模式没有审批交互入口；`--approve` 只表示本轮信任项目文件
  （`.pi/mcp.json` 等），不是工具放行开关。
- 桌面端本地运行时使用同一适配器，Pi 由桌面端随包交付（仓库根 `versions.env` 固定版本，与服务端镜像一致），
  以 Electron 的 Node 模式启动；随桌面端发版同步升级，不开放运行期自主或自动升级。

### Cursor stream-json

- 启动：`-p --force --output-format stream-json`，提示词是位置参数，不能运行中追加；
  `--force` 即非交互授权。
- 会话：`--resume <chatId>`；模型 `--model`。
- MCP：本轮连接在运行期合入工作目录 `.cursor/mcp.json`（`${ENV}` 占位，运行结束还原），
  并加 `--approve-mcps`。
- 事件：Cursor 原生 `tool_call` / `tool_use` / `tool_result` / `thinking` / `step_finish`，
  兼容 Claude 形状的 `system` / `assistant` / `user` / `result`。

### OpenCode NDJSON（OpenCode / DevEco / CodeArts）

- 启动：`run --format json`，权限参数按工具取 `--dangerously-skip-permissions` 或 `--auto`。
- 注意 OpenCode 与 DevEco 的 MCP 配置走 `OPENCODE_CONFIG_CONTENT` 环境变量，不落盘。
- 选项：`--session`、`--model`。
- 事件：`step_start`、`text`、`tool_use`（取 `part.callID`，v2 回退 `part.id`）、`step_finish`、`error`（取 `error.data.message`，v2 回退 `error.message`）。

### OpenClaw

- 启动：`agent --local --json --session-id <id> [--agent <model>] --message <prompt>`。
- 输出为单个 JSON 结果，字段 `sessionId`、`text` / `reply`、`usage`。
- `--local` 让 agent 在本机执行而不经 gateway；模型目录：`agents list --json`。
- 非交互授权：OpenClaw 没有单次运行的开关，`agent --local` 的审批取本地 `tools.exec.*` 与
  `$OPENCLAW_STATE_DIR/exec-approvals.json` 的交集。上游默认已是 `security=full` / `ask=off`（不追问），
  但运维自己加固过 approvals 文件时，无人值守运行会被静默拒绝。启动前用
  `exec-policy show --json` 校一次有效策略，不是 full/off 就直接拒绝启动并给出修复命令；
  适配器不代改这项机器级配置（它同时影响运维其他 OpenClaw 渠道），结果缓存 30 秒。

### Copilot JSONL

- 启动：`--output-format json --allow-all --no-ask-user --no-auto-update [--resume <id>] [--model <m>]`，
  提示词走一次性 stdin 并立即关闭。
- 授权：`--allow-all` 即全工具放行，`--no-ask-user` 禁止反问，两者缺一都会在无 TTY 环境卡住。
- MCP：`--additional-mcp-config @<file>`。
- 事件：JSONL，`type` 取 `session.start`、`assistant.message`、`tool.*`、`result` 等，
  `sessionId` 在每条帧上携带。

### DSH stdio v2

- 启动：`--profile podgents --stdio`，stdin 首帧 `{"v":2,"type":"execute","request_id","cwd","prompt"}`。
- 事件：`ready` / `session_started`、`thinking_delta`、`text_delta`、`tool_use`、`tool_result`、
  `usage`、`turn_completed`、`error`（帧带 `session_id` 与 `status`）。
- 模型目录：`--profile podgents --list-models`（同形状），回退 `--probe`。
- 无运行中追加入口。

### ACP v1

- 请求：`initialize`（protocolVersion 1）、`session/new`、`session/load`、`session/resume`、
  `session/set_mode`、`session/set_model`、`session/set_config_option`、`session/prompt`、`session/cancel`。
- 通知：`session/update`，`sessionUpdate` 取 `agent_message_chunk`、`agent_thought_chunk`、
  `tool_call`、`tool_call_update`、`usage_update`。
- 非交互授权：`session/request_permission` 由客户端自动选 allow 选项（优先会话级 allow，
  否则 `allow_once` / `allow*`，最后回退首个选项），因此不需要人工批准；Gemini、TRAE、
  Kiro、Grok、Antigravity 另外在启动参数里直接关掉审批；Cline 传 `--acp --auto-approve true`；
  Command Code 在首轮前通过 `session/set_mode` 切换到 `bypass`，Mistral Vibe 切换到 `auto-approve`。
- 运行中追加与续接：基础 ACP 无运行中追加入口，Kiro（`_session/steer`）、Grok（`_x.ai/interject`）
  与 Antigravity（并发 `session/prompt`）支持运行中追加；续接默认先试 `session/load`，失败回退
  `session/resume`（Kimi / Hermes / Reasonix / ZeroClaw / Antigravity / Command Code / Mistral Vibe / Crush 优先走 `session/resume`）。
- 模型目录与切换：同时解析 `models.availableModels` 与 `configOptions`（`category: "model"` /
  `"thought_level"`）。会话建立后若 `session/new` 返回了 `model` 配置项，则优先用
  `session/set_config_option` 切换模型（Goose / Kimi 2.x / Cline / Kilo / Antigravity / Command Code / Crush），否则走
  `session/set_model`；模型与思考配置失败不影响会话继续（QwenPaw / MiniMax / ZeroClaw / Mistral Vibe
  不支持会话隔离的动态切模型，故不探测模型表）。
- Antigravity：`agy acp --dangerously-skip-permissions`（并附 `--add-dir <cwd>`），支持
  `session/resume`、并发 `session/prompt` 运行中追加、HTTP `mcpServers` 注入、
  `session/set_config_option`（`model` / `thought_level`）、`PromptResponse.usage` + `usage_update`，
  技能目录为项目 `.agents/skills` 与全局 `~/.gemini/antigravity-cli/skills`；模型目录与登录态仍走
  `agy models`（非空模型表即已登录，模型 ID 本身含思考等级后缀）。
- Gemini CLI：启动 `--acp --approval-mode yolo --skip-trust`。`initialize` 声明 protocolVersion 1、
  `loadSession` 与 authMethods；`session/new` 返回 `sessionId`、`modes`、`models.availableModels`，
  `session/set_model` 生效；技能目录为项目 `.gemini/skills` 与全局 `~/.gemini/skills`，
  模型目录用 `gemini --list-models`。未登录时 `session/prompt` 由上游返回 400。
- Cline CLI：`--acp --auto-approve true`，支持 `loadSession`、`session/set_model` 与
  `session/set_config_option`，技能位于 `.cline/skills` / `~/.cline/skills`。上游 ACP 暂未把
  `mcpServers` 接入 `ClineCore` 且会丢弃 `usage` 事件，因此 `mcp` 与 `usage_report` 标为不支持。
- Kilo Code CLI：`acp`，支持 `loadSession`、`mcpServers`（HTTP/SSE）、`configOptions`（`model`
  与 `effort`）、`usage_update` + `PromptResponse` 用量及 `.kilo/skills` / `~/.kilo/skills` 技能目录。
- Goose：`acp`，支持 `loadSession`、`mcpServers`（HTTP）、`PromptResponse.usage`、`configOptions`
  （`model` 与 `thinking_effort`，走 `session/set_config_option`）及 `.agents/skills` / `~/.agents/skills`。
- Command Code：`command-code acp`（探测回退 `cmdc` / `commandcode`，避开 Windows 的 `cmd.exe`），
  支持 `session/resume`、串行 `session/set_mode`（`bypass`）与 `session/set_config_option`
  （`model` / `effort`）、HTTP `mcpServers` 注入、`PromptResponse.usage` + `usage_update`、
  `~/.commandcode/mcp.json` 本机 MCP 发现以及 `.commandcode/skills` / `~/.commandcode/skills`
  技能目录；登录态走 `status --json`，模型目录优先走 ACP `session/new` 并回退 `--no-auto-update --list-models`。
- Mistral Vibe：独立 `vibe-acp` ACP v1 stdio 二进制，支持 `session/resume`（失败回退 `session/load`）、
  串行 `session/set_mode`（`auto-approve`）、HTTP `mcpServers` 注入、`PromptResponse.usage` +
  `usage_update` 以及 `.vibe/skills` / `~/.vibe/skills` 技能目录；登录态通过 ACP `_auth/status` 探测；
  因上游 `session/set_config_option` 会改写用户全局默认配置，暂不开放动态模型与思考档位切换。
- Crush：`crush acp --yolo`（v1.2.0+），支持 `session/resume`（失败回退 `session/load`）、串行
  `session/set_config_option`（`model` / `reasoning_effort`）、HTTP `mcpServers` 注入、
  `usage_update` 上下文用量、`~/.config/crush/crush.json` 本机 MCP 发现以及 `.crush/skills` /
  `~/.config/crush/skills` 技能目录；登录态通过 ACP `initialize` 的 `authMethods` 探测（已配置提供方时不含
  `crush-login`），模型目录通过 ACP `session/new` `configOptions` 探测。

### 探测命令

- 所有工具：`--version` 取版本。
- Claude Code：`auth status`；Codex：`login status`；Pi：`auth check --provider <p> --json --no-refresh`；
  Qoder：`--list-models`；Cursor：`status`；Command Code：`status --json`；Mistral Vibe：ACP `_auth/status`；
  Crush：ACP `initialize`（`authMethods`）。
- 能力矩阵只读 `--help` 中真实存在的参数；无法读取帮助或无法确认机制时标为不支持。

## 3. 变更落点

| 内容 | 位置 |
| --- | --- |
| 工具身份、二进制、技能目录、协议与启动参数 | `daemon/internal/tools/registry.go` |
| 版本、登录状态、`--help` 能力探测 | `daemon/internal/tools/detect.go` |
| 模型目录与思考等级 | `daemon/internal/tools/catalog.go` |
| 结构化协议适配器 | `daemon/internal/toolchain/` |
| 最低支持版本 | `daemon/configs/daemon.example.yaml` |
| 服务端与桌面端内置 Pi、桌面端随包工具版本 | `versions.env` |
| 本基线 | `docs/AGENT-RUNTIMES.zh-CN.md` |

## 4. 新运行时准入

新增一个运行时前先回答：

- 是否有非交互入口，能稳定拿到最终结果与工具调用事件？
- 是否能续接会话，或者明确接受每次重建上下文？
- 登录与授权是否需要人工交互？能否在无 TTY 环境下判断登录状态？
- 二进制如何分发（npm、安装脚本、厂商包管理器），能否固定版本？
- 上游是否有可跟踪的发布说明或源码，出问题时能否定位协议变化？

四项以上为“否”时先不接入，记录为候选并说明缺口。

### 候选观察清单

| 候选工具 | 上游仓库 / 包 | 当前结论 | 主要缺口 / 备注 |
| --- | --- | --- | --- |
| Continue CLI | `continuedev/continue` (`@continuedev/cli`) | 候选 | 具备 `--headless --format json --resume --auto`，待核验 JSON 事件结构 |
| OpenHands | `OpenHands/OpenHands` (`v1.60.0`) | 候选 | 具备 `--headless --json` 与 `openhands acp`，待核验 ACP 帧结构与本地轻量分发方式 |
| Aider | `Aider-AI/aider` | 暂不接入 | 无结构化 JSON / ACP 工具调用事件协议 |
| Factory Droid / Auggie / Amp | 闭源商业 CLI | 暂不接入 | 缺少本机运行时或公开可核验的结构化协议细节 |
