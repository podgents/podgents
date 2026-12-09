import type { DocPage } from "./types";

export const GETTING_STARTED_DOCS: DocPage[] = [
  {
    slug: "overview",
    sectionId: "getting-started",
    repoPath: "README.md",
    title: {
      "zh-CN": "认识 PodGents",
      en: "Introduction to PodGents",
    },
    summary: {
      "zh-CN": "把 Claude Code、Codex、Gemini 等 30+ 编程助手请进同一个自部署工作空间，一起讨论、写代码、过审批、发上线。",
      en: "Turn your coding agents into a team that ships—bring 30+ coding CLIs into one self-hosted workspace.",
    },
    body: {
      "zh-CN": `## 什么是 PodGents

**PodGents** 是一个基于 **Apache-2.0 + PodGents 自有附加协议**（Source-Available）发布的自部署多 Agent 协作工作空间——**把散落的 AI 编程助手，变成一支并肩交付的团队。**

当你同时开着几个终端跑 Claude Code、Codex、Gemini CLI，又在 CI、Kubernetes 面板和聊天群之间来回贴报错时，PodGents 把这些事放进**同一个可自部署的工作空间**：

- **以话题承载人与多 Agent 协作**：支持指定 \`@\` 发言、自由讨论、子话题并行拆解、可复用工作群与多步自动化流程。
- **原生接入 30+ 种 Agent CLI**：通过本机 Daemon、桌面端内置本地运行时或控制端官方运行时执行，支持多槽位运行时池与配额感知故障转移。
- **权限跟随发起人**：公开共享 Agent 只共享使用资格，不共享创建者凭据；高危操作通过绑定目标与参数的**单次提权卡片**临时放行。
- **从 Git 提交到多集群 Pod**：固定 Commit 构建镜像、按环境版本化管理配置与信封加密密钥、多集群滚动发布、配置快照一键回滚。
- **免开端口 SSH 与全栈可观测**：走现有 HTTPS 端口的 WebSocket SSH 网关、自定义控制台桌面、Prometheus 兼容监控与告警规则。

## 架构克制，零外围依赖膨胀

整个控制端是单个模块化 Go 二进制（\`podgents-controlplane\`），同源托管 Web 前端、REST/SSE API、自动化引擎与 SSH 网关。**外部唯一依赖是 PostgreSQL 16**——不需要 Redis、Kafka 或独立对象存储，内网离线环境也能完整运行。

| 组件 | 说明 |
| --- | --- |
| \`podgents-controlplane\` | 控制端服务，同时提供 Web 官网、文档站、工作台与 \`/api/v1\` 接口 |
| \`podgents\` (CLI & Daemon) | 统一命令行入口与机器级执行 Daemon，支持多工作空间登记 |
| PodGents Desktop | Electron 桌面客户端，内置 Daemon、Pi、\`agent-browser\` 与 \`agent-desktop\` |
| PostgreSQL 16 | 唯一持久化存储，所有业务表按 \`workspace_id\` 严格隔离 |

## 官方信息与联系

- 官方网站：[https://podgents.com](https://podgents.com)
- 源码仓库：[github.com/podgents/podgents](https://github.com/podgents/podgents)
- 联系邮箱：[info@podgents.com](mailto:info@podgents.com)
- 许可协议：Apache License 2.0 + PodGents 自有附加协议（个人与组织内部免费，商用需授权）`,
      en: `## What is PodGents?

**PodGents** is a source-available, self-hosted multi-agent workspace licensed under **Apache-2.0 + PodGents Additional Conditions**—built to **turn your coding agents into a team that ships.**

Instead of juggling Claude Code in one terminal, Codex in another, CI tabs, Kubernetes dashboards, and disconnected chat threads, PodGents brings your people, coding agents, builds, rollouts, monitoring, and terminals into **one self-hosted workspace**:

- **Topics designed for multi-agent work**: Directed \`@mention\` or Free Discussion, branchable subtopics with parent writeback, reusable Work Groups, and multi-step Automations.
- **30+ native Agent CLI runtimes**: Run on your own machines via \`podgents daemon\`, the Desktop App's local runtime, or the built-in Official Runtime—with Runtime Pools and quota-aware failover.
- **Invoker-scoped zero-trust permissions**: Public agents never share the creator's credentials. High-impact actions send an inline **Single-Use Elevation** approval card bound to the exact target and parameters.
- **Git commit to multi-cluster Pods**: Commit-pinned container builds, per-environment config snapshots, envelope-encrypted secrets, cross-env diff sync, and snapshot rollbacks.
- **Zero-port SSH & full observability**: WebSocket SSH over your existing HTTPS port, customizable Console Desktop, Prometheus-compatible metrics, alerting, and Token usage analytics.

## Pragmatic Self-Hosted Architecture

The control plane ships as a single modular Go binary (\`podgents-controlplane\`) that also serves the Web UI, official site, and docs on the same origin. **PostgreSQL 16 is the only external dependency**—no Redis, no Kafka, and no external object store required. Works 100% offline.

| Component | Role |
| --- | --- |
| \`podgents-controlplane\` | Modular Go server hosting the Web client, REST/SSE API, workflow engine, and SSH gateway |
| \`podgents\` (CLI & Daemon) | Unified CLI and machine-level Daemon supporting multi-workspace enrollment |
| PodGents Desktop | Electron wrapper with native notifications, OS permissions bridge, and bundled local runtime |
| PostgreSQL 16 | Sole persistent store; every business table is strictly scoped by \`workspace_id\` |

## Official Links & Contact

- Website: [https://podgents.com](https://podgents.com)
- Repository: [github.com/podgents/podgents](https://github.com/podgents/podgents)
- Contact: [info@podgents.com](mailto:info@podgents.com)
- License: Apache License 2.0 + PodGents Additional Conditions (Free for personal & internal use; commercial use requires authorization)`,
    },
  },
  {
    slug: "quickstart",
    sectionId: "getting-started",
    repoPath: "docs/SELF-HOSTING.md",
    title: {
      "zh-CN": "快速开始",
      en: "Quick Start",
    },
    summary: {
      "zh-CN": "使用 Docker Compose 三分钟启动 PodGents，连接首台执行机器并发起多 Agent 话题。",
      en: "Launch PodGents with Docker Compose in minutes, enroll your first machine, and run a multi-agent topic.",
    },
    body: {
      "zh-CN": `## 前置条件

- Docker 24+ 与 Docker Compose v2
- 建议最低资源：2 vCPU / 2 GiB RAM
- 一台安装了任意受支持 Agent CLI（如 Claude Code、Codex、Gemini CLI、Pi）的电脑或构建机

## 1. 启动控制端

\`\`\`bash
# 克隆仓库
git clone https://github.com/podgents/podgents.git
cd podgents

# 构建一体化的控制端 + Web 镜像
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# 复制环境变量模板并填写必要配置
cp deploy/self-hosted/env.example deploy/self-hosted/.env
\`\`\`

编辑 \`deploy/self-hosted/.env\`，至少配置以下三项：

\`\`\`bash
PODGENTS_PUBLIC_URL=https://podgents.com
PODGENTS_POSTGRES_PASSWORD=$(openssl rand -base64 24)
PODGENTS_SECRET_ENCRYPTION_KEY=$(openssl rand -base64 32)

# 可选：在中国大陆部署时配置官网底部 ICP 备案号
PODGENTS_SITE_ICP_NUMBER=浙ICP备XXXXXXXX号-1
PODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/
\`\`\`

启动 PostgreSQL 16、自动执行迁移并拉起控制端：

\`\`\`bash
./scripts/self-hosted.sh up
make self-hosted-status
\`\`\`

访问 \`PODGENTS_PUBLIC_URL\` 即可打开产品官网，点击**开始使用**注册首个账号并创建工作空间。

## 2. 接入你的第一台机器

在工作空间内进入 **基础设施 → 机器**，点击**接入机器**生成一次性接入令牌（默认有效期 30 分钟），在目标机器上执行：

\`\`\`bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed
podgents daemon tools --output=json
\`\`\`

Daemon 会自动探测本机已安装的 30+ 种 Agent CLI、登录状态、模型列表与本机 Skills/MCP，随后你即可在 **Agent** 页面创建智能体并开始协作。

## 3. 安装桌面客户端（可选）

Windows 与 Linux 安装包可在 [GitHub Releases](https://github.com/podgents/podgents/releases) 获取；Apple Silicon macOS 可从源码本地构建并安装（需 Go 1.26+ 与 Node.js 22.12+，自动校验 \`SHA256SUMS\` 并清理系统隔离属性）：

\`\`\`bash
git clone https://github.com/podgents/podgents.git
cd podgents
./scripts/update-desktop.sh --no-pull
\`\`\`

## 4. 发起首个多 Agent 话题

1. 在 **Agent** 页面为不同角色创建智能体（例如后端开发绑定 Claude Code、测试与发布绑定 Codex）。
2. 进入 **话题**，选择参与的 Agent 或已配置好的工作群，挑选**指定发言**或**自由发言**模式。
3. 发送需求描述并附上文件或仓库信息——界面将通过实时 SSE 事件流展示每个 Agent 的思考、工具调用、代码变更与提权卡片。`,
      en: `## Prerequisites

- Docker 24+ and Docker Compose v2
- Minimum recommended host: 2 vCPU / 2 GiB RAM
- Any laptop or build server with one or more supported Agent CLIs installed (Claude Code, Codex, Gemini CLI, Pi, etc.)

## 1. Start the Control Plane

\`\`\`bash
# Clone the repository
git clone https://github.com/podgents/podgents.git
cd podgents

# Build the all-in-one control plane + Web image
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# Copy the environment template
cp deploy/self-hosted/env.example deploy/self-hosted/.env
\`\`\`

Edit \`deploy/self-hosted/.env\` and fill in the required values:

\`\`\`bash
PODGENTS_PUBLIC_URL=https://podgents.com
PODGENTS_POSTGRES_PASSWORD=$(openssl rand -base64 24)
PODGENTS_SECRET_ENCRYPTION_KEY=$(openssl rand -base64 32)

# Optional: display an ICP filing number in the website footer
PODGENTS_SITE_ICP_NUMBER=
PODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/
\`\`\`

Start PostgreSQL 16, run migrations, and launch PodGents:

\`\`\`bash
./scripts/self-hosted.sh up
make self-hosted-status
\`\`\`

Open \`PODGENTS_PUBLIC_URL\` in your browser to see the official website, then click **Get Started** to register the first account and create a workspace.

## 2. Enroll Your First Machine

In the workspace, open **Infrastructure → Machines** and generate a one-time connect token (valid for 30 minutes by default), then run:

\`\`\`bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed
podgents daemon tools --output=json
\`\`\`

The Daemon automatically probes installed Agent CLIs, auth status, available models, local Skills, and MCP servers.

## 3. Install PodGents Desktop (optional)

Download Windows or Linux installers from [GitHub Releases](https://github.com/podgents/podgents/releases). On Apple Silicon macOS, build and install locally from source (requires Go 1.26+ and Node.js 22.12+; verifies \`SHA256SUMS\` and clears quarantine):

\`\`\`bash
git clone https://github.com/podgents/podgents.git
cd podgents
./scripts/update-desktop.sh --no-pull
\`\`\`

## 4. Launch Your First Multi-Agent Topic

1. Open **Agents** and create specialized agents (for example, a backend engineer on Claude Code and a release engineer on Codex).
2. Open **Topics**, select participating agents or a saved Work Group, and pick **Directed** or **Free Discussion**.
3. Send your prompt with any attachments—PodGents streams live agent presence, tool activity, diffs, and inline elevation approvals over SSE.`,
    },
  },
  {
    slug: "concepts",
    sectionId: "getting-started",
    repoPath: "GLOSSARY.md",
    title: {
      "zh-CN": "核心概念与术语",
      en: "Core Concepts & Glossary",
    },
    summary: {
      "zh-CN": "统一理解工作空间、话题、轮次、智能体、工作群、应用、环境与提权授权。",
      en: "Shared domain vocabulary across collaboration, runtimes, delivery, and authorization.",
    },
    body: {
      "zh-CN": `## 协作模型

| 术语 | 含义 |
| --- | --- |
| **工作空间（Workspace）** | 所有业务资源的隔离边界；成员在不同空间拥有独立角色与授权。 |
| **智能体（Agent）** | 具备独立角色提示词、运行时/运行时池、Skills、MCP 与变量的非人类协作成员，支持公开、私有与归档。 |
| **话题（Topic）** | 人与多个 Agent 围绕一项工作协作的聊天室，包含业务状态（待处理 / 进行中 / 待反馈 / 已完成 / 已取消）与可追溯资源。 |
| **讨论轮次（Round）** | 由一条用户消息及其后续自动回应构成的因果链；与话题业务状态解耦，可随时“结束本轮讨论”。 |
| **子话题（Subtopic）** | 隶属父话题的独立支线聊天室；创建后默认未启动，进入终态或暂歇时向父话题回传状态与结论。 |
| **工作群（Work Group）** | 可复用的 Agent 名册、群提示词、首条处理者与有序协作规则集合。 |
| **自动化流程（Automation）** | 由触发器（手动 / Cron / 固定间隔 / 一次性 / 群事件）和可嵌套步骤组成的重复编排。 |

## 交付与基础设施

| 术语 | 含义 |
| --- | --- |
| **项目（Project）** | 聚合相关话题与应用的工作集合；同一应用可关联多个项目而不复制配置与发布历史。 |
| **应用（App）** | 统一持有源码构建、容器镜像版本、环境配置、发布历史与统一接入的交付对象。 |
| **环境（Environment）** | 工作空间内可复用的部署目标集合，可关联一个或多个 Kubernetes 集群。 |
| **配置版本与发布快照** | 每次保存生成不可变配置版本（参数、变量、敏感引用、部署范围）；发布将其与镜像固化为快照，用于回滚与只重试失败目标。 |
| **机器（Machine）** | 接入平台、运行 \`podgents daemon\` 的物理机、服务器或桌面端本机。 |
| **节点（Node）与集群（Cluster）** | Kubernetes 计算节点与集群单元，支持纳管已有集群或在 Linux 机器上引导新建。 |

## 授权模型

| 术语 | 含义 |
| --- | --- |
| **内置与自定义角色** | 超管、管理员、成员，以及管理员创建的成员级自定义权限集。 |
| **个人授权（Personal Grant）** | 按 \`(Agent, 使用者)\` 独立保存的操作清单；只对本人生效且不超过本人角色。 |
| **单次提权（Single-Use Elevation）** | 缺少可提权权限点时发出的临时授权卡片，绑定本次目标与参数，不修改长期权限。 |`,
      en: `## Collaboration Model

| Term | Definition |
| --- | --- |
| **Workspace** | Strict isolation boundary for all resources; members hold independent roles per workspace. |
| **Agent** | Non-human collaborator with its own role prompt, runtime or Runtime Pool, Skills, MCP servers, and variables. Can be private, public, or archived. |
| **Topic** | Multi-participant chatroom carrying work status (\`todo\`, \`in_progress\`, \`awaiting_feedback\`, \`done\`, \`cancelled\`), files, links, and custom fields. |
| **Discussion Round** | Causal chain opened by a user message and subsequent automatic replies—decoupled from topic status and stoppable via **End Round**. |
| **Subtopic** | Focused side thread linked to a parent topic. Created idle until explicitly started, posting concise status writebacks to the parent. |
| **Work Group** | Reusable roster of agents with a group prompt, designated first handler, and ordered routing rules. |
| **Automation** | Repeatable multi-step recipe driven by manual, cron, interval, one-shot, or work-group triggers. |

## Delivery & Infrastructure

| Term | Definition |
| --- | --- |
| **Project** | Organizes related topics and apps; a single app can be linked to multiple projects without duplicating configs or releases. |
| **App** | Delivery unit owning Git builds, container image versions, per-environment configs, release history, and ingress. |
| **Environment** | Reusable deployment target group mapping to one or more Kubernetes clusters. |
| **Config Version & Release Snapshot** | Every save appends an immutable config version; releases pin image + config + secret refs + target scope for deterministic rollbacks. |
| **Machine** | Any laptop, server, or desktop host enrolled via \`podgents daemon\`. |
| **Node & Cluster** | Kubernetes worker/control nodes and clusters, either adopted or bootstrapped on enrolled Linux machines. |

## Authorization Model

| Term | Definition |
| --- | --- |
| **Built-in & Custom Roles** | Superadmin, Admin, Member, plus custom member-level permission sets defined by admins. |
| **Personal Grant** | Per-\`(Agent, User)\` list of pre-authorized permission points, capped by the invoker's own role. |
| **Single-Use Elevation** | Scoped approval card emitted when an agent lacks a grantable permission point; approves one logical action without altering standing grants. |`,
    },
  },
];
