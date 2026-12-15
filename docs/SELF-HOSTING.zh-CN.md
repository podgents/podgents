# 自部署

同一份控制端镜像在同一源上同时提供 API 与 Web 客户端，唯一必需的外部依赖是 PostgreSQL 16，
不需要 Redis、消息队列、对象存储，也不连接任何托管服务。全部配置项见
[CONFIGURATION.md](CONFIGURATION.zh-CN.md)。

## 1. 用 Docker Compose 安装

前置：Docker 24+ 与 Compose v2、2 vCPU、2 GiB 内存、10 GiB 磁盘起。

```bash
# 在仓库根构建镜像（版本取 versions.env）
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

cd deploy/self-hosted
cp env.example .env
# 必填：PODGENTS_POSTGRES_PASSWORD、PODGENTS_SECRET_ENCRYPTION_KEY、PODGENTS_PUBLIC_URL
openssl rand -base64 32          # 填入 PODGENTS_SECRET_ENCRYPTION_KEY
docker compose up -d
# 或在仓库根执行：scripts/self-hosted.sh up
docker compose ps                # controlplane 变为 healthy
```

首次启动顺序由 compose 保证：`postgres` 健康 -> 一次性 `migrate` 服务执行 `migrate up`（失败即退出，
控制端不会在未迁移的库上启动）-> `controlplane` 通过 `/readyz`。

验证：

```bash
curl -fsS http://localhost:8080/healthz        # {"status":"ok",...}
curl -fsS http://localhost:8080/readyz         # 数据库可用时才 ok
curl -fsS http://localhost:8080/api/v1/meta    # 实例名、版本与实际生效的 limits
```

浏览器打开 `PODGENTS_PUBLIC_URL` 注册首个账号并创建空间。反向代理只需转发 `/`；
SSE（`/api/v1/workspaces/*/events/stream`）需要关闭代理缓冲并放宽读超时。

### 压缩

客户端带 `Accept-Encoding: gzip` 时，控制端自己压缩 JSON 响应；`text/event-stream`、已编码的制品下载
与小于 1 KiB 的响应保持原样。默认路径不需要额外配置，但代理不能破坏它：

- 不要对 `/api/` 重写或删除 `Content-Encoding`。
- 若由代理压缩，`gzip_types` 必须包含 `application/json`（nginx/openresty 默认没有）。
- 若设置了 `gzip_proxied`，至少包含 `any`（或 `auth`），否则带 `Authorization` 的请求不会被压缩。

只由代理压缩时，把 `http.compress` 设为 `false`，并使用
`gzip on; gzip_types application/json; gzip_proxied any; gzip_min_length 1024;`。两边不要同时压缩。

### 反向代理与 WebSocket

`podgents ssh`（`/api/v1/shell/ssh`）、Web 终端（`/api/v1/shell/web`）与远程桌面/浏览器实时画面及接管（`/api/v1/bot/stage/web`）均在现有 HTTPS 端口的 WebSocket 上传输。把以下配置放进站点的 `server { }`，其余 `/` 仍转发控制端（请在代理块中配置 `proxy_set_header X-Forwarded-Proto $scheme;`，以便在 HTTPS 请求下正确下发 HSTS 响应头）：

```nginx
location = /api/v1/shell/ssh {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

location = /api/v1/shell/web {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

location = /api/v1/bot/stage/web {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 28800s;
    proxy_send_timeout 28800s;
}

# 其他终端接口是普通 HTTP，但同样不能缓冲。
location ^~ /api/v1/shell/ {
    proxy_pass http://controlplane:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
}
```

`proxy_read_timeout` 覆盖 8 小时会话上限。Web 终端每 30 秒发送 WebSocket ping，CLI 的 SSH 传输每
30 秒发送 keepalive，`/api/v1/bot/stage/web` 每 25 秒发送 WebSocket ping。未透传 `Upgrade` /
`Connection "upgrade"`（例如兜底 `location /` 清空了 `Connection` 头）时，终端与远程桌面/实时画面连接在握手阶段会报 `400 Bad Request`。

## 2. 秘密与持久化

