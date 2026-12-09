# 架构

PodGents 是模块化单体：一个 Go 控制端、一个 PostgreSQL 数据库、一个 Web 客户端，以及每台执行
机器上可选的 Daemon。本文件说明模块划分、数据与契约边界，以及实现必须遵循的状态机。

## 1. 模块

```text
contracts/
  go/            Go 契约模块：事件、错误、状态、权限、动效映射 + contractgen
  api/v1/        OpenAPI 3.1（手写：认证、幂等、游标、错误）
  schema/v1/     生成的 JSON Schema 与状态迁移表
  errors/v1/     生成的错误码表
  permissions/v1/生成的权限点表
  animation/v1/  生成的动效参数与 Agent 在场映射
  ts/v1/         生成的 TypeScript 类型
  fixtures/      契约夹具（事件、授权判定）
server/          Go 控制端：cmd/podgents-controlplane + internal/{config,auth,httpapi,events,store,...}
daemon/          机器级 Daemon：一个进程，可登记多个工作空间
cli/             Go CLI 与统一入口 `podgents`（含 `podgents daemon ...`）
web/             React + TypeScript + Tailwind + shadcn/ui
desktop/         Electron 外壳：加载控制端随包的 Web 客户端
deploy/          自部署 Compose、开发用 PostgreSQL、systemd/launchd 参考单元
scripts/         版本、构建、打包、安装与发布脚本
docs/            架构、构建、配置、自部署、运行时基线
```

依赖方向单向，不允许反向或循环：

```text
web     -> contracts/schema + contracts/ts      （只消费生成产物）
desktop -> 控制端 / Web 产物                    （同一套界面，只提供窗口、连接与更新）
cli     -> contracts/go + 控制端 HTTP API       （不直接访问数据库）
daemon  -> contracts/go + 控制端 HTTP API
server  -> contracts/go + PostgreSQL
contracts/go -> 标准库
```

规则：

- 业务规则只写在 `server`。`cli` 与 `daemon` 不自建授权、状态或重试规则，只调用同一套服务端校验。
- `web` 只通过 API 与事件流读取数据，不复制服务端状态机；在场与进度由事件推导。
- `contracts/go/v1` 不访问文件、网络或数据库，只描述契约与纯函数推导。
- 首版不引入 Redis、消息队列或微服务；持久队列与领取使用 PostgreSQL 事务与行锁。

### 前端约定

- `web/src/styles/tokens.css` 是唯一的视觉来源；`tailwind.config.ts` 把颜色、圆角、阴影、字体与缓动
  指向这些变量，shadcn 的语义名也别名到同一套令牌。
- 登录后的每个页面共用一份 `PageScaffold` 与 `AppShell`（页头、页签、滚动与导航）；页面不再自建
  外壳。话题会话是唯一的三栏满高例外。
- 界面文案在 `web/src/lib/messages/`（由 `messages.ts` 汇总）中以稳定键维护，`zh-CN` 与 `en` 由类型强制完整；日期与数字
  用 `Intl` 按用户语言与时区格式化。
- 客户端只消费生成的契约产物，不复制服务端状态机。
- 减少动态效果有两个独立来源（系统偏好与产品设置），任一命中时组件不挂动画类。

## 2. 运行拓扑

- **控制端**：用一个二进制提供 REST API、SSE 事件流与 Web 产物，负责授权、持久化、调度与审计。
- **Daemon**：运行在承载工具的机器上，可登记多个工作空间，领取运行、启动工具进程、回报日志与结果，
  并提供终端会话。
- **官方运行时**：控制端镜像内置的 Daemon，默认关闭（`official_runtime.enabled`），开启后按空间
  登记为机器，与普通机器走同一条领取/租约路径。
- **桌面端**：复用同一份 Web 客户端；随包的本地运行时登记为登录用户的一台机器。

## 3. 持久化

| 数据 | 位置 | 规则 |
| --- | --- | --- |
| 业务数据 | PostgreSQL 16 | 所有业务表带 `workspace_id`，查询必须按空间过滤 |
| 事件日志 | `event_journal` | 主键 `(workspace_id, sequence)`；客户端唯一的断点续传游标 |
| 幂等键 | `idempotency_keys` | 主键 `(workspace_id, idempotency_key)`；同键异体拒绝 |
| 操作与提权 | `operation_journal` | `operation_id` 绑定目标、参数摘要、过期与外部证据 |
| 上传文件 | `storage.files_dir` | 每次下载重新校验话题可见范围 |
| Daemon 数据 | `data_dir`（0700） | 登记、运行账本、工具日志、工作目录、版本选择器 |
| CLI 配置 | `cli.json`（0600） | 控制端地址、令牌、语言 |

