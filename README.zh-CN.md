<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### 把 AI 助手，变成并肩交付的团队。

**多 Agent 自由讨论、傻瓜式多集群发布、7×24 自动运维——32+ 编程 CLI 在同一个可自部署空间里操控一切。**

<p>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Source--Available-173f35?style=flat-square" alt="License: Source-Available" /></a>
  <a href="https://podgents.com/docs/runtimes"><img src="https://img.shields.io/badge/Agent_CLIs-32_Adapters-d36b49?style=flat-square" alt="32 Agent CLI Adapters" /></a>
  <a href="https://podgents.com/docs/self-hosting"><img src="https://img.shields.io/badge/架构-Go_1.26_%2B_PostgreSQL_16-1fa07e?style=flat-square" alt="Go 1.26 + PostgreSQL 16" /></a>
  <a href="https://podgents.com"><img src="https://img.shields.io/badge/自部署-零_Redis_%2F_Kafka-0e2620?style=flat-square" alt="零 Redis / Kafka" /></a>
</p>

[官方网站](https://podgents.com) · [产品文档](https://podgents.com/docs) · [Discord](https://discord.gg/pbvfu7vTm) · [X (@usepodgents)](https://x.com/usepodgents) · [快速开始](#快速开始) · [系统架构](#系统架构) · [许可协议](LICENSE) · [更新日志](CHANGELOG.md)

[English](README.md) · **简体中文**

</div>

<br />

<div align="center">
  <img src="docs/assets/hero-workspace.gif" alt="PodGents 真实工作空间运行演示：自由讨论与工具执行轨迹、话题卡片墙、空间控制台、多集群发布与 7×24 自动运维" width="100%" />
</div>

<br />

用 AI 交付软件，不该演变成同时盯五个终端窗口、在聊天群贴残缺报错截图、再切去 CI、Kubernetes 与监控面板来回拼凑上下文。

**PodGents** 把人、**32+ 种编程 CLI**、多集群 Kubernetes 发布、7×24 自动运维与统一 RBAC 平台操控收拢进**同一个可自部署工作空间**——外部仅依赖单个 Go 二进制与 PostgreSQL 16。直接复用团队已有的 CLI 订阅、本地 Skills 与 MCP 服务，不转售 Token。

---

## 产品界面与核心能力

### 1. 多 Agent 自由讨论、并行子话题与空间控制台

- **免 `@` 自由讨论与可展开工具轨迹**：开启**自由讨论**后，参与话题的 Agent 自主判断何时查日志、改代码、跑测试或静默监听；需要精准指派时也可 `@` 指定成员。每条回复基于 SSE 实时流呈现执行状态、可折叠的 `bash`/`edit`/`metrics` 工具调用轨迹与内联代码 Diff。
- **话题卡片墙与并行子话题**：在经典三栏分栏与多话题卡片墙之间一键切换；将压测、安全审计、性能基准等支线工作拆进独立子话题并行推进，结论自动回传主线程。
- **多分区空间控制台**：通过底部悬浮毛玻璃 Dock 在**聚焦**、**监控**、**基础设施**、**总览**与自定义画布间自由切换，实时同屏查看活跃智能体、集群健康度、PromQL / Categraf 延迟曲线与 Token 缓存命中分析。

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/spatial-console-dark.png" />
    <img src="docs/assets/spatial-console.png" alt="PodGents 空间控制台：多分区画布汇聚活跃话题、应用发布、智能体、实时监控曲线与悬浮 Dock" width="100%" />
  </picture>
</div>

<br />

### 2. 傻瓜式构建发布与多集群原子回滚

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/multi-cluster-delivery-dark.png" />
    <img src="docs/assets/multi-cluster-delivery.png" alt="PodGents 应用发布页：多集群同步发布记录、值守 Agent 与一键回滚" width="100%" />
  </picture>
</div>

<br />

- **固定 Commit 一键构建**：在应用工作台直接按 Git Commit 构建容器镜像或部署既有 Digest，无需维护复杂的 CI 胶水脚本。
- **镜像与加密配置一体快照**：每次发布将镜像摘要与 AES-256-GCM 信封加密环境变量锁定为**单一不可变快照**；跨多个 Kubernetes 集群滚动上线并实时查看 Pod 状态、流式容器日志与托管 TLS 域名，回滚时镜像与配置同步还原，零配置漂移。

### 3. 7×24 自动运维与统一 RBAC 全栈操控

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/auto-ops-dark.png" />
    <img src="docs/assets/auto-ops.png" alt="PodGents 7×24 自动运维：值守 Agent 自动响应告警、输出根因结论与操作审计明细" width="100%" />
  </picture>
</div>

<br />

- **7×24 自动运维工作台（Auto-Ops）**：将 PromQL / Categraf 告警规则直连值守 Agent。当网关 P99 飙升或容器异常时，值班 Agent 自动唤醒，抓取日志与指标、定位根因、滚动应用恢复快照并持续回归验证，全过程留存可回放的事件处置时间线。
- **Agent 操控一切**：人与 Agent 共用同一套 `podgents` CLI 与 RBAC 权限边界——一句话驱动集群接入、HTTPS 域名与 TLS 证书、零端口受审计 SSH、建应用构建发布、扩缩容回滚、监控告警与工作群/自动化编排。

### 4. 工作群自动交接、可视化编排与 32+ CLI 配额容灾池

<div align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/workgroup-dark.png" />
    <img src="docs/assets/workgroup.png" alt="PodGents 工作群详情页：可视化交接流程图、名册与自动化规则" width="100%" />
  </picture>
</div>

<br />

- **工作群与可视化自动化**：配置首条处理者与有序路由规则（交接结论 `outcome`、自然语言条件 `judge` 与兜底 `always`），或用定时 / 事件触发器串联 `agent` → `condition` → `loop` → `handoff` 多步骤编排。
- **灵活接入三种运行环境**：一条 `podgents daemon` 命令接入你自己的 macOS / Linux / Windows 开发机或服务器，直接复用本机已登录的 CLI 订阅、本地 Skills 与 MCP 服务；也可使用内置 Daemon、Pi、`agent-browser` 与 `agent-desktop` 的 **PodGents 桌面端**，或直接使用控制端内置官方 **Pi** 零额外机器开跑。
- **配额感知运行时池**：为同一个智能体绑定跨机器、跨 CLI 的**运行时池（Runtime Pool）**（支持 `quota_aware`、`priority`、`least_loaded`、`round_robin`、`weighted` 策略），实时追踪 `5h` / `24h` 订阅额度余量，遇到限流或主机离线时秒级切换至健康备槽，任务不中断。

---

## 支持的 Agent 运行时

PodGents 内置 **32 种编程 CLI** 原生协议适配器（详见 [`docs/AGENT-RUNTIMES.zh-CN.md`](docs/AGENT-RUNTIMES.zh-CN.md) 或 [podgents.com/docs/runtimes](https://podgents.com/docs/runtimes)）：

| 执行协议 | 支持的 CLI 工具 |
| --- | --- |
| **Claude `stream-json`** | Claude Code、CodeBuddy Code、Qoder CLI、Qoder CN CLI、Qwen Code |
| **Codex `app-server`** | OpenAI Codex |
| **Pi RPC** | Pi（同时内置于控制端与桌面端） |
| **ACP v1** | Gemini CLI、Antigravity、Kimi Code CLI、Hermes、Reasonix、Kiro CLI、TRAE CLI、Grok Build CLI、QwenPaw、MiniMax Code、DimCode、ZeroClaw、Cline CLI、Kilo Code CLI、Goose、Command Code、Mistral Vibe、OpenHands |
| **原生 JSON / Stream** | Cursor Agent、GitHub Copilot CLI、OpenCode、DevEco Code、CodeArts Agent、OpenClaw、DSH |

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

Windows 与 Linux 安装包可在 [GitHub Releases](https://github.com/podgents/podgents/releases) 下载；Apple Silicon macOS 可从源码本地构建并安装（需 Go 1.26+ 与 Node.js 22.12+，脚本会自动校验 `SHA256SUMS` 并清理隔离属性）：

```bash
git clone https://github.com/podgents/podgents.git
cd podgents
./scripts/update-desktop.sh --no-pull
```

---

## 系统架构

整个控制端为单个模块化 Go 二进制（`podgents-controlplane`），**外部仅依赖 PostgreSQL 16**——零 Redis、零 Kafka、零外部对象存储，支持纯内网离线运行。

<div align="center">
  <img src="docs/assets/architecture.png" alt="PodGents 自部署系统拓扑图" width="100%" />
</div>

<br />

| 目录 | 职责 |
| --- | --- |
| `contracts/` | 跨端 Go 契约、OpenAPI 3.1、JSON Schema、权限/错误码表及生成的 TypeScript 类型 |
| `server/` | Go 模块化单体控制端（`podgents-controlplane`）：REST、SSE、自动化引擎、监控告警、SSH 网关 |
| `daemon/` | 机器级守护进程（`podgents daemon`）：多空间登记、32+ CLI 协议适配、主机与 Pod 终端 |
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
- **Discord**：[discord.gg/pbvfu7vTm](https://discord.gg/pbvfu7vTm)
- **X**：[@usepodgents](https://x.com/usepodgents)
- **问题反馈与贡献**：[github.com/podgents/podgents](https://github.com/podgents/podgents)（[贡献指南](CONTRIBUTING.zh-CN.md) · [CLA 协议](CLA.md)）
- **联系邮箱**：[info@podgents.com](mailto:info@podgents.com)

---

## 许可协议

PodGents 采用 **Apache License 2.0 + PodGents 自有附加协议（Source-Available）**发布（详见 [LICENSE](LICENSE)）：

- **个人与组织内部使用（免费）**：个人开发者、企业、高校及其他组织可免费自部署、修改源码并将其用于个人项目或组织内部研发、CI/CD 与日常运维流程。
- **商业使用（需获取授权）**：将 PodGents 用于对外提供托管或公有云/多租户 SaaS 服务、商业软件集成/OEM 贴牌/付费转售交付，或移除、修改界面及代码中的 PodGents 版权与品牌标识，需联系官方获取书面商业授权。

商业授权咨询请联系 [info@podgents.com](mailto:info@podgents.com)。
