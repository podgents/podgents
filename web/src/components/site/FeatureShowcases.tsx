import { useEffect, useMemo, useState } from "react";
import {
  CheckCircle2,
  Flag,
  Lock,
  MessageSquare,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Sparkles,
  Zap,
} from "lucide-react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { QuotaCompactStrip } from "@/components/quota/QuotaSummary";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
  toolLabel: string;
  machine: string;
  model: string;
  quota: ToolQuota;
}

function makeTelemetrySeries(
  range: TelemetryRange,
  kind: "cpu" | "latency",
): QuerySeries[] {
  const nowMs = Date.now();
  const stepMs = range === "15m" ? 40_000 : range === "1h" ? 150_000 : 3_600_000;
  const count = 24;

  const specs =
    kind === "cpu"
      ? [
          { id: "m-studio", label: "mac-studio-m4", base: range === "24h" ? 42 : 34, amp: 8, drift: -4 },
          { id: "m-build", label: "build-linux-02", base: range === "24h" ? 56 : 48, amp: 10, drift: -6 },
          { id: "m-runner", label: "runner-shanghai-01", base: 26, amp: 5, drift: -2 },
        ]
      : [
          { id: "cl-hz", label: "cn-hangzhou", base: range === "15m" ? 21 : 27, amp: 5, drift: -6 },
          { id: "cl-sg", label: "sg-prod", base: range === "15m" ? 24 : 31, amp: 6, drift: -5 },
        ];

  return specs.map((spec, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * stepMs;
      const wave = Math.sin(i * 0.42 + idx * 1.3) * spec.amp + Math.cos(i * 0.2) * (spec.amp * 0.35);
      const val = Math.max(6, Number((spec.base + wave + (i / count) * spec.drift).toFixed(1)));
      return { ts, value: val };
    });
    const labels: Record<string, string> =
      kind === "cpu" ? { host: spec.label } : { cluster_name: spec.label };
    return {
      series_id: idx + 1,
      metric_name: kind === "cpu" ? "cpu_usage_active" : "http_p99_ms",
      target_kind: kind === "cpu" ? "machine" : "cluster",
      target_id: spec.id,
      plugin: "system",
      labels,
      latest: points[points.length - 1]?.value ?? spec.base,
      points,
    };
  });
}

/**
 * Original multi-rhythm product capabilities showcase built from live PodGents components and purposeful motion.
 * Combines animated Work Group orchestration, kinetic Runtime Pool failover, snapshot rollout, and live MetricChart panels.
 */
