import { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  Check,
  CheckCircle2,
  GitBranch,
  Globe,
  Layers,
  Lock,
  Rocket,
  RotateCcw,
  ScrollText,
  Server,
  ShieldCheck,
  SlidersHorizontal,
  Terminal,
} from "lucide-react";

import { AppMark } from "@/components/apps/shared";
import { StepFlow } from "@/components/automations/StepFlow";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { GroupFlow } from "@/components/groups/GroupFlow";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot } from "@/components/ui/pill";
import { useReveal } from "@/hooks/useReveal";
import type { Agent, AgentTool, ToolQuota, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import type { WorkflowStep } from "@/lib/workflows";
import { useReducedMotion } from "@/providers/preferences";

type ReleaseVersion = "v15" | "v16";
type AppWorkbenchTab = "deploy" | "config" | "logs" | "ingress";
type ControlScenarioId = "launch" | "scale" | "crew";
type OpsRightView = "cli" | "replay";
type OrchestrationView = "group" | "automation";

interface CliStep {
  id: string;
  permission: string;
  cmd: string;
  outcome: string;
}

interface ControlScenario {
  id: ControlScenarioId;
  label: string;
  prompt: string;
  steps: CliStep[];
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
 * Full-width real-system product showcases built directly from PodGents UI primitives:
 * 1) AppDetailPage Multi-Cluster Delivery Workbench with release timeline & AES-256 snapshots
 * 2) AutoOpsView Workbench + Incident Replay & RBAC-bounded podgents CLI execution trace
 * 3) GroupFlow routing graph + StepFlow automation DAG + Quota-Aware Runtime Pool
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
  const [logCluster, setLogCluster] = useState<"all" | "cn-hangzhou" | "sg-prod">("all");

  // Stage 2: Real Auto-Ops Workbench & CLI execution state
  const [opsPhase, setOpsPhase] = useState<0 | 1 | 2 | 3>(0);
  const [opsRightView, setOpsRightView] = useState<OpsRightView>("cli");
  const [controlId, setControlId] = useState<ControlScenarioId>("launch");
  const [controlStep, setControlStep] = useState<number>(reduced ? 4 : 3);
  const [controlPaused, setControlPaused] = useState(false);

  // Stage 3: GroupFlow / StepFlow + Quota-Aware Runtime Pool failover state
  const [orchView, setOrchView] = useState<OrchestrationView>("group");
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

  // Progressive step animation across CLI commands
  useEffect(() => {
    if (reduced || controlPaused || !inView || opsRightView !== "cli") return;
    const delay = controlStep >= 4 ? 3600 : 1250;
    const timer = window.setTimeout(() => {
      setControlStep((prev) => (prev >= 4 ? 1 : prev + 1));
    }, delay);
    return () => window.clearTimeout(timer);
  }, [controlPaused, controlStep, inView, reduced, controlId, opsRightView]);

  // Pod-by-pod rolling animation when user triggers Deploy / Rollback
  useEffect(() => {
    if (rollingCount >= 4) return;
    const timer = window.setTimeout(() => {
      setRollingCount((c) => Math.min(4, c + 1));
    }, 340);
    return () => window.clearTimeout(timer);
  }, [rollingCount]);

  // Auto-Ops drill progression (paused when off-screen or reduced motion)
  useEffect(() => {
    if (opsPhase === 0 || opsPhase === 3 || !inView) return;
    if (reduced) {
      setOpsPhase(3);
      return;
    }
    const timer = window.setTimeout(() => {
      setOpsPhase((p) => (p === 1 ? 2 : 3));
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [opsPhase, inView, reduced]);

  function triggerDeploy(nextVer: ReleaseVersion, event?: React.MouseEvent<HTMLButtonElement>) {
    setAppTab("deploy");
    setReleaseVer(nextVer);
    setRollingCount(reduced ? 4 : 0);
    if (nextVer === "v16" && event) {
      onCelebrate?.(event.clientX, event.clientY);
    }
  }

  function triggerOpsDrill() {
    setOpsRightView("replay");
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
        steps: [
          {
            id: "s1",
            permission: "infra.ingress.manage",
            cmd: "podgents ingress create --app billing-api --env prod --host billing.acme.com --tls",
            outcome: "billing.acme.com · HTTPS",
          },
          {
            id: "s2",
            permission: "app.release.deploy",
            cmd: "podgents app deploy create --app billing-api --env prod --mode git --ref main",
            outcome: "billing-api v1 · 4/4 Ready",
          },
          {
            id: "s3",
            permission: "infra.alert.manage",
            cmd: "podgents alert rule create --name p99-high --query-mode promql --promql 'p99_ms > 80'",
            outcome: zh ? "P99 < 80ms · 已启用" : "P99 < 80ms · Active",
          },
          {
            id: "s4",
            permission: "infra.alert.respond",
            cmd: "podgents ops assignment set --object-kind app --object-id billing-api --agent beacon --autonomy auto",
            outcome: zh ? "Beacon · 7×24 值守" : "Beacon · 24/7 On Duty",
          },
        ],
      },
      {
        id: "scale",
        label: zh ? "高峰扩容" : "Scale",
        prompt: zh
          ? "把支付服务扩到 6 副本，调大连接池并盯住未来 10 分钟错误率"
          : "Scale payment-api to 6 replicas, tune pool limits, and watch errors.",
        steps: [
          {
            id: "s1",
            permission: "app.instance.scale",
            cmd: "podgents app scale --app payment-api --env prod --replicas 6",
            outcome: "replicas 4 → 6 · Ready",
          },
          {
            id: "s2",
            permission: "app.release.deploy",
            cmd: "podgents app config save-and-restart --app payment-api --env prod --file pool.json",
            outcome: "AES-256 snapshot locked",
          },
          {
            id: "s3",
            permission: "app.logs.read",
            cmd: "podgents app logs --app payment-api --env prod --level error --limit 50",
            outcome: "0 errors · P99 19ms",
          },
          {
            id: "s4",
            permission: "infra.read",
            cmd: "podgents cluster node list sg-prod",
            outcome: zh ? "CPU 42% · 负载健康" : "CPU 42% · Healthy",
          },
        ],
      },
      {
        id: "crew",
        label: zh ? "编排值守" : "Crew",
        prompt: zh
          ? "拉起发布值守群，把夜间巡检、日志排障和自动回滚串起来"
          : "Spin up a release crew linking nightly patrol, triage, and rollback.",
        steps: [
          {
            id: "s1",
            permission: "collab.work_group.manage",
            cmd: "podgents work-group create --name release-crew --members atlas,forge,beacon --first-handler atlas",
            outcome: "Atlas → Forge → Beacon",
          },
          {
            id: "s2",
            permission: "collab.automation.manage",
            cmd: "podgents automation create --name nightly-patrol --trigger cron --cron '0 3 * * *' --enable",
            outcome: zh ? "0 3 * * * · 已启用" : "0 3 * * * · Active",
          },
          {
            id: "s3",
            permission: "infra.alert.respond",
            cmd: "podgents ops assignment set --object-kind app --object-id payment-api --agent beacon --autonomy auto",
            outcome: zh ? "Beacon · 7×24 待命" : "Beacon · 24/7 Ready",
          },
          {
            id: "s4",
            permission: "infra.alert.respond",
            cmd: "podgents ops patrol app payment-api",
            outcome: zh ? "首次巡检 · 0 异常" : "Patrol · 0 incidents",
          },
        ],
      },
    ],
    [zh],
  );

  const activeControl = controlScenarios.find((s) => s.id === controlId) ?? controlScenarios[0]!;

  const demoAgents = useMemo<Agent[]>(() => {
    const make = (id: string, name: string, tool: AgentTool, model: string): Agent => ({
      id,
      name,
      visibility: "public",
      public: true,
      enabled: true,
      config_version: 1,
      machine_id: "mac-studio-m4",
      tool,
      model,
      thinking_level: "medium",
      fast_mode: false,
      launch_args: [],
      role_prompt: "",
      work_dir: "",
      my_permission_points: [],
      grantable_permission_points: [],
      can_use: true,
      skills: [],
      runtime_skills: [],
      mcp_servers: [],
      variables: [],
      avatar: "",
      created_by: "u-1",
      created_at: "2026-11-26T00:00:00Z",
      updated_at: "2026-11-26T00:00:00Z",
    });
    return [
      make("atlas", "Atlas", "claude-code", "claude-opus-4-6"),
      make("forge", "Forge", "codex", "gpt-5.3-codex"),
      make("beacon", "Beacon", "gemini", "gemini-2.5-pro"),
    ];
  }, []);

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

  const demoWorkflowSteps = useMemo<WorkflowStep[]>(
    () => [
      {
        id: "wf-1",
        kind: "agent",
        target: "fixed",
        agent_id: "beacon",
        instruction: zh
          ? "巡检 cn-hangzhou 与 sg-prod 网关 P99、错误率与容器重启次数"
          : "Inspect cn-hangzhou and sg-prod gateway P99, error rate, and pod restarts",
      },
      {
        id: "wf-2",
        kind: "condition",
        condition: zh ? "任一集群 P99 > 80ms 或 Pod 异常" : "Any cluster P99 > 80ms or pod unhealthy",
        true_steps: [
          {
            id: "wf-3",
            kind: "agent",
            target: "fixed",
            agent_id: "atlas",
            instruction: zh ? "拉取日志定位根因，提交修复或回滚至上一个健康快照" : "Inspect logs, patch root cause, or roll back to last healthy snapshot",
          },
          {
            id: "wf-4",
            kind: "handoff",
            agent_id: "forge",
            note: zh ? "并发压测回归并在话题中回传验收结果" : "Run replay benchmark and report verification in topic",
          },
        ],
        false_steps: [
          {
            id: "wf-5",
            kind: "break",
          },
        ],
      },
    ],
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

  const releases = [
    {
      ver: "v16" as ReleaseVersion,
      commit: "a4d91c7",
      digest: "sha256:9f4c82…e1a",
      actor: "Beacon",
      time: zh ? "2 分钟前" : "2m ago",
      note: zh ? "异步预热连接池 · max_conns=64" : "Async pool warmup · max_conns=64",
    },
    {
      ver: "v15" as ReleaseVersion,
      commit: "82e10f3",
      digest: "sha256:4b71a0…9c2",
      actor: "Atlas",
      time: zh ? "46 分钟前" : "46m ago",
      note: zh ? "同步连接池预热 · max_conns=20" : "Sync pool warmup · max_conns=20",
    },
  ];

  const logLines = [
    { cluster: "cn-hangzhou", tone: "muted", text: `14:24:01 [cn-hangzhou/payment-api-a1] starting release ${releaseVer} (${releaseVer === "v16" ? "a4d91c7" : "82e10f3"})` },
    { cluster: "cn-hangzhou", tone: "jade", text: `14:24:02 [cn-hangzhou/payment-api-a1] db pool ready (max_conns=${releaseVer === "v16" ? "64" : "20"}, 14ms)` },
    { cluster: "sg-prod", tone: "jade", text: "14:24:02 [sg-prod/payment-api-c3] readinessProbe /readyz 200 OK · traffic shifted 100%" },
    { cluster: "sg-prod", tone: "muted", text: "14:24:05 [gateway] 0 errors · p99=19.8ms across 4/4 pods" },
  ].filter((l) => logCluster === "all" || l.cluster === logCluster);

  const incidentReplaySteps = [
    {
      t: "02:14:03",
      perm: "infra.alert.respond",
      title: zh ? "告警触发 · sg-prod 网关 P99 飙升至 96ms" : "Alert fired · sg-prod gateway P99 spiked to 96ms",
      done: opsPhase === 0 || opsPhase >= 1,
      running: opsPhase === 1,
    },
    {
      t: "02:14:05",
      perm: "app.logs.read",
      title: zh ? "Beacon 抓取容器日志与指标，定位上游连接池打满 (20/20)" : "Beacon inspected logs & metrics · pool saturated (20/20)",
      done: opsPhase === 0 || opsPhase >= 2,
      running: opsPhase === 2,
    },
    {
      t: "02:14:18",
      perm: "app.config.save",
      title: zh ? "生成 AES-256 加密配置快照 (max_conns=64) 并滚动生效" : "Saved AES-256 config snapshot (max_conns=64) & rolled out",
      done: opsPhase === 0 || opsPhase >= 3,
      running: false,
    },
    {
      t: "02:14:24",
      perm: "app.metrics.read",
      title: zh ? "持续观测 5 分钟 · P99 回落至 21ms · 事件自动闭环" : "Monitored 5m · P99 settled at 21ms · auto-resolved",
      done: opsPhase === 0 || opsPhase >= 3,
      running: false,
    },
  ];

  return (
    <section ref={sectionRef} id="features" className="relative scroll-mt-16 py-16 desk:py-24">
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto flex max-w-[1240px] flex-col gap-8 px-4 transition-[opacity,transform] duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* STAGE 1: Full-Width Real AppDetailPage Multi-Cluster Delivery Workbench */}
        <div
          data-testid="showcase-delivery"
          className="flex flex-col gap-5 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7"
        >
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="m-0 text-[22px] font-bold leading-[1.22] tracking-[-0.025em] text-ink desk:text-[28px]">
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

          {/* Authentic AppDetailPage Workbench Frame */}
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
                  { id: "ingress", label: zh ? "域名与 TLS" : "Ingress & TLS", icon: <Globe className="size-3.5" /> },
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

            {/* App Workbench Content */}
            <div className="min-h-[246px] p-4 sm:p-5">
              {appTab === "deploy" ? (
                <div className="grid gap-4 desk:grid-cols-[0.82fr_1.18fr]">
                  {/* Left: Real Immutable Release Timeline */}
                  <div className="flex flex-col gap-2.5">
                    <div className="flex items-center justify-between text-micro font-medium text-ink-3">
                      <span>{zh ? "不可变发布快照" : "Immutable Release Snapshots"}</span>
                      <span className="inline-flex items-center gap-1 font-mono text-brand-soft">
                        <Lock className="size-3" aria-hidden="true" />
                        AES-256-GCM
                      </span>
                    </div>

                    {releases.map((rel) => {
                      const active = releaseVer === rel.ver;
                      return (
                        <button
                          key={rel.ver}
                          type="button"
                          onClick={(e) => triggerDeploy(rel.ver, e)}
                          className={cn(
                            "flex flex-col gap-1.5 rounded-xl border p-3 text-left transition-colors",
                            active
                              ? "border-brand-400 bg-surface-2"
                              : "border-line bg-surface hover:border-line-2",
                          )}
                        >
                          <div className="flex items-center justify-between gap-2 font-mono text-small">
                            <span className="inline-flex items-center gap-2 font-bold text-ink">
                              <StatusDot tone={active ? (rollingCount === 4 ? "ok" : "run") : "idle"} />
                              payment-api · {rel.ver}
                            </span>
                            <Pill tone={active ? "ok" : "neutral"} size="sm">
                              {active ? (rollingCount === 4 ? "Live" : zh ? "滚动中" : "Rolling") : zh ? "可回滚" : "Rollback"}
                            </Pill>
                          </div>
                          <div className="text-micro text-ink-2">{rel.note}</div>
                          <div className="flex flex-wrap items-center gap-2 font-mono text-[10.5px] text-ink-4">
                            <span>commit {rel.commit}</span>
                            <span>·</span>
                            <span>{rel.digest}</span>
                            <span>·</span>
                            <span>{rel.actor} · {rel.time}</span>
                          </div>
                        </button>
                      );
                    })}
                  </div>

                  {/* Right: Multi-Cluster Live Pod Matrix */}
                  <div className="flex flex-col gap-3">
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line-soft bg-surface-2 px-3.5 py-2 font-mono text-small">
                      <span className="inline-flex items-center gap-2 text-ink">
                        <StatusDot tone={rollingCount === 4 ? "ok" : "run"} />
                        <span className="font-semibold">
                          {releaseVer === "v16" ? "a4d91c7 · 4/4 Pods" : "82e10f3 · 4/4 Pods"}
                        </span>
                      </span>
                      <span className="text-micro text-ink-3">
                        {zh ? "镜像摘要 + 加密变量原子同步" : "Image digest + encrypted env synced atomically"}
                      </span>
                    </div>

                    <div className="grid gap-3 sm:grid-cols-2">
                      {clusters.map((cluster, cIdx) => (
                        <div key={cluster.name} className="rounded-xl border border-line bg-surface-2 p-3.5">
                          <div className="mb-2.5 flex items-center justify-between font-mono text-small">
                            <span className="inline-flex items-center gap-1.5 font-semibold text-ink">
                              <Server className="size-3.5 text-brand-500" aria-hidden="true" />
                              {cluster.name}
                            </span>
                            <span
                              className={cn(
                                "inline-flex items-center gap-1 text-[11px] font-medium",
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

                          <div className="flex flex-col gap-1.5">
                            {cluster.pods.map((pod, pIdx) => {
                              const globalIdx = cIdx * 2 + pIdx;
                              const updated = globalIdx < rollingCount;
                              const shownVer = updated ? releaseVer : releaseVer === "v16" ? "v15" : "v16";
                              return (
                                <div
                                  key={pod}
                                  className={cn(
                                    "flex items-center justify-between rounded-lg border px-2.5 py-2 font-mono text-[11.5px] transition-colors duration-300",
                                    updated
                                      ? "border-ok-line bg-ok-bg text-ink"
                                      : "border-terra-200 bg-terra-50 text-ink-2",
                                  )}
                                >
                                  <span className="inline-flex items-center gap-1.5 truncate">
                                    <StatusDot tone={updated ? "ok" : "run"} />
                                    {pod}
                                  </span>
                                  <span className="shrink-0 text-ink-3">140m · <b className="text-ink">{shownVer}</b></span>
                                </div>
                              );
                            })}
                          </div>
                        </div>
                      ))}
                    </div>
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
                    <div
                      key={row.k}
                      className="flex flex-col gap-1 rounded-xl border border-line bg-surface-2 px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between sm:gap-2"
                    >
                      <span className="truncate font-semibold text-ink">{row.k}</span>
                      <span
                        className={cn(
                          "truncate",
                          row.secret ? "inline-flex items-center gap-1 text-brand-soft" : "text-ink-2",
                        )}
                      >
                        {row.secret ? <Lock className="size-3 shrink-0" aria-hidden="true" /> : null}
                        <span className="truncate">{row.v}</span>
                      </span>
                    </div>
                  ))}
                </div>
              ) : null}

              {appTab === "logs" ? (
                <div className="flex flex-col gap-2.5">
                  <div className="flex items-center gap-1.5">
                    {(["all", "cn-hangzhou", "sg-prod"] as const).map((cl) => (
                      <button
                        key={cl}
                        type="button"
                        onClick={() => setLogCluster(cl)}
                        className={cn(
                          "rounded-pill border px-2.5 py-0.5 font-mono text-[11px] transition-colors",
                          logCluster === cl
                            ? "border-brand-solid bg-brand-solid text-on-brand"
                            : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                        )}
                      >
                        {cl === "all" ? (zh ? "全部集群" : "All Clusters") : cl}
                      </button>
                    ))}
                  </div>
                  <div className="overflow-x-auto rounded-xl border border-code-line bg-code-bg p-4 font-mono text-tiny leading-[1.75] text-code-fg">
                    {logLines.map((line, i) => (
                      <div key={i} className={line.tone === "jade" ? "text-jade" : "text-code-muted"}>
                        {line.text}
                      </div>
                    ))}
                  </div>
                </div>
              ) : null}

              {appTab === "ingress" ? (
                <div className="grid gap-3 sm:grid-cols-2">
                  {[
                    { domain: "api.acme.com", cluster: "cn-hangzhou", tls: "TLS 1.3 · Auto-renewed", latency: "18ms" },
                    { domain: "pay-sg.acme.com", cluster: "sg-prod", tls: "TLS 1.3 · Auto-renewed", latency: "21ms" },
                  ].map((item) => (
                    <div key={item.domain} className="flex flex-col gap-2 rounded-xl border border-line bg-surface-2 p-4">
                      <div className="flex items-center justify-between gap-2">
                        <span className="inline-flex items-center gap-2 font-mono text-body font-semibold text-ink">
                          <Lock className="size-3.5 text-ok" aria-hidden="true" />
                          https://{item.domain}
                        </span>
                        <Pill tone="ok" size="sm">Healthy</Pill>
                      </div>
                      <div className="flex items-center justify-between font-mono text-micro text-ink-3">
                        <span>{item.cluster} · {item.tls}</span>
                        <span className="text-ink-2">P99 {item.latency}</span>
                      </div>
                    </div>
                  ))}
                </div>
              ) : null}
            </div>
          </div>
        </div>

        {/* STAGE 2: Real AutoOpsView Workbench + Live Incident Replay / Full-Stack CLI Control */}
        <div
          data-testid="showcase-autoops"
          className="grid gap-6 desk:grid-cols-12"
        >
          {/* Left: Real AutoOpsView Workbench */}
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
              height={164}
              className="border-line bg-surface"
            />
          </div>

          {/* Right: Real RBAC-Bounded CLI Execution Stream / Auto-Ops Incident Replay */}
          <div
            className="flex flex-col justify-between gap-4 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7 desk:col-span-6"
            onMouseEnter={() => setControlPaused(true)}
            onMouseLeave={() => setControlPaused(false)}
          >
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[24px]">
                {zh ? "Agent 操控一切" : "Agents operate everything."}
              </h2>

              <div className="inline-flex items-center rounded-pill border border-line bg-surface p-0.5">
                <button
                  type="button"
                  onClick={() => setOpsRightView("cli")}
                  className={cn(
                    "rounded-pill px-2.5 py-1 text-micro font-medium transition-colors",
                    opsRightView === "cli" ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                  )}
                >
                  {zh ? "全栈 CLI 轨迹" : "CLI Trace"}
                </button>
                <button
                  type="button"
                  onClick={() => setOpsRightView("replay")}
                  className={cn(
                    "rounded-pill px-2.5 py-1 text-micro font-medium transition-colors",
                    opsRightView === "replay" ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                  )}
                >
                  {zh ? "事件处置回放" : "Incident Replay"}
                </button>
              </div>
            </div>

            {opsRightView === "cli" ? (
              <>
                <div className="flex flex-wrap items-center justify-between gap-2">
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
                  <span className="inline-flex items-center gap-1 font-mono text-[10.5px] text-ink-3">
                    <ShieldCheck className="size-3 text-ok" aria-hidden="true" />
                    RBAC + Audit
                  </span>
                </div>

                {/* User Intent -> Agent executes real podgents CLI commands */}
                <div className="flex items-center gap-3 rounded-2xl border border-line bg-surface px-3.5 py-2.5">
                  <AgentAvatar who="atlas" size={26} state={controlStep < 4 ? "working" : "done"} showRing={controlStep < 4} />
                  <div className="min-w-0 flex-1 truncate text-small font-medium text-ink" title={activeControl.prompt}>
                    {activeControl.prompt}
                  </div>
                </div>

                {/* Real CLI Tool Execution Feed */}
                <div className="flex flex-1 flex-col gap-2">
                  {activeControl.steps.map((stepItem, idx) => {
                    const isDone = controlStep > idx;
                    const isRunning = controlStep === idx;
                    return (
                      <div
                        key={`${activeControl.id}-${stepItem.id}`}
                        className={cn(
                          "flex flex-col gap-1.5 rounded-xl border px-3.5 py-2.5 transition-colors duration-200",
                          isRunning
                            ? "border-brand-400 bg-surface shadow-xs"
                            : "border-line bg-surface",
                        )}
                      >
                        <div className="flex items-center justify-between gap-2 font-mono text-[11.5px]">
                          <span className="inline-flex min-w-0 items-center gap-1.5 text-ink">
                            <Terminal className="size-3 shrink-0 text-ink-4" aria-hidden="true" />
                            <span className="truncate">{stepItem.cmd}</span>
                          </span>
                          <span className="shrink-0">
                            {isDone ? (
                              <Check className="size-3.5 text-ok" aria-hidden="true" />
                            ) : isRunning ? (
                              <MosaicSpinner size={12} />
                            ) : (
                              <span className="size-2 block rounded-full bg-line-2" />
                            )}
                          </span>
                        </div>
                        <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-[10.5px]">
                          <span className="rounded bg-surface-3 px-1.5 py-px text-ink-3">{stepItem.permission}</span>
                          <span className={cn(isDone ? "font-medium text-ok" : "text-ink-4")}>{stepItem.outcome}</span>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </>
            ) : (
              /* Real OpsIncidentDrawer Chronological Action Replay */
              <div className="flex flex-1 flex-col justify-between gap-3 rounded-2xl border border-line bg-surface p-4">
                <div className="flex items-center justify-between gap-2 border-b border-line-soft pb-3">
                  <div className="flex items-center gap-2">
                    <StatusDot tone={opsActive ? "run" : "ok"} />
                    <span className="font-mono text-small font-semibold text-ink">incident #408 · sg-prod</span>
                  </div>
                  <Pill tone={opsActive ? "warn" : "ok"} size="sm">
                    {opsActive ? (zh ? "处置中" : "Healing") : zh ? "已自动闭环" : "Auto-Resolved"}
                  </Pill>
                </div>

                <div className="flex flex-1 flex-col gap-3 py-1">
                  {incidentReplaySteps.map((row) => (
                    <div key={row.t} className="flex items-start gap-2.5">
                      <span className="mt-0.5 shrink-0">
                        {row.running ? (
                          <MosaicSpinner size={14} />
                        ) : row.done ? (
                          <CheckCircle2 className="size-4 text-ok" aria-hidden="true" />
                        ) : (
                          <span className="mt-1 block size-2.5 rounded-full bg-line-2" />
                        )}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className={cn("text-small", row.done || row.running ? "text-ink" : "text-ink-4")}>
                          {row.title}
                        </div>
                        <div className="mt-0.5 flex items-center gap-2 font-mono text-[10.5px] text-ink-4">
                          <span>{row.t}</span>
                          <span>·</span>
                          <span className="rounded bg-surface-2 px-1.5 py-px text-ink-3">{row.perm}</span>
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        </div>

        {/* STAGE 3: Full-Width Real GroupFlow + StepFlow Automation DAG + Quota-Aware Runtime Pool */}
        <div
          data-testid="showcase-workgroup"
          className="flex flex-col gap-5 rounded-[26px] border border-line bg-surface-2 p-4 sm:p-7"
        >
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[26px]">
              {zh ? "工作群自动交接、可视化编排与配额容灾池" : "Work group routing, visual automations & quota failover."}
            </h2>

            <div className="flex flex-wrap items-center gap-2">
              <div className="inline-flex items-center rounded-pill border border-line bg-surface p-0.5">
                <button
                  type="button"
                  onClick={() => setOrchView("group")}
                  className={cn(
                    "rounded-pill px-3 py-1 text-micro font-medium transition-colors",
                    orchView === "group" ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                  )}
                >
                  {zh ? "工作群路由" : "Work Group Flow"}
                </button>
                <button
                  type="button"
                  onClick={() => setOrchView("automation")}
                  className={cn(
                    "rounded-pill px-3 py-1 text-micro font-medium transition-colors",
                    orchView === "automation" ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                  )}
                >
                  {zh ? "自动化编排" : "Automation DAG"}
                </button>
              </div>
              <span className="rounded-pill bg-sage-100 px-3 py-1 font-mono text-micro font-medium text-brand-soft">
                quota_aware
              </span>
            </div>
          </div>

          {/* Authentic GroupFlow OR StepFlow Recipe Canvas */}
          <div className="overflow-x-auto rounded-2xl border border-line bg-surface p-4 strip-scroll">
            {orchView === "group" ? (
              <GroupFlow group={demoGroup} />
            ) : (
              <div className="mx-auto max-w-[780px]">
                <StepFlow
                  readOnly
                  steps={demoWorkflowSteps}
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
                />
              </div>
            )}
          </div>

          {/* Real Quota-Aware Runtime Pool with live failover across 3 hosts */}
          <div className="grid gap-3 desk:grid-cols-3">
            {poolSlots.map((slot, idx) => {
              const isActive = (!failoverActive && idx === 0) || (failoverActive && idx === 1);
              const isExhausted = failoverActive && idx === 0;
              return (
                <div
                  key={slot.id}
                  className={cn(
                    "flex flex-wrap items-center justify-between gap-2 rounded-xl border px-3.5 py-3 transition-colors duration-300",
                    isActive
                      ? "border-brand-400 bg-surface shadow-xs"
                      : isExhausted
                        ? "border-err-line bg-err-bg"
                        : "border-line bg-surface",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    <StatusDot tone={isExhausted ? "err" : isActive ? "ok" : "idle"} />
                    <RuntimeLogo tool={slot.tool} className="size-4.5 shrink-0" />
                    <div className="min-w-0">
                      <div className="truncate font-mono text-small font-semibold text-ink">{slot.machine}</div>
                      <div className="truncate font-mono text-[10.5px] text-ink-3">{slot.model}</div>
                    </div>
                  </div>

                  <div className="flex items-center gap-2">
                    <QuotaCompactStrip quota={slot.quota} />
                    <Pill tone={isExhausted ? "err" : isActive ? "ok" : "neutral"} size="sm">
                      {isExhausted
                        ? zh
                          ? "已切备"
                          : "Failover"
                        : isActive
                          ? zh
                            ? "接管中"
                            : "Live"
                          : zh
                            ? "待命"
                            : "Idle"}
                    </Pill>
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
