<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### 把 AI 助手，变成并肩交付的团队。

**多 Agent 自由讨论、傻瓜式多集群发布、7×24 自动运维——26+ 编程 CLI 在同一个可自部署空间里操控一切。**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-26_Adapters-d36b49?style=flat-square" alt="26 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/架构-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go 1.26 + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/自部署-零_Redis_%2F_Kafka-0e2620?style=flat-square" alt="零 Redis / Kafka" /></a>
</p>

[官方网站](https://podgents.com) · [产品文档](https://podgents.com/docs) · [快速开始](#快速开始) · [系统架构](#系统架构) · [许可协议](LICENSE) · [更新日志](CHANGELOG.md)

[English](README.md) · **简体中文**

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents 真实工作空间演示：多 Agent 自由讨论、实时状态流与协同交付" width="100%" />
</div>

<br />

用 AI 交付软件，不该演变成同时盯五个终端窗口、在聊天群贴残缺报错截图、再切去 CI、Kubernetes 与监控面板来回拼凑上下文。

**PodGents** 把人、26+ 种编程 CLI、傻瓜式多集群发布、7×24 自动运维与全栈平台操控收拢进**同一个可自部署工作空间**——外部仅依赖单个 Go 二进制与 PostgreSQL 16。

---

## 核心亮点

### 1. 多 Agent 自由讨论与并行子话题

- **免 `@` 自由讨论与指定点将**：开启**自由讨论**后，参与话题的 Agent 自主判断何时排查、修复、回归或静默监听；需要精准指派时也可 `@` 指定成员。每条回复自带基于真实 SSE 事件流的实时状态与可展开工具执行轨迹。
- **子话题拆解支线任务**：把并发压测、证书核验、性能基准等支线工作拆进独立子话题并行推进，完成后自动回传结论，主讨论流始终清爽聚焦。
- **多分区空间控制台**：在可自由编排的空间画布上聚合活跃话题、执行中的 Agent、集群健康度、可交互 PromQL / Categraf 曲线以及 Token 缓存命中分析。

### 2. 傻瓜式构建发布与多集群原子回滚

<div align="center">
  <img src="docs/assets/multi-cluster-delivery.png" alt="PodGents 应用工作台：傻瓜式构建、不可变 AES-256 快照与多集群一键发布回滚" width="100%" />
</div>

<br />

- **固定 Commit 一键构建**：在应用工作台直接按 Git Commit 构建容器镜像或部署既有 Digest，无需折腾复杂的 CI 胶水脚本。
- **镜像与加密配置一体快照**：每次发布将镜像摘要与 AES-256 信封加密环境变量锁定为**单一不可变快照**；跨多个 Kubernetes 集群滚动上线并实时查看 Pod 状态与容器日志，回滚时镜像与配置同步还原，彻底告别配置漂移。

### 3. 7×24 自动运维与 Agent 操控一切（53 项原生能力）

<div align="center">
  <img src="docs/assets/auto-ops-and-capabilities.png" alt="PodGents 7×24 自动运维工作台与 53 项全栈 Agent 平台能力矩阵" width="100%" />
</div>

<br />

- **7×24 自动运维工作台（Auto-Ops）**：将 PromQL / Categraf 告警规则直连值守 Agent。当网关 P99 飙升或容器异常时，值班 Agent 自动唤醒，抓取日志与指标、定位根因、滚动应用恢复快照并持续回归验证。
- **Agent 操控一切（53 项全栈平台能力）**：在统一 RBAC 权限与审计边界下，Agent 原生打通平台全栈能力：
  - **基础设施（17 项）**：集群、机器、环境、域名、TLS 证书、镜像仓库以及受审计的零端口 HTTPS SSH 终端（`podgents ssh`）。
  - **应用运维（11 项）**：建应用、构建发布、加密配置、多集群滚动与回滚、扩缩容、实时日志、PromQL 指标与告警规则。
  - **协作编排（12 项）**：话题与子话题、工作群、可视化多步骤自动化、Skills 与代码仓库。
  - **空间治理（13 项）**：智能体、运行时池、模型端点、成员角色与审计记录。

### 4. 工作群自动交接与 26+ CLI 配额容灾池

<div align="center">
  <img src="docs/assets/workgroup-and-failover.png" alt="PodGents 工作群有序交接流转图与配额感知运行时容灾池" width="100%" />
</div>

<br />

- **工作群与可视化自动化**：配置首条处理者与有序路由规则（交接结论 `outcome`、自然语言条件 `judge` 与兜底 `always`），或用定时 / 事件触发器串联 `agent` → `condition` → `loop` → `handoff` 多步骤编排。
- **灵活接入三种运行环境**：一条 `podgents daemon` 命令接入你自己的 macOS / Linux / Windows 开发机或服务器，直接复用本机已登录的 CLI 订阅、本地 Skills 与 MCP 服务；也可使用内置 Daemon、Pi、`agent-browser` 与 `agent-desktop` 的 **PodGents 桌面端**，或直接使用控制端内置官方 **Pi** 零额外机器开跑。
- **配额感知运行时池**：为同一个智能体绑定跨机器、跨 CLI 的**运行时池（Runtime Pool）**（支持 `quota_aware`、`priority`、`least_loaded`、`round_robin`、`weighted` 策略），实时追踪 `5h` / `24h` 订阅额度余量，遇到限流或主机离线时秒级切换至健康备槽，任务不中断。

---

## 支持的 Agent 运行时

PodGents 内置 **26 种编程 CLI** 原生协议适配器（详见 [`docs/AGENT-RUNTIMES.zh-CN.md`](docs/AGENT-RUNTIMES.zh-CN.md) 或 [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)）：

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
# 填写 PODGENTS_POSTGRES_PASSWORD、PODGENTS_PUBLIC_URL（如 https://podgents.com）
# 以及 32 字节 base64 编码的 PODGENTS_SECRET_ENCRYPTION_KEY

# 3. 启动 PostgreSQL 16、执行迁移并拉起服务
./scripts/self-hosted.sh up
```

运行 `make self-hosted-status`（或 `make smoke BASE=http://localhost:8080`）确认就绪后，浏览器打开 `PODGENTS_PUBLIC_URL` 即可访问官网、内置双语文档站（`/docs`）并创建首个工作空间。

> 反向代理 WebSocket/SSE 配置、gzip 注意事项、数据备份与裸机二进制部署，详见 [`docs/SELF-HOSTING.zh-CN.md`](docs/SELF-HOSTING.zh-CN.md)。

### 方式二：接入你自己的开发机或服务器

在 **基础设施 → 机器**（或通过 CLI）生成一次性接入令牌，在本机执行：

```bash
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon service install --managed   # macOS launchd / Linux systemd 托管服务
podgents daemon tools --output=json         # 查看本机已识别的 CLI 与能力矩阵
```

### 方式三：安装 PodGents Desktop 桌面端

Windows 与 Linux 安装包可在 [GitHub Releases](https://github.com/podgents/podgents/releases) 下载；Apple Silicon macOS 可直接用校验脚本一键安装或升级（自动校验 `SHA256SUMS` 并清理 Gatekeeper 隔离属性）：

```bash
curl -fsSL https://github.com/podgents/podgents/releases/latest/download/install-desktop.sh | bash
```

---

## 系统架构

整个控制端为单个模块化 Go 二进制（`podgents-controlplane`），**外部仅依赖 PostgreSQL 16**——零 Redis、零 Kafka、零外部对象存储，支持纯内网离线运行。

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents 自部署系统架构图" width="100%" />
</div>

<br />

| 目录 | 职责 |
| --- | --- |
| `contracts/` | 跨端 Go 契约、OpenAPI 3.1、JSON Schema、权限/错误码表及生成的 TypeScript 类型 |
| `server/` | Go 模块化单体控制端（`podgents-controlplane`）：REST、SSE、自动化引擎、监控告警、SSH 网关 |
| `daemon/` | 机器级守护进程（`podgents daemon`）：多空间登记、26+ CLI 协议适配、主机与 Pod 终端 |
| `cli/` | 统一命令行 `podgents`，与 Web 共用同一套认证与权限规则 |
| `web/` | React + TypeScript + Tailwind + shadcn/ui 前端：官网、双语文档站与工作空间 |
| `desktop/` | Electron 桌面应用，提供原生通知、系统权限引导与内置本地运行时 |
| `deploy/` | 自部署 Docker Compose 编排、开发态 PostgreSQL 及 systemd/launchd 服务模板 |

---

## 本地开发

前置依赖：Go 1.26+、Node 22.12+、Docker（本地 PostgreSQL 16）。

```bash
make db-up       # 启动本地 PostgreSQL 16（localhost:5433）
export PODGENTS_DATABASE_URL='postgres://podgents:podgents@localhost:5433/podgents?sslmode=disable'
make migrate     # 应用数据库迁移
make build       # 构建 bin/podgents-controlplane 与 bin/podgents
make web-build   # 构建前端产物至 web/dist
make serve       # 启动控制端（:8080）
make test        # 运行契约与后端测试（前端请在 web/ 下运行 npm test，桌面端运行 make desktop-test）
```

更多工程与产品文档：
- [在线产品文档](https://podgents.com/docs) — 交互式中英双语使用与运维手册
- [`docs/README.zh-CN.md`](docs/README.zh-CN.md) — 工程文档总览（中英双语）
- [`docs/ARCHITECTURE.zh-CN.md`](docs/ARCHITECTURE.zh-CN.md) — 模块边界、契约、状态机与存储设计
- [`docs/BUILD.zh-CN.md`](docs/BUILD.zh-CN.md) — 构建、版本管理、发行产物与桌面打包签名
- [`docs/SELF-HOSTING.zh-CN.md`](docs/SELF-HOSTING.zh-CN.md) — 自部署、反向代理、升级与备份恢复
- [`docs/CONFIGURATION.zh-CN.md`](docs/CONFIGURATION.zh-CN.md) — 全量配置项与环境变量参考
- [`GLOSSARY.zh-CN.md`](GLOSSARY.zh-CN.md) — 平台业务术语

---

## 社区与联系

- **官方网站**：[https://podgents.com](https://podgents.com)
- **产品文档**：[https://podgents.com/docs](https://podgents.com/docs)
- **问题反馈与贡献**：[github.com/podgents/podgents](https://github.com/podgents/podgents)（[贡献指南](CONTRIBUTING.zh-CN.md) · [CLA 协议](CLA.md)）
- **联系邮箱**：[info@podgents.com](mailto:info@podgents.com)

---

## 许可协议

PodGents 采用 **Apache License 2.0 + PodGents 自有附加协议（Source-Available）**发布（详见 [LICENSE](LICENSE)）：

- **个人与组织内部使用（免费）**：个人开发者、企业、高校及其他组织可免费自部署、修改源码并将其用于个人项目或组织内部研发、CI/CD 与日常运维流程。
- **商业使用（需获取授权）**：将 PodGents 用于对外提供托管或公有云/多租户 SaaS 服务、商业软件集成/OEM 贴牌/付费转售交付，或移除、修改界面及代码中的 PodGents 版权与品牌标识，需联系官方获取书面商业授权。

商业授权咨询请联系 [info@podgents.com](mailto:info@podgents.com)。
