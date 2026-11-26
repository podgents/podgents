<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="brand/logo-dark.svg" />
  <img src="brand/logo.svg" alt="PodGents" width="320" />
</picture>

### 把散落的编程助手，组建成并肩交付的团队。

**将 Claude Code、Codex、Gemini 等 26+ 编程 CLI 请进同一个可自部署工作空间——多智能体讨论、自动编排、多集群发布与实时巡检一线贯通。**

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
  <img src="docs/assets/hero-workspace.gif" alt="PodGents 真实工作空间演示：多 Agent 话题协作、空间控制台、工作群路由与多集群交付" width="100%" />
</div>

<br />

用 AI 写代码，不该演变成同时盯五个终端窗口、在聊天群贴残缺报错截图、再切去 CI 与 Kubernetes 面板来回拼凑上下文。

**PodGents** 把人、26+ 种编程 CLI、可视化自动化、容器构建、多集群滚动发布、PromQL 指标监控与零端口 SSH 终端收拢进**同一个可自部署工作空间**——外部仅依赖单个 Go 二进制与 PostgreSQL 16。

---

## 核心亮点

### 1. 多 Agent 实时话题、并行子话题与工作群自动接力

<div align="center">
  <img src="docs/assets/workgroup-and-automations.png" alt="PodGents 工作群有序交接流转图与可视化自动化编排" width="100%" />
</div>

<br />

- **指定发言与自由讨论**：需要精准点将时 `@` 指定成员；开启**自由讨论**后，参与话题的 Agent 自主判断是否接话补充。每条回复下方自带基于真实 SSE 事件流的可展开工具执行轨迹与耗时明细。
- **子话题拆解支线任务**：把并发压测、证书核验、安全审计等支线工作拆进独立子话题并行推进，完成后自动回传结论，主讨论流始终清爽聚焦。
- **工作群与可视化自动化**：配置首条处理者与有序路由规则（交接结论 `outcome`、自然语言条件 `judge` 与兜底 `always`），或用定时/事件触发器串联智能体步骤、条件分支、循环与交接编排。

### 2. 原生直连 26+ 编程 CLI，配额感知池跨工具无缝容灾

<div align="center">
  <img src="docs/assets/runtime-pool-failover.gif" alt="PodGents 配额感知运行时池自动跨机器跨工具容灾演示" width="100%" />
</div>

<br />

智能体可按需运行在三种环境中，统一接入同一套会话、日志与度量链路：
- **你自己的电脑或服务器**：一条 `podgents daemon` 命令接入 macOS / Linux / Windows，直接复用本机已登录的 CLI 订阅、本地 Skills 与 MCP 服务，支持单 Daemon 同时登记多个工作空间。
- **PodGents 桌面端**：内置本地 Daemon、Pi、`agent-browser` 与 `agent-desktop`，安装即用。
- **控制端内置官方 Pi**：无需额外挂载机器，配置工作空间模型端点即可直接启动运行。

为同一个智能体绑定跨机器、跨 CLI 的**运行时池（Runtime Pool）**（支持 `quota_aware`、`priority`、`least_loaded`、`round_robin`、`weighted` 策略），实时追踪 `5h` / `24h` 订阅额度余量；遇到限流或主机离线时秒级切换至健康备槽，任务不中断。

### 3. 镜像与加密配置一体快照、多集群交付与零端口 SSH

<div align="center">
  <img src="docs/assets/delivery-and-ssh.png" alt="PodGents 多集群不可变快照发布与零端口 WSS SSH 终端" width="100%" />
</div>

<br />

- **固定 Commit 构建与原子回滚**：按 Git Commit 构建镜像或拉取既有 Digest，每次发布将镜像摘要与 AES-256 信封加密环境变量锁定为**单一不可变快照**；跨多个 Kubernetes 集群滚动上线，回滚时镜像与配置同步还原，彻底告别配置漂移。
- **零额外端口 SSH（Web 与 CLI 通用）**：复用控制端现有 HTTPS `:443` 端口承载加密终端（`/api/v1/shell/ssh`），无需跳板机、无需改防火墙，内置 Ed25519 主机公钥固定与完整会话审计：

```bash
podgents ssh machine/mac-studio-m4
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
```

### 4. 空间控制台桌面与 Auto-Ops 值守巡检

- **多分区空间控制台**：在可自由编排的空间画布上聚合活跃话题、执行中的 Agent、集群水位、可交互 PromQL / Categraf 曲线以及 Token 缓存命中统计。
- **告警直唤值守 Agent**：监控规则触发异常时自动唤醒值班智能体查日志、抓现场并输出根因报告。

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
make test        # 运行契约、服务端、Daemon、CLI、前端与桌面端测试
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
