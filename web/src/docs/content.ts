import type { DocPage } from "./types";

type Bi = readonly [zh: string, en: string];
type Cell = string | Bi;
type Block =
  | { k: "h2"; v: Bi }
  | { k: "h3"; q: Bi; a: Bi }
  | { k: "p"; v: Bi }
  | { k: "q"; v: Bi }
  | { k: "ul"; items: readonly Bi[] }
  | { k: "ol"; items: readonly Bi[] }
  | { k: "code"; lang: string; text: Cell }
  | { k: "tbl"; head: readonly Cell[]; rows: readonly (readonly Cell[])[] };

const pick = (v: Cell, i: 0 | 1): string => (typeof v === "string" ? v : v[i]);
const h2 = (zh: string, en: string): Block => ({ k: "h2", v: [zh, en] });
const faq = (q: Bi, a: Bi): Block => ({ k: "h3", q, a });
const p = (zh: string, en: string): Block => ({ k: "p", v: [zh, en] });
const quote = (zh: string, en: string): Block => ({ k: "q", v: [zh, en] });
const ul = (...items: Bi[]): Block => ({ k: "ul", items });
const ol = (...items: Bi[]): Block => ({ k: "ol", items });
const code = (lang: string, text: Cell): Block => ({ k: "code", lang, text });
const tbl = (head: readonly Cell[], rows: readonly (readonly Cell[])[]): Block => ({ k: "tbl", head, rows });

// Renders structured bilingual blocks into GitHub-flavored Markdown per locale.
function render(blocks: readonly Block[], i: 0 | 1): string {
  return blocks.map((b) => {
    if (b.k === "h2") return `## ${b.v[i]}`;
    if (b.k === "h3") return `### ${b.q[i]}\n${b.a[i]}`;
    if (b.k === "p") return b.v[i];
    if (b.k === "q") return `> ${b.v[i]}`;
    if (b.k === "code") return `\`\`\`${b.lang}\n${pick(b.text, i)}\n\`\`\``;
    if (b.k === "ul") return b.items.map((it) => `- ${it[i]}`).join("\n");
    if (b.k === "ol") return b.items.map((it, idx) => `${idx + 1}. ${it[i]}`).join("\n");
    const rows = [b.head, b.head.map(() => "---"), ...b.rows];
    return rows.map((r) => `| ${r.map((c) => pick(c, i)).join(" | ")} |`).join("\n");
  }).join("\n\n");
}

const doc = (slug: string, sectionId: string, repoPath: string, title: Bi, summary: Bi, blocks: readonly Block[]): DocPage => ({
  slug, sectionId, repoPath,
  title: { "zh-CN": title[0], en: title[1] },
  summary: { "zh-CN": summary[0], en: summary[1] },
  body: { "zh-CN": render(blocks, 0), en: render(blocks, 1) },
});

const C = "web/src/docs/content.ts";

