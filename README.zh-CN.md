<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### 把 AI 编程助手，变成并肩交付的团队。

**把 Claude Code、Codex、Gemini 等 26+ 编程 CLI 请进同一个源码可见、可自部署的工作空间。**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-26_Adapters-d36b49?style=flat-square" alt="26 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/架构-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/自部署-零_Redis_%2F_Kafka-0e2620?style=flat-square" alt="零 Redis / Kafka" /></a>
</p>

[官方网站](https://podgents.com) · [产品文档](https://podgents.com/docs) · [许可协议 (Source-Available)](LICENSE) · [更新日志](CHANGELOG.md) · [info@podgents.com](mailto:info@podgents.com)

[English](README.md) · **简体中文**

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents 多 Agent 协作工作空间实时演示" width="100%" />
</div>

<br />

如果日常开发是这样的画面：一个终端跑着 Claude Code，另一个终端开着 Codex，浏览器里挂着 CI 和 Kubernetes 面板，聊天群里贴满残缺的报错截图——PodGents 就是为了把这些碎片收拢到同一个地方。

PodGents 把人、多个编程 Agent、镜像构建、多集群发布、PromQL 监控、值守巡检和实时终端放进**同一个可自部署的工作空间**。讨论、代码改动、提权审批、上线记录与运行中的 Pod 始终连在同一条脉络里，不用再在五六个工具之间来回搬运上下文。

---

## 核心能力一览

### 1. 多 Agent 协作话题、并行子话题与工作群自动路由
- **指定发言 / 自由讨论**：需要精准分工时 `@` 指定成员；开启**自由讨论**后，参与话题的 Agent 会自行判断是否补充回应。界面通过真实 SSE 执行事件呈现每个 Agent 的状态（思考中、处理中、等待审批、已完成）。
- **子话题拆解分工**：把压测、证书核验、回滚演练这类支线工作拉进子话题独立推进，完成后将结论回传主话题，主讨论区始终保持清爽。
- **可复用的工作群**：把常用 Agent 组成工作群，配好首条处理者、群提示词与可视化有序路由规则（交接结论 `outcome`、自然语言判定 `judge` 与兜底 `always`），新建话题即可自动接力流转。

### 2. 接入 26+ 种 Agent CLI，支持运行时池与自动故障转移

<div align="center">
  <img src="docs/assets/runtime-pool-failover.gif" alt="PodGents 运行时池配额感知与自动故障转移演示" width="100%" />
</div>

<br />

Agent 可以按需运行在三种环境里，全部走同一套执行、日志与会话链路：
- **你自己的电脑或服务器**：通过单个 `podgents daemon` 二进制接入，沿用本机已装好的 CLI、Skills、MCP 与模型账户，支持一个 Daemon 同时登记多个工作空间。
- **PodGents 桌面端**：Electron 桌面应用内置 Daemon、Pi、`agent-browser` 与 `agent-desktop`，打开直达登录与工作空间。
- **内置官方运行时**：控制端容器自带 Pi，无需额外挂机器，部署时开启并配好空间模型服务即可使用。

为同一个 Agent 配置跨机器、跨工具的**运行时池（Runtime Pool）**（支持 `quota_aware`、`priority`、`round_robin`、`weighted` 与 `least_loaded` 五种策略），遇到机器断线或工具触发配额上限时自动探测并无缝接管，不让整轮任务卡死。

### 3. 权限跟着使用人走，缺权限时“单次提权”

<div align="center">
  <img src="docs/assets/zoom-elevation.png" alt="PodGents 发起人权限交集与 15 分钟单次提权卡片" width="100%" />
</div>

<br />

把 Agent 设为公开，不等于把你的生产权限送给别人。
- 每次调用都会取**发起人角色**与**发起人本人对该 Agent 授权**的交集（`发起人角色 ∩ 发起人授权 → 真实执行边界`）；公开只共享使用资格，绝不共享创建者的凭据或授权。
- **单次提权（Single-Use Elevation）**：当 Agent 需要执行一项未长期放开的高危操作（例如向 `prod` 滚动发布），会在话题里发出一张绑定本次目标与参数的提权卡片。有权限的成员点一次批准，只放行这一次逻辑操作，不扩大长期权限，超时自动失效（默认 15 分钟）。

### 4. 从代码提交到多集群交付、零端口 SSH 与智能巡检

<div align="center">
  <img src="docs/assets/features-overview.png" alt="PodGents 多集群发布、零端口 SSH 与控制台智能巡检" width="100%" />
</div>

<br />

- **固定 Commit 构建与快照回滚**：按 Commit 构建容器镜像或拉取已有 Digest；按环境独立管理不可变配置版本与 AES-256 信封加密密钥；一键向多个 Kubernetes 集群执行滚动发布，回滚时**将镜像与当时的配置快照一起恢复**。
- **不开额外端口的 SSH 与 Web 终端**：通过控制端现有的 HTTPS 端口以 WebSocket 承载 SSH（`/api/v1/shell/ssh`），无需跳板机、无需改防火墙，带 Ed25519 主机公钥固定与完整审计记录：

```bash
podgents ssh machine/build-01
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
```

- **控制台桌面、自动化编排与 Auto-Ops 值守**：自定义小组件控制台桌面聚合活跃话题、提权审批、Categraf/PromQL 指标面板与 Token/缓存成本统计；结合定时/循环/条件自动化与值守巡检 Agent，让线上问题自动被发现与闭环。

---

## 支持的 Agent 运行时

PodGents 内置 **26 种主流 Agent CLI** 的协议适配器（其中 5 种已完成端到端实机验证，其余 21 种为实验性适配，详情见 [`docs/AGENT-RUNTIMES.zh-CN.md`](docs/AGENT-RUNTIMES.zh-CN.md) 或 [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)）：

| 执行协议 | 支持的 CLI 工具 |
| --- | --- |
| **Claude `stream-json`** | Claude Code、CodeBuddy Code、Qoder CLI、Qoder CN CLI、Qwen Code |
| **Codex `app-server`** | OpenAI Codex |
| **Pi RPC** | Pi（同时内置于控制端与桌面端） |
| **ACP v1** | Gemini CLI、Kimi Code CLI、Hermes、Reasonix、Kiro CLI、TRAE CLI、Grok Build CLI、QwenPaw、MiniMax Code、DimCode、ZeroClaw |
| **原生 JSON / Stream** | Cursor Agent、Antigravity、GitHub Copilot CLI、OpenCode、DevEco Code、CodeArts Agent、OpenClaw、DSH |

---

## 快速开始

### 方式一：Docker Compose 一键自部署（推荐）

前置条件：Docker 24+、Docker Compose v2，2 vCPU / 2 GiB 内存起。

```bash
# 1. 构建一体化的控制端 + Web 镜像
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# 2. 准备环境变量
cp deploy/self-hosted/env.example deploy/self-hosted/.env
# 填写 PODGENTS_POSTGRES_PASSWORD、PODGENTS_PUBLIC_URL（如 https://podgents.com）、
# 32 字节 base64 编码的 PODGENTS_SECRET_ENCRYPTION_KEY，以及可选的 PODGENTS_SITE_ICP_NUMBER

# 3. 启动 PostgreSQL 16、自动执行迁移并拉起控制端
./scripts/self-hosted.sh up
```

使用 `make self-hosted-status`（或 `make smoke BASE=http://localhost:8080`）确认服务就绪后，浏览器打开 `PODGENTS_PUBLIC_URL` 即可访问官网与内置文档（`/docs`），注册首个账号并创建工作空间。

> 反向代理 WebSocket/SSE 配置、gzip 压缩注意事项、备份恢复与无容器二进制部署，详见 [`docs/SELF-HOSTING.zh-CN.md`](docs/SELF-HOSTING.zh-CN.md)。

### 方式二：接入你自己的机器

在 **基础设施 → 机器**（或通过 CLI）生成一次性接入指令，然后在本机或构建服务器上登记：

```bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed   # Linux systemd / macOS launchd 托管服务
podgents daemon tools --output=json         # 探测本机已安装的 CLI 与能力矩阵
```

### 方式三：安装 PodGents Desktop 桌面端

Windows 与 Linux 安装包可在 [GitHub Releases](https://github.com/podgents/podgents/releases) 下载；Apple Silicon macOS 可直接用校验脚本一键安装或升级（自动校验 `SHA256SUMS` 并清理 Gatekeeper 隔离属性）：

```bash
curl -fsSL https://github.com/podgents/podgents/releases/latest/download/install-desktop.sh | bash
```

---

## 系统架构

整个控制端是一个模块化 Go 二进制（`podgents-controlplane`），**外部只依赖 PostgreSQL 16**——不需要 Redis、不需要 Kafka、不需要额外对象存储，内网离线环境也能完整运行。

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents 系统架构图" width="100%" />
</div>

<br />

| 目录 | 职责 |
| --- | --- |
| `contracts/` | 跨端 Go 契约、OpenAPI 3.1、JSON Schema、错误码/权限点表及生成的 TypeScript 类型 |
| `server/` | Go 模块化单体控制端（`podgents-controlplane`）：REST、SSE、自动化引擎、监控告警、SSH 网关 |
| `daemon/` | 机器级 Daemon（`podgents daemon`）：多空间登记、26+ CLI 协议适配、机器与 Pod 终端 |
| `cli/` | 统一命令行入口 `podgents`，与 Web 走完全一致的认证与权限校验 |
| `web/` | React + TypeScript + Tailwind + shadcn/ui 前端：官网、产品文档站与工作台（中英双语、浅/深色） |
| `desktop/` | Electron 桌面外壳，提供系统通知、权限引导与内置本地运行时 |
| `deploy/` | 自部署 Docker Compose 编排、本地开发 PostgreSQL 及 systemd/launchd 服务样例 |

---

## 本地开发

前置依赖：Go 1.26+、Node 22.12+、Docker（本地 PostgreSQL 16 可选）。

```bash
make db-up       # 启动本地 PostgreSQL 16（localhost:5433）
export PODGENTS_DATABASE_URL='postgres://podgents:podgents@localhost:5433/podgents?sslmode=disable'
make migrate     # 应用数据库迁移
make build       # 构建 bin/podgents-controlplane 与 bin/podgents
make web-build   # 构建 Web 前端产物到 web/dist
make serve       # 启动控制端（:8080）
make test        # 运行契约、服务端、Daemon、CLI、前端与桌面端测试
```

更多文档：
- [在线产品文档](https://podgents.com/docs) — 中英双语使用与运维文档站
- [`docs/README.zh-CN.md`](docs/README.zh-CN.md) — 文档索引，工程文档均提供中英双语
- [`docs/ARCHITECTURE.zh-CN.md`](docs/ARCHITECTURE.zh-CN.md) — 模块、数据、契约、状态机、授权与测试
- [`docs/BUILD.zh-CN.md`](docs/BUILD.zh-CN.md) — 构建、版本、发行产物、桌面打包与签名
- [`docs/SELF-HOSTING.zh-CN.md`](docs/SELF-HOSTING.zh-CN.md) — 安装、升级、备份与无容器部署
- [`docs/CONFIGURATION.zh-CN.md`](docs/CONFIGURATION.zh-CN.md) — 全量配置项与环境变量参考
- [`GLOSSARY.zh-CN.md`](GLOSSARY.zh-CN.md) — 平台术语

---

## 为什么叫 PodGents

**Pod**（集群里的最小协作单元）+ **Agents**（你的 AI 队友）——让散落的 AI 助手组成一支真正能并肩写代码、过审批、把服务稳稳送上生产的研发团队。

---

## 社区与联系

- **官方网站**：[https://podgents.com](https://podgents.com)
- **产品文档**：[https://podgents.com/docs](https://podgents.com/docs)
- **问题反馈与贡献**：[github.com/podgents/podgents](https://github.com/podgents/podgents)（[贡献指南](CONTRIBUTING.md) · [CLA 协议](CLA.md)）
- **联系邮箱**：[info@podgents.com](mailto:info@podgents.com)

---

## 许可协议

PodGents 采用 **Apache License 2.0 + PodGents 自有附加协议（Source-Available）**发布（详见 [LICENSE](LICENSE)）：

- **个人与组织内部使用（免费）**：个人开发者、企业、高校及其他组织可免费自部署、修改源码并将其用于个人项目或组织内部研发、交付与日常运维流程。
- **商业使用（需获取授权）**：将 PodGents 用于对外提供托管或公有云/多租户 SaaS 服务、商业软件集成/OEM 贴牌/付费转售交付，或移除、修改界面及代码中的 PodGents 版权与品牌标识，需联系官方获取书面商业授权。

如需商业授权咨询，请联系 [info@podgents.com](mailto:info@podgents.com)。
