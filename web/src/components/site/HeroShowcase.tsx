import { useEffect, useMemo, useState } from "react";
import {
  Activity,
  Boxes,
  Check,
  CornerDownRight,
  Cpu,
  FileCode2,
  GitBranch,
  Globe,
  HardDrive,
  LayoutDashboard,
  Lock,
  MessageSquare,
  Package,
  SendHorizontal,
  Server,
  Sparkles,
  Terminal,
} from "lucide-react";

import { AgentAvatarStack, AgentMark, ToolBadge } from "@/components/agents/AgentMark";
import { StepFlow } from "@/components/automations/StepFlow";
import { Tool, ToolBlock, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { LogoMark } from "@/components/brand/Logo";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { GroupFlow } from "@/components/groups/GroupFlow";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Badge } from "@/components/ui/badge";
import { CodeBlock, CodeBlockContent, CodeBlockHeader, CodeBlockTitle } from "@/components/ui/code-block";
import { Message, MessageAvatar, MessageCard, MessageContent, MessageHeader } from "@/components/ui/message";
import { StatusDot, Tag } from "@/components/ui/pill";
import {
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from "@/components/ui/trace";
import type { Agent, ToolQuota, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import type { WorkflowStep } from "@/lib/workflows";
import { useReducedMotion } from "@/providers/preferences";

export type WorkspaceView = "topics" | "console" | "groups" | "apps";
type RangeKey = "15m" | "1h" | "24h";
type ConsoleZoneKey = "overview" | "fleet";
type ActiveTopicKey = "webhook" | "gateway";

const PATCH_DIFF = `func (s *Ledger) Claim(ctx context.Context, id string) (bool, error) {
    q := \`INSERT INTO webhook_claims (event_id)
          VALUES ($1) ON CONFLICT DO NOTHING\`
    res, err := s.db.ExecContext(ctx, q, id)
    return rowsAffected(res) == 1, err
}`;

function buildConsoleSeries(range: RangeKey, zh: boolean): QuerySeries[] {
  const nowMs = Date.now();
  const stepMs = range === "15m" ? 45_000 : range === "1h" ? 180_000 : 3_600_000;
  const count = 20;
  const presets = [
    { id: "cl-hz", name: "cn-hangzhou", base: range === "24h" ? 41 : 33, amp: 7, drift: -4 },
    { id: "cl-sg", name: "sg-prod", base: range === "24h" ? 29 : 23, amp: 5, drift: -3 },
  ];

  return presets.map((item, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * stepMs;
      const wave = Math.sin(i * 0.44 + idx * 1.3) * item.amp + Math.cos(i * 0.21) * (item.amp * 0.35);
      const val = Math.max(8, Number((item.base + wave + (i / count) * item.drift).toFixed(1)));
      return { ts, value: val };
    });
    return {
      series_id: idx + 1,
      metric_name: zh ? "集群 P99 延迟 (ms)" : "Cluster P99 Latency (ms)",
      target_kind: "cluster",
      target_id: item.id,
      plugin: "kube",
      labels: { cluster_name: item.name },
      latest: points[points.length - 1]?.value ?? item.base,
      points,
    };
  });
}

function makeQuota(tool: "claude-code" | "codex" | "gemini", used: number): ToolQuota {
  return {
    tool,
    kind: "subscription",
    status: "ok",
    windows: [
      {
        key: "5h",
        used_percent: used,
        remaining_percent: 100 - used,
        resets_at: new Date(Date.now() + 140 * 60_000).toISOString(),
        window_seconds: 18000,
      },
    ],
    detected_at: new Date().toISOString(),
  };
}

/**
 * Interactive authentic PodGents workspace showcase rendered in the hero stage.
 * Uses real PodGents shell icons, TopicRail items, Trace/Tool primitives, GroupFlow, StepFlow, Console surfaces, and Pod tables.
 */
