# 配置

本文件汇总构建、控制端、Daemon、CLI、桌面端和自部署实例的变量与配置项。构建与发布见
[`BUILD.zh-CN.md`](BUILD.zh-CN.md)，安装与升级见 [`SELF-HOSTING.zh-CN.md`](SELF-HOSTING.zh-CN.md)。

## 1. 优先级与秘密

控制端配置按以下顺序覆盖，后者优先：

```text
内置默认 < YAML 文件 < 环境变量（PODGENTS_*）
```

秘密（数据库密码、SMTP 密码、OAuth client secret、信封加密密钥、LLM key、制品仓库 PAT）
只从环境变量或文件注入，不写进 YAML、仓库、日志或接口响应。示例配置里的开发密钥只用于
`environment: dev`；`staging` / `production` 使用它会被拒绝启动。

## 2. 控制端

配置文件路径：`-config <path>` > `PODGENTS_CONFIG`；都为空时只使用内置默认。
`make serve` 默认带 `server/configs/controlplane.example.yaml`，自部署镜像内的默认路径是 `/app/controlplane.yaml`。

### 2.1 YAML 配置

| 路径 | 默认 | 说明 |
| --- | --- | --- |
| `environment` | `dev` | `dev`、`staging`、`production`；生产禁止 `dev_tokens` 和开发密钥 |
| `instance_mode` | `self_hosted` | `hosted`、`self_hosted`；只影响对外说明与默认开关 |
| `http.addr` | `:8080` | 监听地址 |
| `http.public_url` | `http://localhost:8080` | 对外地址；生成接入指令、OAuth 回调与链接时使用 |
| `http.web_dir` | 空 | Web 产物目录；空表示只提供 API |
| `http.read_timeout` | `30s` | 请求读取超时 |
| `http.write_timeout` | `0s` | 写超时；SSE 长连接由心跳控制 |
| `http.idle_timeout` | `120s` | 空闲连接超时 |
| `http.shutdown_timeout` | `15s` | 优雅关闭预算，必须覆盖执行端续租窗口 |
| `http.compress` | `true` | 控制端 gzip 压缩 JSON 响应；代理已压缩同一批响应时关闭 |
| `site.icp_number` | 空 | 官网底部展示的 ICP 备案号；留空不展示 |
| `site.icp_url` | 空 | 可选的 ICP 备案查询链接；留空时官网默认指向 `https://beian.miit.gov.cn/` |
| `desktop.download_url` | 项目 Release 页面 | Web 里的桌面端下载入口；只提供链接，不代管版本 |
| `database.url` | 空 | PostgreSQL 连接串；生产用 `PODGENTS_DATABASE_URL` 注入 |
| `database.max_conns` | `10` | 连接池上限 |
| `database.connect_timeout` | `5s` | 连接超时 |
| `database.auto_migrate` | `false` | 仅本地开发；发布流程显式执行迁移 |
| `auth.providers` | `[password]` | `password`、`email`、`github`、`gitlab`、`google`；未启用的方式不显示 |
| `auth.forgot_password` | `true` | 是否开放找回密码 |
| `auth.session_ttl` | `720h` | 浏览器会话有效期 |
| `auth.allow_registration` | `true` | 关闭后只能通过邀请加入 |
| `auth.invitation_ttl` | `168h` | 邀请链接有效期 |
| `auth.reset_ttl` | `2h` | 找回密码令牌有效期 |
| `auth.password_min_length` | `8` | 密码最小长度 |
| `auth.github` / `auth.gitlab` / `auth.google` | 内置端点 | `client_id`、`client_secret`、`authorize_url`、`token_url`、`user_info_url`、`scopes` |
| `auth.mail.mode` | `none` | `none` 或 `smtp`；`email` 登录和找回密码需要 `smtp` |
| `auth.mail.host` | 空 | SMTP 主机 |
| `auth.mail.port` | `587` | SMTP 端口 |
| `auth.mail.username` / `password` / `from` | 空 | SMTP 凭据与发件人 |
| `secrets.encryption_key` | 开发值 | base64(32 字节) 信封加密密钥；生产必须由环境变量注入 |
| `secrets.key_version` | `1` | 密钥版本，随密文保存 |
| `storage.files_dir` | `data/files` | 空间文件目录；相对路径基于进程工作目录 |
| `i18n.locales` | `[zh-CN, en]` | 可用语言 |
| `i18n.default_locale` | `en` | 浏览器语言未匹配时的回退 |
| `machine.connect_token_ttl` | `30m` | 一次性接入指令有效期 |
| `machine.heartbeat_interval` | `30s` | 下发给 Daemon 的心跳周期 |
| `machine.offline_after` | `90s` | 超过该时长未联系显示离线；只等待恢复，不迁移任务 |
| `machine.credential_ttl` | `0s` | 机器凭据过期；`0` 表示只在解绑/删除空间时撤销 |
| `agent.elevation_ttl` | `15m` | 单次提权请求有效期 |
| `artifacts.version` | 空 | 固定发布版本，例如 `0.1.1`；不接受 `latest` |
| `artifacts.controlplane_version` / `web_version` / `desktop_version` | 空 | 本实例对外声明的各制品版本，必须与 `manifest.json` 一致；留空表示不声明 |
| `artifacts.min_daemon_version` | 空 | 清单声明的最低 Daemon 版本 |
| `artifacts.targets` | `[darwin/arm64, linux/amd64, linux/arm64]` | 安装 allowlist，唯一事实源 |
| `artifacts.local_dir` | 空 | 本地制品目录：`manifest.json` + `podgents-agent-*` |
| `artifacts.github_repo` | `podgents/podgents` | GitHub Release 仓库 `owner/name` |
| `artifacts.github_token_env` | 空 | 读取可选只读令牌的环境变量名 |
| `limits.run_retry_max_attempts` | `5` | 单次运行最大尝试次数 |
| `limits.run_heartbeat_timeout` | `45s` | 运行租约心跳超时 |
| `limits.run_reconcile_timeout` | `60m` | 执行端失联后等待对账的上限 |
| `limits.result_submit_window` | `168h` | 结果延迟提交窗口 |
| `limits.automation_work_expiry` | `12h` | 自动化待办（尚未开始执行）的作废期限；`0` 表示不作废 |
| `limits.automation_run_timeout` | `45m` | 一次自动化运行的时长上限（含所有步骤）；步骤等的是 Agent 那次运行的结果，这是配方唯一的时钟 |
| `limits.log_retention` | `336h` | 日志保留期 |
| `limits.metrics_sample_interval` | `15s` | 指标采样周期 |
| `limits.event_replay_max` | `2000` | 事件重放上限 |
| `limits.event_stream_heartbeat` | `20s` | SSE 心跳周期；`<=0` 按 20s |
| `limits.max_upload_bytes` | `67108864` | 单文件上传上限（64 MiB） |
| `limits.run_context_budget_tokens` | `12000` | 单次运行上下文预算（token 估算） |
| `limits.skill_auto_update_interval` | `15m` | 自动更新技能的同步周期 |
| `deploy.rollout_timeout` | `2m` | 单目标发布就绪上限 |
| `deploy.poll_interval` | `2s` | 发布状态轮询周期 |
| `deploy.max_log_lines` | `1000` | 单次日志查询上限 |
| `deploy.log_follow_heartbeat` | `15s` | 日志跟随心跳 |
| `ssh.session_ttl` | `8h` | 终端会话硬上限 |
| `official_runtime.enabled` | `false` | 是否启用平台内置 Pi 执行主机；默认关闭，按需开启 |
| `official_runtime.daemon_binary` | 空 | 内置 Daemon 路径；空时取控制端同目录二进制 |
| `official_runtime.data_dir` | 空 | 内置运行时数据目录；空时从文件目录推导 |
| `official_runtime.control_plane_url` | 空 | 内置运行时回调地址；空时用回环监听地址 |
| `official_runtime.capacity` | `1` | 每个登记空间的并发运行数 |
| `llm.base_url` | 空 | 可选：OpenAI 兼容标题生成端点 |
| `llm.default_model` | 空 | 标题模型；留空用内置轻量默认值 |
| `llm.timeout` | `6s` | 标题生成上限 |
| `support.min_daemon_version` | `0.1.0` | 支持下限；低于此版本停止领取新工作 |
| `support.min_web_version` | `0.1.0` | Web 支持下限 |
| `support.min_kubernetes_version` | `1.27` | Kubernetes 支持下限 |
| `log.level` | `info` | 日志级别 |
| `log.format` | `json` | 日志格式 |
| `dev_tokens` | 空 | 仅 `dev` 环境：固定令牌到主体的映射；生产出现即拒绝启动 |

