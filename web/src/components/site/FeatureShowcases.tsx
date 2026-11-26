import { useEffect, useMemo, useState } from "react";
import { CheckCircle2, Flag, Lock, MessageSquare, ShieldAlert, Sparkles, Terminal } from "lucide-react";

import { ToolBadge } from "@/components/agents/AgentMark";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Badge } from "@/components/ui/badge";
import { StatusDot } from "@/components/ui/pill";
import { useReveal } from "@/hooks/useReveal";
import type { AgentTool, ToolQuota } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { QuerySeries } from "@/lib/monitoring";
import { useReducedMotion } from "@/providers/preferences";

type WorkflowScenario = "incident" | "release";
type TelemetryRange = "15m" | "1h" | "24h";

interface PoolSlotItem {
  id: string;
  tool: AgentTool;
  machine: string;
  model: string;
  quota: ToolQuota;
}

function makeLatencySeries(range: TelemetryRange): QuerySeries[] {
  const nowMs = Date.now();
  const stepMs = range === "15m" ? 40_000 : range === "1h" ? 150_000 : 3_600_000;
  const count = 22;
  const specs = [
    { id: "cl-hz", label: "cn-hangzhou", base: range === "15m" ? 19 : 24, amp: 4.5, drift: -4 },
    { id: "cl-sg", label: "sg-prod", base: range === "15m" ? 22 : 28, amp: 5.2, drift: -4 },
  ];

  return specs.map((spec, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * stepMs;
      const wave = Math.sin(i * 0.42 + idx * 1.3) * spec.amp + Math.cos(i * 0.2) * (spec.amp * 0.35);
      const val = Math.max(8, Number((spec.base + wave + (i / count) * spec.drift).toFixed(1)));
      return { ts, value: val };
    });
    return {
      series_id: idx + 1,
      metric_name: "http_p99_ms",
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
 * Asymmetric living bento showcase of PodGents core system capabilities.
 * Every cell animates real product states autonomously without gimmicky simulation buttons.
 */
export function FeatureShowcases() {
  const { locale } = useI18n();
  const reduced = useReducedMotion();
  const zh = locale === "zh-CN";

  const [scenario, setScenario] = useState<WorkflowScenario>("incident");
  const [activeStage, setActiveStage] = useState(1);
  const [poolPhase, setPoolPhase] = useState<0 | 1 | 2>(0);
  const [sshStep, setSshStep] = useState(3);
  const [telemetryRange, setTelemetryRange] = useState<TelemetryRange>("1h");

  const bentoReveal = useReveal();

  // Autonomous choreography across the living bento cells
  useEffect(() => {
    if (reduced) return;
    const flowTimer = window.setInterval(() => {
      setActiveStage((step) => (step + 1) % 4);
    }, 2100);
    const poolTimer = window.setInterval(() => {
      setPoolPhase((phase) => ((phase + 1) % 3) as 0 | 1 | 2);
    }, 3000);
    const sshTimer = window.setInterval(() => {
      setSshStep((step) => (step % 4) + 1);
    }, 2300);
    return () => {
      window.clearInterval(flowTimer);
      window.clearInterval(poolTimer);
      window.clearInterval(sshTimer);
    };
  }, [reduced]);

  const failoverActive = poolPhase === 2;
  const primaryUsed = poolPhase === 0 ? 64 : poolPhase === 1 ? 94 : 100;

  const poolSlots = useMemo<PoolSlotItem[]>(() => {
    const resetsSoon = new Date(Date.now() + 38 * 60_000).toISOString();
    const resetsLater = new Date(Date.now() + 195 * 60_000).toISOString();
    const resetsDay = new Date(Date.now() + 680 * 60_000).toISOString();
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
              used_percent: failoverActive ? 29 : 18,
              remaining_percent: failoverActive ? 71 : 82,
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

  const latencySeries = useMemo(() => makeLatencySeries(telemetryRange), [telemetryRange]);

  const branches =
    scenario === "incident"
      ? [
          {
            id: "forge",
            who: "forge" as const,
            name: "Forge",
            rule: "outcome: patch_ready",
            highlighted: true,
          },
          {
            id: "beacon",
            who: "beacon" as const,
            name: "Beacon",
            rule: zh ? "judge: 涉及集群" : "judge: touches k8s",
            highlighted: false,
          },
        ]
      : [
          {
            id: "forge",
            who: "forge" as const,
            name: "Forge",
            rule: "outcome: patch_ready",
            highlighted: false,
          },
          {
            id: "beacon",
            who: "beacon" as const,
            name: "Beacon",
            rule: zh ? "judge: 发版巡检" : "judge: release check",
            highlighted: true,
          },
        ];

  return (
    <section id="features" className="relative scroll-mt-16 py-16 desk:py-24">
      <div
        ref={bentoReveal.ref}
        className={cn(
          "mx-auto flex max-w-[1200px] flex-col gap-5 px-4 transition-all duration-700 ease-ease desk:px-6",
          bentoReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* Row 1: 7-col Work Group Routing + 5-col Autonomous Runtime Pool */}
        <div className="grid gap-5 desk:grid-cols-12">
          {/* Cell 1: Work Group Auto-Routing */}
          <div className="flex flex-col justify-between gap-6 overflow-hidden rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-7">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <div className="max-w-[440px]">
                <h2 className="m-0 text-[22px] font-bold leading-[1.22] tracking-[-0.02em] text-ink desk:text-[26px]">
                  {zh ? "工作群有序交接，任务自动接力" : "Work groups that route and hand off automatically."}
                </h2>
              </div>

              <div className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface p-0.5">
                {(
                  [
                    { id: "incident", label: zh ? "故障修复" : "Incident" },
                    { id: "release", label: zh ? "发版巡检" : "Release" },
                  ] as const
                ).map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => setScenario(item.id)}
                    className={cn(
                      "rounded-pill px-3 py-1 text-tiny font-medium transition-colors",
                      scenario === item.id ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                    )}
                  >
                    {item.label}
                  </button>
                ))}
              </div>
            </div>

            <div className="rounded-2xl border border-line bg-surface p-4 sm:p-5">
              <div className="grid items-center gap-2.5 desk:grid-cols-[minmax(0,0.8fr)_32px_minmax(0,0.95fr)_40px_minmax(0,1.25fr)_40px_minmax(0,0.75fr)] desk:gap-0">
                <div
                  className={cn(
                    "flex items-center gap-2.5 rounded-xl border px-3 py-3 transition-all duration-300",
                    activeStage === 0 ? "border-brand-solid bg-brand-solid text-on-brand shadow-sm" : "border-line bg-surface-2 text-ink",
                  )}
                >
                  <MessageSquare className="size-4 shrink-0" aria-hidden="true" />
                  <span className="truncate text-small font-semibold">{zh ? "新话题" : "Topic"}</span>
                </div>

                <svg viewBox="0 0 32 24" className="hidden h-6 w-full desk:block" aria-hidden="true">
                  <line x1="0" y1="12" x2="32" y2="12" stroke="var(--line-2)" strokeWidth="2" />
                  <line
                    x1="0"
                    y1="12"
                    x2="32"
                    y2="12"
                    stroke="var(--terra)"
                    strokeWidth="2.5"
                    strokeDasharray="5 5"
                    className={cn("animate-beam-flow transition-opacity duration-300", activeStage >= 1 ? "opacity-100" : "opacity-20")}
                  />
                </svg>

                <div
                  className={cn(
                    "flex items-center gap-2.5 rounded-xl border bg-surface px-3 py-2.5 transition-all duration-300",
                    activeStage === 1 ? "border-terra shadow-sm" : "border-line",
                  )}
                >
                  <AgentAvatar who="atlas" size={30} state={activeStage === 1 ? "working" : "done"} />
                  <div className="min-w-0">
                    <div className="text-small font-semibold text-ink">Atlas</div>
                    <div className="font-mono text-[10px] text-terra">{zh ? "首条处理" : "First"}</div>
                  </div>
                </div>

                <svg viewBox="0 0 40 120" preserveAspectRatio="none" className="hidden h-[120px] w-full desk:block" aria-hidden="true">
                  <path d="M0 60 C20 60, 20 26, 40 26" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                  <path
                    d="M0 60 C20 60, 20 26, 40 26"
                    fill="none"
                    stroke="var(--jade)"
                    strokeWidth="2.5"
                    strokeDasharray="5 5"
                    className={cn(
                      "animate-beam-flow transition-opacity duration-300",
                      scenario === "incident" && activeStage >= 2 ? "opacity-100" : "opacity-15",
                    )}
                  />
                  <path d="M0 60 C20 60, 20 94, 40 94" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                  <path
                    d="M0 60 C20 60, 20 94, 40 94"
                    fill="none"
                    stroke="var(--terra)"
                    strokeWidth="2.5"
                    strokeDasharray="5 5"
                    className={cn(
                      "animate-beam-flow transition-opacity duration-300",
                      scenario === "release" && activeStage >= 2 ? "opacity-100" : "opacity-15",
                    )}
                  />
                </svg>

                <div className="flex flex-col gap-2.5">
                  {branches.map((b) => {
                    const hot = activeStage === 2 && b.highlighted;
                    return (
                      <button
                        key={b.id}
                        type="button"
                        onClick={() => setScenario(b.id === "forge" ? "incident" : "release")}
                        className={cn(
                          "flex items-center gap-2.5 rounded-xl border bg-surface px-3 py-2 text-left transition-all duration-300",
                          hot ? "border-brand-400 shadow-sm" : b.highlighted ? "border-line-2" : "border-line opacity-60 hover:opacity-100",
                        )}
                      >
                        <AgentAvatar who={b.who} size={28} state={hot ? "working" : "done"} />
                        <div className="min-w-0 flex-1">
                          <div className="text-small font-semibold text-ink">{b.name}</div>
                          <div className="truncate font-mono text-[10px] text-ink-3">{b.rule}</div>
                        </div>
                      </button>
                    );
                  })}
                </div>

                <svg viewBox="0 0 40 120" preserveAspectRatio="none" className="hidden h-[120px] w-full desk:block" aria-hidden="true">
                  <path d="M0 26 C20 26, 20 60, 40 60" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                  <path d="M0 94 C20 94, 20 60, 40 60" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                  <path
                    d={scenario === "incident" ? "M0 26 C20 26, 20 60, 40 60" : "M0 94 C20 94, 20 60, 40 60"}
                    fill="none"
                    stroke="var(--jade)"
                    strokeWidth="2.5"
                    strokeDasharray="5 5"
                    className={cn("animate-beam-flow transition-opacity duration-300", activeStage >= 3 ? "opacity-100" : "opacity-15")}
                  />
                </svg>

                <div
                  className={cn(
                    "flex items-center gap-2 rounded-xl border px-3 py-3 transition-all duration-300",
                    activeStage === 3 ? "border-ok-line bg-ok-bg text-ink shadow-xs" : "border-dashed border-line-2 bg-surface-2/70 text-ink-3",
                  )}
                >
                  <Flag className={cn("size-4 shrink-0", activeStage === 3 ? "text-ok" : "text-ink-3")} aria-hidden="true" />
                  <span className="truncate text-small font-semibold">{zh ? "闭环" : "Done"}</span>
                </div>
              </div>
            </div>
          </div>

          {/* Cell 2: Quota-Aware Runtime Pool */}
          <div className="flex flex-col justify-between gap-5 overflow-hidden rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-5">
            <div className="flex items-start justify-between gap-3">
              <h2 className="m-0 text-[22px] font-bold leading-[1.22] tracking-[-0.02em] text-ink desk:text-[25px]">
                {zh ? "配额感知池，跨工具无缝容灾" : "Quota-aware runtime pools that fail over mid-flight."}
              </h2>
              <Badge variant={failoverActive ? "run" : "ok"} size="sm" className="shrink-0">
                {failoverActive ? (zh ? "备槽接管" : "Failover") : "quota_aware"}
              </Badge>
            </div>

            <div className="flex flex-col gap-2.5">
              {poolSlots.map((slot, idx) => {
                const isCooling = failoverActive && idx === 0;
                const isServing = (!failoverActive && idx === 0) || (failoverActive && idx === 1);
                return (
                  <div
                    key={slot.id}
                    className={cn(
                      "flex items-center justify-between gap-2.5 rounded-xl border px-3.5 py-3 transition-all duration-500",
                      isServing
                        ? "border-brand-400 bg-surface shadow-xs"
                        : isCooling
                          ? "border-err-line bg-err-bg/55 opacity-85"
                          : "border-line bg-surface/75",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <StatusDot tone={isServing ? "ok" : isCooling ? "err" : "off"} />
                      <RuntimeLogo tool={slot.tool} className="size-4.5 shrink-0" />
                      <div className="min-w-0">
                        <div className="truncate font-mono text-small font-semibold text-ink">{slot.machine}</div>
                        <div className="truncate font-mono text-[10.5px] text-ink-3">{slot.model}</div>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-2">
                      <QuotaCompactStrip quota={slot.quota} />
                      {isCooling ? (
                        <span className="inline-flex items-center gap-1 rounded-pill bg-warn-bg px-2 py-0.5 font-mono text-[10.5px] font-medium text-warn">
                          <ShieldAlert className="size-3" aria-hidden="true" />
                          100%
                        </span>
                      ) : isServing ? (
                        <span className="rounded-pill bg-ok-bg px-2 py-0.5 font-mono text-[10.5px] font-medium text-ok">
                          {zh ? "执行中" : "Active"}
                        </span>
                      ) : null}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        </div>

        {/* Row 2: 5-col Zero-Port HTTPS SSH + 7-col Immutable K8s Snapshots & Auto-Ops */}
        <div className="grid gap-5 desk:grid-cols-12">
          {/* Cell 3: Zero-Port WSS SSH */}
          <div className="flex flex-col justify-between gap-5 overflow-hidden rounded-[24px] border border-code-line bg-code-bg p-6 text-code-fg sm:p-7 desk:col-span-5">
            <div className="flex items-start justify-between gap-3">
              <h2 className="m-0 text-[22px] font-bold leading-[1.22] tracking-[-0.02em] text-on-brand desk:text-[25px]">
                {zh ? "零额外端口，直连机器与 Pod" : "Zero-port SSH straight into hosts and Pods."}
              </h2>
              <span className="shrink-0 whitespace-nowrap rounded-pill bg-brand-800 px-2.5 py-0.5 font-mono text-[10.5px] text-jade">
                WSS :443
              </span>
            </div>

            <div className="rounded-xl border border-code-line bg-code-head/90 p-4 font-mono text-tiny leading-[1.75]">
              <div className="flex items-center gap-2 text-code-muted">
                <Terminal className="size-3.5 text-jade" aria-hidden="true" />
                <span>Ed25519 host key pinned</span>
              </div>
              <div className="mt-2.5 text-on-brand">
                <span className="text-jade">$</span> podgents ssh pod/prod/payment-api-7d9b4
              </div>
              {sshStep >= 2 ? (
                <div className="text-code-muted animate-fade">
                  ✓ Tunnel established via /api/v1/shell/ssh (19ms)
                </div>
              ) : null}
              {sshStep >= 3 ? (
                <div className="mt-1 text-on-brand animate-fade">
                  <span className="text-terra">pod$</span> ps aux | grep payment-api
                </div>
              ) : null}
              {sshStep >= 4 ? (
                <div className="text-jade animate-fade">
                  1 root  0:14 /app/payment-api --config-ver=v15
                </div>
              ) : null}
            </div>
          </div>

          {/* Cell 4: Multi-Cluster Snapshot + Auto-Ops Telemetry */}
          <div className="flex flex-col justify-between gap-5 overflow-hidden rounded-[24px] border border-line bg-surface-2 p-6 sm:p-7 desk:col-span-7">
            <div className="flex flex-wrap items-start justify-between gap-3">
              <h2 className="m-0 max-w-[440px] text-[22px] font-bold leading-[1.22] tracking-[-0.02em] text-ink desk:text-[26px]">
                {zh ? "镜像与加密配置一体快照，异常直唤值守 Agent" : "Immutable K8s snapshots & live Auto-Ops patrol."}
              </h2>

              <div className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface p-0.5">
                {(["15m", "1h", "24h"] as const).map((item) => (
                  <button
                    key={item}
                    type="button"
                    onClick={() => setTelemetryRange(item)}
                    className={cn(
                      "rounded-pill px-2.5 py-0.5 font-mono text-[11px] font-medium transition-colors",
                      telemetryRange === item ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
                    )}
                  >
                    {item}
                  </button>
                ))}
              </div>
            </div>

            <div className="grid gap-3.5 desk:grid-cols-[0.86fr_1.14fr]">
              <div className="flex flex-col justify-between gap-2.5">
                <div className="rounded-xl border border-line bg-surface p-3.5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-small font-bold text-ink">payment-api · v15</span>
                    <span className="inline-flex items-center gap-1 rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[10px] text-ink-2">
                      <Lock className="size-2.5 text-brand-500" aria-hidden="true" />
                      AES-256
                    </span>
                  </div>
                  <div className="mt-2.5 flex flex-col gap-1.5">
                    {["cn-hangzhou · 2/2", "sg-prod · 2/2"].map((cl) => (
                      <div
                        key={cl}
                        className="flex items-center justify-between rounded-lg border border-ok-line bg-ok-bg/55 px-2.5 py-1.5 font-mono text-[11px] text-ink"
                      >
                        <span className="inline-flex items-center gap-1.5">
                          <CheckCircle2 className="size-3.5 text-ok" aria-hidden="true" />
                          {cl}
                        </span>
                        <span className="text-ok">Ready</span>
                      </div>
                    ))}
                  </div>
                </div>

                <div className="flex items-center justify-between rounded-xl border border-line bg-surface px-3.5 py-2.5">
                  <span className="inline-flex items-center gap-1.5 text-small font-medium text-ink">
                    <Sparkles className="size-3.5 text-jade" aria-hidden="true" />
                    {zh ? "Beacon 自动值守" : "Beacon Auto-Ops"}
                  </span>
                  <ToolBadge tool="gemini" />
                </div>
              </div>

              <MetricChart
                title={zh ? "双集群 P99 耗时 (ms)" : "Multi-Cluster P99 (ms)"}
                series={latencySeries}
                unit="number"
                height={186}
                className="console-widget-card border-line"
              />
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
