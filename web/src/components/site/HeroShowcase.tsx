import { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Bell,
  Bot,
  Boxes,
  Check,
  CheckCircle2,
  FileCode2,
  Globe,
  LayoutDashboard,
  Lock,
  MessageSquare,
  Package,
  Pause,
  Play,
  Plus,
  Rocket,
  RotateCcw,
  Search,
  SendHorizontal,
  Server,
  Sparkles,
} from "lucide-react";

import { AgentAvatarStack, AgentMark, ToolBadge } from "@/components/agents/AgentMark";
import { LogoMark } from "@/components/brand/Logo";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Badge } from "@/components/ui/badge";
import { StatusDot } from "@/components/ui/pill";
import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { useReducedMotion } from "@/providers/preferences";

type WorkspaceView = "topics" | "console" | "apps" | "monitoring";
type ScenarioKey = "outage" | "feature" | "patrol";

interface CrewMember {
  id: "atlas" | "forge" | "beacon";
  name: string;
  tool: AgentTool;
  roleZh: string;
  roleEn: string;
}

interface TurnMessage {
  id: string;
  sender: "atlas" | "forge" | "beacon";
  text: string;
  resultChip: string;
  appearAtStep: number;
}

interface ScenarioConfig {
  id: ScenarioKey;
  title: string;
  tag: string;
  humanPrompt: string;
  resources: string[];
  stepStates: Record<
    number,
    Record<CrewMember["id"], { status: "reading" | "working" | "speaking" | "silent" | "done"; label: string }>
  >;
  turns: TurnMessage[];
}

const CREW: CrewMember[] = [
  { id: "beacon", name: "Beacon", tool: "gemini", roleZh: "运维与发布", roleEn: "Ops" },
  { id: "atlas", name: "Atlas", tool: "claude-code", roleZh: "后端研发", roleEn: "Backend" },
  { id: "forge", name: "Forge", tool: "codex", roleZh: "测试验证", roleEn: "QA" },
];

const MAX_STEP = 4;

function buildOverviewSeries(zh: boolean): QuerySeries[] {
  const nowMs = Date.now();
  const count = 16;
  const presets = [
    { id: "cl-hz", name: "cn-hangzhou", base: 22, amp: 4 },
    { id: "cl-sg", name: "sg-prod", base: 26, amp: 5 },
  ];
  return presets.map((item, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * 180_000;
      const val = Number((item.base + Math.sin(i * 0.5 + idx * 1.2) * item.amp).toFixed(1));
      return { ts, value: val };
    });
    return {
      series_id: idx + 1,
      metric_name: zh ? "集群 P99 (ms)" : "Cluster P99 (ms)",
      target_kind: "cluster",
      target_id: item.id,
      plugin: "kube",
      labels: { cluster_name: item.name },
      latest: points[points.length - 1]?.value ?? item.base,
      points,
    };
  });
}

