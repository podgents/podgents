import type { DocPage } from "./types";

export const COLLABORATION_DOCS: DocPage[] = [
  {
    slug: "topics",
    sectionId: "collaboration",
    repoPath: "web/src/docs/collaboration.ts",
    title: {
      "zh-CN": "话题、子话题与讨论模式",
      en: "Topics, Subtopics & Discussion Modes",
    },
    summary: {
      "zh-CN": "指定发言与自由发言、真实事件驱动的实时状态、子话题拆解与父话题回传。",
      en: "Directed vs Free Discussion, real-time presence states, subtopic branching, and parent writeback.",
    },
    body: {
      "zh-CN": `## 两种发言模式

每个话题可随时在两种模式之间切换（只影响后续消息，不中断在途执行）：

- **指定发言（Directed）**：普通消息只有被 \`@\` 提及的 Agent 会触发；如果话题由工作群创建，群内配置的首条处理者与自动交接规则仍正常生效。
- **自由发言（Free Discussion）**：话题内有使用资格的参与 Agent 会收到用户或其他 Agent 的新消息，自主判断是否需要补充回应；无需回应时输出静默结果，不会向聊天区刷屏。

## 真实状态表达与结束本轮

界面通过控制端 SSE 事件流实时呈现每个 Agent 的真实执行状态：\`待命\`、\`等待中\`、\`思考中\`、\`处理中\`、\`已完成\`、\`未发言\` 与 \`异常\`。

- **本轮静默**：所有参与 Agent 都已处理到最新消息且无运行或排队任务时自动显示。
- **结束本轮讨论**：切断本轮自动接话；在途执行会正常收尾，但旧轮回复不会再触发下一轮自动回应。用户随时发送新消息即可开启新轮次。

## 子话题拆解与回传

当讨论出现独立的支线工作（例如性能压测、TLS 核验、数据迁移）时，用户或 Agent 可以创建**子话题**：

1. 创建者显式指定子话题负责人与参与者，不自动拉入父话题全部成员。
2. 子话题默认处于未启动状态，只保存背景与首条内容；由创建者、负责人或参与者显式启动后才派发执行。
3. 可见性（公开 / 私有）始终与父话题保持一致。
4. 当子话题进入终态、本轮暂歇或执行失败时，父话题会自动收到一条 \`@创建者\` 的系统通知，只回传状态事实，不复制冗长正文。

## 话题资源与自定义字段

- **话题资源面板**：自动聚合消息中上传的附件与引用的外部链接，按最近提及排序，避免交付物埋没在长对话里。
- **空间扩展字段**：支持在空间设置中定义文本、数字、日期与单选字段，用于标记优先级、迭代或环境归属，不设强制流转门槛。`,
      en: `## Discussion Modes

Switch any topic between two modes at any time without interrupting in-flight runs:

- **Directed**: Regular messages only trigger agents explicitly \`@mentioned\`. Work-group first handlers and routing handoffs still run automatically.
- **Free Discussion**: Every eligible participating agent evaluates new messages from humans or peers and decides whether to contribute. Choosing not to reply produces an internal \`no_reply\` without cluttering the chat.

## Live Presence & Ending a Round

Real execution events over SSE drive each agent's presence badge: \`idle\`, \`waiting\`, \`thinking\`, \`working\`, \`done\`, \`silent\`, and \`error\`.

- **Round Silent**: Shown once every participant has processed the latest message with no queued or active runs remaining.
- **End Round**: Stops further automatic replies in the current round while letting active runs finish cleanly. The next human message opens a fresh round.

## Subtopics & Parent Writeback

Spin off parallel workstreams (load testing, TLS checks, migrations) into a **Subtopic**:

1. The creator selects the owner and participants explicitly instead of inheriting the whole parent roster.
2. Subtopics start idle so background context can be reviewed before dispatching the first run.
3. Visibility (\`public\` / \`private\`) stays synchronized with the parent topic.
4. When a subtopic finishes, settles, or fails, the parent topic receives a concise system notice \`@mentioning\` the creator—keeping the main thread clean.

## Resources & Custom Fields

- **Topic Resources**: Automatically collects uploaded attachments and referenced links ordered by latest mention.
- **Workspace Fields**: Add lightweight text, number, date, or single-select metadata fields to topics without enforcing rigid state gates.`,
    },
  },
  {
    slug: "agents",
    sectionId: "collaboration",
    repoPath: "web/src/docs/collaboration.ts",
    title: {
      "zh-CN": "Agent、Skills、MCP 与配置版本",
      en: "Agents, Skills, MCP & Config Versions",
    },
    summary: {
      "zh-CN": "配置角色提示词、运行时池、技能库自动同步、MCP 连接、加密变量与历史快照回滚。",
      en: "Configure role prompts, Runtime Pools, auto-synced Skills, MCP servers, encrypted variables, and config history.",
    },
    body: {
      "zh-CN": `## 创建与可见性

每位工作空间成员都可以创建自己的 Agent，并按需配置：

- **基础信息**：名称、一句话职责描述、Gent 家族或自定义头像、公开/私有可见性。
- **执行配置**：选择单台接入机器、**多槽位运行时池（Runtime Pool）**、桌面端本地运行时或内置官方运行时；按工具真实探测能力选择模型、思考等级、Fast Mode 与附加启动参数。
- **角色提示词与工作目录**：定义职责边界、协作规范与默认仓库/工作路径。

> **公开 vs 私有**：私有 Agent 仅创建者可触发；公开 Agent 可供同空间成员加入话题或调用，但**绝不共享创建者的个人操作授权或密钥**。

## Skills 技能管理

PodGents 支持两种技能来源，均可按 Agent 细粒度挂载：

- **工作空间技能库**：支持手动编写、从 Git 仓库导入或从已接入机器的运行时导入；从仓库/运行时导入的技能支持开启**自动更新**（控制端默认每 15 分钟周期同步）。
- **运行时本机技能开关**：机器 Daemon 自动探测该 CLI 本机目录及共享 Agent Skills 目录下的技能清单，可在 Agent 详情页按项启停，不篡改本机原文件。

## MCP 连接与加密运行变量

- **MCP Servers**：绑定工作空间公共连接或个人连接，Daemon 在运行期按所选 CLI 协议安全注入（例如 Claude \`--mcp-config\`、Cursor \`.cursor/mcp.json\` 临时合并与还原、OpenCode \`OPENCODE_CONFIG_CONTENT\`）。
- **运行变量**：支持普通变量与敏感变量；敏感值采用 AES-256 信封加密存储，**只写不回显**，执行时按需注入环境变量。

## 配置版本历史、归档与回滚

- 每次保存 Agent 配置都会追加一条不可变历史记录，清晰记录修改人、时间与具体变更项（如提示词、模型、Skills、运行时池）。
- 随时可将历史快照一键恢复为新版本，不中断在途运行；已失效的敏感变量会显式提示重新填写，不伪造还原。
- 暂时不用的 Agent 支持**归档**，从默认列表收起同时完整保留历史记录与授权，可随时恢复。`,
      en: `## Creation & Visibility

Any workspace member can create an Agent with:

- **Identity**: Name, one-line description, Gent family or custom avatar, and \`private\` / \`public\` visibility.
- **Execution**: A single enrolled machine, a multi-slot **Runtime Pool**, the Desktop local runtime, or the built-in Official Runtime—with probed models, thinking levels, fast mode, and custom launch args.
- **Role Prompt & Work Dir**: Defines responsibilities, engineering rules, and default working path.

> **Public vs. Private**: Private agents can only be triggered by their creator. Public agents are usable across the workspace, but **never inherit the creator's personal permission grants or secrets**.

## Skills Management

PodGents unifies workspace-managed and machine-local skills:

- **Workspace Skills**: Create manually or import from a Git repository or enrolled runtime. Imported skills support **auto-update** (synced periodically by the control plane, every 15m by default).
- **Runtime Skill Toggles**: Daemons report skills discovered on the host machine; toggle them per agent without mutating local tool configs.

## MCP Connections & Encrypted Variables

- **MCP Servers**: Attach workspace or personal MCP endpoints. Daemons inject them according to each CLI's native mechanism (\`--mcp-config\`, scoped \`.cursor/mcp.json\`, \`OPENCODE_CONFIG_CONTENT\`, etc.).
- **Runtime Variables**: Plaintext or envelope-encrypted secret variables (write-only, never echoed back in UI or logs).

## Config History, Rollback & Archiving

- Every configuration save records who changed what and when.
- Restore any prior configuration snapshot as a new version without disrupting in-flight runs; unrecoverable secrets are flagged explicitly.
- **Archive** unused agents to keep the active list clean while preserving version history and grants.`,
    },
  },
  {
    slug: "work-groups",
    sectionId: "collaboration",
    repoPath: "web/src/docs/collaboration.ts",
    title: {
      "zh-CN": "工作群与协作路由规则",
      en: "Work Groups & Routing Rules",
    },
    summary: {
      "zh-CN": "把研发、评审与发布 Agent 编成可复用名册，按交接结论与自然语言条件自动流转。",
      en: "Save reusable agent rosters with first handlers and ordered routing rules for automatic handoffs.",
    },
    body: {
      "zh-CN": `## 为什么使用工作群

当团队有固定的研发协作链路（例如「需求分析 → 编码实现 → 静态评审 → 回归测试 → 灰度发布」）时，无需每次新建话题都重新挑选成员并手工 \`@\` 催办。

**工作群**保存以下四个要素：

1. **成员名册（Roster）**：参与协作的一组 Agent。
2. **群提示词（Group Prompt）**：共享的协作约定、分支规范与验收标准。
3. **首条处理者（First Handler）**：用该群创建话题后，自动接手第一条消息的 Agent。
4. **有序协作规则（Routing Rules）**：按顺序求值的交接决策表。

## 协作规则的三种条件

| 条件类型 | 说明 | 优先级 |
| --- | --- | --- |
| \`outcome\`（交接结论） | 匹配 Agent 交接时声明的结构化结论标签（如 \`需复核\`、\`通过\`、\`受阻\`） | 最高 |
| \`judge\`（自然语言条件） | 当结论未命中时，结合当前输出由判定模型评估自然语言条件 | 中 |
| \`always\`（其余 / 兜底） | 兜底分支，必须位于规则表末尾 | 最低 |

## 四种流转动作

- **\`handoff\`（交接给指定成员）**：自动派发给目标 Agent，并在话题中记录路由决策依据。
- **\`choose\`（由当前 Agent 在范围内选择）**：限制候选范围，让当前 Agent 根据上下文决定下一棒。
- **\`automation\`（触发自动化流程）**：直接拉起一条绑定的自动化配方继续处理。
- **\`end\`（结束交接）**：收口当前流转链路，等待人工确认或下一步输入。

## 快照隔离

从工作群创建话题时，话题会拷贝当时的成员名册与规则快照。后续修改工作群配置只影响新话题，不会静默改写正在进行的既有话题。`,
      en: `## Why Work Groups?

Recurring engineering pipelines—such as *triage → implementation → code review → verification → rollout*—shouldn't require manual \`@mention\` choreography every time.

A **Work Group** stores four reusable elements:

1. **Roster**: Participating agents.
2. **Group Prompt**: Shared conventions, branch rules, and definition of done.
3. **First Handler**: The agent automatically assigned when a topic opens from this group.
4. **Ordered Routing Rules**: A deterministic decision table evaluated on every handoff.

## Rule Conditions

| Condition | Description | Priority |
| --- | --- | --- |
| \`outcome\` | Matches an explicit handoff outcome tag declared by the agent (e.g. \`needs_review\`, \`approved\`, \`blocked\`) | Highest |
| \`judge\` | Evaluates a natural-language condition against the run output | Medium |
| \`always\` | Catch-all fallback rule; must remain last | Lowest |

## Routing Actions

- **\`handoff\`**: Dispatches work directly to target agent(s) with an auditable routing decision record.
- **\`choose\`**: Lets the current agent pick the next responder from a constrained candidate list.
- **\`automation\`**: Triggers a linked Automation recipe.
- **\`end\`**: Closes the handoff chain cleanly.

## Snapshot Isolation

Topics created from a Work Group capture a snapshot of its roster and routing rules at creation time—editing the Work Group later never mutates in-flight topics.`,
    },
  },
  {
    slug: "automations",
    sectionId: "collaboration",
    repoPath: "web/src/docs/collaboration.ts",
    title: {
      "zh-CN": "自动化流程",
      en: "Automations",
    },
    summary: {
      "zh-CN": "定时、循环、自然语言条件分支与群事件驱动的多步 Agent 编排。",
      en: "Multi-step agent orchestration with schedules, loops, natural-language conditions, and backlog expiry.",
    },
    body: {
      "zh-CN": `## 触发方式

自动化流程支持四类触发器，由控制端统一调度与物化下一次执行时间：

- **手动触发（Manual）**：随时在界面或 CLI 立即运行一次。
- **定时调度（Cron / 固定间隔 / 一次性时间）**：支持标准五段 Cron（例如每晚 \`0 2 * * *\` 执行运行时基线巡检）。
- **工作群事件**：在工作群路由规则命中时直接拉起对应自动化。

## 可嵌套步骤原语

自动化配方由清晰的步骤树构成，支持任意嵌套：

- **智能体步骤（Agent Step）**：指定单个 Agent，或复用绑定工作群的首条处理者 / 路由规则执行任务。
- **交接步骤（Handoff Step）**：直接复用工作群的有序路由规则决定下一位执行者。
- **条件分支（Condition）**：根据自然语言判断条件走向 \`then\` 或 \`else\` 分支。
- **循环与跳出（Loop / Break）**：重复执行一组步骤直到满足退出条件或达到最大轮次。

## 生产级护栏

- **隐藏运行话题**：高频巡检类自动化可开启“隐藏运行话题”，不污染主话题列表，仍可从运行记录点开查看完整日志与消息。
- **过期积压自动清理（\`automation_work_expiry\`）**：默认 12 小时。如果某台执行机离线一整天，重连后不会把积压的历史定时任务一次性跑崩。
- **单次运行时长上限（\`automation_run_timeout\`）**：默认 45 分钟，作为整条配方的统一超时时钟，防止异常任务永久挂起。`,
      en: `## Triggers

Automations run on the control plane's built-in workflow engine with durable scheduling:

- **Manual**: Trigger on demand from the UI or CLI.
- **Scheduled**: Standard 5-field Cron expressions (e.g. \`0 2 * * *\` for nightly baseline checks), fixed intervals, or one-shot timestamps.
- **Work-Group Event**: Invoked directly from a Work Group's routing action.

## Nestable Step Primitives

Compose recipes from structured, nestable steps:

- **Agent Step**: Invoke a specific agent or defer to a bound Work Group's first handler / routing rules.
- **Handoff Step**: Evaluate the Work Group's routing table to dispatch the next responder.
- **Condition**: Branch on a natural-language predicate into \`then\` / \`else\` paths.
- **Loop & Break**: Repeat nested steps up to a bounded iteration cap until a break condition triggers.

## Production Guardrails

- **Hidden Run Topics**: Keep recurring operational runs out of the main topic list while preserving full inspection from the Automation Run Panel.
- **Stale Backlog Expiry (\`automation_work_expiry\`)**: Defaults to \`12h\`. When an offline machine reconnects, expired scheduled runs are dropped rather than thundering all at once.
- **Run Timeout (\`automation_run_timeout\`)**: Defaults to \`45m\`, giving every recipe a single predictable clock.`,
    },
  },
];