| 数据 | 位置 | 备份方式 |
| --- | --- | --- |
| 数据库（全部业务数据） | 卷 `podgents_podgents-db` | `pg_dump` 逻辑备份（第 6 节） |
| 空间文件 | 卷 `podgents_podgents-data`（容器内 `/data/files`） | 卷打包 |
| 官方运行时数据 | 卷 `podgents_podgents-data`（容器内 `/data/runtime`） | 与卷一起打包 |
| 秘密（连接凭据、镜像仓库密码） | 数据库内密文，密钥来自 `PODGENTS_SECRET_ENCRYPTION_KEY` | 与数据库一起备份，密钥单独保管 |

`PODGENTS_SECRET_ENCRYPTION_KEY` 只在环境变量中，重启与升级必须保持不变。丢失后密文无法解密，
界面会显示为不可用，不会伪装成功。不要把 `.env` 提交到仓库。

## 3. 注册、邮件与第三方登录

```yaml
auth:
  allow_registration: false   # 只允许邀请加入
  providers: [password, email, github, google]
  mail:
    mode: smtp                # email 验证码与找回密码需要
```

SMTP 凭据来自 `PODGENTS_SMTP_HOST`、`PORT`、`USERNAME`、`PASSWORD` 与 `FROM`。GitHub/Google 还需在
OAuth 应用里登记回调 `https://<实例>/login/oauth/github`（或 `/google`），并注入
`PODGENTS_GITHUB_CLIENT_ID`/`_SECRET` 与 `PODGENTS_GOOGLE_CLIENT_ID`/`_SECRET`。未配置凭据的方式
不会出现在登录页。

## 4. 官方运行时

镜像自带 Pi 与本地执行主机，默认不启用。把 `official_runtime.enabled` 设为 `true`（或
`PODGENTS_OFFICIAL_RUNTIME_ENABLED=true`）后，控制端才会登记执行主机，并在创建 Agent 时提供
“官方运行时”。模型地址、协议、模型清单与密钥在“设置 -> 模型服务”里按空间配置，密钥只写不读。
内置 Pi 版本固定在 `versions.env`（`PI_VERSION`），跟随镜像重新构建升级。

官方运行时与控制端共用容器与账号：只用于受信任的单团队部署，托管多租户需要额外的运行级隔离。
`/api/v1/meta` 的 `features.official_runtime` 是开通检查项，托管实例启动时会记录同账号边界的告警。
平台不会给官方运行时下发集群或构建任务。

## 5. 升级

1. 先备份（第 6 节）。升级不会自动回退数据；`migrate down` 只回退表结构。
2. 把发行包内的 `controlplane.yaml` 与本机挂载配置 diff 一次，补齐新增键。新增键默认为空且契约省略
   空值，少一个键不会报错，但依赖它的功能会静默失效（例如缺少 `artifacts.desktop_version` 会导致
   桌面端更新检查拿不到目标版本）。
3. 换镜像 tag 后拉起：`PODGENTS_IMAGE=podgents/podgents:<新版本> docker compose up -d`。
   `migrate` 服务先执行 `migrate up`，迁移在单事务中执行，失败则不启动控制端。
4. 检查 `curl /api/v1/meta`、`docker compose ps`，并确认依赖的字段真的出现在响应里。配置留空而
   manifest 声明了版本时，启动日志会打 `artifacts_component_version_unset`。
5. 不兼容迁移会让 `migrate up` 明确报错：保持旧镜像并回滚数据库备份，不要用 `migrate down`
   代替备份恢复。

数据库 schema 已归一化为单一基线。由更早版本创建的数据库会被 `migrate up` 原地接管：迁移器写入基线
记录并跳过 DDL 重放，不需要手工操作。

### Daemon 升级

Linux 与 macOS 上的 Daemon 由版本选择器托管，升级只改写数据目录里的选择器，不需要重新生成接入指令，
也不需要 root 修改服务单元。

```bash
podgents daemon update policy --mode notify   # auto | notify（默认）| off
podgents daemon update status

# 界面：基础设施 -> 机器 -> 选择目标后推送
# 或：POST /api/v1/workspaces/<id>/machines/updates {"machine_ids":[...]}
```