### 2.2 环境变量

| 变量 | 对应配置 | 备注 |
| --- | --- | --- |
| `PODGENTS_CONFIG` | 配置文件路径 | 等价于 `-config` |
| `PODGENTS_ENV` | `environment` | |
| `PODGENTS_INSTANCE_MODE` | `instance_mode` | |
| `PODGENTS_HTTP_ADDR` | `http.addr` | |
| `PODGENTS_HTTP_WEB_DIR` | `http.web_dir` | 镜像内为 `/app/web` |
| `PODGENTS_HTTP_COMPRESS` | `http.compress` | `true` / `false` |
| `PODGENTS_PUBLIC_URL` | `http.public_url` | 生成接入指令与 OAuth 回调 |
| `PODGENTS_SITE_ICP_NUMBER` | `site.icp_number` | 官网底部 ICP 备案号 |
| `PODGENTS_SITE_ICP_URL` | `site.icp_url` | 可选 ICP 备案查询链接 |
| `PODGENTS_DESKTOP_DOWNLOAD_URL` | `desktop.download_url` | |
| `PODGENTS_DATABASE_URL` | `database.url` | 必填；秘密 |
| `PODGENTS_SECRET_ENCRYPTION_KEY` | `secrets.encryption_key` | 必填；base64(32 字节) |
| `PODGENTS_FILES_DIR` | `storage.files_dir` | 镜像内为 `/data/files` |
| `PODGENTS_ARTIFACTS_VERSION` | `artifacts.version` | Daemon 制品固定版本 |
| `PODGENTS_ARTIFACTS_CONTROLPLANE_VERSION` | `artifacts.controlplane_version` | 控制端版本 |
| `PODGENTS_ARTIFACTS_WEB_VERSION` | `artifacts.web_version` | Web 版本 |
| `PODGENTS_ARTIFACTS_DESKTOP_VERSION` | `artifacts.desktop_version` | 桌面端版本 |
| `PODGENTS_ARTIFACTS_LOCAL_DIR` | `artifacts.local_dir` | |
| `PODGENTS_ARTIFACTS_GITHUB_REPO` | `artifacts.github_repo` | |
| `PODGENTS_ARTIFACTS_TARGETS` | `artifacts.targets` | 逗号分隔 |
| `PODGENTS_OFFICIAL_RUNTIME_ENABLED` | `official_runtime.enabled` | `true` / `false` |
| `PODGENTS_OFFICIAL_RUNTIME_BINARY` | `official_runtime.daemon_binary` | |
| `PODGENTS_OFFICIAL_RUNTIME_DIR` | `official_runtime.data_dir` | |
| `PODGENTS_OFFICIAL_RUNTIME_URL` | `official_runtime.control_plane_url` | |
| `PODGENTS_OFFICIAL_RUNTIME_CAPACITY` | `official_runtime.capacity` | |
| `PODGENTS_AGENT_ELEVATION_TTL` | `agent.elevation_ttl` | 默认 `15m` |
| `PODGENTS_MACHINE_CONNECT_TOKEN_TTL` | `machine.connect_token_ttl` | |
| `PODGENTS_MACHINE_HEARTBEAT_INTERVAL` | `machine.heartbeat_interval` | |
| `PODGENTS_MACHINE_OFFLINE_AFTER` | `machine.offline_after` | |
| `PODGENTS_SSH_SESSION_TTL` | `ssh.session_ttl` | |
| `PODGENTS_MAIL_MODE` | `auth.mail.mode` | |
| `PODGENTS_SMTP_HOST` / `PODGENTS_SMTP_PORT` | `auth.mail.host` / `port` | |
| `PODGENTS_SMTP_USERNAME` / `PODGENTS_SMTP_PASSWORD` / `PODGENTS_SMTP_FROM` | 邮件凭据与发件人 | 秘密 |
| `PODGENTS_GITHUB_CLIENT_ID` / `PODGENTS_GITHUB_CLIENT_SECRET` | `auth.github` | |
| `PODGENTS_GITLAB_CLIENT_ID` / `PODGENTS_GITLAB_CLIENT_SECRET` | `auth.gitlab` | |
| `PODGENTS_GOOGLE_CLIENT_ID` / `PODGENTS_GOOGLE_CLIENT_SECRET` | `auth.google` | |
| `PODGENTS_ALLOW_REGISTRATION` | `auth.allow_registration` | |
| `PODGENTS_AUTH_PROVIDERS` | `auth.providers` | 逗号分隔 |
| `PODGENTS_LOCALES` | `i18n.locales` | 逗号分隔 |
| `PODGENTS_SHUTDOWN_TIMEOUT` | `http.shutdown_timeout` | |
| `PODGENTS_EVENT_REPLAY_MAX` | `limits.event_replay_max` | |
| `PODGENTS_SKILL_AUTO_UPDATE_INTERVAL` | `limits.skill_auto_update_interval` | |
| `PODGENTS_LOG_LEVEL` | `log.level` | |
| `PODGENTS_LLM_API_KEY` | 标题模型密钥 | 只在环境变量；秘密 |
| `PODGENTS_LLM_BASE_URL` | `llm.base_url` | |
| `PODGENTS_LLM_DEFAULT_MODEL` | `llm.default_model` | |
| `PODGENTS_LLM_TIMEOUT` | `llm.timeout` | |