export const DOC_PAGES: DocPage[] = [
  doc("overview", "getting-started", "README.md",
    ["认识 PodGents", "Introduction to PodGents"],
    ["把 Claude Code、Codex、Gemini 等 32+ 编程助手请进同一个自部署工作空间，一起讨论、写代码、过审批、发上线。", "Turn your coding agents into a team that ships—bring 32+ coding CLIs into one self-hosted workspace."], [
    h2("什么是 PodGents", "What is PodGents?"),
    p("**PodGents** 是一个基于 **Apache-2.0 + PodGents 自有附加协议**（Source-Available）发布的自部署多 Agent 协作工作空间——**把散落的 AI 编程助手，变成一支并肩交付的团队。**", "**PodGents** is a source-available, self-hosted multi-agent workspace licensed under **Apache-2.0 + PodGents Additional Conditions**—built to **turn your coding agents into a team that ships.**"),
    ul(
      ["**以话题承载人与多 Agent 协作**：支持指定 `@` 发言、自由讨论、子话题并行拆解、可复用工作群与多步自动化流程。", "**Topics designed for multi-agent work**: Directed `@mention` or Free Discussion, branchable subtopics with parent writeback, reusable Work Groups, and multi-step Automations."],
      ["**原生接入 32+ 种 Agent CLI**：通过本机 Daemon、桌面端内置本地运行时或控制端官方运行时执行，支持多槽位运行时池与配额感知故障转移。", "**32+ native Agent CLI runtimes**: Run on your own machines via `podgents daemon`, the Desktop App's local runtime, or the built-in Official Runtime—with Runtime Pools and quota-aware failover."],
      ["**权限跟随发起人**：公开共享 Agent 只共享使用资格，不共享创建者凭据；高危操作通过绑定目标与参数的**单次提权卡片**临时放行。", "**Invoker-scoped zero-trust permissions**: Public agents never share the creator's credentials. High-impact actions send an inline **Single-Use Elevation** approval card bound to the exact target and parameters."],
      ["**从 Git 提交到多集群 Pod**：固定 Commit 构建镜像、按环境版本化管理配置与信封加密密钥、多集群滚动发布、配置快照一键回滚。", "**Git commit to multi-cluster Pods**: Commit-pinned container builds, per-environment config snapshots, envelope-encrypted secrets, cross-env diff sync, and snapshot rollbacks."],
      ["**免开端口 SSH 与全栈可观测**：走现有 HTTPS 端口的 WebSocket SSH 网关、自定义控制台桌面、Prometheus 兼容监控与告警规则。", "**Zero-port SSH & full observability**: WebSocket SSH over your existing HTTPS port, customizable Console Desktop, Prometheus-compatible metrics, alerting, and Token usage analytics."]),
    h2("架构克制，零外围依赖膨胀", "Pragmatic Self-Hosted Architecture"),
    p("整个控制端是单个模块化 Go 二进制（`podgents-controlplane`），同源托管 Web 前端、REST/SSE API、自动化引擎与 SSH 网关。**外部唯一依赖是 PostgreSQL 16**——不需要 Redis、Kafka 或独立对象存储，内网离线环境也能完整运行。", "The control plane ships as a single modular Go binary (`podgents-controlplane`) that also serves the Web UI, official site, and docs on the same origin. **PostgreSQL 16 is the only external dependency**—no Redis, no Kafka, and no external object store required. Works 100% offline."),
    tbl([["组件", "Component"], ["说明", "Role"]], [
      ["`podgents-controlplane`", ["控制端服务，同时提供 Web 官网、文档站、工作台与 `/api/v1` 接口", "Modular Go server hosting the Web client, REST/SSE API, workflow engine, and SSH gateway"]],
      ["`podgents` (CLI & Daemon)", ["统一命令行入口与机器级执行 Daemon，支持多工作空间登记", "Unified CLI and machine-level Daemon supporting multi-workspace enrollment"]],
      ["PodGents Desktop", ["Electron 桌面客户端，内置 Daemon、Pi、`agent-browser` 与 `agent-desktop`", "Electron wrapper with native notifications, OS permissions bridge, and bundled local runtime"]],
      ["PostgreSQL 16", ["唯一持久化存储，所有业务表按 `workspace_id` 严格隔离", "Sole persistent store; every business table is strictly scoped by `workspace_id`"]],
    ]),
    h2("官方信息与联系", "Official Links & Contact"),
    ul(["官方网站：[https://podgents.com](https://podgents.com)", "Website: [https://podgents.com](https://podgents.com)"], ["源码仓库：[github.com/podgents/podgents](https://github.com/podgents/podgents)", "Repository: [github.com/podgents/podgents](https://github.com/podgents/podgents)"], ["联系邮箱：[info@podgents.com](mailto:info@podgents.com)", "Contact: [info@podgents.com](mailto:info@podgents.com)"], ["许可协议：Apache License 2.0 + PodGents 自有附加协议（个人与组织内部免费，商用需授权）", "License: Apache License 2.0 + PodGents Additional Conditions (Free for personal & internal use; commercial use requires authorization)"]),
  ]),
  doc("quickstart", "getting-started", "docs/SELF-HOSTING.md",
    ["快速开始", "Quick Start"],
    ["使用 Docker Compose 三分钟启动 PodGents，连接首台执行机器并发起多 Agent 话题。", "Launch PodGents with Docker Compose in minutes, enroll your first machine, and run a multi-agent topic."], [
    h2("前置条件", "Prerequisites"),
    ul(["Docker 24+ 与 Docker Compose v2", "Docker 24+ and Docker Compose v2"], ["建议最低资源：2 vCPU / 2 GiB RAM", "Minimum recommended host: 2 vCPU / 2 GiB RAM"], ["一台安装了任意受支持 Agent CLI（如 Claude Code、Codex、Gemini CLI、Pi）的电脑或构建机", "Any laptop or build server with one or more supported Agent CLIs installed (Claude Code, Codex, Gemini CLI, Pi, etc.)"]),
    h2("1. 启动控制端", "1. Start the Control Plane"),
    code("bash", "git clone https://github.com/podgents/podgents.git\ncd podgents\ndocker build -t \"podgents/podgents:$(./scripts/version.sh get controlplane)\" .\ncp deploy/self-hosted/env.example deploy/self-hosted/.env"),
    p("编辑 `deploy/self-hosted/.env` 填写必要配置（ICP 备案可选），启动 PostgreSQL 16 与控制端后访问 `PODGENTS_PUBLIC_URL` 注册首个账号：", "Edit `deploy/self-hosted/.env` with required values (ICP is optional), start PostgreSQL 16 and the control plane, then open `PODGENTS_PUBLIC_URL` to register:"),
    code("bash", "PODGENTS_PUBLIC_URL=https://podgents.com\nPODGENTS_POSTGRES_PASSWORD=$(openssl rand -base64 24)\nPODGENTS_SECRET_ENCRYPTION_KEY=$(openssl rand -base64 32)\nPODGENTS_SITE_ICP_NUMBER=\nPODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/"),
    code("bash", "./scripts/self-hosted.sh up\nmake self-hosted-status"),
    h2("2. 接入你的第一台机器", "2. Enroll Your First Machine"),
    p("在 **基础设施 → 机器** 生成一次性接入令牌（默认 30 分钟有效），在目标机器执行（Daemon 自动探测 32+ CLI、模型与本机 Skills/MCP）：", "Open **Infrastructure → Machines** to generate a 30m connect token and run on the target machine (Daemon auto-probes 32+ CLIs, models, Skills, and MCP):"),
    code("bash", "podgents daemon enroll --server https://podgents.com --token <connect-token>\npodgents daemon service install --managed\npodgents daemon tools --output=json"),
    h2("3. 安装桌面客户端（可选）", "3. Install PodGents Desktop (optional)"),
    p("Windows 与 Linux 安装包可在 [dl.podgents.com/desktop](https://dl.podgents.com/desktop) 获取；Apple Silicon macOS 可从源码本地构建（需 Go 1.26+ 与 Node.js 22.12+）：", "Download Windows/Linux installers at [dl.podgents.com/desktop](https://dl.podgents.com/desktop); on Apple Silicon macOS build locally from source (Go 1.26+ & Node.js 22.12+):"),
    code("bash", "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull"),
    h2("4. 发起首个多 Agent 话题", "4. Launch Your First Multi-Agent Topic"),
    ol(["在 **Agent** 页面为不同角色创建智能体（如后端开发绑定 Claude Code、测试与发布绑定 Codex）。", "Open **Agents** and create specialized agents (e.g. backend engineer on Claude Code, release engineer on Codex)."], ["进入 **话题**，选择参与 Agent 或工作群，挑选**指定发言**或**自由发言**模式。", "Open **Topics**, select participating agents or a Work Group, and pick **Directed** or **Free Discussion**."], ["发送需求描述并附上文件——界面通过 SSE 实时展示思考、工具调用、代码变更与提权卡片。", "Send your prompt with attachments—PodGents streams presence, tool activity, diffs, and elevation cards over SSE."]),
  ]),

  doc("concepts", "getting-started", "GLOSSARY.md",
    ["核心概念与术语", "Core Concepts & Glossary"],
    ["统一理解工作空间、话题、轮次、智能体、工作群、应用、环境与提权授权。", "Shared domain vocabulary across collaboration, runtimes, delivery, and authorization."], [
    h2("协作模型", "Collaboration Model"),
    tbl([["术语", "Term"], ["含义", "Definition"]], [
      [["**工作空间（Workspace）**", "**Workspace**"], ["所有业务资源的隔离边界；成员在不同空间拥有独立角色与授权。", "Strict isolation boundary for all resources; members hold independent roles per workspace."]],
      [["**智能体（Agent）**", "**Agent**"], ["具备独立角色提示词、运行时/运行时池、Skills、MCP 与变量的非人类协作成员，支持公开、私有与归档。", "Non-human collaborator with its own role prompt, runtime or Runtime Pool, Skills, MCP servers, and variables. Can be private, public, or archived."]],
      [["**话题（Topic）**", "**Topic**"], ["人与多个 Agent 围绕一项工作协作的聊天室，包含业务状态（待处理 / 进行中 / 待反馈 / 已完成 / 已取消）与可追溯资源。", "Multi-participant chatroom carrying work status (`todo`, `in_progress`, `awaiting_feedback`, `done`, `cancelled`), files, links, and custom fields."]],
      [["**讨论轮次（Round）**", "**Discussion Round**"], ["由一条用户消息及其后续自动回应构成的因果链；与话题业务状态解耦，可随时“结束本轮讨论”。", "Causal chain opened by a user message and subsequent automatic replies—decoupled from topic status and stoppable via **End Round**."]],
      [["**子话题（Subtopic）**", "**Subtopic**"], ["隶属父话题的独立支线聊天室；创建后默认未启动，进入终态或暂歇时向父话题回传状态与结论。", "Focused side thread linked to a parent topic. Created idle until explicitly started, posting concise status writebacks to the parent."]],
      [["**工作群（Work Group）**", "**Work Group**"], ["可复用的 Agent 名册、群提示词、首条处理者与有序协作规则集合。", "Reusable roster of agents with a group prompt, designated first handler, and ordered routing rules."]],
      [["**自动化流程（Automation）**", "**Automation**"], ["由触发器（手动 / Cron / 固定间隔 / 一次性 / 群事件）和可嵌套步骤组成的重复编排。", "Repeatable multi-step recipe driven by manual, cron, interval, one-shot, or work-group triggers."]],
    ]),
    h2("交付与基础设施", "Delivery & Infrastructure"),
    tbl([["术语", "Term"], ["含义", "Definition"]], [
      [["**项目（Project）**", "**Project**"], ["聚合相关话题与应用的工作集合；同一应用可关联多个项目而不复制配置与发布历史。", "Organizes related topics and apps; a single app can be linked to multiple projects without duplicating configs or releases."]],
      [["**应用（App）**", "**App**"], ["统一持有源码构建、容器镜像版本、环境配置、发布历史与统一接入的交付对象。", "Delivery unit owning Git builds, container image versions, per-environment configs, release history, and ingress."]],
      [["**环境（Environment）**", "**Environment**"], ["工作空间内可复用的部署目标集合，可关联一个或多个 Kubernetes 集群。", "Reusable deployment target group mapping to one or more Kubernetes clusters."]],
      [["**配置版本与发布快照**", "**Config Version & Release Snapshot**"], ["每次保存生成不可变配置版本；发布将其与镜像固化为快照，用于回滚与只重试失败目标。", "Every save appends an immutable config version; releases pin image + config + secret refs + target scope for deterministic rollbacks."]],
      [["**机器（Machine）**", "**Machine**"], ["接入平台、运行 `podgents daemon` 的物理机、服务器或桌面端本机。", "Any laptop, server, or desktop host enrolled via `podgents daemon`."]],
      [["**节点（Node）与集群（Cluster）**", "**Node & Cluster**"], ["Kubernetes 计算节点与集群单元，支持纳管已有集群或在 Linux 机器上引导新建。", "Kubernetes worker/control nodes and clusters, either adopted or bootstrapped on enrolled Linux machines."]],
    ]),
    h2("授权模型", "Authorization Model"),
    tbl([["术语", "Term"], ["含义", "Definition"]], [
      [["**内置与自定义角色**", "**Built-in & Custom Roles**"], ["超管、管理员、成员，以及管理员创建的成员级自定义权限集。", "Superadmin, Admin, Member, plus custom member-level permission sets defined by admins."]],
      [["**个人授权（Personal Grant）**", "**Personal Grant**"], ["按 `(Agent, 使用者)` 独立保存的操作清单；只对本人生效且不超过本人角色。", "Per-`(Agent, User)` list of pre-authorized permission points, capped by the invoker's own role."]],
      [["**单次提权（Single-Use Elevation）**", "**Single-Use Elevation**"], ["缺少可提权权限点时发出的临时授权卡片，绑定本次目标与参数，不修改长期权限。", "Scoped approval card emitted when an agent lacks a grantable permission point; approves one logical action without altering standing grants."]],
    ]),
  ]),

  doc("topics", "collaboration", C,
    ["话题、子话题与讨论模式", "Topics, Subtopics & Discussion Modes"],
    ["指定发言与自由发言、真实事件驱动的实时状态、子话题拆解与父话题回传。", "Directed vs Free Discussion, real-time presence states, subtopic branching, and parent writeback."], [
    h2("两种发言模式", "Discussion Modes"),
    p("每个话题可随时在两种模式之间切换（只影响后续消息，不中断在途执行）：", "Switch any topic between two modes at any time without interrupting in-flight runs:"),
    ul(["**指定发言（Directed）**：普通消息只有被 `@` 提及的 Agent 会触发；工作群的首条处理者与自动交接规则仍正常生效。", "**Directed**: Regular messages only trigger agents explicitly `@mentioned`. Work-group first handlers and routing handoffs still run automatically."], ["**自由发言（Free Discussion）**：有资格的参与 Agent 会评估新消息并自主决定是否回应；无需回应时输出内部静默结果，不刷屏。", "**Free Discussion**: Every eligible participating agent evaluates new messages and decides whether to contribute. Choosing not to reply produces an internal `no_reply` without cluttering the chat."]),
    h2("真实状态表达与结束本轮", "Live Presence & Ending a Round"),
    p("界面通过 SSE 实时呈现每个 Agent 的真实执行状态：`待命`、`等待中`、`思考中`、`处理中`、`已完成`、`未发言` 与 `异常`。", "Real execution events over SSE drive each agent's presence badge: `idle`, `waiting`, `thinking`, `working`, `done`, `silent`, and `error`."),
    ul(["**本轮静默**：所有参与 Agent 都已处理到最新消息且无运行或排队任务时自动显示。", "**Round Silent**: Shown once every participant has processed the latest message with no queued or active runs remaining."], ["**结束本轮讨论**：切断本轮自动接话，在途执行正常收尾；用户发送新消息即可开启新轮次。", "**End Round**: Stops further automatic replies in the current round while letting active runs finish cleanly. The next human message opens a fresh round."]),
    h2("子话题拆解与回传", "Subtopics & Parent Writeback"),
    ol(["创建者显式指定子话题负责人与参与者，不自动拉入父话题全部成员。", "The creator selects the owner and participants explicitly instead of inheriting the whole parent roster."], ["子话题默认处于未启动状态，确认背景后由创建者、负责人或参与者显式启动。", "Subtopics start idle so background context can be reviewed before dispatching the first run."], ["可见性（公开 / 私有）始终与父话题保持一致。", "Visibility (`public` / `private`) stays synchronized with the parent topic."], ["进入终态、本轮暂歇或失败时，父话题自动收到一条 `@创建者` 的精简系统通知。", "When a subtopic finishes, settles, or fails, the parent topic receives a concise system notice `@mentioning` the creator."]),
    h2("话题资源与自定义字段", "Resources & Custom Fields"),
    ul(["**话题资源面板**：自动聚合附件与外部链接并按最近提及排序。", "**Topic Resources**: Automatically collects uploaded attachments and referenced links ordered by latest mention."], ["**空间扩展字段**：支持文本、数字、日期与单选字段标记优先级、迭代或环境归属，不设强制流转门槛。", "**Workspace Fields**: Add lightweight text, number, date, or single-select metadata fields to topics without enforcing rigid state gates."]),
  ]),
  doc("agents", "collaboration", C,
    ["Agent、Skills、MCP 与配置版本", "Agents, Skills, MCP & Config Versions"],
    ["配置角色提示词、运行时池、技能库自动同步、MCP 连接、加密变量与历史快照回滚。", "Configure role prompts, Runtime Pools, auto-synced Skills, MCP servers, encrypted variables, and config history."], [
    h2("创建与可见性", "Creation & Visibility"),
    ul(["**基础信息**：名称、一句话职责描述、Gent 家族或自定义头像、公开/私有可见性。", "**Identity**: Name, one-line description, Gent family or custom avatar, and `private` / `public` visibility."], ["**执行配置**：单台接入机器、多槽位**运行时池（Runtime Pool）**、桌面端本地运行时或内置官方运行时；按探测能力选择模型、思考等级、Fast Mode 与启动参数。", "**Execution**: A single enrolled machine, a multi-slot **Runtime Pool**, the Desktop local runtime, or the built-in Official Runtime—with probed models, thinking levels, fast mode, and custom launch args."], ["**角色提示词与工作目录**：定义职责边界、协作规范与默认仓库/工作路径。", "**Role Prompt & Work Dir**: Defines responsibilities, engineering rules, and default working path."]),
    quote("**公开 vs 私有**：私有 Agent 仅创建者可触发；公开 Agent 可供同空间成员加入话题或调用，但**绝不共享创建者的个人操作授权或密钥**。", "**Public vs. Private**: Private agents can only be triggered by their creator. Public agents are usable across the workspace, but **never inherit the creator's personal permission grants or secrets**."),
    h2("Skills 技能管理", "Skills Management"),
    ul(["**工作空间技能库**：支持手动编写或从 Git 仓库/运行时导入，支持开启**自动更新**（默认每 15 分钟周期同步）。", "**Workspace Skills**: Create manually or import from a Git repository or enrolled runtime, with optional **auto-update** (synced every 15m by default)."], ["**运行时本机技能开关**：Daemon 自动探测 CLI 本机与共享目录技能清单，按 Agent 细粒度启停，不篡改原文件。", "**Runtime Skill Toggles**: Daemons report skills discovered on the host machine; toggle them per agent without mutating local tool configs."]),
    h2("MCP 连接与加密运行变量", "MCP Connections & Encrypted Variables"),
    ul(["**MCP Servers**：绑定空间公共或个人连接，Daemon 按 CLI 原生协议安全注入（`--mcp-config`、临时 `.cursor/mcp.json`、`OPENCODE_CONFIG_CONTENT` 等）。", "**MCP Servers**: Attach workspace or personal MCP endpoints. Daemons inject them via each CLI's native mechanism (`--mcp-config`, scoped `.cursor/mcp.json`, `OPENCODE_CONFIG_CONTENT`, etc.)."], ["**运行变量**：普通变量与 AES-256 信封加密敏感变量，**只写不回显**，执行时按需注入。", "**Runtime Variables**: Plaintext or envelope-encrypted secret variables (write-only, never echoed back in UI or logs)."]),
    h2("配置版本历史、归档与回滚", "Config History, Rollback & Archiving"),
    ul(["每次保存追加不可变历史记录，记录修改人、时间与具体变更项。", "Every configuration save records who changed what and when."], ["随时一键恢复历史快照为新版本，不中断在途运行；失效敏感变量显式提示重填。", "Restore any prior snapshot as a new version without disrupting in-flight runs; unrecoverable secrets are flagged explicitly."], ["**归档**闲置 Agent 收起默认列表并完整保留历史与授权，可随时恢复。", "**Archive** unused agents to keep the active list clean while preserving version history and grants."]),
  ]),

  doc("work-groups", "collaboration", C,
    ["工作群与协作路由规则", "Work Groups & Routing Rules"],
    ["把研发、评审与发布 Agent 编成可复用名册，按交接结论与自然语言条件自动流转。", "Save reusable agent rosters with first handlers and ordered routing rules for automatic handoffs."], [
    h2("为什么使用工作群", "Why Work Groups?"),
    p("把固定协作链路（需求分析 → 编码实现 → 评审 → 测试 → 发布）沉淀为可复用模板，保存四个要素：", "Capture recurring engineering pipelines (*triage → implementation → review → verification → rollout*) in four reusable elements:"),
    ol(["**成员名册（Roster）**：参与协作的一组 Agent。", "**Roster**: Participating agents."], ["**群提示词（Group Prompt）**：共享协作约定、分支规范与验收标准。", "**Group Prompt**: Shared conventions, branch rules, and definition of done."], ["**首条处理者（First Handler）**：用该群创建话题后自动接手首条消息的 Agent。", "**First Handler**: The agent automatically assigned when a topic opens from this group."], ["**有序协作规则（Routing Rules）**：按顺序求值的交接决策表。", "**Ordered Routing Rules**: A deterministic decision table evaluated on every handoff."]),
    h2("协作规则的三种条件", "Rule Conditions"),
    tbl([["条件类型", "Condition"], ["说明", "Description"], ["优先级", "Priority"]], [
      ["`outcome`", ["匹配 Agent 交接时声明的结构化结论标签（如 `需复核`、`通过`、`受阻`）", "Matches an explicit handoff outcome tag declared by the agent (e.g. `needs_review`, `approved`, `blocked`)"], ["最高", "Highest"]],
      ["`judge`", ["结论未命中时，结合当前输出由判定模型评估自然语言条件", "Evaluates a natural-language condition against the run output"], ["中", "Medium"]],
      ["`always`", ["兜底分支，必须位于规则表末尾", "Catch-all fallback rule; must remain last"], ["最低", "Lowest"]],
    ]),
    h2("四种流转动作", "Routing Actions"),
    ul(["**`handoff`**：自动派发给目标 Agent，并在话题中记录路由决策依据。", "**`handoff`**: Dispatches work directly to target agent(s) with an auditable routing decision record."], ["**`choose`**：限制候选范围，让当前 Agent 根据上下文决定下一棒。", "**`choose`**: Lets the current agent pick the next responder from a constrained candidate list."], ["**`automation`**：直接拉起绑定的自动化流程继续处理。", "**`automation`**: Triggers a linked Automation recipe."], ["**`end`**：收口当前流转链路，等待人工确认或下一步输入。", "**`end`**: Closes the handoff chain cleanly."]),
    h2("快照隔离", "Snapshot Isolation"),
    p("从工作群创建话题时拷贝成员名册与规则快照；后续编辑工作群只影响新话题，不会改写进行中的话题。", "Topics created from a Work Group capture a snapshot of its roster and routing rules at creation time—editing the Work Group later never mutates in-flight topics."),
  ]),

  doc("automations", "collaboration", C,
    ["自动化流程", "Automations"],
    ["定时、循环、自然语言条件分支与群事件驱动的多步 Agent 编排。", "Multi-step agent orchestration with schedules, loops, natural-language conditions, and backlog expiry."], [
    h2("触发方式", "Triggers"),
    ul(["**手动触发（Manual）**：随时在界面或 CLI 立即运行一次。", "**Manual**: Trigger on demand from the UI or CLI."], ["**定时调度（Cron / 固定间隔 / 一次性时间）**：支持标准五段 Cron（如 `0 2 * * *` 夜间巡检）。", "**Scheduled**: Standard 5-field Cron expressions (e.g. `0 2 * * *` for nightly checks), fixed intervals, or one-shot timestamps."], ["**工作群事件**：在工作群路由规则命中时直接拉起对应自动化。", "**Work-Group Event**: Invoked directly from a Work Group's routing action."]),
    h2("可嵌套步骤原语", "Nestable Step Primitives"),
    ul(["**智能体步骤（Agent Step）**：指定单个 Agent，或复用绑定工作群的首条处理者与路由规则。", "**Agent Step**: Invoke a specific agent or defer to a bound Work Group's first handler / routing rules."], ["**交接步骤（Handoff Step）**：复用工作群有序路由规则决定下一位执行者。", "**Handoff Step**: Evaluate the Work Group's routing table to dispatch the next responder."], ["**条件分支（Condition）**：根据自然语言判断条件走向 `then` 或 `else` 分支。", "**Condition**: Branch on a natural-language predicate into `then` / `else` paths."], ["**循环与跳出（Loop / Break）**：在最大轮次上限内重复执行直到满足退出条件。", "**Loop & Break**: Repeat nested steps up to a bounded iteration cap until a break condition triggers."]),
    h2("生产级护栏", "Production Guardrails"),
    ul(["**隐藏运行话题**：高频巡检类自动化不污染主话题列表，仍可在运行记录查看完整消息与日志。", "**Hidden Run Topics**: Keep recurring operational runs out of the main topic list while preserving full inspection from the Automation Run Panel."], ["**过期积压自动清理（`automation_work_expiry`）**：默认 `12h`，机器离线重连后丢弃过期积压任务。", "**Stale Backlog Expiry (`automation_work_expiry`)**: Defaults to `12h`. Expired scheduled runs are dropped on reconnect rather than thundering all at once."], ["**单次运行时长上限（`automation_run_timeout`）**：默认 `45m`，防止异常任务永久挂起。", "**Run Timeout (`automation_run_timeout`)**: Defaults to `45m`, giving every recipe a single predictable clock."]),
  ]),

  doc("runtimes", "runtimes", "docs/AGENT-RUNTIMES.md",
    ["32+ Agent 运行时与运行时池", "32+ Agent Runtimes & Runtime Pool"],
    ["原生结构化协议支持清单、五种运行时池调度策略与跨工具自动故障转移。", "Complete native protocol matrix for 32 CLIs, five Runtime Pool schedulers, and automatic failover."], [
    h2("支持的 32 种 Agent CLI", "32 Native Agent CLI Integrations"),
    p("PodGents 对接各 CLI 原生结构化协议而非终端屏幕抓取，精准提取工具调用、思考过程、Token 用量与会话恢复标识：", "Rather than fragile PTY scraping, PodGents speaks native structured protocols to capture tool invocations, thinking frames, token usage, and session resume IDs:"),
    tbl([["执行协议", "Protocol"], ["支持的 CLI 工具", "Supported CLIs"]], [
      ["**Claude `stream-json`**", "Claude Code (`claude`), CodeBuddy Code (`codebuddy`), Qoder CLI (`qodercli`), Qoder CN CLI (`qoderclicn`), Qwen Code (`qwen`)"],
      ["**Codex `app-server`**", "OpenAI Codex (`codex`)"],
      ["**Pi RPC**", ["Pi (`pi`) — 同时内置于控制端官方运行时与桌面端本地运行时", "Pi (`pi`) — also bundled in both the control plane and Desktop app"]],
      ["**ACP v1**", "Gemini CLI (`gemini`), Antigravity (`agy`), Kimi Code CLI (`kimi`), Hermes (`hermes`), Reasonix (`reasonix`), Kiro CLI (`kiro-cli`), TRAE CLI (`traecli`), Grok Build CLI (`grok`), QwenPaw (`qwenpaw`), MiniMax Code (`mcode`), DimCode (`dim`), ZeroClaw (`zeroclaw`), Cline CLI (`cline`), Kilo Code CLI (`kilo`), Goose (`goose`), Command Code (`command-code`), Mistral Vibe (`vibe-acp`), Crush (`crush`)"],
      [["**原生 JSON / Stream**", "**Native JSON / Stream**"], "Cursor Agent (`cursor-agent`), GitHub Copilot CLI (`copilot`), OpenCode (`opencode`), DevEco Code (`deveco`), CodeArts Agent (`codearts`), OpenClaw (`openclaw`), DSH (`dsh`)"],
    ]),
    h2("三种执行承载环境", "Three Execution Targets"),
    ol(["**用户接入机器（`podgents daemon`）**：运行在开发机、Mac Mini 或 Linux 构建机上，复用本机 CLI、Skills、MCP 与模型订阅。", "**Enrolled Machines (`podgents daemon`)**: Run on your macOS, Linux, or Windows hosts using existing CLIs, Skills, MCP configs, and subscriptions."], ["**桌面端本地运行时**：PodGents Desktop 随包内置 Daemon、Pi、`agent-browser` 与 `agent-desktop`，开箱即用。", "**Desktop Local Runtime**: PodGents Desktop bundles Daemon, Pi, `agent-browser`, and `agent-desktop` out of the box."], ["**控制端官方运行时**：控制端镜像内置固定版本 Pi，开启 `PODGENTS_OFFICIAL_RUNTIME_ENABLED=true` 并配置空间模型服务即可使用。", "**Built-in Official Runtime**: Opt-in bundled Pi inside the control plane container (`PODGENTS_OFFICIAL_RUNTIME_ENABLED=true`), backed by your workspace Model Service."]),
    h2("运行时池（Runtime Pool）与故障转移", "Runtime Pool & Automatic Failover"),
    p("单个 Agent 可绑定多个跨机器、跨 CLI 槽位并配合五种调度模式；开启 `failover.enabled` 后异常或配额耗尽槽位自动冷却并无缝切换备槽：", "Attach multiple slots across machines and CLIs to a single Agent; with failover enabled, disconnected or quota-exhausted slots enter cooldown while the scheduler retries on the next healthy slot:"),
    tbl([["调度模式", "Mode"], ["说明", "Behavior"]], [
      ["`priority`", ["按优先级顺序选用首个健康槽位", "Selects the highest-priority healthy slot"]],
      ["`round_robin`", ["在健康槽位间轮询分摊负载", "Rotates runs across healthy slots"]],
      ["`weighted`", ["按槽位权重比例分配任务", "Distributes runs proportionally by slot weight"]],
      ["`least_loaded`", ["优先调度到当前空闲度最高的机器", "Prefers the machine with the most available capacity"]],
      ["`quota_aware`", ["结合探测到的订阅/额度窗口避开即将耗尽的槽位", "Reads probed CLI quota windows and routes away from exhausted slots"]],
    ]),
  ]),

  doc("daemon-desktop", "runtimes", "docs/SELF-HOSTING.md",
    ["机器 Daemon 与桌面客户端", "Machines, Daemon & Desktop App"],
    ["单 Daemon 多空间登记、系统托管服务、自动升级策略与 Electron 桌面端本地能力。", "Multi-workspace Daemon enrollment, managed OS services, update policies, and Electron Desktop features."], [
    h2("单机单 Daemon，多空间登记", "One Daemon, Multiple Workspaces"),
    p("单台机器运行一个 `podgents daemon` 即可同时登记多个工作空间，凭据、工作目录与运行账本彼此隔离：", "A single `podgents daemon` instance per computer can register with multiple workspaces simultaneously while keeping credentials, workspaces, and execution ledgers isolated:"),
    code("bash", `podgents daemon enroll --server https://podgents.com --token <connect-token>\npodgents daemon service install --managed\npodgents daemon status --output json\npodgents daemon tools --output json`),
    h2("托管升级与断线续传", "Managed Updates & Disconnect Resilience"),
    ul(["**升级策略**：支持 `auto`、`notify`、`off` 与维护窗口（如 `02:00-05:00`），新版本异常自动回滚。", "**Update Policy**: Choose `auto`, `notify`, or `off` with optional maintenance windows (e.g. `02:00-05:00`). Failed activations roll back automatically."], ["**断线恢复与结果补交**：本地维护运行账本（`runs.jsonl`），控制端重启或网络抖动不中断在途任务，恢复后先对账再补交。", "**Durable Result Sync**: Persists a local run ledger (`runs.jsonl`); control-plane restarts or brief drops never abort active runs and results reconcile on reconnect."]),
    h2("PodGents Desktop 桌面端", "PodGents Desktop"),
    p("Electron 桌面端（macOS / Linux）封装同一套 Web 工作台并直达登录与工作空间，同时提供本机能力：", "The Electron desktop app (macOS / Linux) loads the same Web workspace straight to sign-in or your workspace and adds native integrations:"),
    ul(["**内置本地运行时**：随包自带固定版本 Daemon、Pi、`agent-browser` 与 `agent-desktop`，与本机工具互不干扰。", "**Bundled Local Runtime**: Ships pinned Daemon, Pi, `agent-browser`, and `agent-desktop` binaries without conflicting with user-installed tools."], ["**系统原生通知**：`@` 提及、提权申请与告警通过 OS 横幅提醒，点击直达话题。", "**Native Notifications**: OS notification banners for `@mentions`, elevation requests, and alerts that deep-link straight to the topic."], ["**OS 权限桥接**：应用内统一检测与引导通知、辅助功能（Accessibility）和录屏权限。", "**OS Permissions Bridge**: Built-in status checks and System Settings shortcuts for Notifications, Accessibility, and Screen Recording."]),
  ]),

  doc("permissions", "security", "docs/ARCHITECTURE.md",
    ["角色、个人授权与单次提权", "Roles, Personal Grants & Single-Use Elevation"],
    ["权限始终跟随发起人而非创建者；细粒度权限点、应用授权与 15 分钟绑定提权卡片。", "Invoker-scoped permissions, custom roles, app grants, and scoped 15-minute single-use elevation cards."], [
    h2("核心安全原则：权限跟随使用人", "Core Rule: Permissions Follow the Invoker"),
    p("**公开 Agent 只共享使用资格，绝不共享创建者的权限或密钥。** Web UI、`podgents` CLI 与 Agent 运行令牌全部走同一套服务端三重交集鉴权：", "**Making an Agent public shares availability—never the creator's privileges or keys.** The Web UI, `podgents` CLI, and Agent run tokens all enforce the same server-side intersection:"),
    code("text", ["生效权限 = 发起人对该 Agent 的个人授权 ∩ 发起人的空间角色权限集 ∩ 发起人的应用授权", "Effective Access = Invoker's Personal Grant to Agent ∩ Invoker's Workspace Role ∩ Invoker's App Authorization"]),
    h2("空间角色与应用授权", "Workspace Roles & App Grants"),
    ul(["**内置角色**：`superadmin`（超管）、`admin`（管理员）、`member`（成员）。", "**Built-in Roles**: `superadmin`, `admin`, and `member`."], ["**自定义角色**：管理员按权限点组合创建成员级命名角色，精细划分研发、测试与运维操作面。", "**Custom Roles**: Admins define named member-level permission sets tailored to engineering, QA, or SRE workflows."], ["**应用授权**：构建、配置、发布、日志与终端统一按应用粒度授予，撤权立即生效。", "**App Authorization**: Build, config, deploy, log, and shell access to an app is governed uniformly by app-level grants."]),
    h2("单次提权（Single-Use Elevation）", "Single-Use Elevation"),
    ol(["Agent 发起未预授的高危操作（如 `app.release.deploy`）时，服务端返回 `elevation_required` 与唯一 `operation_id`，并在话题生成**单次提权卡片**。", "When an agent attempts a grantable high-impact action (like `app.release.deploy`), the server returns `elevation_required` with an `operation_id` and posts an inline **Elevation Card**."], ["卡片绑定操作类型、目标资源与参数摘要，默认有效期 **15 分钟**（`agent.elevation_ttl`）。", "The card binds the exact action, target, and parameter digest, expiring after **15 minutes** (`agent.elevation_ttl`)."], ["有权限的成员批准后仅放行这一次逻辑操作，不修改长期权限；参数变化或超时需重新申请。", "Approving unlocks that single logical operation without modifying standing grants; changing targets or parameters requires a fresh approval."]),
    h2("秘密保护与工作空间隔离", "Secret Vault & Workspace Isolation"),
    ul(["连接凭据、敏感变量与模型 API Key 均用 **AES-256 信封加密**（`PODGENTS_SECRET_ENCRYPTION_KEY`）存储，支持密钥轮换，只写不回显。", "Connections, secret env vars, and model API keys use **AES-256 envelope encryption** (`PODGENTS_SECRET_ENCRYPTION_KEY`) and are write-only—never echoed in chat, logs, or lists."], ["数据库与文件目录按 `workspace_id` 强制隔离，跨空间探测一律拒绝。", "Every database query and stored file is strictly scoped by `workspace_id`."]),
  ]),

  doc("delivery", "delivery", C,
    ["应用构建、配置快照与多集群发布", "Apps, Config Snapshots & Multi-Cluster Rollouts"],
    ["固定 Commit 构建、按环境版本化配置、跨环境 Diff 同步、滚动发布与快照回滚。", "Commit-pinned builds, versioned per-env configs, cross-env diff sync, rolling deploys, and snapshot rollbacks."], [
    h2("应用版本来源", "Container Image Versions"),
    ul(["**Git 仓库构建**：关联 Git 与镜像仓库连接，配置 Dockerfile 与上下文（支持 Monorepo），构建固定精确 Commit SHA。", "**Git Builds**: Connect workspace Git and container registry credentials, configure Dockerfile and context (including monorepos), and pin every build to an exact commit SHA."], ["**已有镜像接入**：直接选用已有镜像并解析不可变 Digest，避免可变 Tag 导致集群漂移。", "**Existing Images**: Reference a pre-built image; PodGents resolves its immutable digest so every target cluster runs identical bits."]),
    h2("环境配置版本与跨环境同步", "Per-Environment Config Versions & Diff Sync"),
    p("每个 `(应用, 环境)` 维护独立不可变配置时间线（镜像、端口、参数、规格、副本数、探针、目标集群、普通与敏感变量引用）：", "Each `(App, Environment)` pair keeps an immutable config timeline (image ref, ports, args, CPU/memory, replicas, probes, target clusters, plaintext vars, and encrypted secret refs):"),
    ul(["**保存与生效分离**：「仅保存」只追加待生效版本，界面清晰区分已保存草稿与线上实例版本。", "**Saved vs. Live**: Saving creates a new config version without touching running Pods; the UI clearly distinguishes saved drafts from live cluster state."], ["**跨环境配置同步**：预览增删改 Diff 并勾选复制项，默认不覆盖敏感引用、集群范围与入口。", "**Cross-Environment Sync**: Preview additions, changes, and deletions before copying selected settings—leaving secrets, cluster scopes, and ingress untouched by default."]),
    h2("多集群滚动发布与快照回滚", "Multi-Cluster Rollouts & Snapshot Rollbacks"),
    ul(["**串行保护与分项追踪**：同应用环境发布严格串行，逐集群追踪拉取、滚动健康与入口就绪状态。", "**Serialized & Per-Target Visibility**: Concurrent rollouts to the same app environment are serialized, with per-cluster progress for image pull, rollout health, and ingress readiness."], ["**只重试失败目标**：部分集群失败时沿用原快照仅重试失败目标，不重复变更已成功集群。", "**Retry Failed Targets Only**: Partial failures retry only failed clusters using the exact original snapshot."], ["**一键回滚**：任选历史发布复用当时**镜像 + 配置快照 + 敏感引用**直接发布，无需重新构建。", "**Snapshot Rollback**: Pick any historical release to re-apply its pinned **image + config snapshot + secret refs** without rebuilding."]),
  ]),

  doc("infrastructure", "delivery", "docs/ARCHITECTURE.md",
    ["集群、环境与免开端口 SSH", "Clusters, Environments & Zero-Port SSH"],
    ["纳管已有集群或引导自建、多集群环境与统一接入、走 HTTPS 的 WebSocket SSH 网关。", "Adopt or bootstrap Kubernetes clusters, configure HTTPS ingress, and shell into machines/Pods over WebSocket SSH."], [
    h2("Kubernetes 集群与环境", "Kubernetes Clusters & Environments"),
    ul(["**纳管已有集群**：提交 kubeconfig / 凭据校验后直接纳管 Kubernetes 1.27+，不重装节点、不干扰已有负载。", "**Adopt Existing Clusters**: Connect any Kubernetes 1.27+ cluster without reinstalling nodes or touching existing workloads."], ["**Linux 机器引导新建集群**：自动完成系统、端口与资源预检后引导建群，支持扩缩容与安全排空（Drain）。", "**Bootstrap on Linux Machines**: Select enrolled Linux hosts to preflight OS/ports/resources and bootstrap a cluster with safe joins and draining."], ["**环境与统一接入（Ingress）**：将集群组合为可复用环境（`staging`、`prod`），绑定域名、路径与 TLS 证书并独立观测 DNS、证书有效期与网关状态。", "**Environments & HTTPS Ingress**: Group clusters into reusable environments (`staging`, `prod`), bind domains/paths/TLS certs, and monitor DNS, cert expiry, and gateway sync independently."]),
    h2("免开端口的 WebSocket SSH 网关", "Zero-Port WebSocket SSH Gateway"),
    p("控制端在现有 HTTPS 端口提供 `/api/v1/shell/ssh`，无需额外防火墙规则或独立跳板机：", "The control plane exposes `/api/v1/shell/ssh` on its existing HTTPS listener—no bastion hosts or extra firewall rules:"),
    code("bash", `podgents ssh machine/build-01\npodgents ssh pod/prod/payments/payment-api-7d9b4 --container api`),
    ul(["**Ed25519 主机公钥固定**：复用现有 TLS 连接升级为 WebSocket 并校验网关身份。", "**Ed25519 Host Pinning**: Verifies gateway identity over your existing TLS endpoint."], ["**统一鉴权与审计**：复用空间角色与应用授权，记录发起人、目标与退出码，会话硬上限默认 8 小时（`ssh.session_ttl`）。", "**Unified Auth & Audit**: Enforces workspace roles and app grants, recording initiator, target, and exit status with an 8h default cap (`ssh.session_ttl`)."], ["**Web 终端**：浏览器内直接打开基于 xterm.js 的实时交互终端。", "**Integrated Web Terminal**: Open the same interactive xterm.js shell directly in the browser."]),
  ]),

  doc("observability", "delivery", C,
    ["控制台桌面、监控告警与统计", "Console Desktop, Monitoring, Alerting & Stats"],
    ["自定义小组件桌面、Prometheus 兼容指标采集与查询、告警规则、通知渠道及 Token 统计。", "Customizable widget Console, Prometheus-compatible metrics, alert rules, notification channels, and Token analytics."], [
    h2("控制台桌面（Console）", "Console Desktop"),
    p("**控制台**提供可自由排布的小组件工作台：将活跃话题、待审批提权、机器健康、最近发布与关键监控卡片拼在首屏，支持预设分区与自定义布局。", "The **Console** gives each member a customizable widget desktop—pin active topics, pending elevation approvals, fleet health, recent deployments, and live metric cards with preset layouts."),
    h2("监控、大盘与告警", "Monitoring, Dashboards & Alerting"),
    ul(["**采集配置与指标浏览器**：下发 Categraf 采集配置，使用类 PromQL 表达式实时查询曲线。", "**Collectors & Metric Explorer**: Push Categraf collector configs to enrolled machines and run PromQL-compatible queries directly."], ["**自定义大盘**：按空间、应用或环境追踪 Pod CPU/内存、Agent 成功率、错误率与队列深度。", "**Dashboards**: Track Pod CPU/memory, agent run success rates, error rates, and build/release health across apps and environments."], ["**告警规则、静默与通知渠道**：定义阈值与持续时间、临时静默（Silence）与 Webhook/邮件/空间内渠道，并可从告警一键拉起排查话题。", "**Alert Rules, Silences & Channels**: Configure threshold rules, temporary silences, and Webhook/SMTP/in-app channels—and jump straight from an incident into a triage topic."]),
    h2("协作与交付统计", "Token, Quota & Delivery Analytics"),
    ul(["**Token 与缓存口径**：输入、输出与缓存读写分列统计（不重复相加），支持按时间窗、项目、话题、Agent 与 CLI 筛选。", "**Accurate Token Accounting**: Separates input, output, and cache read/write tokens without double-counting; filter by timeframe, project, topic, agent, or CLI."], ["**模型额度治理**：官方/本地运行时支持按成员限额或空间共享池（日/周/月滚动窗口），超限平滑停止领单。", "**Workspace Model Quotas**: Cap official/local runtime usage per member or across a shared pool on rolling daily, weekly, or monthly windows."], ["**交付指标与导出**：按应用与环境查看发布次数、成功率、耗时与回滚次数，支持带时区与语言声明的 CSV 导出。", "**Delivery Metrics & CSV Export**: Inspect release counts, success rates, duration, and rollbacks with locale-aware CSV exports."]),
  ]),

  doc("self-hosting", "operations", "docs/SELF-HOSTING.md",
    ["自部署、反向代理与 ICP 配置", "Self-Hosting, Reverse Proxy & ICP Setup"],
    ["生产级 Docker Compose 部署、Nginx/Caddy 反代 WebSocket/SSE 规范、备份恢复与 ICP 备案展示。", "Production Docker Compose guide, Nginx/Caddy SSE & WebSocket proxy rules, backups, and ICP footer setup."], [
    h2("生产自部署拓扑", "Production Deployment"),
    p("推荐在 `deploy/self-hosted/` 运行 Docker Compose，前方由 Nginx 或 Caddy 终止 HTTPS：", "Run the official Docker Compose bundle in `deploy/self-hosted/` behind Nginx or Caddy for TLS termination:"),
    code("bash", `cp deploy/self-hosted/env.example deploy/self-hosted/.env\n./scripts/self-hosted.sh up\n./scripts/self-hosted.sh status`),
    h2("官网 ICP 备案配置", "ICP Filing Footer Configuration"),
    p("通过环境变量或 `controlplane.yaml` 配置官网底部备案号；留空自动隐藏：", "Configure an optional ICP filing notice via env vars or `controlplane.yaml` (omitted when empty):"),
    code("bash", `PODGENTS_SITE_ICP_NUMBER=浙ICP备2026000001号-1\nPODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/`),
    code("yaml", `site:\n  icp_number: "浙ICP备2026000001号-1"\n  icp_url: "https://beian.miit.gov.cn/"`),
    h2("反向代理（Nginx）关键规则", "Reverse Proxy Rules (Nginx)"),
    p("PodGents 使用 **SSE（事件流/日志）** 与 **WebSocket（SSH）**，反代需关闭缓冲并传递 Upgrade 头：", "PodGents relies on **SSE** and **WebSocket**; disable proxy buffering and forward Upgrade headers:"),
    code("nginx", `server {\n    listen 443 ssl http2;\n    server_name podgents.com;\n    client_max_body_size 64m;\n    location / {\n        proxy_pass http://127.0.0.1:8080;\n        proxy_http_version 1.1;\n        proxy_set_header Host $host;\n        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;\n        proxy_set_header X-Forwarded-Proto $scheme;\n        proxy_set_header Upgrade $http_upgrade;\n        proxy_set_header Connection $connection_upgrade;\n        proxy_buffering off;\n        proxy_cache off;\n        proxy_read_timeout 3600s;\n    }\n}`),
    quote("若反代已对 `application/json` 启用 gzip，设置 `PODGENTS_HTTP_COMPRESS=false` 避免双重压缩。", "If your reverse proxy already gzips `application/json`, set `PODGENTS_HTTP_COMPRESS=false` to avoid double compression."),
    h2("备份与升级", "Backups & Upgrades"),
    ul(["**一致性备份**：使用 `./scripts/self-hosted.sh backup` 同时备份 PostgreSQL 16 与 `/data` 卷。", "**Consistent Backups**: Back up both PostgreSQL 16 and the `/data` volume together with `./scripts/self-hosted.sh backup`."], ["**平滑升级**：更新 `.env` 中的 `PODGENTS_IMAGE` 后执行 `./scripts/self-hosted.sh up`，`migrate` 服务先执行向前迁移再重启控制端。", "**Upgrades**: Bump `PODGENTS_IMAGE` in `.env` and run `./scripts/self-hosted.sh up`; the `migrate` service applies SQL migrations first."]),
  ]),

  doc("configuration", "operations", "docs/CONFIGURATION.md",
    ["配置项与环境变量参考", "Configuration & Environment Variables"],
    ["控制端 YAML 与 PODGENTS_* 环境变量优先级及常用生产参数速查。", "Control-plane YAML keys, PODGENTS_* environment overrides, and production configuration reference."], [
    h2("配置优先级", "Precedence"),
    code("text", ["内置默认值 < YAML 配置文件 < 环境变量（PODGENTS_*）", "Built-in defaults < YAML config file < Environment variables (PODGENTS_*)"]),
    p("所有秘密（数据库密码、信封加密密钥、SMTP/OAuth 凭据、LLM API Key）仅通过环境变量注入，绝不写入仓库或接口响应。", "All secrets (database DSN, encryption key, SMTP/OAuth secrets, LLM API keys) are injected exclusively via environment variables and never exposed in API responses or logs."),
    h2("常用环境变量速查", "Essential Environment Variables"),
    tbl([["环境变量", "Variable"], ["对应 YAML 字段", "YAML Key"], ["说明", "Description"]], [
      ["`PODGENTS_PUBLIC_URL`", "`http.public_url`", ["对外访问地址，用于接入指令与 OAuth 回调", "External URL for onboarding commands and OAuth callbacks"]],
      ["`PODGENTS_HTTP_ADDR`", "`http.addr`", ["监听地址，默认 `:8080`", "HTTP listen address (default `:8080`)"]],
      ["`PODGENTS_HTTP_WEB_DIR`", "`http.web_dir`", ["Web 静态产物目录（镜像内为 `/app/web`）", "Built Web assets directory (`/app/web` in container)"]],
      ["`PODGENTS_SITE_ICP_NUMBER`", "`site.icp_number`", ["官网底部 ICP 备案号，留空不展示", "Optional ICP filing number shown in the website footer"]],
      ["`PODGENTS_SITE_ICP_URL`", "`site.icp_url`", ["备案查询链接，默认 `https://beian.miit.gov.cn/`", "Optional lookup URL for ICP notice (default `https://beian.miit.gov.cn/`)"]],
      ["`PODGENTS_DESKTOP_DOWNLOAD_URL`", "`desktop.download_url`", ["官网与工作台桌面端下载链接", "Desktop download URL advertised on site and workspace menu"]],
      ["`PODGENTS_DATABASE_URL`", "`database.url`", ["PostgreSQL 16 连接串（必填）", "PostgreSQL 16 connection string (required)"]],
      ["`PODGENTS_SECRET_ENCRYPTION_KEY`", "`secrets.encryption_key`", ["base64 编码 32 字节 AES-256 信封密钥（生产必填）", "Base64-encoded 32-byte AES-256 envelope key (required in production)"]],
      ["`PODGENTS_FILES_DIR`", "`storage.files_dir`", ["空间文件存储目录（镜像内为 `/data/files`）", "Workspace file directory (`/data/files` in container)"]],
      ["`PODGENTS_OFFICIAL_RUNTIME_ENABLED`", "`official_runtime.enabled`", ["是否启用内置官方 Pi 运行时（默认 `false`）", "Enable bundled Pi official runtime (default `false`)"]],
      ["`PODGENTS_OFFICIAL_RUNTIME_CAPACITY`", "`official_runtime.capacity`", ["官方运行时每空间并发数（默认 `1`）", "Concurrent runs per workspace for official runtime (default `1`)"]],
      ["`PODGENTS_AUTH_PROVIDERS`", "`auth.providers`", ["启用登录方式：`password,email,github,gitlab,google`", "Comma-separated login providers: `password,email,github,gitlab,google`"]],
      ["`PODGENTS_ALLOW_REGISTRATION`", "`auth.allow_registration`", ["是否开放自助注册；关闭后仅支持邀请加入", "Allow self-registration; when `false`, join by invitation only"]],
      ["`PODGENTS_AGENT_ELEVATION_TTL`", "`agent.elevation_ttl`", ["单次提权卡片有效期，默认 `15m`", "Lifetime of single-use elevation cards (default `15m`)"]],
      ["`PODGENTS_SSH_SESSION_TTL`", "`ssh.session_ttl`", ["终端会话最大时长，默认 `8h`", "Maximum shell session duration (default `8h`)"]],
      ["`PODGENTS_LOCALES`", "`i18n.locales`", ["实例开放语言，默认 `zh-CN,en`", "Enabled UI locales (default `zh-CN,en`)"]],
    ]),
    p("完整字段清单见仓库内 `docs/CONFIGURATION.md` 与 `deploy/self-hosted/controlplane.yaml`。", "See `docs/CONFIGURATION.md` and `deploy/self-hosted/controlplane.yaml` in the repository for every tunable limit and timeout."),
  ]),

  doc("cli", "operations", "cli/cmd/podgents/main.go",
    ["命令行（CLI）参考", "CLI Reference"],
    ["人与 Agent 共用同一个 podgents CLI 入口：登录配对、话题协作、发布运维与机器管理。", "Humans and agents share the same podgents CLI for pairing, topics, releases, SSH, and daemon management."], [
    h2("登录与环境配置", "Authentication & Config"),
    p("`podgents` CLI 通过浏览器一次性配对登录，凭据存于 `~/.config/podgents/cli.json`（权限 `0600`）：", "Pair the `podgents` CLI through your browser; credentials are saved in `~/.config/podgents/cli.json` (`0600`):"),
    code("bash", `podgents login --server https://podgents.com\npodgents config show\npodgents help --output json`),
    h2("高频命令速查", "Common Commands"),
    code("bash", `# Topics & messages\npodgents topic list\npodgents topic get <topic-id>\npodgents topic update <topic-id> --status in_progress\npodgents topic message post <topic-id> --body-file ./reply.md --attach ./screenshot.png\n\n# Files & releases (pass --operation-id after elevation approval)\npodgents file upload --file ./report.pdf\npodgents app list\npodgents app release deploy <app-id> --env prod --version <version-id> [--operation-id <op-id>]\n\n# Infrastructure, SSH & Daemon\npodgents infra machine list\npodgents ssh machine/build-01\npodgents ssh pod/prod/payments/payment-api-7d9b4 --container api\npodgents daemon enroll --server https://podgents.com --token <connect-token>\npodgents daemon status --output json\npodgents daemon tools --output json`),
    p("所有命令均支持 `--output json` 且与 Web 界面执行完全一致的服务端权限校验与审计记录。", "Every command supports `--output json` and enforces the exact same server-side permissions and audit trail as the Web UI."),
  ]),

  doc("licensing", "operations", "LICENSE",
    ["许可协议与商业授权", "License & Commercial Licensing"],
    ["Apache-2.0 + PodGents 自有附加协议说明：个人与组织内部免费使用边界、商用授权条件与 FAQ。", "Apache-2.0 + PodGents Additional Conditions: free personal/internal use, commercial authorization rules, and FAQ."], [
    h2("协议总览", "Overview"),
    p("PodGents 采用 **Apache License 2.0 + PodGents 自有附加协议**（Source-Available）发布（全文见仓库 `LICENSE`）：保留 Apache-2.0 版权/专利/免责条款，附加条款明确区分免费内部自用与商业授权边界，冲突时以附加条款为准。", "PodGents is licensed under **Apache License 2.0 with PodGents Additional Conditions** (see `LICENSE` in the repo root): incorporates standard Apache-2.0 terms while establishing a clear boundary between free personal/internal use and licensed commercial offerings."),
    h2("授权边界一览", "Usage Matrix"),
    tbl([["使用场景", "Scenario"], ["商业授权", "Commercial License?"], ["说明", "Notes"]], [
      [["个人学习、研究与个人项目自部署", "Personal study, research & projects"], ["不需要（免费）", "No (Free)"], ["可自由下载、修改源码并在个人环境运行", "Free to self-host, modify, and run for personal use"]],
      [["企业、团队、高校内部私有化部署", "Internal organizational deployment"], ["不需要（免费）", "No (Free)"], ["仅限组织内部使用，须保留版权与品牌标识", "Free for internal R&D and ops; copyright & brand notices must stay intact"]],
      [["对外提供托管或公有云 SaaS 服务", "Hosted, managed, or multi-tenant SaaS"], ["需要书面授权", "Yes"], ["严禁未经授权对外运营多租户或付费云服务", "Prohibited without a separate written Commercial License"]],
      [["商业软件集成、OEM 贴牌或付费交付", "Commercial bundling, OEM, or paid delivery"], ["需要书面授权", "Yes"], ["打包进商业产品转售或向外部客户收费交付需授权", "Selling or delivering PodGents to external customers requires authorization"]],
      [["移除或修改控制台品牌 Logo 与声明", "Removing or altering branding/notices"], ["需要书面授权", "Yes"], ["未获授权不得抹去或篡改源码、CLI 与界面版权标识", "White-labeling requires written commercial authorization"]],
    ]),
    h2("常见问题（FAQ）", "Frequently Asked Questions"),
    faq(["企业内部多部门共用一套实例是否允许？", "Can our company run one shared instance across internal departments?"], ["允许。只要所有使用者均为贵司及关联实体内部成员，不向外部第三方收费或开放注册，即属于“组织内部使用”，无需商业授权。", "Yes. As long as access is restricted to your organization's internal staff and workflows without offering services to external third parties, it is covered under free Internal Organizational Use."]),
    faq(["内部使用能否修改源码？", "Can we modify the source code for internal use?"], ["可以。可针对内部研发流程修改代码或编写插件，但必须保留原有版权声明与界面品牌标识。", "Yes. Internal customization and extension are permitted, provided all PodGents copyright notices, trademarks, and UI branding remain intact."]),
    faq(["如何申请商业授权？", "How do we obtain a Commercial License?"], ["请将贵司名称、业务场景与预计规模发送至 [info@podgents.com](mailto:info@podgents.com)，我们将在 7 个工作日内回复。", "Email [info@podgents.com](mailto:info@podgents.com) with your organization name, intended commercial use case, and scale. We respond within 7 business days."]),
  ]),
];