### 迁移

- 位置：`server/internal/migrations/sql/<version>_<name>.{up,down}.sql`，内嵌进二进制。
- `0001_baseline` 是归一化后的完整 schema；新迁移从 `0002` 开始，只增量扩展。修改基线或任何已发布
  迁移都会改变校验和，迁移器会拒绝启动。
- 每个迁移在单事务中执行，必须提供可回滚的 `down`；破坏性回滚在文件内注明数据影响。
- 发布流程显式执行 `podgents-controlplane migrate up`；`database.auto_migrate` 仅用于本地开发。
- 由归一化前迁移链升级上来的数据库会原地接管：迁移器把 `schema_migrations` 记录改写为基线，
  不重放 DDL。见 [SELF-HOSTING.zh-CN.md](SELF-HOSTING.zh-CN.md#5-升级)。

### SSH 网关与终端

- SSH 网关是可选能力，复用现有 HTTPS 端口上的 WebSocket（`/api/v1/shell/ssh`、`/api/v1/shell/web`）；
  远程桌面/浏览器实时画面与接管同样复用该端口的 WebSocket（`/api/v1/bot/stage/web`），不额外开放端口。
  反向代理必须为这三个入口转发升级头（见
  [SELF-HOSTING.zh-CN.md](SELF-HOSTING.zh-CN.md#反向代理与-websocket)）。
- SSH 用户名携带目标（`machine/<id>` 或 `pod/<集群>/<命名空间>/<pod>`），密码是平台令牌，每次建立
  通道都重新判定权限。机器终端需要 `infra.machine.shell`，Pod 终端需要
  `infra.cluster.pod_exec`；两者只按管理员判定，不可提权。
- 主机公钥由 `secrets.encryption_key` 派生（Ed25519），进程重启不变；
  `GET /api/v1/shell/gateway` 返回 WebSocket 路径与公钥。
- 机器终端由 Daemon 启动其系统账号的登录 shell（没有登录 shell 时回退 `/bin/sh`）。Pod 终端由
  控制端通过 Kubernetes `pods/exec` WebSocket 直接代理；平台创建的集群使用短时 `podgents-shell`
  身份，纳管集群沿用运维提交的凭据，该凭据必须允许 `pods/exec`。
- 会话记录（谁、目标、时间、退出码）写入审计；终端输出是短时帧，被读完即删除，关闭会话时清空，
  平台不保留命令输出。
- 每台机器最多 4 个并发终端，每个集群最多 4 个并发 Pod 终端；会话超过 60 秒没有执行端联系时关闭，
  机器终端记为 `daemon_lost`，Pod 终端记为 `pod_exec_lost`。官方运行时不是终端目标。

## 4. 契约

`contracts/` 是控制端、Daemon、CLI 与 Web 必须一致的全部内容的唯一事实源。生成产物已提交，
`contracts/go/v1/contract_test.go` 会重新生成并逐字节比对。

| 内容 | 事实源 | 生成产物 | 消费方 |
| --- | --- | --- | --- |
| 事件信封与载荷 | `go/v1/envelope.go`、`go/v1/events.go` | `schema/v1/event-*.json`、`ts/v1/event-*.ts` | 控制端、Daemon、CLI、Web |
| 错误码 | `go/v1/errors.go` | `schema/v1/api-error.schema.json`、`errors/v1/codes.json`、`ts/v1/api-error.ts` | 控制端、CLI、Web |
| 实例元信息 | `go/v1/meta.go` | `schema/v1/meta.schema.json`、`ts/v1/meta.ts` | 控制端、Web |
| 状态机 | `go/v1/states.go` | `schema/v1/state-transitions.json` | 控制端、Web |
| 权限点与角色 | `go/v1/permissions.go`、`go/v1/authz/` | `permissions/v1/permissions.json` | 控制端、CLI、Web |
| 在场与动效 | `go/v1/animation.go`、`go/v1/presence.go` | `animation/v1/*.json` | Web |
| HTTP API | `api/v1/openapi.yaml`（手写） | - | 控制端、Web、CLI |
| 夹具 | `fixtures/` | - | 契约测试、本地开发 |

版本规则：

- v1 内只允许向后兼容的增量：新增可选字段、事件类型、错误码与权限点。
- 重命名或删除字段、改变枚举语义、必填性或迁移方向，必须新开 `/api/v2`（事件用
  `schema_version: v2`，并在一个发行周期内双写）。
- 新增事件类型必须在同一次改动里补齐载荷、`requiredSubject`、夹具，以及状态或在场映射。

事件语义：

- `sequence` 是空间内唯一的排序游标。客户端从 `sequence + 1` 续传，不依赖到达顺序。
- 事件只描述已经发生的事实，用过去式命名。界面状态由事件推导，计时器不得伪造进度。
- `message.delivered` 表示已交给目标或其队列，`message.processed` 表示目标已消费；
  两者都不代表话题完成。
- `run.failed` 带 `failure_stage` 与 `retryable`；结果不明用 `run.result_unknown`，
  没有证据不得报告成功。
- 提权批准只对一个 `operation_id`（目标、参数摘要、过期时间）有效，晚到的批准不能复活已失效申请。

## 5. 状态机

可执行定义在 `contracts/go/v1/states.go`；服务端写状态前校验迁移。生成的
`schema/v1/state-transitions.json` 由 `go test ./contracts/go/...` 与 Go 源码比对。

### 运行（run）

| 状态 | 含义 | 允许迁移到 |
| --- | --- | --- |
| `queued` | 等待容量或串行槽位 | `leased`、`waiting`、`failed`、`cancelled` |
| `leased` | Daemon 已领取，租约有效 | `running`、`queued`（租约过期）、`waiting`、`failed`、`cancelled` |
| `running` | 执行中 | `succeeded`、`failed`、`unknown`、`waiting`、`cancelled` |
| `waiting` | 等待外部条件（机器离线、工具未登录、对账、容量） | `queued`、`failed`、`unknown`、`cancelled` |
| `failed` | 失败，带 `failure_stage` 与 `retryable` | 用户显式重试后 `queued` |
| `unknown` | 结果不明，需先核验 | 用户显式重试后 `queued` |
| `succeeded` / `cancelled` | 终态 | - |

- 同一话题同一 Agent 同时最多一个非终态运行；串行由调度层保证，不由客户端保证。
- 重试产生新的 `attempt_id`，逻辑工作与输入水位不变；被取代尝试的迟到回报会被拒绝
  （`attempt_superseded`）。
- 中止先写 `cancel_requested_at`；执行端读取控制接口后结束进程并回报 `cancelled`。
  排队中或租约已过期的运行由控制端直接落定。
- 心跳超时把运行转为 `waiting/reconciling`，不判定失败、不自动重跑；机器持续离线时收口为
  `unknown`（`stage=reconcile`），保留手动重试入口。

### 尝试（attempt）

`leased` -> `running` -> `succeeded | failed | unknown | cancelled`；租约在开始前过期则
`leased` -> `abandoned`。同一运行同时最多一个 `leased` 或 `running` 尝试，结果按 `attempt_id`
幂等。

### 消息（message）

`pending` -> `delivered` -> `processed`，允许 `pending`/`delivered` -> `failed` 与 `failed` ->
`pending`（重试）。送达不等于完成，处理消息也不等于话题完成。

### 讨论轮次（round）

`open` -> `ended`。结束本轮会停止未启动的自由回应，在途运行正常完成；不改变话题状态、
不取消外部动作、不影响子话题。整轮静默是推导值（`RoundSilence`），不是状态：需要所有参与者都已处理
当前水位，且没有执行中或排队中的运行。

### 提权操作（operation）

`requested` -> `approved | rejected | expired | voided`；`approved` -> `applied | failed | unknown |
expired | voided`；`unknown` -> `applied | failed`。超时、运行结束、目标或参数变化、权限被撤销都会
使其失效。批准人资格在批准时重新判定。

### 发布（release）与目标（target）

发布：`created` -> `deploying` -> `succeeded | partial | failed`；重试保持 `deploying`。
目标：`pending` -> `deploying` -> `verifying` -> `succeeded | failed | unknown`，目标被移除时为
`exited`。健康、入口与状态是三个字段；未配置入口的应用报告 `ingress: not_configured`，不因此判失败。
部分成功不得显示为成功。

### 话题工作项（work item）

`pending` -> `claimed` -> `completed`，或 `pending` -> `cancelled`。部分唯一索引保证同话题同 Agent
只有一条 `claimed`；`pending` 可以排队。结束本轮只取消不含明确触发（`mention`、`group_first`、
`group_handoff`、`direct`）的待处理项。完成项记录 `outcome=replied|no_reply|failed`；
`no_reply` 不进入聊天、不触发其他 Agent。同一来源事件与同一 Agent 只产生一条记录，多条触发路径合并。
交付给在途运行的新输入保持 `pending`，直到运行消费。

### 集群、节点、基础设施与构建

集群：`pending`、`installing`、`ready`、`degraded`、`unreachable`、`failed`、`detaching`、
`detached`、`destroying`、`destroyed`。连接失败（`connect_failed`）与集群自身故障
（`cluster_fault`）分开表达。解除纳管保留节点与负载；只有平台创建的集群可以销毁。

节点：`joining` -> `ready | not_ready` -> `draining` -> `drained` -> `removing` -> `removed`，
`drain_failed` 可重试回到 `draining`；未排空的节点不能移出。

基础设施操作：`queued` -> `running` -> `succeeded | failed | unknown | blocked`；重试只执行未成功的
步骤；租约过期转 `blocked`，不自动重跑。

构建：`queued` -> `running` -> `succeeded | failed | unknown | cancelled`，阶段为
`queued -> preparing -> resolving -> building -> pushing -> succeeded | failed`。重试创建新的构建记录
（`retry_of_build_id` + `attempt`）；成功构建必须带 `sha256:` digest。

## 6. 授权

可执行模型是 `contracts/go/v1/permissions.go` 与 `contracts/go/v1/authz` 中的参考实现；
`contracts/fixtures/authz/cases.json` 的夹具在所有入口逐条执行。

```text
用户操作：  与资源同一空间
           且 角色权限集包含该点
           且（应用相关 ? 本人持有该应用授权 : true）

使用 Agent：Agent 属于请求空间
           且（公开，或请求者是创建者，或创建者已安排该工作）

Agent 执行：与资源同一空间
           且（（发起人的个人授权包含该点
                 且 发起人角色权限集包含该点
                 且（应用相关 ? 发起人持有该应用授权 : true））
                或 持有效的单次提权）
```

- 授权跟着使用人走，而不是创建者：`agent_permission_grants` 按 (Agent, 用户) 各存一行，运行取发起人
  的那一份。公开只共享使用资格，其他用户首次使用需自行授权；授权上限是本人角色权限集，不能借公开
  Agent 越权。
- 管理员能管理 Agent 配置，不等于能使用私有 Agent，也不等于能修改别人的授权。
- 权限点按能力族分组（`collab`、`app_delivery`、`app_ops`、`infrastructure`、`workspace_admin`），
  完整点表生成到 `contracts/permissions/v1/permissions.json`。
- 打开任意命令执行环境的权限点（`infra.machine.shell`、`infra.cluster.pod_exec`）只按管理员判定，
  不可提权：SSH 会话无法在终端里等待一次批准。
- 读能力与基础协作能力（日志、指标、话题消息、文件）不可提权；缺少授权直接返回 `forbidden`，
  不制造“批准即得”的假象。
- Agent 执行与人使用同一个 `podgents` CLI 入口。控制端向执行端签发运行凭据，执行端把它放进工具
  进程的环境变量；一份凭据通用于所有命令，能做什么由上述权限点决定。
- 改变“谁有什么能力”的动作只属于人：提权审批、修改个人授权、恢复历史版本、超管转移、委托凭据管理、
  登录/会话/个人资料、空间创建与列表、删除记录回看。
- 错误判定顺序：`workspace_scope_mismatch`、`invalid_argument`（未知权限点）、`role_required`、
  `app_not_authorized`、`forbidden`、`elevation_expired`、`elevation_required`，最后放行。有效提权
  绑定 `operation_id`、权限点、空间、目标、参数摘要与过期时间。

## 7. 测试

- 契约测试重新生成 schema 并逐字节比对，校验夹具、状态迁移、动效参数与授权用例。
- 控制端测试覆盖认证、空间边界、统一错误、游标与 SSE 重放/重置。
- 需要 PostgreSQL 的用例在未设置 `PODGENTS_TEST_DATABASE_URL` 时跳过。每个测试命名空间使用
  `<管理库名>__<命名空间>` 的独占数据库，首次使用时重建，因此 `go test ./...` 可反复执行；
  数据库账号必须能创建与删除数据库。
- Daemon 测试覆盖单实例锁、目录权限、路径穿越、工具探测（“未确认即不支持”）与契约错误解码。
- 前端测试覆盖契约消费、在场推导、SSE 解析、表单与键盘行为；桌面端测试覆盖打包元信息与更新路径。

## 8. 交付约定

- 每个改动独立分支：`feat/<feature>`。
- 提交信息用英文，不写任务编号；一个提交只做一件事。
- 合入 `main` 前必须通过 `make version` 与 `make test`；有数据库变更时先核对最新迁移号再递增。
- 正常合并到 `main`，不 force、不绕过分支保护。
