import { useEffect, useMemo, useState } from "react";
import {
  Activity,
  CheckCircle2,
  Flag,
  Lock,
  MessageSquare,
  RotateCcw,
  Rocket,
  ShieldAlert,
  ShieldCheck,
  Sparkles,
  Terminal,
} from "lucide-react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { useReveal } from "@/hooks/useReveal";
import type { AgentTool, ToolQuota } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { useReducedMotion } from "@/providers/preferences";

type ReleaseVersion = "v15" | "v16";
type CliCapabilityId = "deploy" | "scale" | "observe" | "shell" | "collab";
type ScheduleTab = "pool" | "routing";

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
 * Interactive capability showcase highlighting PodGents' core product strengths:
 * effortless multi-cluster delivery, 24/7 Auto-Ops, unified agent CLI control,
 * and zero-CLS runtime scheduling & failover.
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

  // Pillar 1: One-click deploy & atomic rollback
  const [releaseVer, setReleaseVer] = useState<ReleaseVersion>("v15");
  const [rollingCount, setRollingCount] = useState<number>(4);

  // Pillar 2: Auto-Ops drill state (0 = healthy, 1 = alert fired, 2 = investigating, 3 = healed)
  const [opsPhase, setOpsPhase] = useState<0 | 1 | 2 | 3>(0);

  // Pillar 3: Unified agent CLI capability selector
  const [cliCap, setCliCap] = useState<CliCapabilityId>("deploy");

  // Pillar 4: Quota-aware runtime pool & work-group handoff
  const [scheduleTab, setScheduleTab] = useState<ScheduleTab>("pool");
  const [poolPhase, setPoolPhase] = useState<0 | 1 | 2>(0);
  const [routeStage, setRouteStage] = useState<0 | 1 | 2 | 3>(1);

  // Autonomous subtle cycling for Pillar 4 only — strictly zero layout shift
  useEffect(() => {
    if (reduced) return;
    const poolTimer = window.setInterval(() => {
      setPoolPhase((p) => ((p + 1) % 3) as 0 | 1 | 2);
    }, 3400);
    const routeTimer = window.setInterval(() => {
      setRouteStage((s) => ((s + 1) % 4) as 0 | 1 | 2 | 3);
    }, 2200);
    return () => {
      window.clearInterval(poolTimer);
      window.clearInterval(routeTimer);
    };
  }, [reduced]);

  // Pod-by-pod rolling animation when user triggers Deploy / Rollback
  useEffect(() => {
    if (rollingCount >= 4) return;
    const timer = window.setTimeout(() => {
      setRollingCount((c) => Math.min(4, c + 1));
    }, 360);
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

  const cliCapabilities: Record<
    CliCapabilityId,
    {
      label: string;
      permission: string;
      approval: "granted" | "elevated";
      command: string;
      lines: string[];
    }
  > = {
    deploy: {
      label: zh ? "构建与发布" : "Build & Deploy",
      permission: "app.release.deploy",
      approval: "granted",
      command: "podgents app deploy payment-api --env prod --commit a4d91c7",
      lines: [
        "✓ Built immutable image digest sha256:9c4e7f2b",
        "✓ Sealed AES-256 env snapshot (release v16)",
        "✓ Rolled out cn-hangzhou (2/2) · sg-prod (2/2)",
      ],
    },
    scale: {
      label: zh ? "扩容与重启" : "Scale & Restart",
      permission: "app.instance.scale",
      approval: "granted",
      command: "podgents app scale payment-api --env prod --replicas 4",
      lines: [
        "✓ Target replicas updated 2 → 4 across 2 clusters",
        "✓ Readiness probes healthy (avg boot 1.4s)",
        "✓ Audit log recorded under agent/beacon",
      ],
    },
    observe: {
      label: zh ? "日志与指标" : "Logs & Metrics",
      permission: "app.metrics.read",
      approval: "granted",
      command: "podgents app logs payment-api --env prod --since 10m --grep 502",
      lines: [
        "14:21:08 sg-prod  upstream pool wait=71ms (20/20 busy)",
        "14:21:11 sg-prod  readinessProbe timeout after 3000ms",
        "→ 2 anomalies grouped · root cause attached to topic",
      ],
    },
    collab: {
      label: zh ? "工作流与子话题" : "Topics & Flows",
      permission: "collab.subtopic.create",
      approval: "granted",
      command: "podgents subtopic create --title '500 RPS replay' --assign forge",
      lines: [
        "✓ Isolated subtopic #42 created for @Forge",
        "✓ Main thread stays clean while load test runs",
        "✓ Summary auto-posted back to parent topic",
      ],
    },
    shell: {
      label: zh ? "零端口终端" : "Encrypted Shell",
      permission: "infra.cluster.pod_exec",
      approval: "elevated",
      command: "podgents ssh pod/prod/payment-api-7d9b4 --container api",
      lines: [
        "✓ One-time human elevation approved (#op-8f2a)",
        "✓ Tunneled over HTTPS :443 · Ed25519 key pinned",
        "✓ Full terminal transcript audited in workspace",
      ],
    },
  };

  const activeCli = cliCapabilities[cliCap];
  const clusters = [
    { name: "cn-hangzhou", pods: ["payment-api-a1", "payment-api-b2"] },
    { name: "sg-prod", pods: ["payment-api-c3", "payment-api-d4"] },
  ];

  return (
    <section id="features" className="relative scroll-mt-16 py-16 desk:py-24">
      <div
        ref={reveal.ref}
        className={cn(
          "mx-auto flex max-w-[1200px] flex-col gap-6 px-4 transition-[opacity,transform] duration-700 ease-ease desk:px-6",
          reveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* Row 1: Effortless Delivery (7 cols) + 24/7 Auto-Ops (5 cols) */}
        <div className="grid gap-6 desk:grid-cols-12">
          {/* Pillar 1: Foolproof Multi-Cluster Build, Deploy & Atomic Rollback */}
          <div className="flex flex-col justify-between gap-6 rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-7">
            <div className="flex flex-col gap-3.5">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[24px]">
                {zh ? "傻瓜式构建发布，一键多集群滚动与回滚" : "One-click multi-cluster deploy and atomic rollback."}
              </h2>

              <div className="flex flex-wrap items-center gap-2">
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

            {/* Visual Snapshot Pipeline */}
            <div className="flex flex-col gap-3 rounded-2xl border border-line bg-surface p-4 sm:p-5">
              {/* Immutable Snapshot Header */}
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-line-soft bg-surface-2 px-3.5 py-2.5">
                <div className="flex flex-wrap items-center gap-2 font-mono text-small">
                  <span className="font-bold text-ink">payment-api · {releaseVer}</span>
                  <span className="text-ink-4">/</span>
                  <span className="text-ink-3">{releaseVer === "v16" ? "commit a4d91c7" : "commit 82e10f3"}</span>
                </div>
                <div className="flex items-center gap-2">
                  <span className="inline-flex items-center gap-1 rounded-pill bg-sage-100 px-2.5 py-0.5 font-mono text-[10.5px] font-medium text-brand-soft">
                    <Lock className="size-3" aria-hidden="true" />
                    {zh ? "镜像 + AES-256 配置快照" : "Image + AES-256 Config"}
                  </span>
                </div>
              </div>

              {/* Dual-Cluster Rolling Pod Grid */}
              <div className="grid gap-3 sm:grid-cols-2">
                {clusters.map((cluster, cIdx) => (
                  <div key={cluster.name} className="rounded-xl border border-line bg-surface-2/60 p-3.5">
                    <div className="mb-2.5 flex items-center justify-between font-mono text-small">
                      <span className="font-semibold text-ink">{cluster.name}</span>
                      <span
                        className={cn(
                          "inline-flex w-[80px] items-center justify-end gap-1 text-[11px] font-medium",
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
                              "flex items-center justify-between rounded-lg border px-2.5 py-1.5 font-mono text-[11.5px] transition-colors duration-300",
                              updated
                                ? "border-ok-line/80 bg-ok-bg/45 text-ink"
                                : "border-terra-200 bg-terra-50/70 text-ink-2",
                            )}
                          >
                            <span className="inline-flex items-center gap-2 truncate">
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
          </div>

          {/* Pillar 2: 24/7 Autonomous Auto-Ops */}
          <div className="flex flex-col justify-between gap-5 rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-5">
            <div className="flex flex-col gap-3">
              <div className="flex items-center justify-between gap-3">
                <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[24px]">
                  {zh ? "7×24 自动运维巡检" : "24/7 Auto-Ops patrol"}
                </h2>
                <Button
                  variant="outline"
                  size="sm"
                  className="shrink-0 rounded-pill px-3"
                  onClick={triggerOpsDrill}
                >
                  <Activity className="size-3.5 text-terra" aria-hidden="true" />
                  {opsPhase === 1 || opsPhase === 2
                    ? zh
                      ? "演练中…"
                      : "Running…"
                    : zh
                      ? "模拟告警"
                      : "Trigger Drill"}
                </Button>
              </div>
            </div>

            <div className="flex flex-col gap-3">
              <MetricChart
                title={zh ? "双集群网关 P99 (ms)" : "Cluster Gateway P99 (ms)"}
                series={latencySeries}
                unit="number"
                height={152}
                className="border-line bg-surface"
              />

              {/* Fixed 3-step Auto-Ops status bar — zero vertical expansion */}
              <div className="grid grid-cols-3 gap-2">
                {[
                  {
                    step: 1,
                    label: zh ? "告警触发" : "Alert Fired",
                    sub: opsPhase >= 1 ? "P99 96ms" : "P99 21ms",
                    hot: opsPhase === 1,
                    done: opsPhase > 1,
                  },
                  {
                    step: 2,
                    label: zh ? "Beacon 排查" : "Beacon Check",
                    sub: opsPhase >= 2 ? (zh ? "连接池满" : "Pool full") : zh ? "值守待命" : "Standing by",
                    hot: opsPhase === 2,
                    done: opsPhase > 2,
                  },
                  {
                    step: 3,
                    label: zh ? "自愈闭环" : "Auto-Healed",
                    sub: opsPhase === 3 ? (zh ? "恢复 21ms" : "Back 21ms") : zh ? "0 未处理" : "0 open",
                    hot: opsPhase === 3,
                    done: opsPhase === 0 || opsPhase === 3,
                  },
                ].map((item) => (
                  <div
                    key={item.step}
                    className={cn(
                      "rounded-xl border px-2.5 py-2 transition-colors duration-300",
                      item.hot
                        ? "border-terra bg-terra-50"
                        : item.done
                          ? "border-ok-line/80 bg-surface"
                          : "border-line bg-surface/70",
                    )}
                  >
                    <div className="truncate text-micro font-semibold text-ink">{item.label}</div>
                    <div
                      className={cn(
                        "mt-0.5 truncate font-mono text-[10.5px]",
                        item.hot ? "text-terra-soft" : item.done ? "text-ok" : "text-ink-3",
                      )}
                    >
                      {item.sub}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          </div>
        </div>

        {/* Row 2: Agents Operate Everything (7 cols) + Zero-CLS Scheduling & Failover (5 cols) */}
        <div className="grid gap-6 desk:grid-cols-12">
          {/* Pillar 3: Agents Operate Everything via Unified CLI + Permissions */}
          <div className="flex flex-col justify-between gap-5 rounded-[24px] border border-code-line bg-brand-950 p-6 text-on-brand sm:p-7 desk:col-span-7">
            <div className="flex flex-col gap-3">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-on-brand desk:text-[24px]">
                {zh ? "Agent 操控一切：与人共用同一套 CLI" : "Agents operate everything through one CLI."}
              </h2>

              <div className="flex flex-wrap gap-1.5 pt-1">
                {(Object.keys(cliCapabilities) as CliCapabilityId[]).map((key) => {
                  const active = cliCap === key;
                  return (
                    <button
                      key={key}
                      type="button"
                      onClick={() => setCliCap(key)}
                      className={cn(
                        "rounded-pill border px-3 py-1 text-tiny font-medium transition-colors",
                        active
                          ? "border-jade bg-brand-600 text-on-brand"
                          : "border-code-line bg-code-head text-code-muted hover:border-brand-500 hover:text-on-brand",
                      )}
                    >
                      {cliCapabilities[key].label}
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Fixed-height Command & Permission Surface */}
            <div className="flex min-h-[196px] flex-col justify-between rounded-2xl border border-code-line bg-code-bg p-4 font-mono text-tiny">
              <div>
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-code-line pb-2.5">
                  <span className="inline-flex items-center gap-1.5 text-code-muted">
                    <Terminal className="size-3.5 text-jade" aria-hidden="true" />
                    <span>{activeCli.permission}</span>
                  </span>
                  <span
                    className={cn(
                      "inline-flex items-center gap-1 rounded-pill px-2.5 py-0.5 text-[10.5px] font-medium",
                      activeCli.approval === "granted"
                        ? "bg-brand-800 text-jade"
                        : "bg-terra/20 text-terra-200",
                    )}
                  >
                    <ShieldCheck className="size-3" aria-hidden="true" />
                    {activeCli.approval === "granted"
                      ? zh
                        ? "实时鉴权通过"
                        : "Policy granted"
                      : zh
                        ? "敏感操作需审批"
                        : "Requires elevation"}
                  </span>
                </div>

                <div className="mt-3 text-on-brand">
                  <span className="text-jade">$</span> {activeCli.command}
                </div>

                <div className="mt-2.5 flex flex-col gap-1 leading-[1.65] text-code-muted">
                  {activeCli.lines.map((line) => (
                    <div key={line} className={line.startsWith("✓") ? "text-jade/90" : "text-code-fg/85"}>
                      {line}
                    </div>
                  ))}
                </div>
              </div>
            </div>
          </div>

          {/* Pillar 4: Quota-Aware Runtime Pool & Work Group Routing — Strictly Zero-CLS */}
          <div className="flex flex-col justify-between gap-5 rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-5">
            {/* Heading sits on its own row so status pills NEVER push it from 1 line to 2 lines */}
            <div className="flex flex-col gap-3">
              <h2 className="m-0 text-[22px] font-bold leading-[1.24] tracking-[-0.02em] text-ink desk:text-[25px]">
                {zh ? "智能体调度与配额容灾池" : "Crew routing & quota-aware failover."}
              </h2>

              <div className="flex items-center justify-between gap-2">
                <div className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface p-0.5">
                  <button
                    type="button"
                    onClick={() => setScheduleTab("pool")}
                    className={cn(
                      "rounded-pill px-3 py-1 text-tiny font-medium transition-colors",
                      scheduleTab === "pool" ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                    )}
                  >
                    {zh ? "配额容灾" : "Quota Pool"}
                  </button>
                  <button
                    type="button"
                    onClick={() => setScheduleTab("routing")}
                    className={cn(
                      "rounded-pill px-3 py-1 text-tiny font-medium transition-colors",
                      scheduleTab === "routing" ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                    )}
                  >
                    {zh ? "工作群接力" : "Work Group"}
                  </button>
                </div>

                {/* Fixed-width status indicator prevents horizontal jitter */}
                <span
                  className={cn(
                    "inline-flex w-[92px] shrink-0 items-center justify-center rounded-pill px-2 py-0.5 font-mono text-[10.5px] font-medium transition-colors",
                    scheduleTab === "pool" && failoverActive
                      ? "bg-terra-100 text-terra-soft"
                      : "bg-ok-bg text-ok",
                  )}
                >
                  {scheduleTab === "pool"
                    ? failoverActive
                      ? zh
                        ? "备槽接管"
                        : "Failover"
                      : "quota_aware"
                    : zh
                      ? "有序交接"
                      : "Auto-Route"}
                </span>
              </div>
            </div>

            {/* Fixed-height body container so switching tabs or failover phases never shifts page Y */}
            <div className="h-[222px]">
              {scheduleTab === "pool" ? (
                <div className="flex h-full flex-col justify-between gap-2.5">
                  {poolSlots.map((slot, idx) => {
                    const isCooling = failoverActive && idx === 0;
                    const isServing = (!failoverActive && idx === 0) || (failoverActive && idx === 1);
                    return (
                      <div
                        key={slot.id}
                        className={cn(
                          "flex h-[66px] items-center justify-between gap-2 rounded-xl border px-3.5 transition-colors duration-300",
                          isServing
                            ? "border-brand-400 bg-surface shadow-xs"
                            : isCooling
                              ? "border-err-line bg-err-bg/45"
                              : "border-line bg-surface/75",
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <StatusDot tone={isServing ? "ok" : isCooling ? "err" : "off"} />
                          <RuntimeLogo tool={slot.tool} className="size-4 shrink-0" />
                          <div className="min-w-0">
                            <div className="truncate font-mono text-[11.5px] font-semibold text-ink">{slot.machine}</div>
                            <div className="truncate font-mono text-[10px] text-ink-3">{slot.model}</div>
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-1.5">
                          <QuotaCompactStrip quota={slot.quota} className="[&>span>span:last-child]:hidden sm:[&>span>span:last-child]:inline-flex" />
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
              ) : (
                <div className="flex h-full flex-col justify-between rounded-2xl border border-line bg-surface p-4">
                  <div className="flex items-center justify-between gap-2">
                    <div
                      className={cn(
                        "flex items-center gap-2 rounded-xl border px-3 py-2 text-small font-semibold transition-colors duration-300",
                        routeStage === 0 ? "border-brand-solid bg-brand-solid text-on-brand" : "border-line bg-surface-2 text-ink",
                      )}
                    >
                      <MessageSquare className="size-3.5 shrink-0" aria-hidden="true" />
                      <span>{zh ? "新任务" : "Topic"}</span>
                    </div>

                    <span className="h-[2px] flex-1 bg-line-2" />

                    <div
                      className={cn(
                        "flex items-center gap-2 rounded-xl border px-3 py-1.5 transition-colors duration-300",
                        routeStage === 1 ? "border-terra bg-terra-50" : "border-line bg-surface-2",
                      )}
                    >
                      <AgentAvatar who="atlas" size={24} state={routeStage === 1 ? "working" : "done"} />
                      <span className="text-small font-semibold text-ink">Atlas</span>
                    </div>
                  </div>

                  <div className="grid grid-cols-2 gap-2.5">
                    {[
                      { who: "forge" as const, name: "Forge", rule: "outcome: patch_ready", active: routeStage === 2 },
                      { who: "beacon" as const, name: "Beacon", rule: zh ? "judge: 涉及发布" : "judge: deploy", active: routeStage === 2 },
                    ].map((branch) => (
                      <div
                        key={branch.name}
                        className={cn(
                          "flex items-center gap-2 rounded-xl border px-3 py-2 transition-colors duration-300",
                          branch.active ? "border-brand-400 bg-sage-50/70" : "border-line bg-surface-2/70",
                        )}
                      >
                        <AgentAvatar who={branch.who} size={24} state={branch.active ? "working" : "done"} />
                        <div className="min-w-0">
                          <div className="text-small font-semibold text-ink">{branch.name}</div>
                          <div className="truncate font-mono text-[10px] text-ink-3">{branch.rule}</div>
                        </div>
                      </div>
                    ))}
                  </div>

                  <div
                    className={cn(
                      "flex items-center justify-between rounded-xl border px-3.5 py-2 text-small transition-colors duration-300",
                      routeStage === 3 ? "border-ok-line bg-ok-bg/65 text-ink" : "border-dashed border-line-2 bg-surface-2/60 text-ink-3",
                    )}
                  >
                    <span className="inline-flex items-center gap-2 font-medium">
                      <Flag className={cn("size-3.5", routeStage === 3 ? "text-ok" : "text-ink-3")} aria-hidden="true" />
                      {zh ? "条件命中自动交接，完成即闭环" : "Rules match automatically until resolved"}
                    </span>
                    <Sparkles className={cn("size-3.5", routeStage === 3 ? "text-ok" : "text-ink-4")} aria-hidden="true" />
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
