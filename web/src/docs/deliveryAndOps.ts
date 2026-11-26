import type { DocPage } from "./types";

export const DELIVERY_AND_OPS_DOCS: DocPage[] = [
  {
    slug: "delivery",
    sectionId: "delivery",
    repoPath: "web/src/docs/deliveryAndOps.ts",
    title: {
      "zh-CN": "应用构建、配置快照与多集群发布",
      en: "Apps, Config Snapshots & Multi-Cluster Rollouts",
    },
    summary: {
      "zh-CN": "固定 Commit 构建、按环境版本化配置、跨环境 Diff 同步、滚动发布与快照回滚。",
      en: "Commit-pinned builds, versioned per-env configs, cross-env diff sync, rolling deploys, and snapshot rollbacks.",
    },
    body: {
      "zh-CN": `## 应用版本来源

PodGents 统一采用容器交付，支持两种版本来源并全部解析为不可变内容标识：

- **Git 仓库构建**：关联空间 Git 与镜像仓库连接，指定分支/Commit、Dockerfile 与上下文目录（支持 Monorepo 子目录），构建时固定精确 Commit SHA。
- **已有镜像接入**：直接选用镜像仓库中的镜像，校验架构与访问权限后解析固定 Digest，避免可变 Tag 导致多集群内容漂移。

## 环境配置版本与跨环境同步

每个应用在每个环境中维护独立的不可变配置时间线：

- **包含内容**：镜像版本、端口、启动参数、CPU/内存规格、副本数、健康检查、部署集群范围、普通变量与敏感变量引用。
- **保存与生效分离**：点击「仅保存」只追加待生效配置版本，不扰动线上实例；界面明确区分已保存草稿与各集群实际运行版本。
- **跨环境配置同步**：支持预览两个环境间的增删改 Diff，显式选择要复制的参数或变量，默认不覆盖敏感引用、部署范围与入口，源环境保持不变。

## 多集群滚动发布与快照回滚

- **并发保护与分项追踪**：同一应用环境的发布严格串行；多集群发布逐集群记录准备、部署、Pod 健康与入口状态。
- **只重试失败目标**：若部分集群失败，整单明确标记为部分成功，可直接重试失败集群且沿用原发布快照，已成功集群不重复变更。
- **一键回滚**：选择任意历史发布记录，自动复用当时的**镜像版本 + 配置快照 + 敏感引用**生成新发布，无需重新构建。`,
      en: `## Container Image Versions

PodGents standardizes on immutable container delivery from two sources:

- **Git Builds**: Connect workspace Git and container registry credentials, configure Dockerfile and build context (including monorepo subdirectories), and pin every build to an exact commit SHA.
- **Existing Images**: Reference a pre-built image; PodGents resolves its immutable digest so every target cluster runs identical bits.

## Per-Environment Config Versions & Diff Sync

Each \`(App, Environment)\` pair keeps an immutable configuration timeline covering image ref, ports, args, CPU/memory limits, replicas, health probes, target clusters, plaintext variables, and encrypted secret references.

- **Saved vs. Live**: Saving creates a new config version without touching running Pods; the UI clearly distinguishes saved drafts from live cluster state.
- **Cross-Environment Sync**: Preview exact additions, changes, and deletions before copying selected settings to another environment—leaving secrets, cluster scopes, and ingress untouched by default.

## Multi-Cluster Rollouts & Snapshot Rollbacks

- **Serialized & Per-Target Visibility**: Concurrent rollouts to the same app environment are serialized, with per-cluster progress for image pull, rollout health, and ingress readiness.
- **Retry Failed Targets Only**: Partial failures can retry only the failed clusters using the exact original snapshot.
- **Snapshot Rollback**: Pick any historical release to re-apply its pinned **image + config snapshot + secret refs** without rebuilding.`,
    },
  },
  {
    slug: "infrastructure",
    sectionId: "delivery",
    repoPath: "docs/ARCHITECTURE.md",
    title: {
      "zh-CN": "集群、环境与免开端口 SSH",
      en: "Clusters, Environments & Zero-Port SSH",
    },
    summary: {
      "zh-CN": "纳管已有集群或引导自建、多集群环境与统一接入、走 HTTPS 的 WebSocket SSH 网关。",
      en: "Adopt or bootstrap Kubernetes clusters, configure HTTPS ingress, and shell into machines/Pods over WebSocket SSH.",
    },
    body: {
      "zh-CN": `## Kubernetes 集群与环境

- **纳管已有集群**：提交 kubeconfig / 连接凭据，校验连通性与权限后直接纳管，不重装节点、不干扰已有业务负载。
- **在 Linux 机器上引导新建集群**：选择已接入的 Linux 服务器，自动完成系统、端口与资源预检后引导组建集群，支持节点扩缩容与安全排空（Drain）。
- **环境与统一接入（Ingress）**：将一台或多台集群组合为可复用环境（如 \`staging\`、\`prod\`），为应用绑定域名、路径与 HTTPS 证书，分别展示 DNS、证书有效期与网关连通状态。

## 免开端口的 WebSocket SSH 网关

控制端在现有 HTTPS 端口上提供 \`/api/v1/shell/ssh\` 终端网关，无需开放额外 SSH 端口，也无需部署独立跳板机：

\`\`\`bash
# 直连已接入的机器
podgents ssh machine/build-01

# 直连 Kubernetes Pod（可指定容器名）
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
\`\`\`

- **传输安全**：走现有 TLS/HTTPS 连接升级为 WebSocket，带 Ed25519 主机公钥固定。
- **统一鉴权与审计**：直接使用平台令牌与角色/应用权限校验，记录发起人、目标与退出状态，会话默认硬上限 8 小时（\`ssh.session_ttl\`）。
- **Web 终端**：在浏览器内同样可直接打开基于 xterm.js 的实时交互终端。`,
      en: `## Kubernetes Clusters & Environments

- **Adopt Existing Clusters**: Connect any Kubernetes 1.27+ cluster without reinstalling nodes or touching existing workloads.
- **Bootstrap on Linux Machines**: Select enrolled Linux hosts to preflight OS/ports/resources and bootstrap a cluster, with safe node joins and workload draining.
- **Environments & HTTPS Ingress**: Group clusters into reusable environments (\`staging\`, \`prod\`), bind domains, paths, and TLS certificates, and monitor DNS, cert expiry, and gateway sync independently.

## Zero-Port WebSocket SSH Gateway

The control plane exposes \`/api/v1/shell/ssh\` on its existing HTTPS listener—no bastion hosts and no extra firewall rules:

\`\`\`bash
# Shell into any enrolled machine
podgents ssh machine/build-01

# Shell into a Kubernetes Pod container
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api
\`\`\`

- **Ed25519 Host Pinning**: Verifies gateway identity over your existing TLS endpoint.
- **Unified Auth & Audit**: Enforces the same workspace roles and app grants, recording initiator, target, and exit status with an 8-hour default session cap (\`ssh.session_ttl\`).
- **Integrated Web Terminal**: Open the exact same interactive xterm.js shell directly in the browser.`,
    },
  },
  {
    slug: "observability",
    sectionId: "delivery",
    repoPath: "web/src/docs/deliveryAndOps.ts",
    title: {
      "zh-CN": "控制台桌面、监控告警与统计",
      en: "Console Desktop, Monitoring, Alerting & Stats",
    },
    summary: {
      "zh-CN": "自定义小组件桌面、Prometheus 兼容指标采集与查询、告警规则、通知渠道及 Token 统计。",
      en: "Customizable widget Console, Prometheus-compatible metrics, alert rules, notification channels, and Token analytics.",
    },
    body: {
      "zh-CN": `## 控制台桌面（Console）

**控制台**为成员提供可自由排布的小组件工作台：把活跃话题、待审批单次提权、在线机器健康、最近发布记录与关键监控卡片拼在首屏，支持多种预设分区与自定义布局。

## 监控、大盘与告警

内置完整的轻量级可观测模块，直接服务于应用与接入机器：

- **采集配置与指标浏览器**：支持为机器与集群下发 Categraf 采集配置，使用类 PromQL 表达式在 **指标浏览器** 中实时查询曲线。
- **自定义大盘**：按空间、应用或环境组合多张时序面板，查看 Pod CPU/内存、Agent 运行成功率、错误率与队列深度。
- **告警规则、静默与通知渠道**：定义阈值告警规则与触发持续时间，支持临时静默（Silence）与 Webhook / 邮件 / 空间内通知渠道，并可从告警事件一键拉起排查话题。

## 协作与交付统计

- **Token 与缓存口径**：输入、输出与缓存读写分列统计（缓存作为输入子项不重复相加），支持按时间窗、项目、话题、Agent 与 CLI 工具多维筛选。
- **模型额度治理**：使用官方或本地运行时时，可配置按成员独立限额或全空间共享额度池（按日/周/月滚动窗口），超限后平滑停止领取新任务。
- **交付指标与导出**：按应用与环境查看发布次数、成功率、耗时与回滚次数，支持带时区与语言声明的 CSV 导出。`,
      en: `## Console Desktop

The **Console** gives each member a customizable widget desktop—pin active topics, pending elevation approvals, machine fleet health, recent deployments, and live metric cards into one view with preset layouts.

## Monitoring, Dashboards & Alerting

Built-in observability covers both your enrolled fleet and deployed workloads:

- **Collectors & Metric Explorer**: Push Categraf collector configs to enrolled machines and run PromQL-compatible queries directly in the explorer.
- **Dashboards**: Track Pod CPU/memory, agent run success rates, error rates, and build/release health across apps and environments.
- **Alert Rules, Silences & Channels**: Configure threshold alert rules, temporary silences, and notification channels (Webhook, SMTP, in-app)—and jump straight from an incident into a triage topic.

## Token, Quota & Delivery Analytics

- **Accurate Token Accounting**: Separates input, output, and cache read/write tokens without double-counting cache reads; filter by timeframe, project, topic, agent, or CLI tool.
- **Workspace Model Quotas**: Cap official/local runtime consumption per member or across a shared pool on rolling daily, weekly, or monthly windows.
- **Delivery Metrics & CSV Export**: Inspect release counts, success rates, duration, and rollbacks with locale-aware CSV exports.`,
    },
  },
  {
    slug: "self-hosting",
    sectionId: "operations",
    repoPath: "docs/SELF-HOSTING.md",
    title: {
      "zh-CN": "自部署、反向代理与 ICP 配置",
      en: "Self-Hosting, Reverse Proxy & ICP Setup",
    },
    summary: {
      "zh-CN": "生产级 Docker Compose 部署、Nginx/Caddy 反代 WebSocket/SSE 规范、备份恢复与 ICP 备案展示。",
      en: "Production Docker Compose guide, Nginx/Caddy SSE & WebSocket proxy rules, backups, and ICP footer setup.",
    },
    body: {
      "zh-CN": `## 生产自部署拓扑

推荐在 \`deploy/self-hosted/\` 目录下运行 Docker Compose，前方放置 Nginx 或 Caddy 终止 HTTPS：

\`\`\`bash
cp deploy/self-hosted/env.example deploy/self-hosted/.env
./scripts/self-hosted.sh up
./scripts/self-hosted.sh status
\`\`\`

## 官网 ICP 备案配置

部署在中国大陆域名（如 \`podgents.com\`）时，可通过环境变量或 YAML 配置官网底部展示的 ICP 备案号；留空时官网底部自动隐藏该项：

\`\`\`bash
# deploy/self-hosted/.env
PODGENTS_SITE_ICP_NUMBER=浙ICP备2026000001号-1
PODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/
\`\`\`

或在 \`controlplane.yaml\` 中配置：

\`\`\`yaml
site:
  icp_number: "浙ICP备2026000001号-1"
  icp_url: "https://beian.miit.gov.cn/"
\`\`\`

## 反向代理（Nginx）关键规则

PodGents 使用 **SSE（事件流与日志跟随）** 和 **WebSocket（SSH 终端）**，反代必须关闭缓冲并传递 Upgrade 头：

\`\`\`nginx
server {
    listen 443 ssl http2;
    server_name podgents.com;

    client_max_body_size 64m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # WebSocket (SSH gateway)
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;

        # SSE (real-time events & log streaming)
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
    }
}
\`\`\`

> 若反向代理已对 \`application/json\` 启用 gzip 压缩，可将 \`PODGENTS_HTTP_COMPRESS=false\` 避免双重压缩。

## 备份与升级

- **一致性备份**：同时备份 PostgreSQL 16 数据库与 \`/data\` 卷（含上传文件与内置运行时目录），可使用 \`./scripts/self-hosted.sh backup\`。
- **平滑升级**：替换 \`.env\` 中的 \`PODGENTS_IMAGE\` 版本号后重新执行 \`./scripts/self-hosted.sh up\`，内置的 \`migrate\` 服务会先执行向前迁移再滚动重启控制端。`,
      en: `## Production Deployment

Run the official Docker Compose bundle in \`deploy/self-hosted/\` behind Nginx or Caddy for TLS termination:

\`\`\`bash
cp deploy/self-hosted/env.example deploy/self-hosted/.env
./scripts/self-hosted.sh up
./scripts/self-hosted.sh status
\`\`\`

## ICP Filing Footer Configuration

When hosting on a domain requiring an ICP filing notice, configure it at deployment time via environment variables or YAML (omitted from the footer when empty):

\`\`\`bash
# deploy/self-hosted/.env
PODGENTS_SITE_ICP_NUMBER=浙ICP备2026000001号-1
PODGENTS_SITE_ICP_URL=https://beian.miit.gov.cn/
\`\`\`

Or in \`controlplane.yaml\`:

\`\`\`yaml
site:
  icp_number: "浙ICP备2026000001号-1"
  icp_url: "https://beian.miit.gov.cn/"
\`\`\`

## Reverse Proxy Rules (Nginx)

PodGents relies on **SSE** (live event streams & log follow) and **WebSocket** (SSH gateway). Ensure buffering is disabled and Upgrade headers are forwarded:

\`\`\`nginx
server {
    listen 443 ssl http2;
    server_name podgents.com;

    client_max_body_size 64m;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;

        # WebSocket (SSH gateway)
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;

        # SSE (real-time events & log streaming)
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
    }
}
\`\`\`

> If your reverse proxy already gzips \`application/json\`, set \`PODGENTS_HTTP_COMPRESS=false\` to avoid double compression.

## Backups & Upgrades

- **Consistent Backups**: Back up both PostgreSQL 16 and the \`/data\` volume together using \`./scripts/self-hosted.sh backup\`.
- **Upgrades**: Bump \`PODGENTS_IMAGE\` in \`.env\` and run \`./scripts/self-hosted.sh up\`. The \`migrate\` service applies SQL migrations before starting the new control plane.`,
    },
  },
  {
    slug: "configuration",
    sectionId: "operations",
    repoPath: "docs/CONFIGURATION.md",
    title: {
      "zh-CN": "配置项与环境变量参考",
      en: "Configuration & Environment Variables",
    },
    summary: {
      "zh-CN": "控制端 YAML 与 PODGENTS_* 环境变量优先级及常用生产参数速查。",
      en: "Control-plane YAML keys, PODGENTS_* environment overrides, and production configuration reference.",
    },
    body: {
      "zh-CN": `## 配置优先级

\`\`\`text
内置默认值 < YAML 配置文件 < 环境变量（PODGENTS_*）
\`\`\`

所有秘密（数据库密码、信封加密密钥、SMTP 密码、OAuth Client Secret、LLM API Key）只通过环境变量注入，不写入仓库或接口响应。

## 常用环境变量速查

| 环境变量 | 对应 YAML 字段 | 说明 |
| --- | --- | --- |
| \`PODGENTS_PUBLIC_URL\` | \`http.public_url\` | 对外访问地址，用于生成接入指令与 OAuth 回调（如 \`https://podgents.com\`） |
| \`PODGENTS_HTTP_ADDR\` | \`http.addr\` | 监听地址，默认 \`:8080\` |
| \`PODGENTS_HTTP_WEB_DIR\` | \`http.web_dir\` | Web 静态产物目录（镜像内为 \`/app/web\`） |
| \`PODGENTS_SITE_ICP_NUMBER\` | \`site.icp_number\` | 官网底部 ICP 备案号，留空不展示 |
| \`PODGENTS_SITE_ICP_URL\` | \`site.icp_url\` | 备案查询链接，留空默认 \`https://beian.miit.gov.cn/\` |
| \`PODGENTS_DESKTOP_DOWNLOAD_URL\` | \`desktop.download_url\` | 官网与工作台里的桌面端下载链接 |
| \`PODGENTS_DATABASE_URL\` | \`database.url\` | PostgreSQL 16 连接串（必填） |
| \`PODGENTS_SECRET_ENCRYPTION_KEY\` | \`secrets.encryption_key\` | base64 编码的 32 字节 AES-256 信封加密密钥（生产必填） |
| \`PODGENTS_FILES_DIR\` | \`storage.files_dir\` | 空间文件存储目录（镜像内为 \`/data/files\`） |
| \`PODGENTS_OFFICIAL_RUNTIME_ENABLED\` | \`official_runtime.enabled\` | 是否启用内置官方 Pi 运行时（默认 \`false\`） |
| \`PODGENTS_OFFICIAL_RUNTIME_CAPACITY\` | \`official_runtime.capacity\` | 官方运行时每空间并发数（默认 \`1\`） |
| \`PODGENTS_AUTH_PROVIDERS\` | \`auth.providers\` | 启用的登录方式，逗号分隔：\`password,email,github,gitlab,google\` |
| \`PODGENTS_ALLOW_REGISTRATION\` | \`auth.allow_registration\` | 是否开放自助注册；关闭后仅支持邀请链接加入 |
| \`PODGENTS_AGENT_ELEVATION_TTL\` | \`agent.elevation_ttl\` | 单次提权卡片有效期，默认 \`15m\` |
| \`PODGENTS_SSH_SESSION_TTL\` | \`ssh.session_ttl\` | 终端会话最大时长，默认 \`8h\` |
| \`PODGENTS_LOCALES\` | \`i18n.locales\` | 实例开放语言，默认 \`zh-CN,en\` |

完整字段清单可查阅仓库内的 \`docs/CONFIGURATION.md\` 与 \`deploy/self-hosted/controlplane.yaml\`。`,
      en: `## Precedence

\`\`\`text
Built-in defaults < YAML config file < Environment variables (PODGENTS_*)
\`\`\`

Secrets (database DSN, encryption key, SMTP password, OAuth client secrets, LLM API keys) are injected exclusively via environment variables and never exposed in API responses or logs.

## Essential Environment Variables

| Variable | YAML Key | Description |
| --- | --- | --- |
| \`PODGENTS_PUBLIC_URL\` | \`http.public_url\` | External URL used for onboarding commands and OAuth callbacks (e.g. \`https://podgents.com\`) |
| \`PODGENTS_HTTP_ADDR\` | \`http.addr\` | HTTP listen address (default \`:8080\`) |
| \`PODGENTS_HTTP_WEB_DIR\` | \`http.web_dir\` | Path to built Web assets (\`/app/web\` in the container image) |
| \`PODGENTS_SITE_ICP_NUMBER\` | \`site.icp_number\` | Optional ICP filing number shown in the website footer |
| \`PODGENTS_SITE_ICP_URL\` | \`site.icp_url\` | Optional lookup URL for the ICP notice (defaults to \`https://beian.miit.gov.cn/\`) |
| \`PODGENTS_DESKTOP_DOWNLOAD_URL\` | \`desktop.download_url\` | Download URL advertised on the website and workspace menu |
| \`PODGENTS_DATABASE_URL\` | \`database.url\` | PostgreSQL 16 connection string (required) |
| \`PODGENTS_SECRET_ENCRYPTION_KEY\` | \`secrets.encryption_key\` | Base64-encoded 32-byte AES-256 envelope key (required in production) |
| \`PODGENTS_FILES_DIR\` | \`storage.files_dir\` | Workspace file directory (\`/data/files\` in container) |
| \`PODGENTS_OFFICIAL_RUNTIME_ENABLED\` | \`official_runtime.enabled\` | Enable bundled Pi official runtime (default \`false\`) |
| \`PODGENTS_OFFICIAL_RUNTIME_CAPACITY\` | \`official_runtime.capacity\` | Concurrent runs per workspace for official runtime (default \`1\`) |
| \`PODGENTS_AUTH_PROVIDERS\` | \`auth.providers\` | Comma-separated login providers: \`password,email,github,gitlab,google\` |
| \`PODGENTS_ALLOW_REGISTRATION\` | \`auth.allow_registration\` | Allow self-registration; when \`false\`, join by invitation only |
| \`PODGENTS_AGENT_ELEVATION_TTL\` | \`agent.elevation_ttl\` | Lifetime of single-use elevation cards (default \`15m\`) |
| \`PODGENTS_SSH_SESSION_TTL\` | \`ssh.session_ttl\` | Maximum shell session duration (default \`8h\`) |
| \`PODGENTS_LOCALES\` | \`i18n.locales\` | Enabled UI locales (default \`zh-CN,en\`) |

See \`docs/CONFIGURATION.md\` and \`deploy/self-hosted/controlplane.yaml\` in the repository for every tunable limit and timeout.`,
    },
  },
  {
    slug: "cli",
    sectionId: "operations",
    repoPath: "cli/cmd/podgents/main.go",
    title: {
      "zh-CN": "命令行（CLI）参考",
      en: "CLI Reference",
    },
    summary: {
      "zh-CN": "人与 Agent 共用同一个 podgents CLI 入口：登录配对、话题协作、发布运维与机器管理。",
      en: "Humans and agents share the same podgents CLI for pairing, topics, releases, SSH, and daemon management.",
    },
    body: {
      "zh-CN": `## 登录与环境配置

\`podgents\` CLI 支持通过浏览器一次性配对登录，凭据保存在本机 \`~/.config/podgents/cli.json\`（权限 \`0600\`）：

\`\`\`bash
# 浏览器交互配对登录
podgents login --server https://podgents.com

# 查看当前配置与完整命令树（支持 JSON）
podgents config show
podgents help --output json
\`\`\`

## 高频命令速查

\`\`\`bash
# 话题与消息
podgents topic list
podgents topic get <topic-id>
podgents topic update <topic-id> --status in_progress
podgents topic message post <topic-id> --body-file ./reply.md --attach ./screenshot.png

# 文件上传与下载
podgents file upload --file ./report.pdf

# 应用与发布
podgents app list
podgents app release deploy <app-id> --env prod --version <version-id>
# 当返回 elevation_required 时，待批准后携带同一 operation_id 重试：
podgents app release deploy <app-id> --env prod --version <version-id> --operation-id <op-id>

# 机器、集群与免开端口 SSH
podgents infra machine list
podgents ssh machine/build-01
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api

# Daemon 管理
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon status --output json
podgents daemon tools --output json
\`\`\`

所有命令均支持 \`--output json\` 以便脚本或 Agent 结构化解析，且与 Web 界面执行完全一致的服务端权限校验与审计记录。`,
      en: `## Authentication & Config

Pair the \`podgents\` CLI through your browser; credentials are saved locally in \`~/.config/podgents/cli.json\` (\`0600\`):

\`\`\`bash
# Interactive browser pairing
podgents login --server https://podgents.com

# Inspect active config and full machine-readable command tree
podgents config show
podgents help --output json
\`\`\`

## Common Commands

\`\`\`bash
# Topics & messages
podgents topic list
podgents topic get <topic-id>
podgents topic update <topic-id> --status in_progress
podgents topic message post <topic-id> --body-file ./reply.md --attach ./screenshot.png

# File attachments
podgents file upload --file ./report.pdf

# Apps & releases
podgents app list
podgents app release deploy <app-id> --env prod --version <version-id>
# If elevation_required is returned, retry with the approved operation_id:
podgents app release deploy <app-id> --env prod --version <version-id> --operation-id <op-id>

# Infrastructure & zero-port SSH
podgents infra machine list
podgents ssh machine/build-01
podgents ssh pod/prod/payments/payment-api-7d9b4 --container api

# Daemon lifecycle
podgents daemon enroll --server https://podgents.com --token <connect-token>
podgents daemon status --output json
podgents daemon tools --output json
\`\`\`

Every command supports \`--output json\` for automation and enforces the exact same server-side permissions and audit trail as the Web UI.`,
    },
  },
  {
    slug: "licensing",
    sectionId: "operations",
    repoPath: "LICENSE",
    title: {
      "zh-CN": "许可协议与商业授权",
      en: "License & Commercial Licensing",
    },
    summary: {
      "zh-CN": "Apache-2.0 + PodGents 自有附加协议说明：个人与组织内部免费使用边界、商用授权条件与 FAQ。",
      en: "Apache-2.0 + PodGents Additional Conditions: free personal/internal use, commercial authorization rules, and FAQ.",
    },
    body: {
      "zh-CN": `## 协议总览

PodGents 采用 **Apache License 2.0 + PodGents 自有附加协议**（Source-Available）发布（完整文本见仓库根目录 \`LICENSE\`）：

- **基础协议**：保留 Apache License 2.0 的版权许可、专利授权、免责声明与责任限制条款。
- **自有附加条款**：明确区分“免费内部自用”与“商业授权使用”的边界；当附加条款与 Apache 2.0 存在冲突时，以附加条款为准。

## 授权边界一览

| 使用场景 | 是否需要商业授权 | 说明 |
| --- | --- | --- |
| 个人学习、研究与个人项目自部署 | 不需要（免费） | 可自由下载、修改源码并在个人环境运行 |
| 企业、团队、高校内部私有化部署 | 不需要（免费） | 仅限组织内部研发协作与运维使用，须保留版权与品牌标识 |
| 对外提供托管或公有云 SaaS 服务 | 需要书面授权 | 严禁未经授权以 PodGents 为基础对外运营多租户或付费云服务 |
| 商业软件集成、OEM 贴牌或付费交付 | 需要书面授权 | 包括将 PodGents 打包进商业产品转售或向外部客户收费交付 |
| 移除或修改控制台品牌 Logo 与声明 | 需要书面授权 | 未获授权不得抹去或篡改源码、CLI、桌面端与界面的版权标识 |

## 常见问题（FAQ）

### 企业内部多部门共用一套实例是否允许？
允许。只要所有使用者均为贵司及关联实体内部成员，不向外部第三方收费或开放注册使用，即属于“组织内部使用”，无需商业授权。

### 内部使用能否修改源码？
可以。你可以针对内部研发流程修改代码或编写插件，但必须保留原有的版权声明与界面品牌标识。

### 如何申请商业授权？
请将贵司名称、业务场景与预计规模发送至 [official@podgents.com](mailto:official@podgents.com)，我们将在 1–2 个工作日内与您联系。`,
      en: `## Overview

PodGents is licensed under the **Apache License 2.0 with PodGents Additional Conditions** (see \`LICENSE\` in the repository root):

- **Baseline Terms**: Incorporates the standard Apache License 2.0 copyright, patent, warranty, and liability provisions.
- **Additional Conditions**: Establishes a clear boundary between free personal/internal use and licensed commercial offerings. In the event of conflict, the Additional Conditions prevail.

## Usage Matrix

| Scenario | Commercial License Required? | Notes |
| --- | --- | --- |
| Personal study, research & personal projects | No (Free) | Free to self-host, modify, and run for personal use |
| Internal organizational deployment | No (Free) | Free for internal R&D, CI/CD, and ops; copyright & brand notices must stay intact |
| Hosted, managed, or multi-tenant SaaS | Yes | Prohibited without a separate written Commercial License |
| Commercial bundling, OEM, or paid delivery | Yes | Selling or delivering PodGents to external customers requires authorization |
| Removing or altering PodGents branding/notices | Yes | White-labeling requires written commercial authorization |

## Frequently Asked Questions

### Can our company run one shared instance across internal departments?
Yes. As long as access is restricted to your organization's internal staff and internal workflows without offering services to external third parties, it is covered under free Internal Organizational Use.

### Can we modify the source code for internal use?
Yes. Internal customization and extension are permitted, provided all PodGents copyright notices, trademarks, and UI branding remain intact.

### How do we obtain a Commercial License?
Email [official@podgents.com](mailto:official@podgents.com) with your organization name, intended commercial use case, and scale. We respond within 1–2 business days.`,
    },
  },
];
