import { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Boxes,
  CheckCircle2,
  GitBranch,
  Layers,
  Lock,
  Rocket,
  RotateCcw,
  ScrollText,
  Server,
  ShieldAlert,
  SlidersHorizontal,
} from "lucide-react";

import { AppMark } from "@/components/apps/shared";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { GroupFlow } from "@/components/groups/GroupFlow";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot } from "@/components/ui/pill";
import { useReveal } from "@/hooks/useReveal";
import type { AgentTool, ToolQuota, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { useReducedMotion } from "@/providers/preferences";

type ReleaseVersion = "v15" | "v16";
type AppWorkbenchTab = "deploy" | "config" | "logs";
type ControlScenarioId = "launch" | "scale" | "crew";

interface ControlTile {
  id: string;
  domain: string;
  action: string;
  outcome: string;
  icon: "infra" | "apps" | "ops" | "workspace" | "automations";
}

interface ControlScenario {
  id: ControlScenarioId;
  label: string;
  prompt: string;
  tiles: ControlTile[];
}

interface PoolSlotItem {
  id: string;
  tool: AgentTool;
  machine: string;
  model: string;
  quota: ToolQuota;
}

function makeLatencySeries(spiking: boolean, zh: boolean): QuerySeries[] {
  const nowMs = Date.now();
  const stepMs = 120_000;
  const count = 18;
  const specs = [
    { id: "cl-hz", label: "cn-hangzhou", base: 20, spikePeak: 64 },
    { id: "cl-sg", label: "sg-prod", base: 23, spikePeak: 96 },
  ];

  return specs.map((spec, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * stepMs;
      const wave = Math.sin(i * 0.55 + idx * 1.1) * 3.2;
      let val = spec.base + wave;
      if (spiking && i >= 10 && i <= 15) {
        const bell = Math.sin(((i - 9) / 7) * Math.PI);
        val = spec.base + (spec.spikePeak - spec.base) * bell;
      }
      return { ts, value: Math.max(10, Number(val.toFixed(1))) };
    });
    return {
      series_id: idx + 1,
      metric_name: zh ? "网关 P99 (ms)" : "Gateway P99 (ms)",
      target_kind: "cluster",
      target_id: spec.id,
      plugin: "system",
      labels: { cluster_name: spec.label },
      latest: points[points.length - 1]?.value ?? spec.base,
      points,
    };
  });
}

/**
 * Live product showcases built directly from real PodGents interface primitives:
 * App Delivery Workbench, Auto-Ops Workbench, end-to-end Agent Platform Control,
 * and full-width GroupFlow + Quota Pool.
 */