推送流程：心跳下发目标版本 -> 空闲时下载并校验 sha256 -> 写入 `data_dir/bin/versions/<version>-<sha>`
-> 排空在途任务 -> 写选择器并退出 -> 服务管理器拉起新版本 -> 登记并确认心跳后算就绪。第三次启动仍未
就绪则回退上一版本，该制品 hash 进入 `bin/blocked.json` 隔离名单。

- 所有产物共用一个发布版本。`artifacts.version`、`manifest.json` 与 `podgents-agent-*` 文件名必须
  一致，不一致时控制端失败关闭。
- 是否收敛用版本字符串相等判断，是否推送用 semver 比较。换了版本号但没有对应制品会被拒绝
  （`target_not_in_release`）；不接受 `latest`。
- 安装了特权执行器的机器把 infra 单元作为第二个托管单元（`service-run --role infra`）；
  升级后在无在途基础设施步骤的窗口重启 `podgents-daemon-infra` 对齐版本。
- `update_capabilities` 里没有 `update-v1` 的安装，重跑一次安装脚本即可（会带
  `service install --managed`）。
- 低于 `support.min_daemon_version` 的 Daemon 停止领取新工作，页面显示“版本过低”；在途任务不受影响。

## 6. 备份与恢复

```bash
# 备份：数据库 + 文件卷 + 版本标记（等价于 scripts/self-hosted.sh backup）
mkdir -p backup
docker compose exec -T postgres pg_dump -U podgents -Fc podgents > backup/podgents-$(date +%F).dump
docker run --rm -v podgents_podgents-data:/data:ro -v "$PWD/backup":/backup alpine \
  tar -czf /backup/podgents-files-$(date +%F).tar.gz -C /data .
curl -fsS http://localhost:8080/api/v1/meta > backup/meta-$(date +%F).json
```

```bash
# 恢复：先停止控制端，恢复数据库与文件，再启动
docker compose stop controlplane
docker compose exec -T postgres pg_restore -U podgents -d podgents --clean --if-exists < backup/<dump>
docker run --rm -v podgents_podgents-data:/data -v "$PWD/backup":/backup alpine \
  sh -c 'rm -rf /data/* && tar -xzf /backup/<files.tar.gz> -C /data'
docker compose start controlplane
```

恢复后核对：登录已有账号、打开带附件的话题、发布历史与统计可查询。`PODGENTS_SECRET_ENCRYPTION_KEY`
必须与备份时一致，否则秘密无法解密。

## 7. 没有隐藏的官方依赖

自部署实例的外部依赖只有：PostgreSQL、可选的 SMTP、以及运维自己接入的 Git 仓库、镜像仓库与
Kubernetes 集群。仓库内没有指向官方服务的固定地址：OAuth 端点只在配置了客户端凭据时使用，且地址
可配置。构建、发布、日志与指标都在用户自己的机器与集群上执行。离线环境可完成安装、登录、
空间/话题/文件操作。

## 8. 不使用容器

发行包 `podgents-<version>-<os>-<arch>.tar.gz` 内含：

```text
podgents-controlplane     控制端二进制
web/                     Web 产物（配置 http.web_dir 指向它）
controlplane.yaml        生产配置样例（secret 与 database.url 用环境变量注入）
```

包内 `http.web_dir` 与 `storage.files_dir` 是相对路径（`web`、`data/files`），在解包目录直接运行：

```bash
PODGENTS_DATABASE_URL='postgres://...' \
PODGENTS_SECRET_ENCRYPTION_KEY="$(openssl rand -base64 32)" \
./podgents-controlplane migrate up -config controlplane.yaml
PODGENTS_DATABASE_URL='postgres://...' PODGENTS_SECRET_ENCRYPTION_KEY='...' \
./podgents-controlplane serve -config controlplane.yaml
```

`podgents-agent-<version>-<os>-<arch>.tar.gz` 内含单个 `podgents`（CLI + Daemon）。解包后运行
`./podgents daemon service install --managed` 安装托管服务，再用
`./podgents daemon enroll --server <url> --token <connect-token>` 接入空间。服务定义由命令按当前
平台渲染，`deploy/systemd/`、`deploy/launchd/` 只是参考样例。