export function HeroShowcase({ initialView = "topics" }: { initialView?: WorkspaceView }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();

  const [view, setView] = useState<WorkspaceView>(initialView);
  const [topicKey, setTopicKey] = useState<ActiveTopicKey>("webhook");
  const [beat, setBeat] = useState(2);
  const [paused, setPaused] = useState(false);
  const [atlasTraceOpen, setAtlasTraceOpen] = useState(false);
  const [beaconTraceOpen, setBeaconTraceOpen] = useState(false);
  const [consoleZone, setConsoleZone] = useState<ConsoleZoneKey>("overview");
  const [range, setRange] = useState<RangeKey>("1h");

  // Smooth autonomous progression of the live topic execution trace
  useEffect(() => {
    if (reduced || paused || view !== "topics" || topicKey !== "webhook" || atlasTraceOpen || beaconTraceOpen) {
      return;
    }
    const timer = window.setInterval(() => {
      setBeat((prev) => (prev + 1) % 4);
    }, 2600);
    return () => window.clearInterval(timer);
  }, [atlasTraceOpen, beaconTraceOpen, paused, reduced, topicKey, view]);

  const navItems: { id: WorkspaceView; label: string; icon: React.ReactNode }[] = [
    { id: "topics", label: zh ? "话题" : "Topics", icon: <MessageSquare className="size-4" aria-hidden="true" /> },
    { id: "console", label: zh ? "控制台" : "Console", icon: <LayoutDashboard className="size-4" aria-hidden="true" /> },
    { id: "groups", label: zh ? "工作群与编排" : "Work Groups", icon: <Boxes className="size-4" aria-hidden="true" /> },
    { id: "apps", label: zh ? "应用与终端" : "Apps & SSH", icon: <Package className="size-4" aria-hidden="true" /> },
  ];

  const chartSeries = useMemo(() => buildConsoleSeries(range, zh), [range, zh]);

  const demoAgents = useMemo<Agent[]>(
    () =>
      [
        { id: "atlas", name: "Atlas", tool: "claude-code", enabled: true, can_use: true },
        { id: "forge", name: "Forge", tool: "codex", enabled: true, can_use: true },
        { id: "beacon", name: "Beacon", tool: "gemini", enabled: true, can_use: true },
      ] as unknown as Agent[],
    [],
  );

  const demoGroup = useMemo<WorkGroup>(
    () => ({
      id: "grp-core",
      name: zh ? "核心研发交付群" : "Core Delivery Crew",
      description: "",
      group_prompt: "",
      first_handler_agent_id: "atlas",
      members: [
        { id: "atlas", name: "Atlas", enabled: true, available: true },
        { id: "forge", name: "Forge", enabled: true, available: true },
        { id: "beacon", name: "Beacon", enabled: true, available: true },
      ],
      routing_rules: [
        {
          id: "r-1",
          when: { kind: "outcome", value: "patch_ready" },
          then: { action: "handoff", agent_ids: ["forge"] },
        },
        {
          id: "r-2",
          when: { kind: "judge", condition: zh ? "压测通过需上线" : "load test green" },
          then: { action: "handoff", agent_ids: ["beacon"] },
        },
        {
          id: "r-3",
          when: { kind: "always" },
          then: { action: "end", agent_ids: [] },
        },
      ],
      avatar: "",
      created_by: "u-1",
      created_at: "2026-11-26T00:00:00Z",
      updated_at: "2026-11-26T00:00:00Z",
      version: 1,
    }),
    [zh],
  );

  const demoSteps = useMemo<WorkflowStep[]>(
    () => [
      {
        id: "st-1",
        kind: "agent",
        agent_id: "atlas",
        target: "fixed",
        instruction: zh
          ? "扫描最近 24h 异常栈与慢查询，定位根因并生成修复分支"
          : "Scan 24h error traces & slow queries, isolate root cause, and prepare fix branch",
      },
      {
        id: "st-2",
        kind: "condition",
        condition: zh ? "单测与并发竞态检查全部通过" : "Unit and -race checks pass",
        true_steps: [
          {
            id: "st-3",
            kind: "handoff",
            agent_id: "beacon",
            note: zh ? "构建不可变快照并滚动灰度至生产双集群" : "Build immutable snapshot & roll out across prod clusters",
          },
        ],
        false_steps: [],
      },
    ],
    [zh],
  );

  const crumbMap: Record<WorkspaceView, string> = {
    topics:
      topicKey === "webhook"
        ? zh
          ? "话题 / 修复支付回调并发重复入账"
          : "Topics / Fix webhook retry idempotency"
        : zh
          ? "话题 / sg-prod 网关 P99 抖动巡检"
          : "Topics / sg-prod gateway P99 patrol",
    console: zh ? "控制台 / 研发与生产总览" : "Console / Production & Crew Overview",
    groups: zh ? "工作群 / 核心研发交付群" : "Work Groups / Core Delivery Crew",
    apps: "Apps / payment-api · prod",
  };

  return (
    <div
      className="mx-auto w-full max-w-[1200px]"
      data-testid="hero-showcase"
      onMouseEnter={() => setPaused(true)}
      onMouseLeave={() => setPaused(false)}
    >
      <div className="relative">
        {/* Ambient botanical halo matched to active workspace surface */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-x-6 -inset-y-5 -z-10 opacity-85 blur-3xl transition-all duration-700"
          style={{
            background:
              view === "topics"
                ? "radial-gradient(ellipse 64% 58% at 28% 45%, color-mix(in srgb, var(--jade) 18%, transparent), transparent 70%), radial-gradient(ellipse 52% 50% at 76% 56%, color-mix(in srgb, var(--terra) 14%, transparent), transparent 72%)"
                : view === "console"
                  ? "radial-gradient(ellipse 64% 58% at 65% 40%, color-mix(in srgb, var(--sky) 18%, transparent), transparent 70%), radial-gradient(ellipse 52% 50% at 25% 60%, color-mix(in srgb, var(--jade) 16%, transparent), transparent 72%)"
                  : "radial-gradient(ellipse 64% 58% at 50% 45%, color-mix(in srgb, var(--terra) 16%, transparent), transparent 70%), radial-gradient(ellipse 52% 50% at 22% 55%, color-mix(in srgb, var(--plum) 14%, transparent), transparent 72%)",
          }}
        />

        {/* Authentic PodGents Workspace Frame */}
        <div className="overflow-hidden rounded-[22px] border border-line-2 bg-surface shadow-[0_28px_80px_-28px_rgba(12,28,23,0.22)]">
          {/* Top Workspace Bar: Breadcrumb + Segmented View Tabs */}
          <div className="flex flex-wrap items-center justify-between gap-2.5 border-b border-line bg-surface px-3.5 py-2.5 sm:px-5">
            <div className="flex min-w-0 items-center gap-2 text-small text-ink-3">
              <LogoMark className="size-4.5 shrink-0 desk:hidden" />
              <span className="hidden font-medium text-ink-2 sm:inline">acme-core</span>
              <span className="hidden text-ink-4 sm:inline">/</span>
              <span className="truncate font-medium text-ink">{crumbMap[view]}</span>
            </div>

            <div
              role="tablist"
              aria-label={zh ? "切换工作空间视图" : "Switch workspace view"}
              className="console-scroll flex max-w-full flex-nowrap items-center gap-1 overflow-x-auto rounded-pill border border-line bg-surface-2 p-0.5"
            >
              {navItems.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  aria-selected={view === item.id}
                  onClick={() => setView(item.id)}
                  className={cn(
                    "inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-pill px-3 py-1 text-tiny font-medium transition-all duration-200",
                    view === item.id ? "bg-brand-solid text-on-brand shadow-xs" : "text-ink-2 hover:text-ink",
                  )}
                >
                  {item.icon}
                  <span>{item.label}</span>
                </button>
              ))}
            </div>
          </div>

          {/* Main Shell Body: Left Icon Rail + Active Workspace Surface */}
          <div className="grid min-h-[470px] desk:grid-cols-[56px_minmax(0,1fr)]">
            {/* Authentic 56px PodGents Sidebar Rail */}
            <aside
              aria-label={zh ? "工作空间导航栏" : "Workspace sidebar"}
              className="hidden flex-col items-center justify-between border-r border-line bg-surface-2 py-3.5 desk:flex"
            >
              <div className="flex flex-col items-center gap-2">
                <div className="mb-1 grid size-9 place-items-center rounded-xl border border-line bg-surface shadow-xs">
                  <LogoMark className="size-5" />
                </div>
                {navItems.map((item) => {
                  const active = view === item.id;
                  return (
                    <button
                      key={item.id}
                      type="button"
                      title={item.label}
                      aria-label={item.label}
                      onClick={() => setView(item.id)}
                      className={cn(
                        "relative grid size-9 place-items-center rounded-xl transition-colors duration-150",
                        active ? "bg-surface-3 text-terra shadow-xs" : "text-ink-3 hover:bg-surface-3/70 hover:text-ink",
                      )}
                    >
                      {item.icon}
                      {item.id === "topics" ? (
                        <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-brand-500 ring-2 ring-surface-2" />
                      ) : null}
                    </button>
                  );
                })}
              </div>

              <div className="flex flex-col items-center gap-2 text-ink-4">
                <span className="grid size-8 place-items-center rounded-lg">
                  <Activity className="size-4" aria-hidden="true" />
                </span>
                <span className="size-2 rounded-full bg-ok" title="SSE Live" />
              </div>
            </aside>

            {/* VIEW 1: Real PodGents Topic Rail + Multi-Agent Stream + Detail Rail */}
            {view === "topics" ? (
              <div className="grid min-h-[470px] animate-fade desk:grid-cols-[232px_minmax(0,1fr)_216px]">
                {/* Left TopicRail */}
                <div className="hidden flex-col border-r border-line-soft bg-surface-2/80 p-3 desk:flex">
                  <div className="mb-2 flex items-center justify-between px-1.5">
                    <span className="text-small font-semibold text-ink">{zh ? "活跃话题" : "Active Topics"}</span>
                    <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[10.5px] text-ink-3">2</span>
                  </div>

                  <div className="flex flex-col gap-1.5">
                    <button
                      type="button"
                      onClick={() => setTopicKey("webhook")}
                      className={cn(
                        "flex flex-col gap-1.5 rounded-xl border p-2.5 text-left transition-all duration-150",
                        topicKey === "webhook"
                          ? "border-line-2 bg-surface shadow-xs"
                          : "border-transparent hover:bg-surface/70",
                      )}
                    >
                      <div className="flex items-start gap-2">
                        <span className="mt-0.5 shrink-0">
                          <TopicStatusIcon status={beat === 3 ? "done" : "in_progress"} />
                        </span>
                        <span className="line-clamp-2 text-small font-semibold leading-snug text-ink">
                          {zh ? "修复支付回调并发重复入账" : "Fix webhook retry idempotency"}
                        </span>
                      </div>
                      <div className="flex items-center justify-between pl-5">
                        <AgentAvatarStack
                          size={20}
                          agents={[
                            { id: "atlas", name: "Atlas", running: beat <= 1 },
                            { id: "forge", name: "Forge" },
                            { id: "beacon", name: "Beacon", running: beat === 2 },
                          ]}
                        />
                        <span className="inline-flex items-center gap-1 rounded-pill bg-surface-3 px-1.5 py-px font-mono text-[10px] text-ink-3">
                          <GitBranch className="size-2.5" aria-hidden="true" />
                          2/2
                        </span>
                      </div>
                    </button>

                    <button
                      type="button"
                      onClick={() => setTopicKey("gateway")}
                      className={cn(
                        "flex flex-col gap-1.5 rounded-xl border p-2.5 text-left transition-all duration-150",
                        topicKey === "gateway"
                          ? "border-line-2 bg-surface shadow-xs"
                          : "border-transparent hover:bg-surface/70",
                      )}
                    >
                      <div className="flex items-start gap-2">
                        <span className="mt-0.5 shrink-0">
                          <TopicStatusIcon status="done" />
                        </span>
                        <span className="line-clamp-2 text-small font-medium leading-snug text-ink-2">
                          {zh ? "sg-prod 网关 P99 抖动巡检" : "sg-prod gateway P99 patrol"}
                        </span>
                      </div>
                      <div className="flex items-center justify-between pl-5">
                        <AgentAvatarStack
                          size={20}
                          agents={[
                            { id: "beacon", name: "Beacon" },
                            { id: "atlas", name: "Atlas" },
                          ]}
                        />
                        <span className="font-mono text-[10px] text-ok">Auto-Ops</span>
                      </div>
                    </button>
                  </div>

                  {/* Enrolled machine footer card inside rail */}
                  <div className="mt-auto rounded-xl border border-line bg-surface p-2.5">
                    <div className="flex items-center justify-between text-micro">
                      <span className="inline-flex items-center gap-1.5 font-mono font-medium text-ink">
                        <StatusDot tone="ok" />
                        mac-studio-m4
                      </span>
                      <span className="text-ink-3">Daemon</span>
                    </div>
                    <div className="mt-2 flex items-center gap-1.5">
                      {(["claude-code", "codex", "gemini", "pi", "cursor"] as const).map((tool) => (
                        <RuntimeLogo key={tool} tool={tool} className="size-3.5" />
                      ))}
                      <span className="font-mono text-[10px] text-ink-3">+21</span>
                    </div>
                  </div>
                </div>

                {/* Center Conversation Stream */}
                <div className="flex min-w-0 flex-col justify-between bg-surface">
                  <div className="flex flex-col gap-1 px-4 py-3.5 sm:px-6">
                    {topicKey === "webhook" ? (
                      <>
                        {/* Human Message */}
                        <Message align="end" className="py-1.5 ps-8">
                          <MessageContent>
                            <MessageCard className="bg-surface-3 text-body text-ink">
                              {zh
                                ? "支付回调并发重试偶发重复入账，@Atlas 定位并修复，@Forge 压测验证，通过后直接由 @Beacon 灰度上线。"
                                : "Webhook retries occasionally double-charge under burst load—@Atlas patch it, @Forge stress test, @Beacon roll out once green."}
                            </MessageCard>
                          </MessageContent>
                        </Message>

                        {/* Atlas Reply + Real Expandable TraceCollapsible + Real CodeBlock */}
                        <Message align="start" className="py-2">
                          <MessageAvatar>
                            <AgentMark agentId="atlas" name="Atlas" size={28} expression={beat === 0 ? "working" : "idle"} />
                          </MessageAvatar>
                          <MessageContent className="min-w-0 flex-1">
                            <MessageHeader>
                              <b className="text-body font-semibold text-ink">Atlas</b>
                              <ToolBadge tool="claude-code" />
                              <span className="font-mono text-micro text-ink-4">14:22</span>
                            </MessageHeader>

                            {/* Real TraceCollapsible + Tool Calls */}
                            <TraceCollapsible
                              open={atlasTraceOpen}
                              onOpenChange={setAtlasTraceOpen}
                              className="mt-1 w-full max-w-[560px] overflow-hidden rounded-lg border border-line-soft bg-surface-2/70 px-2.5 py-1.5 text-tiny"
                            >
                              <TraceCollapsibleTrigger className="w-full justify-between">
                                <TraceLine status={beat === 0 ? "running" : undefined}>
                                  <TraceIcon className={beat === 0 ? "text-brand-500" : "text-ok"}>
                                    {beat === 0 ? <MosaicSpinner size={12} /> : <Check />}
                                  </TraceIcon>
                                  <TraceTitle className="font-medium text-ink-2">
                                    {beat === 0
                                      ? "Bash · go test -race ./ledger/..."
                                      : zh
                                        ? "3 次工具调用 · 单测与竞态检查通过"
                                        : "3 tool calls · unit & -race suite passed"}
                                  </TraceTitle>
                                  <TraceDescription>4.2s</TraceDescription>
                                </TraceLine>
                              </TraceCollapsibleTrigger>
                              <TraceCollapsibleContent>
                                <div className="flex flex-col gap-0.5 py-1">
                                  <Tool state="completed">
                                    <ToolHeader
                                      icon={<FileCode2 />}
                                      name="Edit"
                                      summary="ledger/webhook_claim.go"
                                      durationMs={840}
                                      expandable={false}
                                    />
                                  </Tool>
                                  <Tool state="completed" defaultOpen>
                                    <ToolHeader
                                      icon={<Terminal />}
                                      name="Bash"
                                      summary="go test -race -count=1 ./ledger/..."
                                      durationMs={1920}
                                    />
                                    <ToolContent>
                                      <ToolBlock label="Output" value="ok  acme/payment-api/ledger  1.884s (0 data races)" />
                                    </ToolContent>
                                  </Tool>
                                </div>
                              </TraceCollapsibleContent>
                            </TraceCollapsible>

                            <p className="m-0 mt-2 text-body leading-[1.6] text-ink-2">
                              {zh
                                ? "根因是重试请求在同一事务提交前并发穿透校验。已改用 PostgreSQL 唯一键原子抢占，转交 @Forge 压测。"
                                : "Concurrent retries slipped past the pre-commit check. Switched to an atomic PostgreSQL ON CONFLICT claim; handing off to @Forge."}
                            </p>

                            <CodeBlock size="sm" className="my-2">
                              <CodeBlockHeader>
                                <CodeBlockTitle>ledger/webhook_claim.go · a4d91c7</CodeBlockTitle>
                              </CodeBlockHeader>
                              <CodeBlockContent>{PATCH_DIFF}</CodeBlockContent>
                            </CodeBlock>
                          </MessageContent>
                        </Message>

                        {/* Subtopic Return Fact Line */}
                        <div className="my-1 flex items-center gap-2 rounded-lg border border-line-soft bg-surface-2 px-3 py-2 text-small text-ink-2">
                          <CornerDownRight className="size-3.5 shrink-0 text-brand-500" aria-hidden="true" />
                          <AgentMark agentId="forge" name="Forge" size={20} showTitle={false} />
                          <span className="min-w-0 flex-1 truncate">
                            {zh
                              ? "子话题「500 RPS 并发回放压测」已完成 · 0 重复入账，P99 19.4ms"
                              : 'Subtopic "500 RPS burst replay" done · 0 duplicate charges, P99 19.4ms'}
                          </span>
                          <ToolBadge tool="codex" />
                        </div>

                        {/* Beacon Multi-Cluster Rollout */}
                        <Message align="start" className="py-2">
                          <MessageAvatar>
                            <AgentMark agentId="beacon" name="Beacon" size={28} expression={beat === 2 ? "working" : "happy"} />
                          </MessageAvatar>
                          <MessageContent className="min-w-0 flex-1">
                            <MessageHeader>
                              <b className="text-body font-semibold text-ink">Beacon</b>
                              <ToolBadge tool="gemini" />
                              <span className="font-mono text-micro text-ink-4">14:24</span>
                            </MessageHeader>

                            <TraceCollapsible
                              open={beaconTraceOpen}
                              onOpenChange={setBeaconTraceOpen}
                              className="mt-1 w-full max-w-[560px] overflow-hidden rounded-lg border border-line-soft bg-surface-2/70 px-2.5 py-1.5 text-tiny"
                            >
                              <TraceCollapsibleTrigger className="w-full justify-between">
                                <TraceLine status={beat === 2 ? "running" : undefined}>
                                  <TraceIcon className={beat === 2 ? "text-brand-500" : "text-ok"}>
                                    {beat === 2 ? <MosaicSpinner size={12} /> : <Check />}
                                  </TraceIcon>
                                  <TraceTitle className="font-medium text-ink-2">
                                    podgents release deploy payment-api --env prod
                                  </TraceTitle>
                                  <TraceDescription>6.8s</TraceDescription>
                                </TraceLine>
                              </TraceCollapsibleTrigger>
                              <TraceCollapsibleContent>
                                <Tool state="completed" defaultOpen>
                                  <ToolHeader
                                    icon={<Terminal />}
                                    name="CLI"
                                    summary="snapshot v15 → cn-hangzhou, sg-prod"
                                    durationMs={6800}
                                  />
                                  <ToolContent>
                                    <ToolBlock
                                      label="Output"
                                      value={"release v15 (sha256:9c4e7f2b) rolled out\ncn-hangzhou: 2/2 pods ready\nsg-prod:     2/2 pods ready"}
                                    />
                                  </ToolContent>
                                </Tool>
                              </TraceCollapsibleContent>
                            </TraceCollapsible>

                            <p className="m-0 mt-1.5 text-body leading-[1.6] text-ink-2">
                              {zh
                                ? "快照 v15 已滚动发布至 cn-hangzhou 与 sg-prod（4/4 Pod Ready，错误率 0.00%）。"
                                : "Snapshot v15 is live across cn-hangzhou and sg-prod (4/4 Pods Ready, 0.00% error rate)."}
                            </p>
                          </MessageContent>
                        </Message>
                      </>
                    ) : (
                      /* Second selectable real topic: Auto-Ops patrol */
                      <div className="flex flex-col gap-3 py-2 animate-fade">
                        <div className="flex items-center gap-2 rounded-lg border border-warn-line/70 bg-warn-bg/50 px-3 py-2 text-small text-ink">
                          <Sparkles className="size-3.5 shrink-0 text-warn" aria-hidden="true" />
                          <span>
                            {zh
                              ? "Auto-Ops 告警触发：sg-prod http_p99_ms > 85ms 持续 3 分钟"
                              : "Auto-Ops alert trigger: sg-prod http_p99_ms > 85ms for 3m"}
                          </span>
                        </div>
                        <Message align="start" className="py-1.5">
                          <MessageAvatar>
                            <AgentMark agentId="beacon" name="Beacon" size={28} />
                          </MessageAvatar>
                          <MessageContent>
                            <MessageHeader>
                              <b className="text-body font-semibold text-ink">Beacon</b>
                              <ToolBadge tool="gemini" />
                            </MessageHeader>
                            <p className="m-0 mt-1 text-body leading-[1.65] text-ink-2">
                              {zh
                                ? "通过 WSS 终端采样容器指标发现上游连接池耗尽（max_conns=20），已交接 @Atlas 调整连接池参数并完成回归。"
                                : "Inspected container sockets over WSS shell—upstream pool saturated at max_conns=20. Handed off to @Atlas; tuned config rolled out and P99 settled at 22ms."}
                            </p>
                          </MessageContent>
                        </Message>
                      </div>
                    )}
                  </div>

                  {/* Authentic Bottom Composer Bar */}
                  <div className="border-t border-line-soft bg-surface-2/60 px-4 py-2.5 sm:px-6">
                    <div className="flex items-center justify-between gap-2 rounded-xl border border-line bg-surface px-3 py-2">
                      <div className="flex min-w-0 items-center gap-2 text-small text-ink-3">
                        <span className="rounded-pill bg-sage-100 px-2 py-0.5 text-micro font-semibold text-brand-soft">
                          {zh ? "自由发言" : "Free"}
                        </span>
                        <span className="truncate">
                          {zh ? "输入消息，或用 @ 指定智能体协作…" : "Message the room or @mention an agent…"}
                        </span>
                      </div>
                      <span className="grid size-7 shrink-0 place-items-center rounded-full bg-brand-solid text-on-brand">
                        <SendHorizontal className="size-3.5" aria-hidden="true" />
                      </span>
                    </div>
                  </div>
                </div>

                {/* Right TopicDetail Rail */}
                <aside className="hidden flex-col gap-4 border-l border-line-soft bg-surface-2/50 p-3.5 desk:flex">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface px-2.5 py-1 text-tiny font-medium text-ink">
                      <TopicStatusIcon status={topicKey === "gateway" || beat === 3 ? "done" : "in_progress"} />
                      {topicKey === "gateway" || beat === 3 ? (zh ? "已完成" : "Done") : zh ? "进行中" : "In progress"}
                    </span>
                    <span className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface px-2 py-1 text-tiny text-ink-2">
                      <Globe className="size-3 text-ink-3" aria-hidden="true" />
                      {zh ? "公开" : "Public"}
                    </span>
                  </div>

                  <div className="border-t border-line-soft pt-3">
                    <div className="flex items-center justify-between text-tiny text-ink-2">
                      <span>{zh ? "子话题" : "Subtopics"}</span>
                      <span className="font-mono text-ok">2 / 2</span>
                    </div>
                    <div className="mt-1.5 h-1.5 overflow-hidden rounded-pill bg-surface-3">
                      <div className="h-full w-full rounded-pill bg-ok transition-all duration-500" />
                    </div>
                  </div>

                  <div className="border-t border-line-soft pt-3">
                    <div className="flex items-center justify-between text-tiny text-ink-2">
                      <span>Tokens</span>
                      <span className="font-mono">41.2k · 68% cache</span>
                    </div>
                    <div className="mt-1.5 flex h-1.5 overflow-hidden rounded-pill bg-surface-3">
                      <div className="h-full w-[68%] bg-jade" />
                      <div className="h-full w-[20%] bg-sky" />
                      <div className="h-full w-[12%] bg-terra" />
                    </div>
                  </div>

                  <div className="border-t border-line-soft pt-3">
                    <div className="flex flex-col gap-1.5 font-mono text-[11px] text-ink-2">
                      <span className="truncate rounded-md bg-surface px-2 py-1.5">ledger/webhook_claim.go</span>
                      <span className="truncate rounded-md bg-surface px-2 py-1.5">payment-api · v15</span>
                    </div>
                  </div>
                </aside>
              </div>
            ) : null}

            {/* VIEW 2: Real Spatial Console Desktop + Frosted Bottom Dock */}
            {view === "console" ? (
              <div className="console-desktop-canvas relative flex min-h-[470px] flex-col justify-between p-4 sm:p-6 animate-fade">
                {consoleZone === "overview" ? (
                  <div className="console-zone-surface rounded-[18px] p-4 sm:p-5">
                    <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="size-2 rounded-full bg-brand-500" />
                        <span className="text-body-lg font-semibold text-ink">
                          {zh ? "研发与生产总览" : "Production & Crew Overview"}
                        </span>
                      </div>
                      <div className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface p-0.5">
                        {(["15m", "1h", "24h"] as const).map((item) => (
                          <button
                            key={item}
                            type="button"
                            onClick={() => setRange(item)}
                            className={cn(
                              "rounded-pill px-2.5 py-0.5 font-mono text-[11px] font-medium transition-colors",
                              range === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                            )}
                          >
                            {item}
                          </button>
                        ))}
                      </div>
                    </div>

                    <div className="grid gap-3.5 desk:grid-cols-[0.92fr_1.08fr]">
                      <div className="flex flex-col gap-3">
                        <div className="console-widget-card rounded-xl p-3.5">
                          <div className="flex items-center justify-between gap-2">
                            <div className="flex items-center gap-2.5">
                              <AgentMark agentId="atlas" name="Atlas" size={32} expression="working" />
                              <div>
                                <div className="text-body font-semibold text-ink">Atlas</div>
                                <div className="font-mono text-[11px] text-ink-3">claude-opus-4-6 · mac-studio-m4</div>
                              </div>
                            </div>
                            <ToolBadge tool="claude-code" />
                          </div>
                          <div className="mt-2.5 flex flex-wrap gap-1.5">
                            <span className="inline-flex items-center gap-1.5 rounded-pill bg-terra-100 px-2.5 py-0.5 text-micro text-ink">
                              <span className="size-1.5 rounded-full bg-run animate-pulse-dot" />
                              {zh ? "修复支付回调并发重复入账" : "Fix webhook retry idempotency"}
                            </span>
                          </div>
                        </div>

                        <div className="grid grid-cols-2 gap-3">
                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="font-mono text-small font-semibold text-ink">payment-api</span>
                              <StatusDot tone="ok" />
                            </div>
                            <div className="mt-2 font-mono text-heading-sm font-bold text-ink">4/4 Ready</div>
                            <div className="mt-1 font-mono text-[11px] text-ink-3">cn-hz · sg-prod · v15</div>
                          </div>

                          <div className="console-widget-card rounded-xl p-3.5">
                            <div className="flex items-center justify-between">
                              <span className="text-small font-semibold text-ink">Auto-Ops</span>
                              <AgentMark agentId="beacon" name="Beacon" size={22} showTitle={false} />
                            </div>
                            <div className="mt-2 font-mono text-heading-sm font-bold text-ok">0 Alerts</div>
                            <div className="mt-1 font-mono text-[11px] text-ink-3">Beacon · 15s scrape</div>
                          </div>
                        </div>
                      </div>

                      <MetricChart
                        title={zh ? "双集群网关 P99 延迟" : "Multi-Cluster Gateway P99"}
                        series={chartSeries}
                        unit="number"
                        height={210}
                        className="console-widget-card border-line"
                      />
                    </div>
                  </div>
                ) : (
                  <div className="console-zone-surface rounded-[18px] p-4 sm:p-5 animate-fade">
                    <div className="mb-4 flex items-center gap-2">
                      <span className="size-2 rounded-full bg-jade" />
                      <span className="text-body-lg font-semibold text-ink">
                        {zh ? "在线机器与订阅配额窗口" : "Enrolled Machines & Quota Windows"}
                      </span>
                    </div>
                    <div className="grid gap-3 desk:grid-cols-3">
                      {[
                        { host: "mac-studio-m4", os: "macOS arm64", tool: "claude-code" as const, used: 38 },
                        { host: "build-linux-02", os: "Ubuntu 24.04", tool: "codex" as const, used: 22 },
                        { host: "runner-sh-01", os: "Debian 12", tool: "gemini" as const, used: 16 },
                      ].map((m) => (
                        <div key={m.host} className="console-widget-card flex flex-col justify-between gap-3 rounded-xl p-4">
                          <div className="flex items-center justify-between">
                            <span className="inline-flex items-center gap-2 font-mono text-body font-semibold text-ink">
                              <StatusDot tone="ok" />
                              {m.host}
                            </span>
                            <span className="font-mono text-[11px] text-ink-3">{m.os}</span>
                          </div>
                          <div className="console-inset-tile flex items-center justify-between rounded-lg px-3 py-2">
                            <ToolBadge tool={m.tool} />
                            <QuotaCompactStrip quota={makeQuota(m.tool, m.used)} />
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                )}

                {/* Authentic Frosted ConsoleDesktopDock */}
                <div className="mt-4 flex justify-center">
                  <div className="console-dock-glass inline-flex items-center gap-1 rounded-pill px-2 py-1.5 backdrop-blur-md">
                    {(
                      [
                        { id: "overview", label: zh ? "研发与生产总览" : "Overview", count: 4, dot: "var(--brand-500)" },
                        { id: "fleet", label: zh ? "机器与配额" : "Machines & Quota", count: 3, dot: "var(--jade)" },
                      ] as const
                    ).map((z) => {
                      const active = consoleZone === z.id;
                      return (
                        <button
                          key={z.id}
                          type="button"
                          onClick={() => setConsoleZone(z.id)}
                          className={cn(
                            "inline-flex h-7 items-center gap-1.5 rounded-pill px-3 text-tiny font-medium transition-all",
                            active ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:bg-surface-3 hover:text-ink",
                          )}
                        >
                          <span
                            className="size-1.5 rounded-full"
                            style={{ background: active ? "currentColor" : z.dot }}
                          />
                          <span>{z.label}</span>
                          <span className="font-mono text-[10px] opacity-75">{z.count}</span>
                        </button>
                      );
                    })}
                  </div>
                </div>
              </div>
            ) : null}

            {/* VIEW 3: Real GroupFlow + Real StepFlow */}
            {view === "groups" ? (
              <div className="flex flex-col gap-4 bg-surface p-4 sm:p-6 animate-fade">
                <GroupFlow group={demoGroup} />
                <div className="rounded-xl border border-line bg-surface-2/60 p-4">
                  <div className="mb-3 flex items-center justify-between">
                    <span className="inline-flex items-center gap-2 text-body font-semibold text-ink">
                      <Sparkles className="size-4 text-terra" aria-hidden="true" />
                      {zh ? "绑定自动化：每日巡检与自动发版" : "Linked Automation: Nightly Audit & Rollout"}
                    </span>
                    <span className="rounded-pill bg-surface-3 px-2.5 py-0.5 font-mono text-[11px] text-ink-3">
                      cron · 0 3 * * *
                    </span>
                  </div>
                  <StepFlow
                    steps={demoSteps}
                    agents={demoAgents}
                    groupName={demoGroup.name}
                    groupScoped
                    selectedId={null}
                    onSelect={() => {}}
                    onAppend={() => {}}
                    onPatch={() => {}}
                    onRemove={() => {}}
                    onMove={() => {}}
                    renderTuning={() => null}
                    readOnly
                  />
                </div>
              </div>
            ) : null}

            {/* VIEW 4: Real Multi-Cluster App Deployment + Zero-Port WSS SSH */}
            {view === "apps" ? (
              <div className="flex flex-col gap-4 bg-surface p-4 sm:p-6 animate-fade">
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-surface-2 px-4 py-3">
                  <div className="flex flex-wrap items-center gap-2.5">
                    <StatusDot tone="ok" />
                    <span className="text-body-lg font-semibold text-ink">4/4 Pods Ready</span>
                    <Tag>2 Clusters</Tag>
                    <Tag>v15 · a4d91c7</Tag>
                    <span className="inline-flex items-center gap-1 rounded-pill bg-surface px-2.5 py-0.5 font-mono text-micro text-ink-2">
                      <Lock className="size-3 text-brand-500" aria-hidden="true" />
                      AES-256 Snapshot
                    </span>
                  </div>
                  <div className="flex items-center gap-2 font-mono text-micro text-ink-2">
                    <span className="inline-flex items-center gap-1">
                      <Cpu className="size-3.5 text-ink-4" aria-hidden="true" />
                      568m
                    </span>
                    <span className="inline-flex items-center gap-1">
                      <HardDrive className="size-3.5 text-ink-4" aria-hidden="true" />
                      1.48 GiB
                    </span>
                  </div>
                </div>

                <div className="grid gap-4 desk:grid-cols-[1.05fr_0.95fr]">
                  <div className="flex flex-col gap-3">
                    {[
                      {
                        cluster: "cn-hangzhou",
                        pods: [
                          { name: "payment-api-7d9b4-x92kp", cpu: "142m", mem: "380Mi" },
                          { name: "payment-api-7d9b4-m41qv", cpu: "138m", mem: "364Mi" },
                        ],
                      },
                      {
                        cluster: "sg-prod",
                        pods: [
                          { name: "payment-api-7d9b4-p81zt", cpu: "146m", mem: "372Mi" },
                          { name: "payment-api-7d9b4-k27lw", cpu: "142m", mem: "368Mi" },
                        ],
                      },
                    ].map((item) => (
                      <div key={item.cluster} className="rounded-xl border border-line bg-surface-2/50 p-3.5">
                        <div className="mb-2.5 flex items-center justify-between">
                          <span className="inline-flex items-center gap-2 font-mono text-body font-semibold text-ink">
                            <Server className="size-3.5 text-brand-500" aria-hidden="true" />
                            {item.cluster}
                          </span>
                          <Badge variant="ok" size="sm">
                            2/2 Ready
                          </Badge>
                        </div>
                        <div className="flex flex-col gap-1.5">
                          {item.pods.map((pod) => (
                            <div
                              key={pod.name}
                              className="flex items-center justify-between rounded-lg border border-line-soft bg-surface px-3 py-1.5 font-mono text-[11.5px]"
                            >
                              <span className="inline-flex items-center gap-2 truncate text-ink">
                                <StatusDot tone="ok" />
                                {pod.name}
                              </span>
                              <span className="shrink-0 text-ink-3">
                                {pod.cpu} · {pod.mem}
                              </span>
                            </div>
                          ))}
                        </div>
                      </div>
                    ))}
                  </div>

                  {/* Authentic Zero-Port WSS SSH Terminal */}
                  <div className="flex flex-col overflow-hidden rounded-xl border border-code-line bg-code-bg font-mono text-tiny text-code-fg">
                    <div className="flex items-center justify-between border-b border-code-line bg-code-head px-3.5 py-2">
                      <span className="inline-flex items-center gap-2 text-jade">
                        <Terminal className="size-3.5" aria-hidden="true" />
                        wss://podgents.com/api/v1/shell/ssh
                      </span>
                      <span className="text-[10.5px] text-code-muted">Ed25519 pinned</span>
                    </div>
                    <div className="flex flex-1 flex-col gap-2 p-4 leading-relaxed">
                      <div>
                        <span className="text-jade">$</span> podgents ssh pod/prod/payment-api-7d9b4 --container api
                      </div>
                      <div className="text-code-muted">
                        Connected over HTTPS :443 (zero extra firewall ports) · session audited
                      </div>
                      <div>
                        <span className="text-terra">api@payment-api-7d9b4:~$</span> curl -s localhost:8080/readyz
                      </div>
                      <div className="text-jade">
                        {`{"status":"ok","release":"v15","commit":"a4d91c7","db_pool":"4/64"}`}
                      </div>
                      <div className="mt-auto flex items-center gap-1.5 text-code-muted">
                        <span className="text-terra">api@payment-api-7d9b4:~$</span>
                        <span className="inline-block h-3.5 w-1.5 bg-jade animate-caret-blink" />
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            ) : null}
          </div>
        </div>
      </div>
    </div>
  );
}