export function FeatureShowcases({
  onCelebrate,
}: {
  onCelebrate?: (x?: number, y?: number) => void;
}) {
  const { locale } = useI18n();
  const reduced = useReducedMotion();
  const zh = locale === "zh-CN";
  const reveal = useReveal();

  // Stage 1: Real AppDetailPage Workbench state
  const [appTab, setAppTab] = useState<AppWorkbenchTab>("deploy");
  const [releaseVer, setReleaseVer] = useState<ReleaseVersion>("v16");
  const [rollingCount, setRollingCount] = useState<number>(4);

  // Stage 2: Real Auto-Ops Workbench state (0=healthy, 1=alert fired, 2=investigating, 3=healed)
  const [opsPhase, setOpsPhase] = useState<0 | 1 | 2 | 3>(0);

  // Stage 3: End-to-end Agent Platform Control scenario & progressive execution step (0..4)
  const [controlId, setControlId] = useState<ControlScenarioId>("launch");
  const [controlStep, setControlStep] = useState<number>(reduced ? 4 : 3);
  const [controlPaused, setControlPaused] = useState(false);

  // Stage 4: Quota-Aware Runtime Pool live failover state
  const [poolPhase, setPoolPhase] = useState<0 | 1 | 2>(0);
  const [inView, setInView] = useState(true);
  const sectionRef = useRef<HTMLElement | null>(null);

  // Pause background demo timers while the features section is off-screen
  useEffect(() => {
    const el = sectionRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      ([entry]) => setInView(Boolean(entry?.isIntersecting)),
      { threshold: 0.02 },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // Autonomous cycling for Runtime Pool failover
  useEffect(() => {
    if (reduced || !inView) return;
    const poolTimer = window.setInterval(() => {
      setPoolPhase((p) => ((p + 1) % 3) as 0 | 1 | 2);
    }, 3400);
    return () => window.clearInterval(poolTimer);
  }, [inView, reduced]);

  // Progressive step animation across the 4 platform modules in the Agent Control showcase
  useEffect(() => {
    if (reduced || controlPaused || !inView) return;
    const delay = controlStep >= 4 ? 3200 : 1200;
    const timer = window.setTimeout(() => {
      setControlStep((prev) => (prev >= 4 ? 0 : prev + 1));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [controlPaused, controlStep, inView, reduced, controlId]);

  // Pod-by-pod rolling animation when user triggers Deploy / Rollback
  useEffect(() => {
    if (rollingCount >= 4) return;
    const timer = window.setTimeout(() => {
      setRollingCount((c) => Math.min(4, c + 1));
    }, 340);
    return () => window.clearTimeout(timer);
  }, [rollingCount]);

  // Auto-Ops drill progression
  useEffect(() => {
    if (opsPhase === 0 || opsPhase === 3) return;
    const timer = window.setTimeout(() => {
      setOpsPhase((p) => (p === 1 ? 2 : 3));
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [opsPhase]);

  function triggerDeploy(nextVer: ReleaseVersion, event: React.MouseEvent<HTMLButtonElement>) {
    setAppTab("deploy");
    setReleaseVer(nextVer);
    setRollingCount(reduced ? 4 : 0);
    if (nextVer === "v16") {
      onCelebrate?.(event.clientX, event.clientY);
    }
  }

  function triggerOpsDrill() {
    setOpsPhase(reduced ? 3 : 1);
  }

  const latencySeries = useMemo(
    () => makeLatencySeries(opsPhase === 1 || opsPhase === 2, zh),
    [opsPhase, zh],
  );

  const controlScenarios = useMemo<ControlScenario[]>(
    () => [
      {
        id: "launch",
        label: zh ? "新服务上线" : "Ship",
        prompt: zh
          ? "新建 billing-api，配好 HTTPS 域名、发到双集群并挂上 P99 告警"
          : "Launch billing-api with HTTPS, deploy to 2 clusters, and set P99 alerts.",
        tiles: [
          {
            id: "infra",
            domain: zh ? "基础设施" : "Infrastructure",
            action: zh ? "配好域名与 TLS 证书" : "Domain & TLS certificate",
            outcome: "billing.acme.com · HTTPS",
            icon: "infra",
          },
          {
            id: "apps",
            domain: zh ? "应用发布" : "Build & Deploy",
            action: zh ? "建应用并双集群滚动发版" : "Build & dual-cluster rollout",
            outcome: "billing-api v1 · 4/4 Ready",
            icon: "apps",
          },
          {
            id: "ops",
            domain: zh ? "监控运维" : "Monitoring & Ops",
            action: zh ? "挂上 P99 告警与值守策略" : "PromQL alerts & on-duty patrol",
            outcome: zh ? "P99 < 80ms · 值守就绪" : "P99 < 80ms · On Duty",
            icon: "ops",
          },
          {
            id: "workspace",
            domain: zh ? "协作空间" : "Crew & Workspace",
            action: zh ? "关联代码仓库与负责小队" : "Link repo & assign crew",
            outcome: zh ? "核心研发群 · 已接管" : "Core Crew · Assigned",
            icon: "workspace",
          },
        ],
      },
      {
        id: "scale",
        label: zh ? "高峰扩容" : "Scale",
        prompt: zh
          ? "把支付服务扩到 6 副本，调大连接池并盯住未来 10 分钟错误率"
          : "Scale payment-api to 6 replicas, tune pool limits, and watch errors.",
        tiles: [
          {
            id: "apps",
            domain: zh ? "应用发布" : "Build & Deploy",
            action: zh ? "保存加密配置并一键扩缩容" : "Encrypted config & scale",
            outcome: "replicas 4 → 6 · Ready",
            icon: "apps",
          },
          {
            id: "ops",
            domain: zh ? "监控运维" : "Monitoring & Ops",
            action: zh ? "拉取容器日志与实时指标" : "Live container logs & metrics",
            outcome: "0 errors · P99 19ms",
            icon: "ops",
          },
          {
            id: "infra",
            domain: zh ? "基础设施" : "Infrastructure",
            action: zh ? "巡检节点水位与集群健康" : "Cluster & node capacity check",
            outcome: zh ? "CPU 42% · 负载健康" : "CPU 42% · Healthy",
            icon: "infra",
          },
          {
            id: "workspace",
            domain: zh ? "协作空间" : "Crew & Workspace",
            action: zh ? "向话题回传变更与验收结论" : "Report rollout in topic",
            outcome: zh ? "变更记录 · 已闭环" : "Thread · Verified",
            icon: "workspace",
          },
        ],
      },
      {
        id: "crew",
        label: zh ? "编排值守" : "Crew",
        prompt: zh
          ? "拉起发布值守群，把夜间巡检、日志排障和自动回滚串起来"
          : "Spin up a release crew linking nightly patrol, triage, and rollback.",
        tiles: [
          {
            id: "workspace",
            domain: zh ? "协作空间" : "Crew & Workspace",
            action: zh ? "组建工作群并配好交接路由" : "Work group & routing rules",
            outcome: "Atlas → Forge → Beacon",
            icon: "workspace",
          },
          {
            id: "automations",
            domain: zh ? "自动化编排" : "Automations",
            action: zh ? "创建定时巡检与条件分支" : "Cron patrol & branch steps",
            outcome: zh ? "0 3 * * * · 已启用" : "0 3 * * * · Active",
            icon: "automations",
          },
          {
            id: "ops",
            domain: zh ? "监控运维" : "Monitoring & Ops",
            action: zh ? "告警事件直连值守智能体" : "Route alerts to on-duty agent",
            outcome: zh ? "Beacon · 7×24 待命" : "Beacon · 24/7 Ready",
            icon: "ops",
          },
          {
            id: "infra",
            domain: zh ? "基础设施" : "Infrastructure",
            action: zh ? "挂载多机运行时与集群权限" : "Bind hosts & cluster access",
            outcome: zh ? "3 台机器 · 双集群就绪" : "3 hosts · 2 clusters",
            icon: "infra",
          },
        ],
      },
    ],
    [zh],
  );

  const activeControl = controlScenarios.find((s) => s.id === controlId) ?? controlScenarios[0]!;

  function renderControlIcon(kind: ControlTile["icon"]) {
    switch (kind) {
      case "infra":
        return <Server className="size-4" aria-hidden="true" />;
      case "apps":
        return <Rocket className="size-4" aria-hidden="true" />;
      case "ops":
        return <Activity className="size-4" aria-hidden="true" />;
      case "automations":
        return <Layers className="size-4" aria-hidden="true" />;
      default:
        return <Boxes className="size-4" aria-hidden="true" />;
    }
  }

  const demoGroup = useMemo<WorkGroup>(
    () => ({
      id: "grp-delivery",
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
          when: { kind: "judge", condition: zh ? "验证通过需发布" : "verified for release" },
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

  const failoverActive = poolPhase === 2;
  const primaryUsed = poolPhase === 0 ? 58 : poolPhase === 1 ? 92 : 100;

  const poolSlots = useMemo<PoolSlotItem[]>(() => {
    const resetsSoon = new Date(Date.now() + 34 * 60_000).toISOString();
    const resetsLater = new Date(Date.now() + 190 * 60_000).toISOString();
    const resetsDay = new Date(Date.now() + 640 * 60_000).toISOString();
    return [
      {
        id: "slot-1",
        tool: "claude-code",
        machine: "mac-studio-m4",
        model: "claude-opus-4-6",
        quota: {
          tool: "claude-code",
          kind: "subscription",
          status: failoverActive ? "exhausted" : "ok",
          windows: [
            {
              key: "5h",
              used_percent: primaryUsed,
              remaining_percent: 100 - primaryUsed,
              resets_at: failoverActive ? resetsSoon : resetsLater,
              window_seconds: 18000,
            },
          ],
          detected_at: new Date().toISOString(),
        },
      },
      {
        id: "slot-2",
        tool: "codex",
        machine: "build-linux-02",
        model: "gpt-5.3-codex",
        quota: {
          tool: "codex",
          kind: "subscription",
          status: "ok",
          windows: [
            {
              key: "5h",
              used_percent: failoverActive ? 31 : 18,
              remaining_percent: failoverActive ? 69 : 82,
              resets_at: resetsLater,
              window_seconds: 18000,
            },
          ],
          detected_at: new Date().toISOString(),
        },
      },
      {
        id: "slot-3",
        tool: "gemini",
        machine: "runner-sh-01",
        model: "gemini-2.5-pro",
        quota: {
          tool: "gemini",
          kind: "subscription",
          status: "ok",
          windows: [
            {
              key: "24h",
              used_percent: 14,
              remaining_percent: 86,
              resets_at: resetsDay,
              window_seconds: 86400,
            },
          ],
          detected_at: new Date().toISOString(),
        },
      },
    ];
  }, [failoverActive, primaryUsed]);

  const clusters = [
    { name: "cn-hangzhou", pods: ["payment-api-a1", "payment-api-b2"] },
    { name: "sg-prod", pods: ["payment-api-c3", "payment-api-d4"] },
  ];

  const opsActive = opsPhase === 1 || opsPhase === 2;

  return (
    <section ref={sectionRef} id="features" className="relative scroll-mt-16 py-16 desk:py-24">
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto flex max-w-[1200px] flex-col gap-6 px-4 transition-[opacity,transform] duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* STAGE 1: Full-Width Real AppDetailPage Delivery Workbench */}
        <div className="flex flex-col gap-5 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[26px]">
              {zh ? "傻瓜式构建发布，一键多集群滚动与回滚" : "One-click multi-cluster deploy and atomic rollback."}
            </h2>

            <div className="flex items-center gap-2">
              <Button
                variant={releaseVer === "v16" ? "primary" : "accent"}
                size="sm"
                className="rounded-pill px-3.5"
                onClick={(e) => triggerDeploy("v16", e)}
              >
                <Rocket className="size-3.5" aria-hidden="true" />
                {zh ? "发布 v16" : "Deploy v16"}
              </Button>
              <Button
                variant="outline"
                size="sm"
                className="rounded-pill px-3"
                disabled={releaseVer === "v15" && rollingCount === 4}
                onClick={(e) => triggerDeploy("v15", e)}
              >
                <RotateCcw className="size-3" aria-hidden="true" />
                {zh ? "回滚 v15" : "Rollback v15"}
              </Button>
            </div>
          </div>

          {/* Real AppDetailPage Workbench Frame */}
          <div className="overflow-hidden rounded-2xl border border-line-2 bg-surface shadow-sm">
            {/* Real App Header Bar */}
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line bg-surface px-4 py-3.5 sm:px-5">
              <div className="flex min-w-0 items-center gap-3">
                <AppMark size={38} />
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-title font-bold text-ink">payment-api</span>
                    <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-0.5 font-mono text-micro text-ink-2">
                      <GitBranch className="size-3 text-ink-4" aria-hidden="true" />
                      <span>podgents/payment-api</span>
                      <span className="rounded-xs bg-surface-3 px-1 text-[10px] text-ink">main</span>
                    </span>
                  </div>
                </div>
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-1 text-micro font-medium text-ink-2">
                  <AgentAvatar who="beacon" size={18} state={rollingCount < 4 ? "working" : "done"} />
                  <span>{zh ? "值守: Beacon" : "Owner: Beacon"}</span>
                </span>
                <span className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-2.5 py-1 text-small font-medium text-ink">
                  <Layers className="size-3.5 text-ink-4" aria-hidden="true" />
                  <StatusDot tone="ok" />
                  <span>prod</span>
                </span>
              </div>
            </div>

            {/* Real App Module Tabs Bar */}
            <div className="flex items-center gap-1 overflow-x-auto border-b border-line-soft bg-surface-2 px-4 py-2 strip-scroll sm:px-5">
              {(
                [
                  { id: "deploy", label: zh ? "构建与发布" : "Deploy", icon: <Rocket className="size-3.5" /> },
                  { id: "config", label: zh ? "加密配置快照" : "Encrypted Config", icon: <SlidersHorizontal className="size-3.5" /> },
                  { id: "logs", label: zh ? "实时容器日志" : "Live Logs", icon: <ScrollText className="size-3.5" /> },
                ] as const
              ).map((tab) => (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setAppTab(tab.id)}
                  className={cn(
                    "inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-3 py-1.5 text-small font-medium transition-colors",
                    appTab === tab.id
                      ? "border border-line bg-surface text-ink shadow-xs"
                      : "border border-transparent text-ink-3 hover:text-ink",
                  )}
                >
                  {tab.icon}
                  <span>{tab.label}</span>
                </button>
              ))}
            </div>

            {/* Fixed-height App Workbench Content */}
            <div className="min-h-[214px] p-4 sm:p-5">
              {appTab === "deploy" ? (
                <div className="flex flex-col gap-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line-soft bg-surface-2 px-3.5 py-2.5">
                    <div className="flex flex-wrap items-center gap-2 font-mono text-small">
                      <StatusDot tone={rollingCount === 4 ? "ok" : "run"} />
                      <span className="font-bold text-ink">payment-api · {releaseVer}</span>
                      <span className="text-ink-4">/</span>
                      <span className="text-ink-3">{releaseVer === "v16" ? "commit a4d91c7" : "commit 82e10f3"}</span>
                    </div>
                    <span className="inline-flex items-center gap-1.5 rounded-pill bg-sage-100 px-2.5 py-0.5 font-mono text-[10.5px] font-medium text-brand-soft">
                      <Lock className="size-3" aria-hidden="true" />
                      {zh ? "镜像 Digest + AES-256 环境变量一体锁定" : "Image Digest + AES-256 Env Locked"}
                    </span>
                  </div>

                  <div className="grid gap-3.5 desk:grid-cols-2">
                    {clusters.map((cluster, cIdx) => (
                      <div key={cluster.name} className="rounded-xl border border-line bg-surface-2 p-3.5">
                        <div className="mb-2.5 flex items-center justify-between font-mono text-small">
                          <span className="inline-flex items-center gap-1.5 font-semibold text-ink">
                            <Server className="size-3.5 text-brand-500" aria-hidden="true" />
                            {cluster.name}
                          </span>
                          <span
                            className={cn(
                              "inline-flex w-[84px] items-center justify-end gap-1 text-[11px] font-medium",
                              rollingCount >= (cIdx + 1) * 2 ? "text-ok" : "text-terra",
                            )}
                          >
                            {rollingCount >= (cIdx + 1) * 2 ? (
                              <>
                                <CheckCircle2 className="size-3" aria-hidden="true" />
                                2/2 Ready
                              </>
                            ) : (
                              <span>{zh ? "滚动中…" : "Rolling…"}</span>
                            )}
                          </span>
                        </div>

                        <div className="grid gap-1.5 sm:grid-cols-2">
                          {cluster.pods.map((pod, pIdx) => {
                            const globalIdx = cIdx * 2 + pIdx;
                            const updated = globalIdx < rollingCount;
                            const shownVer = updated ? releaseVer : releaseVer === "v16" ? "v15" : "v16";
                            return (
                              <div
                                key={pod}
                                className={cn(
                                  "flex items-center justify-between rounded-lg border px-2.5 py-1.5 font-mono text-[11.5px] transition-colors duration-300",
                                  updated
                                    ? "border-ok-line bg-ok-bg text-ink"
                                    : "border-terra-200 bg-terra-50 text-ink-2",
                                )}
                              >
                                <span className="inline-flex items-center gap-1.5 truncate">
                                  <StatusDot tone={updated ? "ok" : "run"} />
                                  {pod}
                                </span>
                                <span className="shrink-0 font-semibold text-ink-2">{shownVer}</span>
                              </div>
                            );
                          })}
                        </div>
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}

              {appTab === "config" ? (
                <div className="grid gap-2.5 font-mono text-small sm:grid-cols-2">
                  {[
                    { k: "DATABASE_URL", v: "•••••••••• (AES-256-GCM)", secret: true },
                    { k: "STRIPE_WEBHOOK_SECRET", v: "•••••••••• (AES-256-GCM)", secret: true },
                    { k: "DB_POOL_MAX_CONNS", v: releaseVer === "v16" ? "64" : "20", secret: false },
                    { k: "READINESS_PROBE_PATH", v: "/readyz (async pool init)", secret: false },
                  ].map((row) => (
                    <div key={row.k} className="flex flex-col gap-1 rounded-xl border border-line bg-surface-2 px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-2">
                      <span className="truncate font-semibold text-ink">{row.k}</span>
                      <span className={cn("truncate", row.secret ? "inline-flex items-center gap-1 text-brand-soft" : "text-ink-2")}>
                        {row.secret ? <Lock className="size-3 shrink-0" aria-hidden="true" /> : null}
                        <span className="truncate">{row.v}</span>
                      </span>
                    </div>
                  ))}
                </div>
              ) : null}

              {appTab === "logs" ? (
                <div className="overflow-x-auto rounded-xl border border-code-line bg-code-bg p-4 font-mono text-tiny leading-[1.75] text-code-fg">
                  <div className="text-code-muted">14:24:01 [cn-hangzhou/payment-api-a1] starting release {releaseVer} (commit a4d91c7)</div>
                  <div className="text-jade">14:24:02 [cn-hangzhou/payment-api-a1] db pool async warm-up ready (max_conns=64, 18ms)</div>
                  <div className="text-jade">14:24:02 [sg-prod/payment-api-c3] readinessProbe /readyz 200 OK · traffic shifted 100%</div>
                  <div className="text-code-muted">14:24:05 [gateway] 0 errors · p99=20.4ms across 4/4 pods</div>
                </div>
              ) : null}
            </div>
          </div>
        </div>

        {/* STAGE 2 & 3: Real Auto-Ops Workbench (6 cols) + Real Agent Capability Matrix (6 cols) */}
        <div className="grid gap-6 desk:grid-cols-12">
          {/* Real AutoOpsView Workbench */}
          <div className="flex flex-col justify-between gap-4 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7 desk:col-span-6">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[24px]">
                {zh ? "7×24 自动运维工作台" : "24/7 Auto-Ops Workbench"}
              </h2>
              <Button variant="outline" size="sm" className="shrink-0 rounded-pill px-3" onClick={triggerOpsDrill}>
                <Activity className="size-3.5 text-terra" aria-hidden="true" />
                {opsActive ? (zh ? "演练中…" : "Running…") : zh ? "模拟告警" : "Trigger Drill"}
              </Button>
            </div>

            {/* Real AutoOpsView 4-KPI Strip */}
            <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
              {[
                { label: zh ? "守护对象" : "Guarded", val: "12", tone: "text-ink" },
                { label: zh ? "活跃事件" : "Active", val: opsActive ? "1" : "0", tone: opsActive ? "text-terra" : "text-ink" },
                { label: zh ? "24h 闭环" : "Resolved", val: opsPhase === 3 ? "9" : "8", tone: "text-ok" },
                { label: zh ? "自治动作" : "Actions", val: opsPhase === 3 ? "34" : "31", tone: "text-brand-soft" },
              ].map((kpi) => (
                <div key={kpi.label} className="rounded-xl border border-line bg-surface px-3 py-2.5">
                  <div className="truncate text-[10.5px] text-ink-3">{kpi.label}</div>
                  <div className={cn("mt-0.5 font-mono text-title-lg font-bold tabular-nums", kpi.tone)}>{kpi.val}</div>
                </div>
              ))}
            </div>

            {/* Real On-Duty Agent Strip with .ops-beacon-ring */}
            <div
              className={cn(
                "flex items-center justify-between gap-3 rounded-2xl border px-3.5 py-2.5 transition-colors duration-300",
                opsActive ? "border-terra-200 bg-terra-50" : "border-line bg-surface",
              )}
            >
              <div className="flex min-w-0 items-center gap-3">
                <div className="ops-beacon-wrap">
                  {opsActive ? <span className="ops-beacon-ring text-terra" aria-hidden="true" /> : null}
                  <AgentAvatar
                    who="beacon"
                    size={30}
                    state={opsPhase === 1 ? "thinking" : opsPhase === 2 ? "working" : "done"}
                    showRing={opsActive}
                  />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="text-small font-semibold text-ink">Beacon</span>
                    <Pill tone={opsActive ? "warn" : "ok"} size="sm">
                      {opsPhase === 1
                        ? zh
                          ? "告警定位中"
                          : "Investigating"
                        : opsPhase === 2
                          ? zh
                            ? "自动处置中"
                            : "Auto-Healing"
                          : zh
                            ? "正常值守"
                            : "On Duty"}
                    </Pill>
                  </div>
                  <div className="mt-0.5 truncate text-micro text-ink-3">
                    {opsPhase === 1
                      ? zh
                        ? "sg-prod P99 飙升至 96ms · 正在抓取容器指标"
                        : "sg-prod P99 spiked to 96ms · sampling pods"
                      : opsPhase === 2
                        ? zh
                          ? "定位连接池打满 · 正在滚动应用 max_conns=64 快照"
                          : "Pool saturated · rolling max_conns=64 snapshot"
                        : zh
                          ? "sg-prod 网关延迟稳定 21ms · 0 未闭环告警"
                          : "sg-prod latency steady at 21ms · 0 open alerts"}
                  </div>
                </div>
              </div>
            </div>

            <MetricChart
              title={zh ? "双集群网关 P99 (ms)" : "Cluster Gateway P99 (ms)"}
              series={latencySeries}
              unit="number"
              height={152}
              className="border-line bg-surface"
            />
          </div>

          {/* End-to-End Agent Platform Control Showcase */}
          <div
            className="flex flex-col justify-between gap-4 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7 desk:col-span-6"
            onMouseEnter={() => setControlPaused(true)}
            onMouseLeave={() => setControlPaused(false)}
          >
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[24px]">
                {zh ? "Agent 操控一切" : "Agents operate everything."}
              </h2>

              <div className="flex items-center gap-1" role="tablist" aria-label={zh ? "场景切换" : "Scenarios"}>
                {controlScenarios.map((scenario) => {
                  const active = scenario.id === controlId;
                  return (
                    <button
                      key={scenario.id}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      onClick={() => {
                        setControlId(scenario.id);
                        setControlStep(reduced ? 4 : 1);
                      }}
                      className={cn(
                        "rounded-pill border px-2.5 py-1 text-micro font-medium transition-colors",
                        active
                          ? "border-brand-solid bg-brand-solid text-on-brand"
                          : "border-line bg-surface text-ink-2 hover:border-brand-400 hover:text-ink",
                      )}
                    >
                      {scenario.label}
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Single-line User Intent Prompt -> Agent Dispatches Across Stack */}
            <div className="flex items-center gap-3 rounded-2xl border border-line bg-surface px-3.5 py-2.5">
              <AgentAvatar who="atlas" size={28} state={controlStep < 4 ? "working" : "done"} showRing={controlStep < 4} />
              <div className="min-w-0 flex-1 truncate text-small font-medium text-ink" title={activeControl.prompt}>
                {activeControl.prompt}
              </div>
            </div>

            {/* 2x2 Spatial Platform Modules — live outcome cards across Infra, Apps, Ops, and Workspace */}
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              {activeControl.tiles.map((tile, idx) => {
                const isDone = controlStep > idx;
                const isRunning = controlStep === idx;
                return (
                  <div
                    key={`${activeControl.id}-${tile.id}`}
                    className={cn(
                      "flex h-[120px] flex-col justify-between rounded-2xl border p-3.5 transition-colors duration-300",
                      isRunning
                        ? "border-brand-400 bg-surface shadow-xs"
                        : isDone
                          ? "border-line bg-surface"
                          : "border-line-soft bg-surface",
                    )}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span
                          className={cn(
                            "grid size-7 shrink-0 place-items-center rounded-lg transition-colors",
                            isDone || isRunning
                              ? "bg-sage-100 text-brand-soft"
                              : "bg-surface-2 text-ink-3",
                          )}
                        >
                          {renderControlIcon(tile.icon)}
                        </span>
                        <span className="text-small font-semibold text-ink">{tile.domain}</span>
                      </div>

                      {isDone ? (
                        <CheckCircle2 className="size-4 shrink-0 text-ok" aria-hidden="true" />
                      ) : isRunning ? (
                        <StatusDot tone="run" />
                      ) : (
                        <StatusDot tone="off" />
                      )}
                    </div>

                    <div className="truncate text-small text-ink-2">{tile.action}</div>

                    <div
                      className={cn(
                        "truncate rounded-lg border px-2.5 py-1 font-mono text-[11px] transition-colors",
                        isDone
                          ? "border-ok-line bg-ok-bg text-ok"
                          : isRunning
                            ? "border-brand-400 bg-surface-2 text-brand-soft"
                            : "border-line-soft bg-surface-2 text-ink-4",
                      )}
                    >
                      {tile.outcome}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        </div>

        {/* STAGE 4: Full-Width Real GroupFlow + 3-Slot Quota-Aware Failover Pool */}
        <div className="flex flex-col gap-5 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[26px]">
              {zh ? "工作群自动交接与配额容灾池" : "Work group auto-routing & quota-aware failover."}
            </h2>

            {/* Fixed-width status indicator — zero layout shift */}
            <span
              className={cn(
                "inline-flex w-[104px] shrink-0 items-center justify-center rounded-pill px-2.5 py-1 font-mono text-micro font-medium transition-colors",
                failoverActive ? "bg-terra-100 text-terra-soft" : "bg-ok-bg text-ok",
              )}
            >
              {failoverActive ? (zh ? "备槽已接管" : "Failover") : "quota_aware"}
            </span>
          </div>

          {/* Real GroupFlow component rendered at full width (>780px) so animated SVG bezier curves shine */}
          <GroupFlow group={demoGroup} />

          {/* 3-Column Live Quota-Aware Runtime Pool Strip */}
          <div className="grid gap-3 desk:grid-cols-3">
            {poolSlots.map((slot, idx) => {
              const isCooling = failoverActive && idx === 0;
              const isServing = (!failoverActive && idx === 0) || (failoverActive && idx === 1);
              return (
                <div
                  key={slot.id}
                  className={cn(
                    "flex min-h-[68px] flex-col justify-between gap-2 rounded-xl border px-3.5 py-2.5 transition-colors duration-300 sm:h-[68px] sm:flex-row sm:items-center sm:py-0",
                    isServing
                      ? "border-brand-400 bg-surface shadow-xs"
                      : isCooling
                        ? "border-err-line bg-err-bg"
                        : "border-line bg-surface",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <StatusDot tone={isServing ? "ok" : isCooling ? "err" : "off"} />
                    <RuntimeLogo tool={slot.tool} className="size-4.5 shrink-0" />
                    <div className="min-w-0">
                      <div className="truncate font-mono text-[11.5px] font-semibold text-ink">{slot.machine}</div>
                      <div className="truncate font-mono text-[10px] text-ink-3">{slot.model}</div>
                    </div>
                  </div>

                  <div className="flex shrink-0 items-center gap-1.5">
                    <QuotaCompactStrip quota={slot.quota} className="[&>span>span:last-child]:hidden" />
                    <span
                      className={cn(
                        "inline-flex w-[52px] items-center justify-center gap-0.5 rounded-pill py-0.5 font-mono text-[10px] font-medium",
                        isCooling
                          ? "bg-warn-bg text-warn"
                          : isServing
                            ? "bg-ok-bg text-ok"
                            : "bg-surface-3 text-ink-3",
                      )}
                    >
                      {isCooling ? (
                        <>
                          <ShieldAlert className="size-2.5" aria-hidden="true" />
                          100%
                        </>
                      ) : isServing ? (
                        zh ? "执行中" : "Live"
                      ) : (
                        zh ? "热备" : "Idle"
                      )}
                    </span>
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      </div>
    </section>
  );
}
