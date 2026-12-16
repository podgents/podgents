import type { DocPage } from "./types";

export const RUNTIMES_AND_SECURITY_DOCS: DocPage[] = [
  {
    slug: "runtimes",
    sectionId: "runtimes",
    repoPath: "docs/AGENT-RUNTIMES.md",
    title: {
      "zh-CN": "32+ Agent 运行时与运行时池",
      en: "32+ Agent Runtimes & Runtime Pool",
    },
    summary: {
      "zh-CN": "原生结构化协议支持清单、五种运行时池调度策略与跨工具自动故障转移。",
      en: "Complete native protocol matrix for 32 CLIs, five Runtime Pool schedulers, and automatic failover.",
    },
    body: {
      "zh-CN": `## 支持的 32 种 Agent CLI

PodGents 不做脆弱的终端屏幕抓取，而是为每种 CLI 对接原生结构化协议，精准提取工具调用、思考过程、Token 用量与会话恢复标识：

| 执行协议 | 支持的 CLI 工具 |
| --- | --- |
| **Claude \`stream-json\`** | Claude Code (\`claude\`)、CodeBuddy Code (\`codebuddy\`)、Qoder CLI (\`qodercli\`)、Qoder CN CLI (\`qoderclicn\`)、Qwen Code (\`qwen\`) |
| **Codex \`app-server\`** | OpenAI Codex (\`codex\`) |
| **Pi RPC** | Pi (\`pi\`) — 同时内置于控制端官方运行时与桌面端本地运行时 |
| **ACP v1** | Gemini CLI (\`gemini\`)、Antigravity (\`agy\`)、Kimi Code CLI (\`kimi\`)、Hermes (\`hermes\`)、Reasonix (\`reasonix\`)、Kiro CLI (\`kiro-cli\`)、TRAE CLI (\`traecli\`)、Grok Build CLI (\`grok\`)、QwenPaw (\`qwenpaw\`)、MiniMax Code (\`mcode\`)、DimCode (\`dim\`)、ZeroClaw (\`zeroclaw\`)、Cline CLI (\`cline\`)、Kilo Code CLI (\`kilo\`)、Goose (\`goose\`)、Command Code (\`command-code\`)、Mistral Vibe (\`vibe-acp\`)、OpenHands (\`openhands\`) |
| **原生 JSON / Stream** | Cursor Agent (\`cursor-agent\`)、GitHub Copilot CLI (\`copilot\`)、OpenCode (\`opencode\`)、DevEco Code (\`deveco\`)、CodeArts Agent (\`codearts\`)、OpenClaw (\`openclaw\`)、DSH (\`dsh\`) |

## 三种执行承载环境

1. **用户接入机器（\`podgents daemon\`）**：运行在你的开发机、Mac Mini 或 Linux 构建机上，完整复用本机已装好的 CLI、Skills、MCP 与模型订阅。
2. **桌面端本地运行时**：PodGents Desktop 随包内置 Daemon、Pi、\`agent-browser\` 与 \`agent-desktop\`，安装即可执行本机私有 Agent。
3. **控制端官方运行时**：控制端镜像内置固定版本的 Pi，开启 \`PODGENTS_OFFICIAL_RUNTIME_ENABLED=true\` 并配置空间模型服务后无需额外接入机器即可使用。

## 运行时池（Runtime Pool）与故障转移

为单个 Agent 配置多个运行时槽位（支持跨机器、跨 CLI 工具组合），配合五种调度模式：

| 调度模式 | 说明 |
| --- | --- |
| \`priority\` | 按优先级顺序选用首个健康槽位 |
| \`round_robin\` | 在健康槽位间轮询分摊负载 |
| \`weighted\` | 按槽位权重比例分配任务 |
| \`least_loaded\` | 优先调度到当前空闲度最高的机器 |
| \`quota_aware\` | 结合各工具实时探测的订阅/额度窗口，避开即将耗尽的槽位 |

开启故障转移（\`failover.enabled\`）后，遇到机器断线、工具触发配额上限或执行失败时，调度器自动把异常槽位放入冷却期并无缝切换到健康备槽，保证话题不中断。`,
      en: `## 32 Native Agent CLI Integrations

Rather than fragile PTY scraping, PodGents speaks native structured protocols to capture tool invocations, thinking frames, token usage, and session resume IDs cleanly:

| Protocol | Supported CLIs |
| --- | --- |
| **Claude \`stream-json\`** | Claude Code (\`claude\`), CodeBuddy Code (\`codebuddy\`), Qoder CLI (\`qodercli\`), Qoder CN CLI (\`qoderclicn\`), Qwen Code (\`qwen\`) |
| **Codex \`app-server\`** | OpenAI Codex (\`codex\`) |
| **Pi RPC** | Pi (\`pi\`) — also bundled in both the control plane and Desktop app |
| **ACP v1** | Gemini CLI (\`gemini\`), Antigravity (\`agy\`), Kimi Code CLI (\`kimi\`), Hermes (\`hermes\`), Reasonix (\`reasonix\`), Kiro CLI (\`kiro-cli\`), TRAE CLI (\`traecli\`), Grok Build CLI (\`grok\`), QwenPaw (\`qwenpaw\`), MiniMax Code (\`mcode\`), DimCode (\`dim\`), ZeroClaw (\`zeroclaw\`), Cline CLI (\`cline\`), Kilo Code CLI (\`kilo\`), Goose (\`goose\`), Command Code (\`command-code\`), Mistral Vibe (\`vibe-acp\`), OpenHands (\`openhands\`) |
| **Native JSON / Stream** | Cursor Agent (\`cursor-agent\`), GitHub Copilot CLI (\`copilot\`), OpenCode (\`opencode\`), DevEco Code (\`deveco\`), CodeArts Agent (\`codearts\`), OpenClaw (\`openclaw\`), DSH (\`dsh\`) |

## Three Execution Targets

1. **Enrolled Machines (\`podgents daemon\`)**: Run on your own macOS, Linux, or Windows hosts using existing CLIs, Skills, MCP configs, and subscriptions.
2. **Desktop Local Runtime**: PodGents Desktop bundles Daemon, Pi, \`agent-browser\`, and \`agent-desktop\` out of the box.
3. **Built-in Official Runtime**: Opt-in bundled Pi inside the control plane container (\`PODGENTS_OFFICIAL_RUNTIME_ENABLED=true\`), backed by your workspace Model Service.

## Runtime Pool & Automatic Failover

Attach multiple slots (even across different machines and CLI tools) to a single Agent using five scheduling strategies:

| Mode | Behavior |
| --- | --- |
| \`priority\` | Selects the highest-priority healthy slot |
| \`round_robin\` | Rotates runs across healthy slots |
| \`weighted\` | Distributes runs proportionally by slot weight |
| \`least_loaded\` | Prefers the machine with the most available capacity |
| \`quota_aware\` | Reads probed CLI quota windows and routes away from exhausted slots |

With failover enabled, disconnected machines or quota-exhausted tools enter a bounded cooldown while the scheduler transparently retries on the next healthy slot.`,
    },
  },
  {
    slug: "daemon-desktop",
    sectionId: "runtimes",
    repoPath: "docs/SELF-HOSTING.md",
    title: {
      "zh-CN": "机器 Daemon 与桌面客户端",
      en: "Machines, Daemon & Desktop App",
    },
    summary: {
      "zh-CN": "单 Daemon 多空间登记、系统托管服务、自动升级策略与 Electron 桌面端本地能力。",
      en: "Multi-workspace Daemon enrollment, managed OS services, update policies, and Electron Desktop features.",
    },
    body: {
      "zh-CN": `## 单机单 Daemon，多空间登记

一台电脑或服务器只需运行一个 \`podgents daemon\` 进程，即可同时登记多个工作空间，每个空间的凭据、工作目录与运行账本彼此隔离。

\`\`\`bash
# 登记到工作空间
podgents daemon enroll --server https://podgents.com --token <connect-token>

# 安装为系统托管服务（Linux systemd / macOS launchd / Windows SCM）
podgents daemon service install --managed

# 查看运行状态与探测到的工具能力
podgents daemon status --output json
podgents daemon tools --output json
\`\`\`

## 托管升级与断线续传

- **升级策略**：支持 \`auto\`（自动）、\`notify\`（提示后确认）与 \`off\`（关闭），可配置维护窗口（如 \`02:00-05:00\`）；若新版本异常则自动回滚至保留的历史版本。
- **断线恢复与结果补交**：Daemon 本地维护运行账本（\`runs.jsonl\`）。控制端升级或网络短时抖动期间，在途执行不会中断，网络恢复后先对账再补交结果。

## PodGents Desktop 桌面端

PodGents Desktop（macOS / Linux）直接封装同一套 Web 工作台，默认直达登录与工作空间（跳过营销官网页），并提供浏览器无法提供的本机能力：

- **内置本地运行时**：随包自带固定版本的 Daemon、Pi、\`agent-browser\` 与 \`agent-desktop\`，与本机自行安装的 Pi 互不干扰。
- **系统原生通知**：话题 \`@\`、提权申请与告警消息通过 OS 原生横幅提醒，点击直达对应话题。
- **OS 权限桥接**：在应用内统一检测与引导通知、辅助功能（Accessibility）和录屏权限。`,
      en: `## One Daemon, Multiple Workspaces

A single \`podgents daemon\` instance per computer can register with multiple workspaces simultaneously while keeping credentials, workspaces, and execution ledgers isolated.

\`\`\`bash
# Enroll a machine into a workspace
podgents daemon enroll --server https://podgents.com --token <connect-token>

# Install as a managed service (Linux systemd / macOS launchd / Windows SCM)
podgents daemon service install --managed

# Inspect daemon health and probed tools
podgents daemon status --output json
podgents daemon tools --output json
\`\`\`

## Managed Updates & Disconnect Resilience

- **Update Policy**: Choose \`auto\`, \`notify\`, or \`off\` with optional maintenance windows (e.g. \`02:00-05:00\`). Failed activations roll back automatically to a previous binary.
- **Durable Result Sync**: Daemons persist a local run ledger (\`runs.jsonl\`). Control-plane restarts or brief network drops never abort active runs; results reconcile on reconnect.

## PodGents Desktop

The Electron desktop app (macOS / Linux) loads the exact same Web workspace—skipping the public landing page straight to sign-in or your workspace—and adds native host integrations:

- **Bundled Local Runtime**: Ships pinned Daemon, Pi, \`agent-browser\`, and \`agent-desktop\` binaries without conflicting with user-installed tools.
- **Native Notifications**: OS notification banners for \`@mentions\`, elevation requests, and alerts that deep-link straight to the topic.
- **OS Permissions Bridge**: Built-in status checks and System Settings shortcuts for Notifications, Accessibility, and Screen Recording.`,
    },
  },
  {
    slug: "permissions",
    sectionId: "security",
    repoPath: "docs/ARCHITECTURE.md",
    title: {
      "zh-CN": "角色、个人授权与单次提权",
      en: "Roles, Personal Grants & Single-Use Elevation",
    },
    summary: {
      "zh-CN": "权限始终跟随发起人而非创建者；细粒度权限点、应用授权与 15 分钟绑定提权卡片。",
      en: "Invoker-scoped permissions, custom roles, app grants, and scoped 15-minute single-use elevation cards.",
    },
    body: {
      "zh-CN": `## 核心安全原则：权限跟随使用人

在 PodGents 中，**公开 Agent 只共享使用资格，绝不共享创建者的权限或密钥**。每次 Agent 代表某位成员执行平台操作时，服务端都会实时求取三重交集：

\`\`\`text
生效权限 = 发起人对该 Agent 的个人授权 ∩ 发起人的空间角色权限集 ∩ 发起人的应用授权
\`\`\`

Web UI、\`podgents\` CLI 与 Agent 运行令牌全部走同一套服务端鉴权矩阵，没有任何绕过入口。

## 空间角色与应用授权

- **内置角色**：\`superadmin\`（超管）、\`admin\`（管理员）、\`member\`（成员）。
- **自定义角色**：管理员可按权限点组合创建命名自定义角色（固定在成员层级），精准控制协作、应用交付、运维与基础设施操作面。
- **应用授权**：成员对应用的构建、配置、发布、日志与终端操作统一按应用粒度授予，移除成员或撤权立即生效。

## 单次提权（Single-Use Elevation）

当你没有把某项高危权限（如 \`app.release.deploy\`、\`infra.cluster.destroy\`）长期预授给 Agent，但本人角色拥有该权限时：

1. Agent 发起操作时，服务端返回 \`elevation_required\` 与唯一的 \`operation_id\`，并在话题中生成一张**单次提权卡片**。
2. 卡片清晰展示本次操作类型、目标资源与关键参数，默认有效期 **15 分钟**（\`agent.elevation_ttl\`）。
3. 有对应权限的成员点击**批准**后，只放行这一次绑定目标与参数的逻辑操作，**不改变任何长期授权**；参数变化或超时后需重新申请。

## 秘密保护与工作空间隔离

- 所有连接凭据、应用敏感变量与模型 API Key 均采用 **AES-256 信封加密**存储（\`PODGENTS_SECRET_ENCRYPTION_KEY\`），支持密钥版本轮换，绝不在日志、聊天或列表接口回显。
- 数据库与文件目录全部按 \`workspace_id\` 强制隔离，跨空间 ID 探测一律拒绝。`,
      en: `## Core Rule: Permissions Follow the Invoker

In PodGents, **making an Agent public shares availability—never the creator's privileges or keys**. Every platform operation an agent performs is evaluated server-side as an intersection:

\`\`\`text
Effective Access = Invoker's Personal Grant to Agent ∩ Invoker's Workspace Role ∩ Invoker's App Authorization
\`\`\`

The Web UI, \`podgents\` CLI, and Agent run tokens enforce the exact same server-side permission matrix.

## Workspace Roles & App Grants

- **Built-in Roles**: \`superadmin\`, \`admin\`, and \`member\`.
- **Custom Roles**: Admins can define named member-level permission sets tailored to engineering, QA, or SRE workflows.
- **App Authorization**: Build, config, deploy, log, and shell access to an app is governed uniformly by app-level grants.

## Single-Use Elevation

When an agent attempts a grantable high-impact action (like \`app.release.deploy\`) that you haven't pre-granted:

1. The server returns \`elevation_required\` with a unique \`operation_id\` and posts an inline **Elevation Card** in the topic.
2. The card binds the exact action, target, and parameter digest, expiring automatically after **15 minutes** (\`agent.elevation_ttl\`).
3. Approving unlocks that single logical operation without modifying standing grants. Changing targets or parameters requires a fresh approval.

## Secret Vault & Workspace Isolation

- Connections, secret env vars, and model API keys are protected with **AES-256 envelope encryption** (\`PODGENTS_SECRET_ENCRYPTION_KEY\`) and are write-only—never echoed in chat, logs, or API lists.
- Every database query and stored file is strictly scoped by \`workspace_id\`.`,
    },
  },
];