未列出的 YAML 字段只支持配置文件，不支持环境变量覆盖。

## 3. Daemon

配置路径：`--config` > `$XDG_CONFIG_HOME/podgents/daemon.yaml`（Windows `%APPDATA%\PodGents\daemon.yaml`）。
系统服务安装会生成实际配置；`daemon/configs/daemon.example.yaml` 只是字段说明。

| 字段 | 默认 | 环境变量 | 说明 |
| --- | --- | --- | --- |
| `data_dir` | `~/.local/share/podgents`；系统服务 `/var/lib/podgents` | `PODGENTS_DAEMON_DATA_DIR` | 数据、账本、日志与版本目录 |
| `log_file` | `<data_dir>/daemon.log` | — | Daemon 自身日志 |
| `log_level` | `info` | `PODGENTS_DAEMON_LOG_LEVEL` | |
| `capacity` | `2` | `PODGENTS_DAEMON_CAPACITY` | 本机并发执行数 |
| `official` | `false` | `PODGENTS_DAEMON_OFFICIAL` | 平台内置运行时标记 |
| `desktop` | `false` | `PODGENTS_DAEMON_DESKTOP` | 桌面端随包运行时标记；关掉自升级，二进制由桌面端替换 |
| `bundled_skills` | 空 | `PODGENTS_DAEMON_BUNDLED_SKILLS` | 随包技能目录 |
| `heartbeat` | `15s` | — | 心跳周期 |
| `tool_timeout` | `30s` | — | 单次控制面调用/探测超时 |
| `run_timeout` | `0` | — | 单次运行硬上限；`0` 表示不限 |
| `run_idle_timeout` | `2h` | — | 工具完全静默后的兜底 |
| `workspace_root` | `<data_dir>/workspaces` | `PODGENTS_DAEMON_WORKSPACE_ROOT` | 工作目录根 |
| `min_versions` | 内置已验证版本 | — | 工具最低支持版本 |
| `tools.claude_code` / `codex` / `pi` | 空（走 PATH） | — | 工具可执行文件覆盖 |
| `metrics.write_url` | 空 | — | 可选指标写入地址 |
| `metrics.token_file` | 空 | — | 指标令牌文件 |
| `metrics.categraf_dir` | 空 | — | 本机 Categraf 采集配置目录 |
| `metrics.managed_workspace` | 空 | — | 从空间接收采集设置 |
| `update.mode` | `notify` | `PODGENTS_DAEMON_UPDATE_MODE` | `auto`、`notify`、`off` |
| `update.window` | 空 | `PODGENTS_DAEMON_UPDATE_WINDOW` | 例 `02:00-05:00` |
| `update.max_defer` | `24h` | — | 忙碌时最多推迟 |
| `update.keep_versions` | `3` | — | 保留的历史版本数 |
| `registrations` | 禁止使用 | — | 旧版字段；出现即启动失败，登记在 `registrations.json` |

