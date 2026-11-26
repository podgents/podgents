import { useMemo, useState } from "react";
import { Check, GitBranch, LayoutGrid, MessagesSquare, RotateCcw, Sparkles } from "lucide-react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MetricChart } from "@/components/monitoring/MetricChart";
import { ElevationCard } from "@/components/topics/ElevationCard";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CodeBlock, CodeBlockContent, CodeBlockHeader, CodeBlockTitle } from "@/components/ui/code-block";
import type { Operation } from "@/lib/conversation";
import type { QuerySeries } from "@/lib/monitoring";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

type TheaterMode = "thread" | "console";
type RangeKey = "15m" | "1h" | "24h";

function buildHeroSeries(range: RangeKey, zh: boolean): QuerySeries[] {
  const nowMs = Date.now();
  const stepMs = range === "15m" ? 45_000 : range === "1h" ? 180_000 : 3_600_000;
  const count = 20;
  const presets =
    range === "15m"
      ? [
          { id: "cl-hz", name: "cn-hangzhou", base: 34, amp: 6, drift: -4 },
          { id: "cl-sg", name: "sg-prod", base: 24, amp: 4, drift: -2 },
        ]
      : range === "1h"
        ? [
            { id: "cl-hz", name: "cn-hangzhou", base: 39, amp: 8, drift: -5 },
            { id: "cl-sg", name: "sg-prod", base: 27, amp: 6, drift: -3 },
          ]
        : [
            { id: "cl-hz", name: "cn-hangzhou", base: 44, amp: 12, drift: -6 },
            { id: "cl-sg", name: "sg-prod", base: 31, amp: 9, drift: -4 },
          ];

  return presets.map((item, idx) => {
    const points = Array.from({ length: count }, (_, i) => {
      const ts = nowMs - (count - 1 - i) * stepMs;
      const wave = Math.sin(i * 0.45 + idx * 1.4) * item.amp + Math.cos(i * 0.22) * (item.amp * 0.4);
      const val = Math.max(8, Number((item.base + wave + (i / count) * item.drift).toFixed(1)));
      return { ts, value: val };
    });
    return {
      series_id: idx + 1,
      metric_name: zh ? "集群 CPU 使用率" : "Cluster CPU Utilization",
      target_kind: "cluster",
      target_id: item.id,
      plugin: "kube",
      labels: { cluster_name: item.name },
      latest: points[points.length - 1]?.value ?? item.base,
      points,
    };
  });
}

const PATCH_SNIPPET = `func (s *Ledger) ClaimWebhook(ctx context.Context, eventID string) (bool, error) {
    res, err := s.db.ExecContext(ctx,
        \`INSERT INTO webhook_claims (event_id) VALUES ($1) ON CONFLICT DO NOTHING\`,
        eventID,
    )
    return rowsAffected(res) == 1, err
}`;

/**
 * Interactive real-component showcase rendered in the hero section.
 * Switches between the focused topic conversation thread and a live console partition.
 */