function buildScenarios(zh: boolean): Record<ScenarioKey, ScenarioConfig> {
  return {
    outage: {
      id: "outage",
      title: zh ? "订单服务华东节点偶发 502" : "Intermittent 502s on cn-east",
      tag: zh ? "自由讨论" : "Free",
      humanPrompt: zh
        ? "订单服务刚发完版，华东节点偶发 502，大家看看怎么回事？"
        : "Seeing intermittent 502s on cn-east right after the release—anyone see why?",
      resources: ["server/pool.go", "payment-api · v16"],
      stepStates: {
        0: {
          beacon: { status: "reading", label: zh ? "阅读中" : "Reading" },
          atlas: { status: "reading", label: zh ? "阅读中" : "Reading" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        1: {
          beacon: { status: "working", label: zh ? "查集群日志" : "Reading logs" },
          atlas: { status: "working", label: zh ? "查变更提交" : "Checking diff" },
          forge: { status: "silent", label: zh ? "暂不插话" : "Staying quiet" },
        },
        2: {
          beacon: { status: "speaking", label: zh ? "已定位现象" : "Spoke up" },
          atlas: { status: "working", label: zh ? "提交修复" : "Patching" },
          forge: { status: "reading", label: zh ? "准备压测" : "Standing by" },
        },
        3: {
          beacon: { status: "done", label: zh ? "待发布" : "Ready" },
          atlas: { status: "speaking", label: zh ? "补丁就绪" : "Patched" },
          forge: { status: "working", label: zh ? "并发压测" : "Load testing" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已上线 v16" : "Shipped v16" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "done", label: zh ? "压测通过" : "Verified" },
        },
      },
      turns: [
        {
          id: "t1",
          sender: "beacon",
          text: zh
            ? "v15 新 Pod 的 readinessProbe 连续超时，2 个实例反复摘流；v14 节点完全正常。"
            : "v15 pods keep failing readinessProbe on startup and cycling out of rotation; v14 stays healthy.",
          resultChip: "cn-east · 2/4 Ready",
          appearAtStep: 2,
        },
        {
          id: "t2",
          sender: "atlas",
          text: zh
            ? "刚合的 PR 把连接池预热放进了同步启动路径，耗时涨到 4s。已改异步初始化并提分支。"
            : "Latest PR moved pool warm-up into the sync boot path (+4s). Switched to async init and pushed.",
          resultChip: "server/pool.go +6 -2",
          appearAtStep: 3,
        },
        {
          id: "t3",
          sender: "forge",
          text: zh
            ? "500 RPS 并发回放 0 异常，已联动 Beacon 滚动发布 v16 至双集群，4/4 Pod 就绪。"
            : "500 RPS replay passed with 0 errors. Triggered v16 rolling deploy—4/4 Pods Ready.",
          resultChip: zh ? "v16 已上线 · 4/4 Ready" : "v16 Live · 4/4 Ready",
          appearAtStep: 4,
        },
      ],
    },
    feature: {
      id: "feature",
      title: zh ? "账单导出异步签名链接" : "Async billing export links",
      tag: zh ? "自由讨论" : "Free",
      humanPrompt: zh
        ? "大商户导出账单经常超时，改成异步任务加短期签名链接，谁有空一起拿下？"
        : "Large billing exports keep timing out—let's make them async with short-lived signed URLs.",
      resources: ["billing/export_job.go", "staging · v29"],
      stepStates: {
        0: {
          beacon: { status: "silent", label: zh ? "静默监听" : "Listening" },
          atlas: { status: "reading", label: zh ? "评估方案" : "Reviewing" },
          forge: { status: "reading", label: zh ? "查看接口" : "Checking API" },
        },
        1: {
          beacon: { status: "silent", label: zh ? "暂不插话" : "Staying quiet" },
          atlas: { status: "working", label: zh ? "编写接口" : "Coding API" },
          forge: { status: "working", label: zh ? "补全用例" : "Writing tests" },
        },
        2: {
          beacon: { status: "silent", label: zh ? "等待合入" : "Watching" },
          atlas: { status: "speaking", label: zh ? "完成实现" : "Implemented" },
          forge: { status: "working", label: zh ? "安全校验" : "Auditing" },
        },
        3: {
          beacon: { status: "working", label: zh ? "构建镜像" : "Building" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "speaking", label: zh ? "评审通过" : "Approved" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已发预发" : "In Staging" },
          atlas: { status: "done", label: zh ? "已完成" : "Done" },
          forge: { status: "done", label: zh ? "已完成" : "Done" },
        },
      },
      turns: [
        {
          id: "f1",
          sender: "atlas",
          text: zh
            ? "我接了——新增了导出任务队列和 15 分钟 HMAC 签名下载地址，接口兼容老参数。"
            : "On it—added the async export worker and 15m HMAC signed download links, backwards compatible.",
          resultChip: "PR #184 ready",
          appearAtStep: 2,
        },
        {
          id: "f2",
          sender: "forge",
          text: zh
            ? "已补齐过期令牌与越权访问单测，42 项回归全过，可发预发环境验收。"
            : "Added expiry and cross-tenant boundary tests. All 42 checks green—ready for staging.",
          resultChip: "42/42 tests ✓",
          appearAtStep: 3,
        },
        {
          id: "f3",
          sender: "beacon",
          text: zh
            ? "已用固定 Commit 快照构建并部署到 staging，健康检查全绿。"
            : "Built the immutable commit snapshot and deployed to staging—all health checks green.",
          resultChip: "staging · v29 Ready",
          appearAtStep: 4,
        },
      ],
    },
    patrol: {
      id: "patrol",
      title: zh ? "sg-prod 网关延迟自动巡检" : "sg-prod gateway P99 patrol",
      tag: "Auto-Ops",
      humanPrompt: zh
        ? "告警触发：sg-prod 网关 P99 连续 3 分钟超过 85ms，值守小队自动介入。"
        : "Alert fired: sg-prod gateway P99 exceeded 85ms for 3m. On-call crew auto-dispatched.",
      resources: ["sg-prod · ingress", "config · max_conns=64"],
      stepStates: {
        0: {
          beacon: { status: "working", label: zh ? "拉取指标" : "Pulling metrics" },
          atlas: { status: "silent", label: zh ? "静默监听" : "Listening" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        1: {
          beacon: { status: "working", label: zh ? "采样容器" : "Sampling pods" },
          atlas: { status: "reading", label: zh ? "待命" : "Standby" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        2: {
          beacon: { status: "speaking", label: zh ? "找到瓶颈" : "Diagnosed" },
          atlas: { status: "working", label: zh ? "调优配置" : "Tuning pool" },
          forge: { status: "silent", label: zh ? "静默监听" : "Listening" },
        },
        3: {
          beacon: { status: "working", label: zh ? "滚动生效" : "Rolling out" },
          atlas: { status: "speaking", label: zh ? "配置已更新" : "Config ready" },
          forge: { status: "working", label: zh ? "回归观测" : "Observing" },
        },
        4: {
          beacon: { status: "done", label: zh ? "已恢复 21ms" : "P99 21ms" },
          atlas: { status: "done", label: zh ? "已归档" : "Archived" },
          forge: { status: "done", label: zh ? "已验证" : "Verified" },
        },
      },
      turns: [
        {
          id: "p1",
          sender: "beacon",
          text: zh
            ? "抓取容器实时指标发现上游连接池打满（20/20），队列等待贡献了 70ms 延迟。"
            : "Live pod telemetry shows upstream connection pool saturated at 20/20 (+70ms queue wait).",
          resultChip: "pool_wait +70ms",
          appearAtStep: 2,
        },
        {
          id: "p2",
          sender: "atlas",
          text: zh
            ? "已把上游连接池上限调到 64 并生成加密配置快照，无需重新构建镜像。"
            : "Raised upstream max_conns to 64 in a new encrypted config snapshot—no rebuild needed.",
          resultChip: "AES-256 snapshot",
          appearAtStep: 3,
        },
        {
          id: "p3",
          sender: "forge",
          text: zh
            ? "滚动生效后观测 5 分钟：sg-prod P99 回落至 21ms，告警自动解除。"
            : "Monitored 5m post-rollout: sg-prod P99 settled at 21ms and alert auto-resolved.",
          resultChip: "P99 21ms · OK",
          appearAtStep: 4,
        },
      ],
    },
  };
}

/**
 * Full PodGents application shell preview in the hero section.
 * Displays the authentic global sidebar rail, top breadcrumb bar, topic list rail,
 * animated Free Discussion stream, and detail panel while maintaining zero layout shift.
 */
export function HeroShowcase({
  onCelebrate,
}: {
  onCelebrate?: (x?: number, y?: number) => void;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();

  const scenarios = useMemo(() => buildScenarios(zh), [zh]);
  const chartSeries = useMemo(() => buildOverviewSeries(zh), [zh]);

  const [view, setView] = useState<WorkspaceView>("topics");
  const [scenarioKey, setScenarioKey] = useState<ScenarioKey>("outage");
  const [customPrompt, setCustomPrompt] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const [step, setStep] = useState<number>(reduced ? MAX_STEP : 2);
  const [paused, setPaused] = useState(false);
  const [inView, setInView] = useState(true);
  const stageRef = useRef<HTMLDivElement | null>(null);

  const scenario = scenarios[scenarioKey];
  const displayPrompt = customPrompt ?? scenario.humanPrompt;

  // Pause auto-progression when the hero showcase scrolls out of view
  useEffect(() => {
    const el = stageRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      ([entry]) => setInView(Boolean(entry?.isIntersecting)),
      { threshold: 0.05 },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // Progress the Free Discussion timeline smoothly while visible on the Topics view
  useEffect(() => {
    if (reduced || paused || !inView || view !== "topics") return;
    const delay = step === MAX_STEP ? 4800 : step === 0 ? 1100 : 1900;
    const timer = window.setTimeout(() => {
      setStep((prev) => (prev >= MAX_STEP ? 1 : prev + 1));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [paused, reduced, inView, step, scenarioKey, customPrompt, view]);

  function selectScenario(next: ScenarioKey) {
    setView("topics");
    setScenarioKey(next);
    setCustomPrompt(null);
    setStep(reduced ? MAX_STEP : 1);
    setPaused(false);
  }

  function handleSendCustom(event: React.FormEvent) {
    event.preventDefault();
    const text = draft.trim();
    if (!text) return;
    const lower = text.toLowerCase();
    if (/发版|部署|上线|需求|feature|ship|deploy|release/.test(lower)) {
      setScenarioKey("feature");
    } else if (/告警|监控|巡检|慢|p99|alert|ops|latency|cpu/.test(lower)) {
      setScenarioKey("patrol");
    } else {
      setScenarioKey("outage");
    }
    setView("topics");
    setCustomPrompt(text);
    setDraft("");
    setStep(reduced ? MAX_STEP : 1);
    setPaused(false);
    if (stageRef.current) {
      const rect = stageRef.current.getBoundingClientRect();
      onCelebrate?.(rect.left + rect.width * 0.68, rect.top + rect.height * 0.28);
    }
  }

  const sidebarItems: {
    id: WorkspaceView | "agents" | "groups" | "automations" | "infra";
    label: string;
    icon: React.ReactNode;
    interactive?: WorkspaceView;
  }[] = [
    { id: "console", label: zh ? "控制台" : "Console", icon: <LayoutDashboard className="size-4" />, interactive: "console" },
    { id: "topics", label: zh ? "话题" : "Topics", icon: <MessageSquare className="size-4" />, interactive: "topics" },
    { id: "agents", label: zh ? "智能体" : "Agents", icon: <Bot className="size-4" /> },
    { id: "groups", label: zh ? "工作群" : "Groups", icon: <Boxes className="size-4" /> },
    { id: "automations", label: zh ? "自动化" : "Automations", icon: <Sparkles className="size-4" /> },
    { id: "apps", label: zh ? "应用发布" : "Apps", icon: <Package className="size-4" />, interactive: "apps" },
    { id: "infra", label: zh ? "基础设施" : "Infra", icon: <Server className="size-4" /> },
    { id: "monitoring", label: zh ? "自动运维" : "Monitoring", icon: <Activity className="size-4" />, interactive: "monitoring" },
  ];

  const crumbSection: Record<WorkspaceView, string> = {
    topics: zh ? `话题 / ${customPrompt ? "自由讨论" : scenario.title}` : `Topics / ${customPrompt ? "Free Discussion" : scenario.title}`,
    console: zh ? "控制台 / 研发与生产总览" : "Console / Production Overview",
    apps: zh ? "应用 / payment-api · 多集群发布" : "Apps / payment-api · Multi-Cluster",
    monitoring: zh ? "监控与自动运维 / sg-prod" : "Monitoring & Auto-Ops / sg-prod",
  };

  const presence = scenario.stepStates[step] ?? scenario.stepStates[MAX_STEP]!;

  return (
    <div
      ref={stageRef}
      id="hero-stage"
      data-testid="hero-showcase"
      className="mx-auto w-full max-w-[1200px] scroll-mt-20"
    >
      <div className="overflow-hidden rounded-[22px] border border-line-2 bg-surface shadow-[0_28px_80px_-28px_rgba(12,28,23,0.22)]">
        {/* Authentic PodGents Workspace Shell: Left 56px Global Sidebar + Right AppFrame */}
        <div className="grid desk:grid-cols-[56px_minmax(0,1fr)]">
          {/* Authentic Global Icon Sidebar Rail */}
          <aside
            aria-label={zh ? "工作空间主导航" : "Workspace navigation"}
            className="hidden flex-col items-center justify-between border-r border-line bg-surface-2 py-3 desk:flex"
          >
            <div className="flex flex-col items-center gap-1.5">
              <div className="mb-2 grid size-9 place-items-center rounded-xl border border-line bg-surface shadow-xs">
                <LogoMark className="size-5" />
              </div>

              {sidebarItems.map((item) => {
                const active = item.interactive === view;
                const clickable = Boolean(item.interactive);
                return (
                  <button
                    key={item.id}
                    type="button"
                    title={item.label}
                    aria-label={item.label}
                    aria-pressed={clickable ? active : undefined}
                    onClick={() => {
                      if (item.interactive) setView(item.interactive);
                    }}
                    className={cn(
                      "relative grid size-9 place-items-center rounded-xl transition-colors duration-150",
                      active
                        ? "bg-surface-3 text-terra shadow-xs"
                        : clickable
                          ? "text-ink-3 hover:bg-surface-3 hover:text-ink"
                          : "cursor-default text-ink-4 opacity-70",
                    )}
                  >
                    {item.icon}
                    {item.id === "topics" ? (
                      <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-jade ring-2 ring-surface-2" />
                    ) : null}
                  </button>
                );
              })}
            </div>

            <div className="flex flex-col items-center gap-2">
              <span className="size-2 rounded-full bg-ok" title="SSE Live" />
            </div>
          </aside>

          {/* Right Main Application Frame (Top Breadcrumb Header + Active Workspace Surface) */}
          <div className="flex min-w-0 flex-col">
            {/* Authentic AppFrame Top Bar */}
            <div className="flex min-h-12 flex-wrap items-center justify-between gap-2 border-b border-line bg-surface px-3 py-2 desk:flex-nowrap desk:gap-3 desk:px-4 desk:py-0">
              <div className="flex min-w-0 items-center gap-2 text-small text-ink-3">
                <LogoMark className="size-4.5 shrink-0 desk:hidden" />
                <span className="hidden font-medium text-ink-2 sm:inline">acme-core</span>
                <span className="hidden text-ink-4 sm:inline">/</span>
                <span className="truncate font-semibold text-ink">{crumbSection[view]}</span>
              </div>

              <div className="flex max-w-full shrink-0 items-center gap-2">
                {/* Mobile view switcher */}
                <div className="flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill border border-line bg-surface-2 p-0.5 strip-scroll desk:hidden">
                  {(
                    [
                      { id: "topics", label: zh ? "话题" : "Topics" },
                      { id: "console", label: zh ? "控制台" : "Console" },
                      { id: "apps", label: zh ? "发布" : "Apps" },
                      { id: "monitoring", label: zh ? "监控" : "Ops" },
                    ] as const
                  ).map((tab) => (
                    <button
                      key={tab.id}
                      type="button"
                      onClick={() => setView(tab.id)}
                      className={cn(
                        "shrink-0 rounded-pill px-2 py-0.5 text-micro font-medium transition-colors",
                        view === tab.id ? "bg-brand-solid text-on-brand" : "text-ink-3",
                      )}
                    >
                      {tab.label}
                    </button>
                  ))}
                </div>

                {/* Desktop authentic topbar search cue + bell + new topic pill */}
                <div className="hidden h-7 w-[176px] items-center justify-between rounded-lg border border-line bg-surface-2 px-2.5 text-micro text-ink-4 desk:flex">
                  <span className="inline-flex items-center gap-1.5">
                    <Search className="size-3" aria-hidden="true" />
                    <span>{zh ? "搜索工作空间…" : "Search…"}</span>
                  </span>
                  <kbd className="border-line-2 text-[10px]">⌘K</kbd>
                </div>
                <span className="relative hidden size-7 place-items-center rounded-lg text-ink-3 desk:grid" aria-hidden="true">
                  <Bell className="size-3.5" />
                  <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-terra" />
                </span>
                <span className="hidden h-7 items-center gap-1 rounded-lg bg-brand-solid px-2.5 text-micro font-medium text-on-brand desk:inline-flex" aria-hidden="true">
                  <Plus className="size-3" />
                  {zh ? "新话题" : "New"}
                </span>
              </div>
            </div>

            {/* Active Workspace Surface — fixed desktop height, adaptive on mobile so nothing clips */}
            <div className="min-h-[448px] bg-surface desk:h-[448px]">
              {/* VIEW 1: Authentic 3-Column Topics Page with Animated Free Discussion */}
              {view === "topics" ? (
                <div className="grid h-full desk:grid-cols-[216px_minmax(0,1fr)_196px]">
                  {/* Column 1: Authentic Left TopicRail */}
                  <div className="hidden flex-col border-r border-line-soft bg-surface-2 p-3 desk:flex">
                    <div className="mb-2.5 flex items-center justify-between px-1.5">
                      <span className="text-small font-semibold text-ink">{zh ? "活跃话题" : "Active Topics"}</span>
                      <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[10px] text-ink-3">3</span>
                    </div>

                    <div className="flex flex-col gap-1.5">
                      {(Object.keys(scenarios) as ScenarioKey[]).map((key) => {
                        const item = scenarios[key];
                        const active = scenarioKey === key && !customPrompt;
                        const isDone = active ? step === MAX_STEP : key === "patrol";
                        return (
                          <button
                            key={key}
                            type="button"
                            onClick={() => selectScenario(key)}
                            className={cn(
                              "flex flex-col gap-1.5 rounded-xl border p-2.5 text-left transition-colors duration-150",
                              active
                                ? "border-line-2 bg-surface shadow-xs"
                                : "border-transparent hover:bg-surface",
                            )}
                          >
                            <div className="flex items-start gap-2">
                              <span className="mt-0.5 shrink-0">
                                <TopicStatusIcon status={isDone ? "done" : "in_progress"} />
                              </span>
                              <span className="line-clamp-2 text-small font-semibold leading-snug text-ink">
                                {item.title}
                              </span>
                            </div>
                            <div className="flex items-center justify-between pl-5">
                              <AgentAvatarStack
                                size={18}
                                agents={[
                                  { id: "beacon", name: "Beacon", running: active && step === 1 },
                                  { id: "atlas", name: "Atlas", running: active && step === 2 },
                                  { id: "forge", name: "Forge", running: active && step === 3 },
                                ]}
                              />
                              <span
                                className={cn(
                                  "rounded-pill px-1.5 py-px font-mono text-[10px]",
                                  item.tag === "Auto-Ops" ? "bg-ok-bg text-ok" : "bg-sage-100 text-brand-soft",
                                )}
                              >
                                {item.tag}
                              </span>
                            </div>
                          </button>
                        );
                      })}
                    </div>

                    <div className="mt-auto flex items-center justify-between rounded-xl border border-line bg-surface px-2.5 py-2 font-mono text-[11px] text-ink-2">
                      <span className="inline-flex items-center gap-1.5">
                        <StatusDot tone="ok" />
                        mac-studio-m4
                      </span>
                      <span className="text-ink-4">26 CLIs</span>
                    </div>
                  </div>

                  {/* Column 2: Clean, Breathable Animated Free Discussion Stream */}
                  <div className="flex min-h-0 min-w-0 flex-col justify-between bg-surface">
                    {/* Compact Free Discussion Live Presence Bar */}
                    <div className="flex items-center justify-between gap-2 border-b border-line-soft bg-surface-2 px-4 py-2">
                      <div className="flex min-w-0 items-center gap-2 overflow-x-auto strip-scroll">
                        <span className="inline-flex shrink-0 items-center gap-1.5 rounded-pill bg-sage-100 px-2 py-0.5 text-micro font-semibold text-brand-soft">
                          <span className="size-1.5 rounded-full bg-jade" />
                          {zh ? "自由讨论" : "Free Discussion"}
                        </span>

                        {CREW.map((member) => {
                          const state = presence[member.id];
                          const isWorking = state.status === "working";
                          const isSpeaking = state.status === "speaking";
                          const isDone = state.status === "done";
                          return (
                            <span
                              key={member.id}
                              className={cn(
                                "inline-flex shrink-0 items-center gap-1 rounded-pill border px-2 py-0.5 text-[11px] transition-colors",
                                isSpeaking
                                  ? "border-terra-200 bg-terra-50 text-terra-soft"
                                  : isWorking
                                    ? "border-brand-400 bg-surface text-brand-soft"
                                    : isDone
                                      ? "border-ok-line bg-surface text-ok"
                                      : "border-line-soft bg-surface text-ink-3",
                              )}
                            >
                              {isWorking ? <MosaicSpinner size={9} /> : null}
                              <span className="font-medium text-ink">{member.name}</span>
                              <span>·</span>
                              <span>{state.label}</span>
                            </span>
                          );
                        })}
                      </div>

                      <div className="flex shrink-0 items-center gap-1">
                        <button
                          type="button"
                          onClick={() => setPaused((p) => !p)}
                          aria-label={paused ? (zh ? "继续播放" : "Resume") : zh ? "暂停演示" : "Pause"}
                          className="inline-flex size-6 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:text-ink"
                        >
                          {paused ? <Play className="size-2.5 fill-current" /> : <Pause className="size-2.5" />}
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            setStep(1);
                            setPaused(false);
                          }}
                          aria-label={zh ? "重播" : "Replay"}
                          className="inline-flex size-6 items-center justify-center rounded-pill border border-line bg-surface text-ink-3 transition-colors hover:text-ink"
                        >
                          <RotateCcw className="size-2.5" />
                        </button>
                      </div>
                    </div>

                    {/* Message Stream — fixed space, opacity/transform reveals keep layout rock solid */}
                    <div className="flex flex-1 flex-col gap-2.5 overflow-y-auto px-4 py-3 sm:px-5">
                      <div className="flex justify-end">
                        <div className="max-w-[86%] rounded-2xl rounded-tr-sm bg-surface-3 px-3.5 py-2 text-small leading-[1.58] text-ink">
                          {displayPrompt}
                        </div>
                      </div>

                      <div className="flex flex-col gap-2.5">
                        {scenario.turns.map((turn) => {
                          const member = CREW.find((c) => c.id === turn.sender)!;
                          const visible = step >= turn.appearAtStep;
                          return (
                            <div
                              key={`${scenario.id}-${turn.id}`}
                              aria-hidden={!visible}
                              className={cn(
                                "flex items-start gap-2.5 transition-[opacity,transform] duration-500 ease-ease",
                                visible ? "translate-y-0 opacity-100" : "pointer-events-none translate-y-1.5 opacity-0",
                              )}
                            >
                              <div className="mt-0.5 shrink-0">
                                <AgentMark
                                  agentId={member.id}
                                  name={member.name}
                                  size={26}
                                  expression={visible && step === turn.appearAtStep ? "happy" : "idle"}
                                  showTitle={false}
                                />
                              </div>

                              <div className="min-w-0 flex-1 rounded-2xl rounded-tl-sm border border-line bg-surface-2 px-3 py-2">
                                <div className="flex flex-wrap items-center justify-between gap-1.5">
                                  <div className="flex items-center gap-1.5">
                                    <span className="text-small font-semibold text-ink">{member.name}</span>
                                    <ToolBadge tool={member.tool} />
                                  </div>
                                  <span className="rounded-pill border border-line-soft bg-surface px-2 py-px font-mono text-[10px] text-ink-3">
                                    {turn.resultChip}
                                  </span>
                                </div>
                                <p className="m-0 mt-1 text-small leading-[1.55] text-ink-2">{turn.text}</p>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    {/* Authentic Bottom Composer Bar */}
                    <div className="border-t border-line-soft bg-surface-2 px-4 py-2.5 sm:px-5">
                      <form
                        onSubmit={handleSendCustom}
                        className="flex items-center gap-2 rounded-xl border border-line bg-surface px-3 py-1.5 focus-within:border-brand-400"
                      >
                        <input
                          type="text"
                          value={draft}
                          onChange={(e) => setDraft(e.target.value)}
                          placeholder={zh ? "试着发一句话给小队，回车触发自由讨论…" : "Message the room and press Enter…"}
                          className="w-full bg-transparent text-[16px] text-ink outline-none placeholder:text-ink-4 desk:text-small"
                        />
                        <button
                          type="submit"
                          aria-label={zh ? "发送演示消息" : "Send demo message"}
                          className="grid size-7 shrink-0 place-items-center rounded-full bg-brand-solid text-on-brand transition-transform hover:scale-105 active:scale-95"
                        >
                          <SendHorizontal className="size-3.5" aria-hidden="true" />
                        </button>
                      </form>
                    </div>
                  </div>

                  {/* Column 3: Authentic Clean Right TopicDetail Rail */}
                  <aside className="hidden flex-col gap-4 border-l border-line-soft bg-surface-2 p-3.5 desk:flex">
                    <div className="flex items-center gap-1.5">
                      <span className="inline-flex w-[84px] items-center justify-center gap-1.5 rounded-pill border border-line bg-surface py-1 text-micro font-medium text-ink">
                        <TopicStatusIcon status={step === MAX_STEP ? "done" : "in_progress"} />
                        {step === MAX_STEP ? (zh ? "已完成" : "Done") : zh ? "进行中" : "Live"}
                      </span>
                      <span className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface px-2 py-1 text-micro text-ink-2">
                        <Globe className="size-3 text-ink-3" aria-hidden="true" />
                        {zh ? "公开" : "Public"}
                      </span>
                    </div>

                    <div className="border-t border-line-soft pt-3">
                      <div className="mb-2 text-micro font-medium text-ink-3">{zh ? "参与者" : "Participants"}</div>
                      <div className="flex flex-col gap-2">
                        {CREW.map((member) => {
                          const st = presence[member.id];
                          return (
                            <div key={member.id} className="flex items-center justify-between gap-2 text-tiny">
                              <span className="inline-flex items-center gap-2 text-ink">
                                <AgentMark agentId={member.id} name={member.name} size={20} showTitle={false} />
                                <span className="font-medium">{member.name}</span>
                              </span>
                              <span
                                className={cn(
                                  "truncate text-[10.5px]",
                                  st.status === "working"
                                    ? "text-brand-soft"
                                    : st.status === "speaking"
                                      ? "text-terra-soft"
                                      : st.status === "done"
                                        ? "text-ok"
                                        : "text-ink-4",
                                )}
                              >
                                {st.label}
                              </span>
                            </div>
                          );
                        })}
                      </div>
                    </div>

                    <div className="border-t border-line-soft pt-3">
                      <div className="mb-2 text-micro font-medium text-ink-3">{zh ? "关联产出" : "Outputs"}</div>
                      <div className="flex flex-col gap-1.5 font-mono text-[11px] text-ink-2">
                        {scenario.resources.map((res) => (
                          <span
                            key={res}
                            className="inline-flex items-center gap-1.5 truncate rounded-lg border border-line-soft bg-surface px-2.5 py-1.5"
                          >
                            <FileCode2 className="size-3 shrink-0 text-brand-500" aria-hidden="true" />
                            <span className="truncate">{res}</span>
                          </span>
                        ))}
                      </div>
                    </div>

                    <div className="mt-auto border-t border-line-soft pt-3">
                      <button
                        type="button"
                        onClick={() => setView("apps")}
                        className="flex w-full items-center justify-between rounded-lg border border-line bg-surface px-2.5 py-2 text-micro font-medium text-ink-2 transition-colors hover:border-brand-400 hover:text-ink"
                      >
                        <span className="inline-flex items-center gap-1.5">
                          <Rocket className="size-3 text-terra" aria-hidden="true" />
                          {zh ? "查看发布快照" : "View Release"}
                        </span>
                        <span>→</span>
                      </button>
                    </div>
                  </aside>
                </div>
              ) : null}

              {/* VIEW 2: Authentic Spatial Console Overview */}
              {view === "console" ? (
                <div className="console-desktop-canvas flex h-full flex-col justify-between p-4 sm:p-5">
                  <div className="console-zone-surface rounded-[18px] p-4 sm:p-5">
                    <div className="mb-3.5 flex items-center justify-between">
                      <div className="flex items-center gap-2">
                        <span className="size-2 rounded-full bg-brand-500" />
                        <span className="text-body-lg font-semibold text-ink">
                          {zh ? "研发与生产总览" : "Production & Crew Overview"}
                        </span>
                      </div>
                      <Badge variant="ok" size="sm">
                        {zh ? "全链路正常" : "All Systems Go"}
                      </Badge>
                    </div>

                    <div className="grid gap-3.5 desk:grid-cols-[0.9fr_1.1fr]">
                      <div className="flex flex-col gap-3">
                        <div className="console-widget-card rounded-xl p-3.5">
                          <div className="flex items-center justify-between">
                            <div className="flex items-center gap-2.5">
                              <AgentMark agentId="atlas" name="Atlas" size={30} expression="working" />
                              <div>
                                <div className="text-body font-semibold text-ink">Atlas · Forge · Beacon</div>
                                <div className="font-mono text-[11px] text-ink-3">3 agents active · 0 blocked</div>
                              </div>
                            </div>
                          </div>
                        </div>

                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="font-mono text-small font-semibold text-ink">payment-api</span>
                              <StatusDot tone="ok" />
                            </div>
                            <div className="mt-2 font-mono text-heading-sm font-bold text-ink">4/4 Ready</div>
                            <div className="mt-0.5 font-mono text-[11px] text-ink-3">cn-hz · sg-prod · v16</div>
                          </div>

                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="text-small font-semibold text-ink">Auto-Ops</span>
                              <StatusDot tone="ok" />
                            </div>
                            <div className="mt-2 font-mono text-heading-sm font-bold text-ok">0 Alerts</div>
                            <div className="mt-0.5 font-mono text-[11px] text-ink-3">Beacon · 15s scrape</div>
                          </div>
                        </div>
                      </div>

                      <MetricChart
                        title={zh ? "双集群网关 P99 延迟" : "Multi-Cluster Gateway P99"}
                        series={chartSeries}
                        unit="number"
                        height={196}
                        className="console-widget-card border-line"
                      />
                    </div>
                  </div>

                  <div className="flex justify-center">
                    <div className="console-dock-glass inline-flex items-center gap-1 rounded-pill px-2 py-1">
                      <button
                        type="button"
                        onClick={() => setView("topics")}
                        className="rounded-pill px-3 py-1 text-tiny font-medium text-ink-2 hover:bg-surface-3 hover:text-ink"
                      >
                        {zh ? "返回自由讨论" : "Back to Topics"}
                      </button>
                      <span className="rounded-pill bg-brand-solid px-3 py-1 text-tiny font-medium text-on-brand">
                        {zh ? "研发与生产总览" : "Overview"}
                      </span>
                    </div>
                  </div>
                </div>
              ) : null}

              {/* VIEW 3: Authentic Multi-Cluster App Delivery */}
              {view === "apps" ? (
                <div className="flex h-full flex-col justify-between p-4 sm:p-5">
                  <div className="flex flex-col gap-4">
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line bg-surface-2 px-4 py-3">
                      <div className="flex flex-wrap items-center gap-2.5">
                        <StatusDot tone="ok" />
                        <span className="font-mono text-body font-bold text-ink">payment-api · v16</span>
                        <span className="inline-flex items-center gap-1 rounded-pill bg-sage-100 px-2.5 py-0.5 font-mono text-micro text-brand-soft">
                          <Lock className="size-3" aria-hidden="true" />
                          AES-256 Snapshot
                        </span>
                      </div>
                      <Badge variant="ok" size="sm">
                        4/4 Pods Ready
                      </Badge>
                    </div>

                    <div className="grid gap-4 sm:grid-cols-2">
                      {[
                        { cluster: "cn-hangzhou", pods: ["payment-api-v16-x92k", "payment-api-v16-m41q"] },
                        { cluster: "sg-prod", pods: ["payment-api-v16-p81z", "payment-api-v16-k27l"] },
                      ].map((cl) => (
                        <div key={cl.cluster} className="rounded-xl border border-line bg-surface-2 p-4">
                          <div className="mb-3 flex items-center justify-between font-mono text-small">
                            <span className="font-semibold text-ink">{cl.cluster}</span>
                            <span className="inline-flex items-center gap-1 text-ok">
                              <CheckCircle2 className="size-3.5" aria-hidden="true" />
                              2/2 Ready
                            </span>
                          </div>
                          <div className="flex flex-col gap-2">
                            {cl.pods.map((pod) => (
                              <div
                                key={pod}
                                className="flex items-center justify-between gap-2 rounded-lg border border-line-soft bg-surface px-3 py-2 font-mono text-tiny text-ink"
                              >
                                <span className="inline-flex min-w-0 items-center gap-2">
                                  <StatusDot tone="ok" />
                                  <span className="truncate">{pod}</span>
                                </span>
                                <span className="shrink-0 text-ink-3">140m · 368Mi</span>
                              </div>
                            ))}
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line-soft pt-3 text-small text-ink-3">
                    <span>{zh ? "镜像摘要与加密配置锁定在同一不可变快照，支持秒级原子回滚。" : "Image digest & encrypted env locked in one immutable snapshot."}</span>
                    <button
                      type="button"
                      onClick={() => setView("topics")}
                      className="shrink-0 font-medium text-brand-soft hover:underline"
                    >
                      {zh ? "返回话题 →" : "Back to Topics →"}
                    </button>
                  </div>
                </div>
              ) : null}

              {/* VIEW 4: Authentic Auto-Ops Monitoring */}
              {view === "monitoring" ? (
                <div className="flex h-full flex-col justify-between p-4 sm:p-5">
                  <div className="grid gap-4 desk:grid-cols-[1.15fr_0.85fr]">
                    <MetricChart
                      title={zh ? "Auto-Ops 实时延迟监控 (ms)" : "Auto-Ops Live Latency (ms)"}
                      series={chartSeries}
                      unit="number"
                      height={224}
                      className="border-line bg-surface"
                    />
                    <div className="flex flex-col gap-2.5 rounded-xl border border-line bg-surface-2 p-4">
                      <div className="flex items-center justify-between">
                        <span className="text-body font-semibold text-ink">{zh ? "最近值守记录" : "Recent Auto-Ops Runs"}</span>
                        <Badge variant="ok" size="sm">
                          Beacon
                        </Badge>
                      </div>
                      {[
                        { t: "14:24", msg: zh ? "sg-prod P99 恢复 21ms，告警解除" : "sg-prod P99 back to 21ms" },
                        { t: "14:21", msg: zh ? "连接池调优快照自动滚动生效" : "Pool config snapshot rolled out" },
                        { t: "14:19", msg: zh ? "告警自动唤醒 Beacon 抓取现场" : "Alert woke Beacon to inspect logs" },
                      ].map((row) => (
                        <div key={row.t} className="flex items-start gap-2.5 rounded-lg border border-line-soft bg-surface px-3 py-2.5 text-small">
                          <Check className="mt-0.5 size-3.5 shrink-0 text-ok" aria-hidden="true" />
                          <div className="min-w-0">
                            <div className="text-ink">{row.msg}</div>
                            <div className="font-mono text-[10.5px] text-ink-4">{row.t}</div>
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>

                  <div className="flex items-center justify-end border-t border-line-soft pt-3">
                    <button
                      type="button"
                      onClick={() => setView("topics")}
                      className="text-small font-medium text-brand-soft hover:underline"
                    >
                      {zh ? "返回话题 →" : "Back to Topics →"}
                    </button>
                  </div>
                </div>
              ) : null}
            </div>
          </div>
        </div>
      </div>
    </div>
  );
}