内部变量（由 service/daemon 子命令设置，不建议手改）：`PODGENTS_DAEMON_UPDATE_STATE`、
`PODGENTS_DAEMON_INFRA_STATE`、`PODGENTS_DAEMON_CONNECT_TOKEN`。
`PODGENTS_DAEMON_UPDATE_MODE` 也可以通过 `podgents daemon update policy --mode …` 写入配置。

## 4. CLI

| 变量/参数 | 默认 | 说明 |
| --- | --- | --- |
| `--config` / `PODGENTS_CLI_CONFIG` | `$XDG_CONFIG_HOME/podgents/cli.json` 或 `~/.config/podgents/cli.json` | 配置文件，0600 |
| `--server` / `PODGENTS_SERVER` | 配置文件 | 控制端地址 |
| `PODGENTS_TOKEN` | 配置文件 | 平台令牌；秘密 |
| `PODGENTS_LANG` / `LC_ALL` / `LC_MESSAGES` / `LANG` | 系统语言 | 人类可读输出语言 |
| `--output` | `table` | `table` 或 `json` |

`cli.json` 字段：`control_plane_url`、`token`、`language`。令牌只存本机，`config show` 脱敏。

## 5. 自部署 Compose

`deploy/self-hosted/docker-compose.yml` 读取同目录 `.env`（由 `env.example` 复制）。

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PODGENTS_IMAGE` | `podgents/podgents:<controlplane 版本>` | 控制端镜像（默认值随 `versions.env` 同步）；升级只换 tag |
| `PODGENTS_HTTP_BIND` | 空（全部网卡） | 可选绑定前缀，如 `127.0.0.1:`（配合反代使用） |
| `PODGENTS_PUBLIC_URL` | `http://localhost:8080` | 对外地址 |
| `PODGENTS_HTTP_PORT` | `8080` | 本机映射端口 |
| `PODGENTS_POSTGRES_VERSION` | `16` | PostgreSQL 镜像版本 |
| `PODGENTS_POSTGRES_USER` | `podgents` | 数据库用户 |
| `PODGENTS_POSTGRES_PASSWORD` | 必填 | 数据库密码；秘密 |
| `PODGENTS_POSTGRES_DB` | `podgents` | 数据库名 |
| `PODGENTS_SECRET_ENCRYPTION_KEY` | 必填 | base64(32 字节)；秘密 |
| `PODGENTS_OFFICIAL_RUNTIME_ENABLED` | `false` | 内置 Pi 运行时；开启后生效 |
| `PODGENTS_OFFICIAL_RUNTIME_CAPACITY` | `1` | 每空间并发 |
| `PODGENTS_OFFICIAL_RUNTIME_DIR` | `/data/runtime` | 运行时数据目录 |
| `PODGENTS_OFFICIAL_RUNTIME_URL` | 空（回环） | 内置运行时回调地址 |