export function HeroShowcase({ onCelebrate }: { onCelebrate?: (x?: number, y?: number) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [mode, setMode] = useState<TheaterMode>("thread");
  const [decision, setDecision] = useState<"requested" | "approved" | "rejected">("requested");
  const [decidedAt, setDecidedAt] = useState<string | undefined>(undefined);
  const [range, setRange] = useState<RangeKey>("1h");

  const operation = useMemo<Operation>(
    () => ({
      id: "op-prod-deploy",
      run_id: "run-beacon",
      topic_id: "topic-webhook",
      agent_id: "ag-beacon",
      permission_point: "app.release.deploy",
      app_id: "payment-api",
      target_resource: "prod · cn-hangzhou, sg-prod",
      params_digest: "sha256:9c4e7f2b108d4a11a81b0c9f",
      state: decision,
      can_decide: decision === "requested",
      requested_by: "ag-beacon",
      requested_at: new Date(Date.now() - 120_000).toISOString(),
      expires_at: new Date(Date.now() + 14 * 60_000).toISOString(),
      ...(decidedAt ? { decided_by: "u-owner", decided_by_role: "superadmin", decided_at: decidedAt } : {}),
    }),
    [decision, decidedAt],
  );

  const chartSeries = useMemo(() => buildHeroSeries(range, zh), [range, zh]);

  const handleDecide = (next: "approved" | "rejected") => {
    setDecision(next);
    setDecidedAt(new Date().toISOString());
    if (next === "approved") {
      onCelebrate?.();
    }
  };

  return (
    <div className="mx-auto w-full max-w-[1200px]" data-testid="hero-showcase">
      <div className="relative">
        {/* Subtle botanical ambient glow behind the focused workspace canvas */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute -inset-x-8 -inset-y-6 -z-10 opacity-85 blur-3xl transition-all duration-700"
          style={{
            background:
              mode === "thread"
                ? "radial-gradient(ellipse 68% 60% at 32% 45%, color-mix(in srgb, var(--jade) 18%, transparent), transparent 70%), radial-gradient(ellipse 56% 52% at 78% 58%, color-mix(in srgb, var(--terra) 14%, transparent), transparent 72%)"
                : "radial-gradient(ellipse 68% 60% at 62% 42%, color-mix(in srgb, var(--sky) 18%, transparent), transparent 70%), radial-gradient(ellipse 52% 48% at 24% 62%, color-mix(in srgb, var(--jade) 16%, transparent), transparent 72%)",
          }}
        />

        {/* Borderless floating stage */}
        <div className="overflow-hidden rounded-[22px] border border-line-2 bg-surface shadow-[0_28px_80px_-28px_rgba(12,28,23,0.2)]">
          {/* Focused mode header bar */}
          <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line bg-surface-2 px-4 py-3 sm:px-6">
            <div className="flex min-w-0 items-center gap-2.5">
              {mode === "thread" ? (
                <>
                  <span className="size-2 shrink-0 rounded-full bg-ok" />
                  <span className="truncate text-body-lg font-semibold text-ink">
                    {zh ? "修复支付回调重复扣款与重试幂等性" : "Fix duplicate webhook charge & retry idempotency"}
                  </span>
                  <span className="hidden items-center gap-1 rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[11px] text-ink-3 sm:inline-flex">
                    <GitBranch className="size-3" aria-hidden="true" />
                    ↳ 2/2
                  </span>
                </>
              ) : (
                <>
                  <span className="size-2 shrink-0 rounded-full bg-brand-400" />
                  <span className="truncate text-body-lg font-semibold text-ink">
                    {zh ? "空间控制台 · payment-api" : "Spatial Console · payment-api"}
                  </span>
                </>
              )}
            </div>

            <div className="flex items-center gap-2">
              {mode === "thread" ? (
                <div className="hidden items-center -space-x-1.5 pr-1 sm:flex">
                  <AgentAvatar who="atlas" size={26} state="done" />
                  <AgentAvatar who="forge" size={26} state="done" />
                  <AgentAvatar
                    who="beacon"
                    size={26}
                    state={decision === "approved" ? "done" : decision === "rejected" ? "idle" : "waiting"}
                  />
                </div>
              ) : null}

              <div
                role="tablist"
                aria-label={zh ? "切换展示视图" : "Switch showcase view"}
                className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface p-0.5"
              >
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "thread"}
                  onClick={() => setMode("thread")}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-tiny font-medium transition-all duration-200",
                    mode === "thread" ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                  )}
                >
                  <MessagesSquare className="size-3" aria-hidden="true" />
                  {zh ? "话题协作" : "Topic Thread"}
                </button>
                <button
                  type="button"
                  role="tab"
                  aria-selected={mode === "console"}
                  onClick={() => setMode("console")}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-tiny font-medium transition-all duration-200",
                    mode === "console" ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:text-ink",
                  )}
                >
                  <LayoutGrid className="size-3" aria-hidden="true" />
                  {zh ? "空间控制台" : "Live Console"}
                </button>
              </div>
            </div>
          </div>

          {/* Focused View 1: Real PodGents Conversation Area (messages + real CodeBlock + live ElevationCard) */}
          {mode === "thread" ? (
            <div className="mx-auto flex max-w-[880px] flex-col gap-3.5 px-4 py-4 sm:px-8 sm:py-5 animate-fade">
              {/* Atlas message with real PodGents CodeBlock */}
              <div className="flex items-start gap-3">
                <AgentAvatar who="atlas" size={32} state="done" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="text-body font-semibold text-ink">Atlas</span>
                    <span className="inline-flex items-center gap-1 rounded-xs bg-surface-3 px-1.5 py-0.5 text-[11px] text-ink-3">
                      <RuntimeLogo tool="claude-code" className="size-3" />
                      Claude Code
                    </span>
                  </div>
                  <p className="m-0 mt-1 text-body leading-[1.65] text-ink-2">
                    {zh
                      ? "已定位并发重试穿透幂等校验问题，补丁改用 PostgreSQL 唯一约束原子占位，单元测试与 -race 通过，已转交 @Forge 压测。"
                      : "Isolated the webhook retry race and patched with an atomic PostgreSQL ON CONFLICT claim. Unit & -race tests pass; handed off to @Forge."}
                  </p>
                  <CodeBlock className="my-2.5">
                    <CodeBlockHeader>
                      <CodeBlockTitle>ledger/webhook_claim.go</CodeBlockTitle>
                    </CodeBlockHeader>
                    <CodeBlockContent>{PATCH_SNIPPET}</CodeBlockContent>
                  </CodeBlock>
                </div>
              </div>

              {/* Forge handoff result */}
              <div className="flex items-start gap-3">
                <AgentAvatar who="forge" size={32} state="done" />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="text-body font-semibold text-ink">Forge</span>
                    <span className="inline-flex items-center gap-1 rounded-xs bg-surface-3 px-1.5 py-0.5 text-[11px] text-ink-3">
                      <RuntimeLogo tool="codex" className="size-3" />
                      Codex
                    </span>
                  </div>
                  <p className="m-0 mt-1 text-body leading-[1.65] text-ink-2">
                    {zh
                      ? "子话题压测完成：500 RPS × 60s 重复入账 0 次（P99 22ms）。镜像已构建，已由 @Beacon 申请单次生产发布权限。"
                      : "Subtopic load check complete: 0 duplicate charges at 500 RPS (P99 22ms). Image built; @Beacon is requesting single-use deploy approval."}
                  </p>
                </div>
              </div>

              {/* Real interactive PodGents ElevationCard component */}
              <div className="flex items-start gap-3">
                <AgentAvatar
                  who="beacon"
                  size={32}
                  state={decision === "approved" ? "done" : decision === "rejected" ? "idle" : "waiting"}
                />
                <div className="min-w-0 flex-1">
                  <div className="mb-2 flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span className="text-body font-semibold text-ink">Beacon</span>
                      <span className="inline-flex items-center gap-1 rounded-xs bg-surface-3 px-1.5 py-0.5 text-[11px] text-ink-3">
                        <RuntimeLogo tool="gemini" className="size-3" />
                        Gemini CLI
                      </span>
                    </div>
                    {decision !== "requested" ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        className="h-6 px-2 text-tiny"
                        onClick={() => {
                          setDecision("requested");
                          setDecidedAt(undefined);
                        }}
                      >
                        <RotateCcw className="size-3" aria-hidden="true" />
                        {zh ? "重播审批" : "Replay"}
                      </Button>
                    ) : null}
                  </div>

                  <ElevationCard
                    operation={operation}
                    agentName="Beacon"
                    decidedByName={zh ? "陈明" : "Alex Chen"}
                    onDecide={handleDecide}
                  />

                  {decision === "approved" ? (
                    <div className="mt-3 flex flex-wrap items-center gap-2 rounded-lg border border-ok-line bg-ok-bg px-3.5 py-2.5 text-small text-ink animate-stage-in">
                      <Check className="size-4 shrink-0 text-ok" aria-hidden="true" />
                      <span>
                        {zh
                          ? "双集群灰度上线完成：cn-hangzhou 2/2 Ready · sg-prod 2/2 Ready（P99 21.4ms）"
                          : "Multi-cluster rollout live: cn-hangzhou 2/2 Ready · sg-prod 2/2 Ready (P99 21.4ms)"}
                      </span>
                    </div>
                  ) : null}
                </div>
              </div>
            </div>
          ) : (
            /* Live Spatial Console overview rendered with real console surfaces and MetricChart */
            <div className="console-desktop-canvas p-4 sm:p-6 animate-fade">
              <div className="console-zone-surface rounded-[18px] p-4 sm:p-5">
                <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
                  <div className="flex items-center gap-2">
                    <Sparkles className="size-4 text-brand-500" aria-hidden="true" />
                    <span className="text-body-lg font-semibold text-ink">
                      {zh ? "支付服务 · 生产运行态" : "Payments · Production"}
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

                <div className="grid gap-4 desk:grid-cols-[0.88fr_1.12fr]">
                  {/* Left curated widget stack */}
                  <div className="flex flex-col gap-3.5">
                    <div className="console-widget-card rounded-xl p-4">
                      <div className="flex items-center justify-between gap-2">
                        <span className="text-body font-semibold text-ink">payment-api</span>
                        <Badge variant="ok" size="sm">
                          {zh ? "4/4 Pod 就绪" : "4/4 Pods Ready"}
                        </Badge>
                      </div>
                      <div className="console-inset-tile mt-3 flex items-center justify-between rounded-lg px-3 py-2 font-mono text-tiny text-ink-2">
                        <span>prod · cn-hangzhou · sg-prod</span>
                        <span className="text-ok">v15</span>
                      </div>
                    </div>

                    <div className="console-widget-card rounded-xl p-4">
                      <div className="flex items-center justify-between gap-2">
                        <div className="flex items-center gap-2.5">
                          <AgentAvatar who="atlas" size={32} state="working" />
                          <div>
                            <div className="text-body font-semibold text-ink">Atlas</div>
                            <div className="flex items-center gap-1.5 text-tiny text-ink-3">
                              <RuntimeLogo tool="claude-code" className="size-3" />
                              <span>claude-opus-4-6 · mac-studio-m4</span>
                            </div>
                          </div>
                        </div>
                        <Badge variant="run" size="sm">
                          {zh ? "执行中" : "Running"}
                        </Badge>
                      </div>
                      <div className="console-inset-tile mt-3 rounded-lg px-3 py-2 text-small text-ink-2">
                        {zh
                          ? "已完成 webhook 幂等补丁，等待双集群流量回归验证。"
                          : "Webhook idempotency patch merged; watching multi-cluster traffic."}
                      </div>
                    </div>

                    <div className="console-widget-card flex items-center justify-between rounded-xl px-4 py-3">
                      <div className="flex items-center gap-2.5">
                        <AgentAvatar who="beacon" size={28} state="done" />
                        <span className="text-body font-medium text-ink">
                          {zh ? "自动巡检值守 · 0 告警" : "Auto-Ops Patrol · 0 alerts"}
                        </span>
                      </div>
                      <span className="font-mono text-tiny text-ok">P99 21.4ms</span>
                    </div>
                  </div>

                  {/* Right real interactive PodGents MetricChart */}
                  <MetricChart
                    title={zh ? "双集群 CPU 实时负载" : "Multi-Cluster CPU Utilization"}
                    series={chartSeries}
                    unit="percent"
                    height={232}
                    className="console-widget-card h-full border-line"
                  />
                </div>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
