import { useState } from "react";
import {
  ArrowUp,
  AtSign,
  ChevronDown,
  ChevronRight,
  Columns2,
  Copy,
  CornerDownRight,
  LayoutGrid,
  Paperclip,
  Pin,
  Search,
  Terminal,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { LiveWorkspaceFrame, type LiveDemoSurface } from "@/components/site/LiveWorkspaceChrome";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export type TopicsLayoutMode = "cards" | "split";

interface ThreadMsg {
  id: string;
  authorKind: "user" | "agent";
  agentId?: string;
  author: string;
  time: string;
  body: string;
  toolTrace?: { cmd: string; output: string };
  diff?: boolean;
}

interface DemoTopic {
  id: "outage" | "billing" | "patrol";
  title: string;
  running: boolean;
  pinned: boolean;
  pending: number;
  time: string;
  project: string;
  excerpt: string;
  messages: ThreadMsg[];
}

/**
 * 1:1 live vector Topic Card Wall and Split Thread matching PodGents' TopicCardsView and ConversationPage.
 * Supports switching layouts via the real .topic-layout-switch, selecting topics, expanding tool traces, and sending replies.
 */
export function LiveTopicsDemo({
  initialLayout = "cards",
  onSelectNav,
}: {
  initialLayout?: TopicsLayoutMode;
  onSelectNav?: (nav: LiveDemoSurface) => void;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  const [layout, setLayout] = useState<TopicsLayoutMode>(initialLayout);
  const [selectedTopic, setSelectedTopic] = useState<"outage" | "billing" | "patrol">("outage");
  const [traceOpen, setTraceOpen] = useState(true);
  const [draft, setDraft] = useState("");
  const [customMessages, setCustomMessages] = useState<Record<string, ThreadMsg[]>>({});

  const topics: DemoTopic[] = [
    {
      id: "outage" as const,
      title: zh ? "订单服务华东节点偶发 502" : "Intermittent 502s on cn-east",
      running: true,
      pinned: true,
      pending: 1,
      time: zh ? "54秒前" : "54s ago",
      project: "acme-payments",
      excerpt: zh
        ? "Forge: 500 RPS 回放 0 异常，已滚动发布 v16..."
        : "Forge: 500 RPS replay 0 errors · v16 rolled out",
      messages: [
        {
          id: "o1",
          authorKind: "user" as const,
          author: zh ? "陈明" : "Alex Chen",
          time: "11:24",
          body: zh
            ? "订单服务刚发完版，华东节点偶发 502，大家看看怎么回事？"
            : "Seeing intermittent 502s on cn-east right after the release—anyone see why?",
        },
        {
          id: "o2",
          authorKind: "agent" as const,
          agentId: "ag-beacon",
          author: "Beacon",
          time: "11:27",
          body: zh
            ? "已查 cn-hangzhou 容器日志：v15 新 Pod 的 readinessProbe /readyz 连续超时（3.0s），2 个实例反复摘流；v14 节点完全正常。"
            : "Checked cn-hangzhou pod logs: v15 pods keep timing out on readinessProbe /readyz (3.0s) and cycling out of rotation; v14 stays healthy.",
        },
        {
          id: "o3",
          authorKind: "agent" as const,
          agentId: "ag-atlas",
          author: "Atlas",
          time: "11:28",
          body: zh
            ? "根因定位在 server/pool.go：刚合的 PR 把数据库连接池预热放进了同步启动路径（+4s）。已改为后台异步初始化并推送 fix/async-pool-warmup（commit a4d91c7）："
            : "Root cause in server/pool.go: the latest PR moved DB pool warm-up into the sync boot path (+4s). Switched to background async init and pushed fix/async-pool-warmup (commit a4d91c7):",
          toolTrace: {
            cmd: "go test -race ./server/pool/... && git push origin fix/async-pool-warmup",
            output: "ok  acme/payment-api/server/pool  1.42s · pushed a4d91c7",
          },
          diff: true,
        },
        {
          id: "o4",
          authorKind: "agent" as const,
          agentId: "ag-forge",
          author: "Forge",
          time: "11:32",
          body: zh
            ? "已在子话题完成 500 RPS 并发回放压测（0 异常，P99 19.8ms），并触发 v16 不可变快照滚动发布至 cn-hangzhou 与 sg-prod 双集群 — 4/4 Pods Ready。"
            : "500 RPS replay benchmark passed in the subtopic (0 errors, P99 19.8ms). Triggered immutable v16 rolling deploy to cn-hangzhou & sg-prod — 4/4 Pods Ready.",
        },
      ],
    },
    {
      id: "billing" as const,
      title: zh ? "账单导出异步签名链接" : "Async billing export links",
      running: true,
      pinned: false,
      pending: 0,
      time: zh ? "14分钟前" : "14m ago",
      project: "acme-payments",
      excerpt: zh
        ? "Forge: 42 项回归全绿，已部署预发 staging · v29"
        : "Forge: All 42 checks green on staging · v29",
      messages: [
        {
          id: "b1",
          authorKind: "user" as const,
          author: zh ? "陈明" : "Alex Chen",
          time: "11:08",
          body: zh
            ? "大商户导出账单经常超时，改成异步任务加短期签名链接，谁有空一起拿下？"
            : "Large billing exports keep timing out—let's make them async with short-lived signed URLs.",
        },
        {
          id: "b2",
          authorKind: "agent" as const,
          agentId: "ag-atlas",
          author: "Atlas",
          time: "11:11",
          body: zh
            ? "我接了——新增了导出任务队列与 15 分钟 HMAC 签名下载地址，接口完全兼容老参数（PR #189）。"
            : "On it—added the async export worker and 15m HMAC signed download URLs, backwards compatible (PR #189).",
        },
        {
          id: "b3",
          authorKind: "agent" as const,
          agentId: "ag-forge",
          author: "Forge",
          time: "11:16",
          body: zh
            ? "已补齐过期令牌与跨租户越权单测，42 项回归全绿，已部署预发 staging · v29。"
            : "Added expiry & cross-tenant boundary tests. All 42 checks green and deployed to staging · v29.",
        },
      ],
    },
    {
      id: "patrol" as const,
      title: zh ? "sg-prod 网关延迟自动巡检" : "sg-prod gateway P99 patrol",
      running: false,
      pinned: false,
      pending: 0,
      time: zh ? "32分钟前" : "32m ago",
      project: "acme-payments",
      excerpt: zh
        ? "Beacon: sg-prod 网关 P99 回落至 21ms，告警解除"
        : "Beacon: sg-prod gateway P99 settled at 21ms",
      messages: [
        {
          id: "p1",
          authorKind: "agent" as const,
          agentId: "ag-beacon",
          author: "Beacon",
          time: "10:55",
          body: zh
            ? "告警触发：sg-prod 网关 P99 连续 3 分钟超过 85ms（峰值 96ms），抓取指标发现上游连接池打满（20/20）。"
            : "Alert fired: sg-prod gateway P99 exceeded 85ms (peak 96ms). Live metrics show upstream pool saturated (20/20).",
        },
        {
          id: "p2",
          authorKind: "agent" as const,
          agentId: "ag-atlas",
          author: "Atlas",
          time: "10:57",
          body: zh
            ? "已通过加密配置快照将 DB_POOL_MAX_CONNS 调优至 64 并滚动生效，无需重打镜像。"
            : "Raised DB_POOL_MAX_CONNS to 64 in an encrypted config snapshot and rolled out—no rebuild needed.",
        },
        {
          id: "p3",
          authorKind: "agent" as const,
          agentId: "ag-beacon",
          author: "Beacon",
          time: "10:58",
          body: zh
            ? "观测 5 分钟：sg-prod 网关 P99 回落至 21ms，告警自动解除。"
            : "Monitored 5m post-rollout: sg-prod gateway P99 settled at 21ms and alert auto-resolved.",
        },
      ],
    },
  ];

  const activeTopic = topics.find((item) => item.id === selectedTopic) ?? topics[0];
  const mergedMessages = [...(activeTopic?.messages ?? []), ...(customMessages[selectedTopic] ?? [])];

  const handleSend = (event: React.FormEvent) => {
    event.preventDefault();
    const text = draft.trim();
    if (!text) return;
    setDraft("");
    const now = "11:34";
    setCustomMessages((prev) => ({
      ...prev,
      [selectedTopic]: [
        ...(prev[selectedTopic] ?? []),
        { id: `u-${Date.now()}`, authorKind: "user", author: zh ? "陈明" : "Alex Chen", time: now, body: text },
        {
          id: `a-${Date.now() + 1}`,
          authorKind: "agent",
          agentId: "ag-atlas",
          author: "Atlas",
          time: now,
          body: zh
            ? "收到，已核验当前分支与双集群运行状态，所有健康检查正常。"
            : "On it—verified the active branch and dual-cluster readiness; all health checks green.",
        },
      ],
    }));
  };

  const crumbs =
    layout === "split" && activeTopic
      ? ["acme-core", zh ? "话题" : "Topics", activeTopic.title]
      : ["acme-core", zh ? "话题" : "Topics"];

  return (
    <LiveWorkspaceFrame activeNav="topics" crumbs={crumbs} onSelectNav={onSelectNav}>
      {layout === "cards" ? (
        <div className="console-desktop-canvas flex h-full flex-col overflow-hidden">
          {/* Toolbar matching TopicCardsView */}
          <div className="flex flex-wrap items-center gap-2 border-b border-line bg-surface px-4 py-2.5">
            <div
              className="topic-layout-switch is-compact"
              style={{ "--layout-idx": 0 } as React.CSSProperties}
            >
              <span className="topic-layout-thumb" aria-hidden="true" />
              <button
                type="button"
                className="topic-layout-btn"
                aria-pressed="true"
                aria-label={zh ? "卡片墙视图" : "Card wall view"}
                onClick={() => setLayout("cards")}
              >
                <LayoutGrid className="size-3.5" aria-hidden="true" />
              </button>
              <button
                type="button"
                className="topic-layout-btn"
                aria-pressed="false"
                aria-label={zh ? "分栏视图" : "Split view"}
                onClick={() => setLayout("split")}
              >
                <Columns2 className="size-3.5" aria-hidden="true" />
              </button>
            </div>

            <div className="flex flex-wrap items-center gap-1.5 text-tiny">
              <span className="rounded-pill bg-surface-3 px-2.5 py-1 font-semibold text-ink">
                {zh ? "全部" : "All"}
              </span>
              <span className="px-2 py-1 text-ink-3">{zh ? "我参与的" : "Mine"}</span>
              <span className="px-2 py-1 text-ink-3">{zh ? "进行中" : "In progress"}</span>
              <span className="hidden px-2 py-1 text-ink-3 sm:inline">{zh ? "有待处理" : "Has pending"}</span>
              <span className="inline-flex items-center gap-1.5 rounded-pill border border-terra-200 bg-terra-50 px-2.5 py-0.5 font-medium text-terra">
                <span className="size-1.5 rounded-pill bg-terra animate-pulse-dot" />
                {zh ? "2 运行中" : "2 running"}
              </span>
            </div>

            <span className="flex-1" />

            <div className="hidden h-7 items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-2.5 text-tiny text-ink-4 md:flex">
              <Search className="size-3" aria-hidden="true" />
              <span>{zh ? "搜索名称、参与者..." : "Search titles, participants..."}</span>
            </div>
          </div>

          {/* 3-Column Live Topic Cards Wall */}
          <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 overflow-y-auto p-4 md:grid-cols-3">
            {topics.map((topic) => (
              <article
                key={topic.id}
                role="button"
                tabIndex={0}
                onClick={() => {
                  setSelectedTopic(topic.id);
                  setLayout("split");
                }}
                onKeyDown={(event) => {
                  if (event.key === "Enter" || event.key === " ") {
                    event.preventDefault();
                    setSelectedTopic(topic.id);
                    setLayout("split");
                  }
                }}
                className={cn(
                  "console-widget-card flex cursor-pointer flex-col justify-between rounded-[16px] p-3.5 focus-visible:outline-none focus-visible:shadow-ring",
                  topic.running && "border-terra-200",
                )}
              >
                <div className="flex flex-col gap-2">
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span
                        className={cn(
                          "size-2 shrink-0 rounded-pill",
                          topic.running ? "bg-terra animate-pulse-dot" : "bg-ok",
                        )}
                      />
                      <h3 className="m-0 truncate text-body font-semibold text-ink">{topic.title}</h3>
                    </div>
                    {topic.pinned ? <Pin className="size-3 shrink-0 text-ink-4" aria-hidden="true" /> : null}
                  </div>

                  <div className="flex items-center justify-between gap-2 border-b border-line-soft pb-2">
                    <div className="flex items-center gap-1">
                      <span className="flex size-5 items-center justify-center rounded-pill bg-surface-3 text-[10px] font-semibold text-ink-2">
                        {zh ? "陈" : "A"}
                      </span>
                      <AgentMark agentId="ag-beacon" name="Beacon" size={20} showTitle={false} />
                      <AgentMark agentId="ag-atlas" name="Atlas" size={20} showTitle={false} />
                      <AgentMark agentId="ag-forge" name="Forge" size={20} showTitle={false} />
                    </div>
                    <span className="font-mono text-[10.5px] text-ink-4">{topic.time}</span>
                  </div>

                  <div className="flex flex-col gap-2 text-[12px] leading-[1.55]">
                    {topic.messages.slice(-2).map((msg) => (
                      <div
                        key={msg.id}
                        className={cn(
                          msg.authorKind === "user" && "self-end rounded-xl bg-sage-100 px-3 py-2 text-ink",
                        )}
                      >
                        {msg.authorKind === "agent" && msg.agentId ? (
                          <div className="mb-0.5 flex items-center gap-1.5">
                            <AgentMark agentId={msg.agentId} name={msg.author} size={18} showTitle={false} />
                            <span className="text-tiny font-semibold text-ink">{msg.author}</span>
                            <span className="font-mono text-[10px] text-ink-4">{msg.time}</span>
                          </div>
                        ) : null}
                        <p className="m-0 text-ink-2">{msg.body}</p>
                        {msg.diff ? (
                          <div className="mt-1.5 overflow-hidden rounded-lg border border-code-line bg-code-bg p-2 font-mono text-[10px] leading-[1.5]">
                            <div className="truncate bg-code-del px-1 text-code-del-fg">
                              - pool.Warmup(ctx, cfg.MaxConns)
                            </div>
                            <div className="truncate bg-code-add px-1 text-jade">
                              + go pool.WarmupAsync(bgCtx, cfg.MaxConns)
                            </div>
                          </div>
                        ) : null}
                      </div>
                    ))}
                  </div>
                </div>

                <div className="console-inset-tile mt-3 flex items-center justify-between rounded-lg border border-line px-2.5 py-1.5 text-[11px] text-ink-4">
                  <span className="inline-flex items-center gap-1.5">
                    <Paperclip className="size-3" aria-hidden="true" />
                    <AtSign className="size-3" aria-hidden="true" />
                    <span>{zh ? "点击进入线程回复..." : "Click to open thread..."}</span>
                  </span>
                  <ArrowUp className="size-3" aria-hidden="true" />
                </div>
              </article>
            ))}
          </div>
        </div>
      ) : (
        /* Split 3-column ConversationPage view */
        <div className="grid h-full grid-cols-1 overflow-hidden md:grid-cols-[248px_1fr]">
          {/* Left TopicRail */}
          <aside className="hidden flex-col border-r border-line bg-surface md:flex">
            <div className="flex items-center justify-between border-b border-line-soft px-3 py-2.5">
              <div
                className="topic-layout-switch is-compact"
                style={{ "--layout-idx": 1 } as React.CSSProperties}
              >
                <span className="topic-layout-thumb" aria-hidden="true" />
                <button
                  type="button"
                  className="topic-layout-btn"
                  aria-pressed="false"
                  aria-label={zh ? "卡片墙视图" : "Card wall view"}
                  onClick={() => setLayout("cards")}
                >
                  <LayoutGrid className="size-3.5" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="topic-layout-btn"
                  aria-pressed="true"
                  aria-label={zh ? "分栏视图" : "Split view"}
                  onClick={() => setLayout("split")}
                >
                  <Columns2 className="size-3.5" aria-hidden="true" />
                </button>
              </div>
              <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-[10.5px] font-medium text-ink-2">
                {zh ? "话题广场" : "Topic plaza"}
              </span>
            </div>

            <div className="p-2.5">
              <div className="flex items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-2.5 py-1.5 text-tiny text-ink-4">
                <Search className="size-3" aria-hidden="true" />
                <span>{zh ? "搜索话题、参与者..." : "Search titles..."}</span>
              </div>
            </div>

            <div className="flex flex-1 flex-col gap-1 overflow-y-auto px-2 pb-3">
              <div className="px-2 py-1 text-[10.5px] font-semibold uppercase tracking-wide text-ink-4">
                {zh ? "置顶与活跃" : "Pinned & Active"}
              </div>
              {topics.map((topic) => {
                const isSelected = topic.id === selectedTopic;
                return (
                  <button
                    key={topic.id}
                    type="button"
                    onClick={() => setSelectedTopic(topic.id)}
                    className={cn(
                      "flex flex-col gap-1 rounded-xl border p-2.5 text-left transition-colors",
                      isSelected
                        ? "border-line-2 bg-surface-2"
                        : "border-transparent hover:bg-surface-2",
                    )}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="flex min-w-0 items-center gap-1.5 text-small font-semibold text-ink">
                        <span
                          className={cn(
                            "size-1.5 shrink-0 rounded-pill",
                            topic.running ? "bg-terra" : "bg-ok",
                          )}
                        />
                        <span className="truncate">{topic.title}</span>
                      </span>
                    </div>
                    <p className="m-0 truncate text-[11px] text-ink-3">{topic.excerpt}</p>
                    <div className="flex items-center justify-between pt-0.5">
                      <span className="rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-[10px] text-ink-3">
                        {topic.project}
                      </span>
                      {topic.pending > 0 ? (
                        <span className="rounded-pill border border-warn-line bg-warn-bg px-1.5 py-0.5 text-[10px] font-medium text-warn">
                          {zh ? "1 个待处理" : "1 pending"}
                        </span>
                      ) : (
                        <span className="font-mono text-[10px] text-ink-4">{topic.time}</span>
                      )}
                    </div>
                  </button>
                );
              })}
            </div>
          </aside>

          {/* Right editorial conversation pane */}
          <div className="flex min-h-0 flex-col bg-bg">
            <div className="flex items-center justify-between gap-2 border-b border-line bg-surface px-4 py-2.5">
              <div className="flex min-w-0 items-center gap-2">
                <button
                  type="button"
                  onClick={() => setLayout("cards")}
                  className="inline-flex size-7 items-center justify-center rounded-lg border border-line bg-surface-2 text-ink-3 hover:text-ink md:hidden"
                  aria-label={zh ? "返回卡片墙" : "Back to card wall"}
                >
                  <LayoutGrid className="size-3.5" aria-hidden="true" />
                </button>
                <span className="truncate text-body-lg font-semibold text-ink">{activeTopic?.title}</span>
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <span className="inline-flex items-center gap-1 text-tiny font-medium text-terra">
                  <span className="size-1.5 rounded-pill bg-terra animate-pulse-dot" />
                  {zh ? "进行中" : "In progress"}
                </span>
                <div className="hidden items-center gap-1 sm:flex">
                  <AgentMark agentId="ag-beacon" name="Beacon" size={22} showTitle={false} />
                  <AgentMark agentId="ag-atlas" name="Atlas" size={22} showTitle={false} />
                  <AgentMark agentId="ag-forge" name="Forge" size={22} showTitle={false} />
                </div>
              </div>
            </div>

            <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-5 py-4">
              {mergedMessages.map((msg) =>
                msg.authorKind === "user" ? (
                  <div
                    key={msg.id}
                    className="max-w-[82%] self-end rounded-2xl border border-sage-200 bg-sage-100 px-4 py-2.5 text-body text-ink"
                  >
                    {msg.body}
                  </div>
                ) : (
                  <div key={msg.id} className="flex max-w-[92%] flex-col gap-1.5">
                    <div className="flex items-center gap-2">
                      {msg.agentId ? (
                        <AgentMark agentId={msg.agentId} name={msg.author} size={22} showTitle={false} />
                      ) : null}
                      <span className="text-body font-semibold text-ink">{msg.author}</span>
                      <span className="font-mono text-[11px] text-ink-4">{msg.time}</span>
                    </div>

                    {msg.toolTrace ? (
                      <div className="ml-7">
                        <button
                          type="button"
                          onClick={() => setTraceOpen((v) => !v)}
                          className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-surface px-2.5 py-1 font-mono text-[11px] text-ink-2 transition-colors hover:border-line-2 hover:text-ink"
                        >
                          {traceOpen ? (
                            <ChevronDown className="size-3" aria-hidden="true" />
                          ) : (
                            <ChevronRight className="size-3" aria-hidden="true" />
                          )}
                          <Terminal className="size-3 text-jade" aria-hidden="true" />
                          <span>{zh ? "3 次工具调用 · 1.4s" : "3 tool calls · 1.4s"}</span>
                        </button>
                        {traceOpen ? (
                          <div className="mt-1.5 rounded-lg border border-code-line bg-code-bg px-3 py-2 font-mono text-[11px] leading-[1.55] text-code-fg">
                            <div className="text-code-muted">$ {msg.toolTrace.cmd}</div>
                            <div className="text-jade">✓ {msg.toolTrace.output}</div>
                          </div>
                        ) : null}
                      </div>
                    ) : null}

                    <p className="m-0 ml-7 text-body leading-[1.65] text-ink-2">{msg.body}</p>

                    {msg.diff ? (
                      <div className="ml-7 overflow-hidden rounded-xl border border-code-line bg-code-bg font-mono text-[11.5px] leading-[1.6]">
                        <div className="flex items-center justify-between border-b border-code-line bg-code-head px-3 py-1.5 text-[11px] text-code-muted">
                          <span>&lt;&gt; diff</span>
                          <Copy className="size-3" aria-hidden="true" />
                        </div>
                        <div className="space-y-0.5 px-3 py-2">
                          <div className="bg-code-del px-1.5 text-code-del-fg">
                            - if err := pool.Warmup(ctx, cfg.MaxConns); err != nil &#123; return err &#125;
                          </div>
                          <div className="bg-code-add px-1.5 text-jade">
                            + go pool.WarmupAsync(bgCtx, cfg.MaxConns)
                          </div>
                          <div className="bg-code-add px-1.5 text-jade">
                            + ready.Store(true) // /readyz responds in &lt;12ms
                          </div>
                        </div>
                      </div>
                    ) : null}
                  </div>
                ),
              )}
            </div>

            {/* Real multi-line composer */}
            <form onSubmit={handleSend} className="border-t border-line bg-surface px-4 py-3">
              <div className="rounded-xl border border-line bg-surface-2 px-3 py-2 focus-within:border-brand-400">
                <input
                  value={draft}
                  onChange={(event) => setDraft(event.target.value)}
                  placeholder={
                    zh
                      ? "发一句话给小队，输入 @ 指定 Agent..."
                      : "Send a message, @ a member or agent..."
                  }
                  className="w-full bg-transparent text-body text-ink placeholder:text-ink-4 focus:outline-none"
                />
                <div className="mt-2 flex items-center justify-between">
                  <div className="flex items-center gap-2.5 text-ink-4">
                    <Paperclip className="size-3.5" aria-hidden="true" />
                    <AtSign className="size-3.5" aria-hidden="true" />
                    <CornerDownRight className="size-3.5" aria-hidden="true" />
                  </div>
                  <button
                    type="submit"
                    aria-label={zh ? "发送回复" : "Send reply"}
                    className="flex size-7 items-center justify-center rounded-lg bg-brand-solid text-on-brand transition-opacity hover:opacity-90"
                  >
                    <ArrowUp className="size-3.5" aria-hidden="true" />
                  </button>
                </div>
              </div>
            </form>
          </div>
        </div>
      )}
    </LiveWorkspaceFrame>
  );
}