export function FeatureShowcases({ onCelebrate }: { onCelebrate?: (x?: number, y?: number) => void }) {
  const { locale } = useI18n();
  const reduced = useReducedMotion();
  const zh = locale === "zh-CN";

  // Section 1: Work group animated orchestration
  const [scenario, setScenario] = useState<WorkflowScenario>("incident");
  const [activeStage, setActiveStage] = useState(1);
  const [stagePaused, setStagePaused] = useState(false);

  // Section 2: Runtime pool kinetic failover
  const [failover, setFailover] = useState(false);

  // Section 3: Multi-cluster snapshot rollout
  const [snapshot, setSnapshot] = useState<"v15" | "v14">("v15");

  // Section 4: Curated real MetricChart telemetry band
  const [telemetryRange, setTelemetryRange] = useState<TelemetryRange>("1h");

  const flowReveal = useReveal();
  const poolReveal = useReveal();
  const deployReveal = useReveal();
  const metricReveal = useReveal();

  // Gently advance the active step along the Work Group handoff graph until clicked
  useEffect(() => {
    if (reduced || stagePaused) return;
    const timer = window.setInterval(() => {
      setActiveStage((step) => (step + 1) % 4);
    }, 2400);
    return () => window.clearInterval(timer);
  }, [reduced, stagePaused]);

  const poolSlots = useMemo<PoolSlotItem[]>(() => {
    const resetsSoon = new Date(Date.now() + 41 * 60_000).toISOString();
    const resetsLater = new Date(Date.now() + 210 * 60_000).toISOString();
    const resetsDay = new Date(Date.now() + 720 * 60_000).toISOString();
    return [
      {
        id: "slot-1",
        tool: "claude-code",
        toolLabel: "Claude Code",
        machine: "mac-studio-m4",
        model: "claude-opus-4-6",
        quota: {
          tool: "claude-code",
          kind: "subscription",
          status: failover ? "exhausted" : "ok",
          windows: [
            {
              key: "5h",
              used_percent: failover ? 100 : 34,
              remaining_percent: failover ? 0 : 66,
              resets_at: failover ? resetsSoon : resetsLater,
              window_seconds: 18000,
            },
          ],
          detected_at: new Date().toISOString(),
        },
      },
      {
        id: "slot-2",
        tool: "codex",
        toolLabel: "OpenAI Codex",
        machine: "build-linux-02",
        model: "gpt-5.3-codex",
        quota: {
          tool: "codex",
          kind: "subscription",
          status: "ok",
          windows: [
            {
              key: "5h",
              used_percent: failover ? 28 : 14,
              remaining_percent: failover ? 72 : 86,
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
        toolLabel: "Gemini CLI",
        machine: "runner-shanghai-01",
        model: "gemini-2.5-pro",
        quota: {
          tool: "gemini",
          kind: "subscription",
          status: "ok",
          windows: [
            {
              key: "24h",
              used_percent: 18,
              remaining_percent: 82,
              resets_at: resetsDay,
              window_seconds: 86400,
            },
          ],
          detected_at: new Date().toISOString(),
        },
      },
    ];
  }, [failover]);

  const cpuSeries = useMemo(() => makeTelemetrySeries(telemetryRange, "cpu"), [telemetryRange]);
  const latencySeries = useMemo(() => makeTelemetrySeries(telemetryRange, "latency"), [telemetryRange]);

  const branches =
    scenario === "incident"
      ? [
          {
            id: "forge",
            who: "forge" as const,
            name: "Forge",
            tool: "codex" as const,
            rule: "outcome: patch_ready",
            action: zh ? "并发压测与安全审计" : "Concurrency & security audit",
            highlighted: true,
          },
          {
            id: "beacon",
            who: "beacon" as const,
            name: "Beacon",
            tool: "gemini" as const,
            rule: zh ? "judge: 涉及生产集群" : "judge: touches prod",
            action: zh ? "核验 Ingress 并申请发布" : "Verify Ingress & request deploy",
            highlighted: false,
          },
        ]
      : [
          {
            id: "forge",
            who: "forge" as const,
            name: "Forge",
            tool: "codex" as const,
            rule: "outcome: patch_ready",
            action: zh ? "回归测试套件核验" : "Regression suite verification",
            highlighted: false,
          },
          {
            id: "beacon",
            who: "beacon" as const,
            name: "Beacon",
            tool: "gemini" as const,
            rule: zh ? "judge: 发版前巡检" : "judge: pre-release check",
            action: zh ? "TLS 证书与集群水位检查" : "TLS certs & cluster headroom",
            highlighted: true,
          },
        ];

  return (
    <section id="features" className="relative scroll-mt-16 py-20 desk:py-28">
      <div className="mx-auto flex max-w-[1200px] flex-col gap-24 px-4 desk:gap-32 desk:px-6">
        {/* 1. Full-Width Animated Work Group Orchestration Band */}
        <div
          ref={flowReveal.ref}
          className={cn(
            "transition-all duration-700 ease-ease",
            flowReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
          )}
        >
          <div className="flex flex-col justify-between gap-6 desk:flex-row desk:items-end">
            <div className="max-w-[600px]">
              <h2 className="m-0 text-[28px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[40px]">
                {zh ? "工作群自动接力，不用人盯每一步" : "Work groups that hand off on their own."}
              </h2>
              <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
                {zh
                  ? "设定首条处理者与有序交接规则，话题进入工作群后按结论与条件自动流转到下一位智能体。"
                  : "Set a first handler with ordered outcome and judge rules—new topics route seamlessly across agents without manual babysitting."}
              </p>
            </div>

            <div className="inline-flex w-fit items-center gap-1 rounded-pill border border-line bg-surface p-1">
              {(
                [
                  { id: "incident", label: zh ? "线上故障修复" : "Incident Fix" },
                  { id: "release", label: zh ? "发版前巡检" : "Pre-Release Audit" },
                ] as const
              ).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => {
                    setScenario(item.id);
                    setActiveStage(2);
                    setStagePaused(true);
                  }}
                  className={cn(
                    "rounded-pill px-3.5 py-1.5 text-small font-medium transition-all duration-200",
                    scenario === item.id
                      ? "bg-brand-solid text-on-brand"
                      : "text-ink-2 hover:bg-surface-3 hover:text-ink",
                  )}
                >
                  {item.label}
                </button>
              ))}
            </div>
          </div>

          {/* Animated Orchestration Stage with dedicated inline SVG connector columns */}
          <div className="relative mt-10 overflow-hidden rounded-[22px] border border-line bg-surface-2 px-5 py-8 sm:px-8 sm:py-10">
            <div className="grid items-center gap-3 desk:grid-cols-[minmax(0,0.88fr)_44px_minmax(0,1.02fr)_56px_minmax(0,1.28fr)_56px_minmax(0,0.82fr)] desk:gap-0">
              {/* Node 1: Trigger */}
              <button
                type="button"
                onClick={() => {
                  setActiveStage(0);
                  setStagePaused(true);
                }}
                className={cn(
                  "flex items-center gap-3 rounded-xl border p-4 text-left transition-all duration-300",
                  activeStage === 0
                    ? "border-brand-solid bg-brand-solid text-on-brand shadow"
                    : "border-line bg-surface text-ink hover:border-line-2",
                )}
              >
                <MessageSquare className="size-4 shrink-0" aria-hidden="true" />
                <div className="min-w-0">
                  <div className="text-body font-semibold">{zh ? "新话题进入" : "New Topic"}</div>
                  <div className={cn("text-tiny", activeStage === 0 ? "text-on-brand/75" : "text-ink-3")}>
                    {zh ? "无需手动 @" : "Zero manual @"}
                  </div>
                </div>
              </button>

              {/* Connector 1: Trigger -> First Handler */}
              <svg viewBox="0 0 44 24" className="hidden h-6 w-full desk:block" aria-hidden="true">
                <line x1="0" y1="12" x2="44" y2="12" stroke="var(--line-2)" strokeWidth="2" />
                <line
                  x1="0"
                  y1="12"
                  x2="44"
                  y2="12"
                  stroke="var(--terra)"
                  strokeWidth="2.5"
                  strokeDasharray="6 6"
                  className={cn("transition-opacity duration-500 animate-beam-flow", activeStage >= 1 ? "opacity-100" : "opacity-25")}
                />
              </svg>

              {/* Node 2: First Handler (Atlas) */}
              <button
                type="button"
                onClick={() => {
                  setActiveStage(1);
                  setStagePaused(true);
                }}
                className={cn(
                  "flex items-center gap-3 rounded-xl border bg-surface p-4 text-left transition-all duration-300",
                  activeStage === 1
                    ? "border-terra shadow-md"
                    : "border-line hover:border-line-2",
                )}
              >
                <AgentAvatar who="atlas" size={38} state={activeStage === 1 ? "working" : "done"} />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="text-body font-semibold text-ink">Atlas</span>
                    <Badge variant="run" size="sm">
                      {zh ? "首条" : "First"}
                    </Badge>
                  </div>
                  <div className="mt-0.5 text-tiny text-ink-3">
                    {scenario === "incident"
                      ? zh
                        ? "定位根因并产出补丁"
                        : "Isolate & patch root cause"
                      : zh
                        ? "核对变更集与迁移脚本"
                        : "Audit diff & DB migrations"}
                  </div>
                </div>
              </button>

              {/* Connector 2: First Handler -> Branching Targets */}
              <svg
                viewBox="0 0 56 144"
                preserveAspectRatio="none"
                className="hidden h-[144px] w-full desk:block"
                aria-hidden="true"
              >
                <path d="M0 72 C28 72, 28 32, 56 32" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                <path
                  d="M0 72 C28 72, 28 32, 56 32"
                  fill="none"
                  stroke="var(--jade)"
                  strokeWidth="2.5"
                  strokeDasharray="6 6"
                  className={cn(
                    "transition-opacity duration-500 animate-beam-flow",
                    scenario === "incident" && activeStage >= 2 ? "opacity-100" : "opacity-20",
                  )}
                />
                <path d="M0 72 C28 72, 28 112, 56 112" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                <path
                  d="M0 72 C28 72, 28 112, 56 112"
                  fill="none"
                  stroke="var(--terra)"
                  strokeWidth="2.5"
                  strokeDasharray="6 6"
                  className={cn(
                    "transition-opacity duration-500 animate-beam-flow",
                    scenario === "release" && activeStage >= 2 ? "opacity-100" : "opacity-20",
                  )}
                />
              </svg>

              {/* Node 3: Branching Handoff Targets */}
              <div className="flex flex-col gap-3">
                {branches.map((branch) => {
                  const active = activeStage === 2 && branch.highlighted;
                  return (
                    <button
                      key={branch.id}
                      type="button"
                      onClick={() => {
                        setScenario(branch.id === "forge" ? "incident" : "release");
                        setActiveStage(2);
                        setStagePaused(true);
                      }}
                      className={cn(
                        "flex items-center gap-3 rounded-xl border bg-surface px-4 py-3 text-left transition-all duration-300",
                        active
                          ? "border-brand-400 shadow-md"
                          : branch.highlighted
                            ? "border-line-2"
                            : "border-line opacity-65 hover:opacity-100",
                      )}
                    >
                      <AgentAvatar who={branch.who} size={34} state={active ? "working" : "done"} />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-body font-semibold text-ink">{branch.name}</span>
                          <span className="truncate rounded-xs bg-surface-3 px-1.5 py-0.5 font-mono text-[10.5px] text-ink-3">
                            {branch.rule}
                          </span>
                        </div>
                        <div className="mt-0.5 truncate text-tiny text-ink-2">{branch.action}</div>
                      </div>
                    </button>
                  );
                })}
              </div>

              {/* Connector 3: Branching Targets -> Report Back */}
              <svg
                viewBox="0 0 56 144"
                preserveAspectRatio="none"
                className="hidden h-[144px] w-full desk:block"
                aria-hidden="true"
              >
                <path d="M0 32 C28 32, 28 72, 56 72" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                <path d="M0 112 C28 112, 28 72, 56 72" fill="none" stroke="var(--line-2)" strokeWidth="2" />
                <path
                  d={scenario === "incident" ? "M0 32 C28 32, 28 72, 56 72" : "M0 112 C28 112, 28 72, 56 72"}
                  fill="none"
                  stroke="var(--jade)"
                  strokeWidth="2.5"
                  strokeDasharray="6 6"
                  className={cn("transition-opacity duration-500 animate-beam-flow", activeStage >= 3 ? "opacity-100" : "opacity-20")}
                />
              </svg>

              {/* Node 4: Converged Result */}
              <button
                type="button"
                onClick={() => {
                  setActiveStage(3);
                  setStagePaused(true);
                }}
                className={cn(
                  "flex items-center gap-3 rounded-xl border p-4 text-left transition-all duration-300",
                  activeStage === 3
                    ? "border-ok-line bg-ok-bg text-ink shadow"
                    : "border-dashed border-line-2 bg-surface/70 text-ink-2 hover:bg-surface",
                )}
              >
                <Flag className={cn("size-4 shrink-0", activeStage === 3 ? "text-ok" : "text-ink-3")} aria-hidden="true" />
                <div className="min-w-0">
                  <div className="text-body font-semibold">{zh ? "结论回传" : "Report Back"}</div>
                  <div className="text-tiny text-ink-3">
                    {scenario === "incident"
                      ? zh
                        ? "更新状态与产物"
                        : "Sync status & artifacts"
                      : zh
                        ? "生成发版就绪报告"
                        : "Post readiness report"}
                  </div>
                </div>
              </button>
            </div>
          </div>
        </div>

        {/* 2. Kinetic Runtime Pool Failover Showcase */}
        <div
          ref={poolReveal.ref}
          className={cn(
            "grid items-center gap-10 transition-all duration-700 ease-ease desk:grid-cols-[1.12fr_0.88fr] desk:gap-16",
            poolReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
          )}
        >
          <div className="relative overflow-hidden rounded-[22px] border border-line bg-surface-2 p-5 sm:p-6">
            <div className="mb-4 flex items-center justify-between gap-3">
              <div className="flex items-center gap-2.5">
                <AgentAvatar who="atlas" size={32} state="working" />
                <div>
                  <div className="text-body font-semibold text-ink">
                    {zh ? "Atlas · 运行时池" : "Atlas · Runtime Pool"}
                  </div>
                  <div className="text-tiny text-ink-3">
                    {zh ? "额度优先 · 自动跨工具容灾" : "Quota-aware · Cross-tool failover"}
                  </div>
                </div>
              </div>
              <Badge variant={failover ? "run" : "ok"} size="sm">
                {failover ? (zh ? "已切至备槽" : "Failover active") : zh ? "主槽位运行中" : "Primary active"}
              </Badge>
            </div>

            <div className="flex flex-col gap-2.5">
              {poolSlots.map((slot, idx) => {
                const isCooling = failover && idx === 0;
                const isServing = (!failover && idx === 0) || (failover && idx === 1);
                return (
                  <div
                    key={slot.id}
                    className={cn(
                      "flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3.5 transition-all duration-300",
                      isServing
                        ? "border-brand-400 bg-surface shadow-sm"
                        : isCooling
                          ? "border-err-line bg-err-bg/60 opacity-85"
                          : "border-line bg-surface/75",
                    )}
                  >
                    <div className="flex min-w-0 items-center gap-3">
                      <span
                        className={cn(
                          "inline-flex size-2 shrink-0 rounded-full transition-colors",
                          isServing ? "bg-ok animate-pulse-dot" : isCooling ? "bg-err" : "bg-ink-4",
                        )}
                      />
                      <RuntimeLogo tool={slot.tool} className="size-5 shrink-0" />
                      <div className="min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="text-body font-semibold text-ink">{slot.toolLabel}</span>
                          <span className="font-mono text-[11px] text-ink-3">{slot.machine}</span>
                        </div>
                        <div className="font-mono text-[11px] text-ink-3">{slot.model}</div>
                      </div>
                    </div>

                    <div className="flex items-center gap-2.5">
                      <QuotaCompactStrip quota={slot.quota} />
                      {isCooling ? (
                        <span className="inline-flex items-center gap-1 rounded-pill bg-warn-bg px-2 py-0.5 text-[11px] font-medium text-warn">
                          <ShieldAlert className="size-3" aria-hidden="true" />
                          {zh ? "冷却中" : "Cooldown"}
                        </span>
                      ) : isServing ? (
                        <span className="inline-flex items-center gap-1 rounded-pill bg-ok-bg px-2 py-0.5 text-[11px] font-medium text-ok">
                          {zh ? "执行中" : "Serving"}
                        </span>
                      ) : (
                        <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-[11px] text-ink-3">
                          {zh ? "热备" : "Standby"}
                        </span>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>

          <div className="flex flex-col items-start gap-5">
            <h3 className="m-0 text-[26px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[36px]">
              {zh ? "额度撞墙或机器离线？热备槽位秒级接力" : "Hit a quota limit or lose a host? Fail over cleanly."}
            </h3>
            <p className="m-0 text-[15.5px] leading-[1.72] text-ink-2">
              {zh
                ? "为同一个智能体绑定跨机器、跨 CLI 的运行时池。实时追踪每个订阅窗口余量，遇到限流或掉线自动将任务路由到下一个健康槽位。"
                : "Bind multiple machines and CLIs into one Runtime Pool. Track subscription windows in real time and fail over to the next healthy slot with zero lost context."}
            </p>
            <div className="flex flex-wrap items-center gap-3 pt-1">
              <Button
                variant={failover ? "default" : "primary"}
                size="lg"
                className="rounded-pill px-5 transition-transform duration-200 ease-spring active:scale-95"
                onClick={() => setFailover((value) => !value)}
              >
                {failover ? (
                  <>
                    <RefreshCw className="size-4" aria-hidden="true" />
                    {zh ? "恢复主槽位" : "Restore Primary"}
                  </>
                ) : (
                  <>
                    <Zap className="size-4" aria-hidden="true" />
                    {zh ? "模拟额度撞墙" : "Simulate Limit"}
                  </>
                )}
              </Button>
            </div>
          </div>
        </div>

        {/* 3. Multi-Cluster Snapshot Rollout & Instant Rollback Showcase */}
        <div
          ref={deployReveal.ref}
          className={cn(
            "grid items-center gap-10 transition-all duration-700 ease-ease desk:grid-cols-[0.88fr_1.12fr] desk:gap-16",
            deployReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
          )}
        >
          <div className="order-2 flex flex-col items-start gap-5 desk:order-1">
            <h3 className="m-0 text-[26px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[36px]">
              {zh ? "镜像与加密配置一体快照，跨集群灰度与秒级回滚" : "One immutable snapshot across every cluster."}
            </h3>
            <p className="m-0 text-[15.5px] leading-[1.72] text-ink-2">
              {zh
                ? "每次发布将 Commit 镜像摘要与 AES-256 加密环境变量绑定为不可变快照；回滚时镜像与配置同步还原，不再出现版本漂移。"
                : "Every release locks image digest and AES-256 encrypted config into one immutable snapshot—roll back both together in one click with zero drift."}
            </p>
            <div className="flex flex-wrap items-center gap-3 pt-1">
              <Button
                variant={snapshot === "v14" ? "primary" : "default"}
                size="lg"
                className="rounded-pill px-5 transition-transform duration-200 ease-spring active:scale-95"
                onClick={(event) => {
                  const next = snapshot === "v15" ? "v14" : "v15";
                  setSnapshot(next);
                  if (next === "v15") onCelebrate?.(event.clientX, event.clientY);
                }}
              >
                <RotateCcw className="size-4" aria-hidden="true" />
                {snapshot === "v15"
                  ? zh
                    ? "演练一键回滚至 v14"
                    : "Simulate Rollback to v14"
                  : zh
                    ? "重新发布 v15"
                    : "Deploy v15 Again"}
              </Button>
            </div>
          </div>

          <div className="order-1 overflow-hidden rounded-[22px] border border-line bg-surface-2 p-5 sm:p-6 desk:order-2">
            {/* Immutable Snapshot Pill */}
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-line bg-surface px-4 py-3.5">
              <div className="flex items-center gap-2.5">
                <span
                  className={cn(
                    "inline-flex size-8 items-center justify-center rounded-lg font-mono text-small font-bold transition-colors duration-300",
                    snapshot === "v15" ? "bg-sage-100 text-brand-500" : "bg-warn-bg text-warn",
                  )}
                >
                  {snapshot}
                </span>
                <div>
                  <div className="flex items-center gap-2">
                    <span className="text-body font-semibold text-ink">payment-api · prod</span>
                    <Badge variant={snapshot === "v15" ? "ok" : "run"} size="sm">
                      {snapshot === "v15" ? (zh ? "线上运行" : "Live") : zh ? "已回滚" : "Rolled back"}
                    </Badge>
                  </div>
                  <div className="font-mono text-[11px] text-ink-3">
                    {snapshot === "v15" ? "sha256:9c4e…a81b · commit a4d91c7" : "sha256:6b21…8a7c · commit 6e204b1"}
                  </div>
                </div>
              </div>
              <span className="inline-flex items-center gap-1.5 rounded-pill bg-surface-3 px-2.5 py-1 font-mono text-[11px] text-ink-2">
                <Lock className="size-3 text-brand-500" aria-hidden="true" />
                AES-256 Config {snapshot}
              </span>
            </div>

            {/* Visual Multi-Cluster Target Pods */}
            <div className="mt-4 grid gap-3 sm:grid-cols-2">
              {[
                { name: "cn-hangzhou", region: "East-CN", pods: ["hz-x92kp", "hz-m41qv"], p99: snapshot === "v15" ? "21ms" : "34ms" },
                { name: "sg-prod", region: "Singapore", pods: ["sg-p81zt", "sg-k27lw"], p99: snapshot === "v15" ? "24ms" : "38ms" },
              ].map((cluster) => (
                <div
                  key={cluster.name}
                  className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-4 transition-all duration-300"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div>
                      <div className="font-mono text-body font-semibold text-ink">{cluster.name}</div>
                      <div className="text-tiny text-ink-3">{cluster.region}</div>
                    </div>
                    <Badge variant="ok" size="sm">
                      2/2 Ready
                    </Badge>
                  </div>

                  <div className="flex gap-2">
                    {cluster.pods.map((pod) => (
                      <div
                        key={`${cluster.name}-${pod}-${snapshot}`}
                        className="flex flex-1 items-center gap-1.5 rounded-lg border border-ok-line bg-ok-bg/60 px-2.5 py-2 font-mono text-[11px] text-ink animate-stage-in"
                      >
                        <CheckCircle2 className="size-3.5 shrink-0 text-ok" aria-hidden="true" />
                        <span className="truncate">{pod}</span>
                      </div>
                    ))}
                  </div>

                  <div className="flex items-center justify-between border-t border-line-soft pt-2 font-mono text-[11px] text-ink-3">
                    <span>Ingress TLS</span>
                    <span className="text-ok">P99 {cluster.p99}</span>
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>

        {/* 4. Live Telemetry & Auto-Ops Showcase */}
        <div
          id="telemetry"
          ref={metricReveal.ref}
          className={cn(
            "scroll-mt-24 transition-all duration-700 ease-ease",
            metricReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
          )}
        >
          <div className="flex flex-col justify-between gap-5 desk:flex-row desk:items-end">
            <div className="max-w-[600px]">
              <h2 className="m-0 text-[28px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[38px]">
                {zh ? "实时指标与值守巡检，异常直达值班智能体" : "Live telemetry wired straight to on-call agents."}
              </h2>
              <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
                {zh
                  ? "统一汇聚机器、集群与容器指标曲线，触发告警时自动拉起值守智能体查日志、定根因并回报结论。"
                  : "Aggregate host, cluster, and container telemetry in one view—alerts automatically wake the assigned on-call agent to diagnose and report."}
              </p>
            </div>

            <div className="inline-flex w-fit items-center gap-1 rounded-pill border border-line bg-surface p-1">
              {(["15m", "1h", "24h"] as const).map((item) => (
                <button
                  key={item}
                  type="button"
                  onClick={() => setTelemetryRange(item)}
                  className={cn(
                    "rounded-pill px-3 py-1 font-mono text-tiny font-medium transition-colors",
                    telemetryRange === item ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                  )}
                >
                  {item}
                </button>
              ))}
            </div>
          </div>

          <div className="console-desktop-canvas mt-8 rounded-[22px] border border-line p-4 sm:p-5">
            <div className="grid gap-4 desk:grid-cols-2">
              <MetricChart
                title={zh ? "执行节点 CPU 使用率" : "Execution Host CPU Utilization"}
                series={cpuSeries}
                unit="percent"
                height={208}
                className="console-widget-card border-line"
              />
              <MetricChart
                title={zh ? "双集群网关 P99 耗时 (ms)" : "Multi-Cluster Gateway P99 (ms)"}
                series={latencySeries}
                unit="number"
                height={208}
                className="console-widget-card border-line"
                action={
                  <span className="inline-flex items-center gap-1.5 rounded-pill bg-ok-bg px-2.5 py-0.5 text-[11px] font-medium text-ok">
                    <Sparkles className="size-3" aria-hidden="true" />
                    {zh ? "Beacon 自动值守中" : "Beacon Auto-Ops"}
                  </span>
                }
              />
            </div>
          </div>
        </div>
      </div>
    </section>
  );
}