`PODGENTS_DATABASE_URL` 由 compose 生成，不需要人工填写。`scripts/self-hosted.sh`
提供 `up`、`down`、`status`、`logs`、`backup`。

## 6. 构建与桌面端

构建变量见 [`BUILD.zh-CN.md`](BUILD.zh-CN.md#5-变量)。桌面端签名、公证和变体地址：

| 变量 | 说明 |
| --- | --- |
| `CSC_NAME` | macOS 签名身份，例如 `Developer ID Application: ...` |
| `APPLE_ID` / `APPLE_APP_SPECIFIC_PASSWORD` / `APPLE_TEAM_ID` | Apple ID 公证 |
| `APPLE_API_KEY` / `APPLE_API_KEY_ID` / `APPLE_API_ISSUER` | API key 公证 |
| `PODGENTS_DESKTOP_SERVER_URL` | 写入安装包的实例地址 |
| `PODGENTS_DESKTOP_UPDATE_URL` | 写入 `app-update.yml` 的 generic feed |
| `PODGENTS_DESKTOP_VERSION` / `PODGENTS_DESKTOP_FEED_URL` / `PODGENTS_DESKTOP_ZIP_URL` | 安装脚本的版本、feed 或直链 |
| `PODGENTS_DESKTOP_SHA256` | 直链安装时的 sha256 |
| `PODGENTS_DESKTOP_INSTALL_DIR` | 安装目录，默认 `/Applications` |
| `PODGENTS_DESKTOP_NO_LAUNCH` | `1` 表示安装后不启动 |
| `PODGENTS_DESKTOP_FORCE_INSTALL` | `1` 表示同版本也重新安装 |

## 7. 镜像构建参数

| 参数 | 默认 | 说明 |
| --- | --- | --- |
| `CONTROLPLANE_VERSION` / `DAEMON_VERSION` | `versions.env` | 写入控制端与 Daemon/CLI 二进制的版本 |
| `COMMIT` | `unknown` | 构建提交号 |
| `GOPROXY` | Go 自身默认值 | 拉取 Go 模块的代理；构建机访问不了 `proxy.golang.org` 时指定 |

镜像内置的 Pi 版本直接从仓库根 `versions.env` 的 `PI_VERSION` 读取，与桌面端内置 Pi 共用同一固定版本。

## 8. 服务与文件

- 控制端数据：PostgreSQL 16；所有业务表带 `workspace_id`。
- 空间文件：`storage.files_dir`，自部署镜像挂载 `/data`。
- Daemon 数据：`data_dir`，权限 0700；登记 `registrations.json`（0600）、运行账本
  `runs.jsonl`、工具日志 `logs/`、工作目录 `workspaces/`。
- CLI 配置：`cli.json`，权限 0600。
- 系统服务：Linux systemd、macOS LaunchAgent、Windows SCM；由
  `podgents daemon service install` 渲染，参考样例在 `deploy/systemd/`、`deploy/launchd/`。

文件布局与备份范围见 [`SELF-HOSTING.zh-CN.md`](SELF-HOSTING.zh-CN.md)。
