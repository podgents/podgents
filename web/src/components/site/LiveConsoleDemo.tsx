import { useEffect, useRef, useState } from "react";
import {
  ArrowUp,
  AtSign,
  Check,
  Copy,
  GitBranch,
  Layers,
  MessageSquare,
  Paperclip,
  Play,
  Plus,
  RefreshCw,
  Rocket,
  Server,
  Sparkles,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { LiveWorkspaceFrame, type LiveDemoSurface } from "@/components/site/LiveWorkspaceChrome";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";

type ConsoleZone = "focus" | "monitoring";

/** Smooth vector SVG ring gauge matching PodGents' Console monitoring widgets. */
function RingGauge({ value, color }: { value: number; color: string }) {
  const r = 46;
  const cx = 62;
  const cy = 62;
  const startAngle = 140;
  const sweep = 260;
  const toRad = (deg: number) => (deg * Math.PI) / 180;
  const arcPath = (start: number, end: number) => {
    const x1 = cx + r * Math.cos(toRad(start));
    const y1 = cy + r * Math.sin(toRad(start));
    const x2 = cx + r * Math.cos(toRad(end));
    const y2 = cy + r * Math.sin(toRad(end));
    const large = end - start > 180 ? 1 : 0;
    return `M ${x1.toFixed(1)} ${y1.toFixed(1)} A ${r} ${r} 0 ${large} 1 ${x2.toFixed(1)} ${y2.toFixed(1)}`;
  };
  const endAngle = startAngle + (sweep * Math.min(100, Math.max(0, value))) / 100;

  return (
    <svg viewBox="0 0 124 114" className="mx-auto h-[112px] w-[124px]" aria-hidden="true">
      <path
        d={arcPath(startAngle, startAngle + sweep)}
        fill="none"
        stroke="var(--surface-3)"
        strokeWidth="9"
        strokeLinecap="round"
      />
      <path
        d={arcPath(startAngle, endAngle)}
        fill="none"
        stroke={color}
        strokeWidth="9"
        strokeLinecap="round"
        className="transition-all duration-700 ease-ease"
      />
      <text
        x={cx}
        y={cy + 6}
        textAnchor="middle"
        className="fill-ink font-sans text-[19px] font-bold tabular-nums"
      >
        {value.toFixed(1)}%
      </text>
      <text x="26" y="106" textAnchor="middle" className="fill-ink-4 font-mono text-[9px]">
        0%
      </text>
      <text x="98" y="106" textAnchor="middle" className="fill-ink-4 font-mono text-[9px]">
        100%
      </text>
    </svg>
  );
}

/** Smooth vector SVG area/line spark chart with crisp axes and gentle live pulse. */
function TelemetryAreaChart({
  seriesA,
  seriesB,
  colorA,
  colorB,
  fillId,
  maxY,
  yLabels,
  showThresholds = false,
}: {
  seriesA: number[];
  seriesB: number[];
  colorA: string;
  colorB: string;
  fillId: string;
  maxY: number;
  yLabels: [string, string, string];
  showThresholds?: boolean;
}) {
  const w = 290;
  const h = 104;
  const pl = 34;
  const pr = 8;
  const pt = 8;
  const pb = 18;
  const plotW = w - pl - pr;
  const plotH = h - pt - pb;

  const toPoints = (vals: number[]) =>
    vals.map((v, idx) => {
      const x = pl + (idx / Math.max(1, vals.length - 1)) * plotW;
      const y = pt + plotH - (Math.min(maxY, Math.max(0, v)) / maxY) * plotH;
      return [x, y] as const;
    });

  const smoothPath = (pts: readonly (readonly [number, number])[]) => {
    if (pts.length === 0) return "";
    const first = pts[0];
    if (!first) return "";
    let d = `M ${first[0].toFixed(1)} ${first[1].toFixed(1)}`;
    for (let i = 1; i < pts.length; i++) {
      const prev = pts[i - 1];
      const curr = pts[i];
      if (!prev || !curr) continue;
      const midX = ((prev[0] + curr[0]) / 2).toFixed(1);
      d += ` C ${midX} ${prev[1].toFixed(1)}, ${midX} ${curr[1].toFixed(1)}, ${curr[0].toFixed(1)} ${curr[1].toFixed(1)}`;
    }
    return d;
  };

  const ptsA = toPoints(seriesA);
  const ptsB = toPoints(seriesB);
  const lineA = smoothPath(ptsA);
  const lineB = smoothPath(ptsB);
  const lastA = ptsA[ptsA.length - 1];
  const firstA = ptsA[0];
  const areaA =
    lineA && lastA && firstA
      ? `${lineA} L ${lastA[0].toFixed(1)} ${(pt + plotH).toFixed(1)} L ${firstA[0].toFixed(1)} ${(pt + plotH).toFixed(1)} Z`
      : "";

  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="h-[108px] w-full" aria-hidden="true">
      <defs>
        <linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={colorA} stopOpacity="0.22" />
          <stop offset="100%" stopColor={colorA} stopOpacity="0.01" />
        </linearGradient>
      </defs>

      {[0, 0.5, 1].map((ratio, idx) => {
        const y = pt + plotH * ratio;
        return (
          <g key={idx}>
            <line x1={pl} y1={y} x2={w - pr} y2={y} stroke="var(--line-soft)" strokeWidth="1" />
            <text x={pl - 5} y={y + 3} textAnchor="end" className="fill-ink-4 font-mono text-[8.5px]">
              {yLabels[idx]}
            </text>
          </g>
        );
      })}

      {showThresholds ? (
        <>
          <line
            x1={pl}
            y1={pt + plotH * 0.16}
            x2={w - pr}
            y2={pt + plotH * 0.16}
            stroke="var(--terra)"
            strokeOpacity="0.45"
            strokeDasharray="3 3"
            strokeWidth="1"
          />
          <line
            x1={pl}
            y1={pt + plotH * 0.34}
            x2={w - pr}
            y2={pt + plotH * 0.34}
            stroke="var(--amber)"
            strokeOpacity="0.55"
            strokeDasharray="3 3"
            strokeWidth="1"
          />
        </>
      ) : null}

      {areaA ? <path d={areaA} fill={`url(#${fillId})`} className="transition-all duration-700" /> : null}
      <path d={lineB} fill="none" stroke={colorB} strokeWidth="1.5" strokeOpacity="0.7" className="transition-all duration-700" />
      <path d={lineA} fill="none" stroke={colorA} strokeWidth="1.8" className="transition-all duration-700" />

      <text x={pl} y={h - 3} className="fill-ink-4 font-mono text-[8.5px]">
        10:32
      </text>
      <text x={pl + plotW * 0.5} y={h - 3} textAnchor="middle" className="fill-ink-4 font-mono text-[8.5px]">
        11:00
      </text>
      <text x={w - pr} y={h - 3} textAnchor="end" className="fill-ink-4 font-mono text-[8.5px]">
        11:30
      </text>
    </svg>
  );
}

/**
 * 1:1 live vector Spatial Console matching PodGents' ConsolePage.
 * Combines live topic cards, interactive app deploy/automation controls, animated SVG telemetry, and floating dock.
 */
export function LiveConsoleDemo({ onSelectNav }: { onSelectNav?: (nav: LiveDemoSurface) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();

  const rootRef = useRef<HTMLDivElement | null>(null);
  const [inView, setInView] = useState(true);
  const [activeZone, setActiveZone] = useState<ConsoleZone>("focus");
  const [tick, setTick] = useState(0);
  const [patrolEnabled, setPatrolEnabled] = useState(true);
  const [deploying, setDeploying] = useState(false);
  const [deployedVer, setDeployedVer] = useState("v16");
  const [draft, setDraft] = useState("");
  const [extraReplies, setExtraReplies] = useState<{ author: string; text: string }[]>([]);

  useEffect(() => {
    const el = rootRef.current;
    if (!el || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        if (entry) setInView(entry.isIntersecting);
      },
      { threshold: 0.1 },
    );
    observer.observe(el);
    return () => observer.disconnect();
  }, []);

  // Gentle telemetry pulse only while the console is visible in the viewport
  useEffect(() => {
    if (reduced || !inView) return;
    const timer = window.setInterval(() => setTick((n) => (n + 1) % 6), 2600);
    return () => window.clearInterval(timer);
  }, [reduced, inView]);

  const cpuSeriesA = [38, 44, 34, 28, 39, 43, 35, 31, 36].map((v, i) => v + Math.sin(tick + i * 0.7) * 3.5);
  const cpuSeriesB = [56, 51, 41, 46, 52, 48, 40, 44, 39].map((v, i) => v + Math.cos(tick + i * 0.6) * 3.2);
  const appSeriesA = [132, 146, 128, 114, 126, 140, 124, 118, 110].map((v, i) => v + Math.sin(tick + i) * 6);
  const appSeriesB = [92, 86, 74, 82, 88, 79, 71, 76, 72].map((v, i) => v + Math.cos(tick + i) * 4);
  const hostCpu = Number((35.0 + Math.sin(tick * 0.9) * 1.8).toFixed(1));
  const clusterCpu = Number((33.1 + Math.sin(tick * 0.7) * 1.4).toFixed(1));
  const clusterMem = Number((49.8 + Math.cos(tick * 0.8) * 1.1).toFixed(1));
  const appCpuM = Math.round(106 + Math.sin(tick) * 5);

  const handleTriggerDeploy = () => {
    if (deploying) return;
    setDeploying(true);
    window.setTimeout(() => {
      setDeployedVer((prev) => (prev === "v16" ? "v17" : "v16"));
      setDeploying(false);
    }, 900);
  };

  const handleSendQuickReply = (event: React.FormEvent) => {
    event.preventDefault();
    const clean = draft.trim();
    if (!clean) return;
    setDraft("");
    setExtraReplies((prev) => [
      ...prev,
      { author: zh ? "陈明" : "Alex", text: clean },
      {
        author: "Beacon",
        text: zh
          ? "收到，已核验双集群 4/4 Pod 就绪且 P99 稳定在 19.6ms。"
          : "Checked—4/4 pods ready across both clusters, P99 steady at 19.6ms.",
      },
    ]);
  };

  return (
    <LiveWorkspaceFrame activeNav="console" showHeader={false} onSelectNav={onSelectNav}>
      <div
        ref={rootRef}
        className="console-desktop-canvas relative flex h-full w-full flex-col overflow-hidden p-3 pb-16 desk:p-4 desk:pb-16"
      >
        <div className="grid min-h-0 flex-1 grid-cols-1 gap-3.5 overflow-hidden lg:grid-cols-[1.68fr_1fr]">
          {/* Zone 1: Focus */}
          <section
            data-active={activeZone === "focus"}
            onClick={() => setActiveZone("focus")}
            className={cn(
              "console-zone-surface console-board-scroll min-h-0 flex-col gap-2.5 overflow-y-auto rounded-[20px] p-3 sm:overflow-hidden",
              activeZone === "focus" ? "flex" : "hidden lg:flex",
            )}
          >
            <div className="flex items-center justify-between gap-2 px-1">
              <div className="flex items-center gap-2">
                <span className="size-2 rounded-pill bg-jade" />
                <span className="text-small font-semibold text-ink">{zh ? "焦点" : "Focus"}</span>
                <span className="font-mono text-tiny text-ink-4">8</span>
              </div>

              <div className="flex items-center gap-1 rounded-pill border border-line bg-surface px-1 py-0.5 text-[11px]">
                <span className="rounded-pill bg-brand-solid px-2 py-0.5 font-medium text-on-brand">
                  {zh ? "全部" : "All"}
                </span>
                <span className="px-2 py-0.5 text-ink-3">{zh ? "我的" : "Mine"}</span>
                <span className="hidden px-2 py-0.5 text-ink-3 sm:inline">{zh ? "活跃" : "Active"}</span>
              </div>
            </div>

            {/* Top cards: live topic thread + two stacked threads */}
            <div className="grid min-h-[290px] flex-none grid-cols-1 gap-2.5 sm:min-h-0 sm:flex-[1.55] sm:grid-cols-[1.12fr_0.88fr]">
              {/* Primary live topic card */}
              <div className="console-widget-card flex min-h-0 flex-col overflow-hidden rounded-[14px] p-3">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <span className="size-2 shrink-0 rounded-pill bg-terra animate-pulse-dot" />
                    <span className="truncate text-body font-semibold text-ink">
                      {zh ? "订单服务华东节点偶发 502" : "Intermittent 502s on cn-east"}
                    </span>
                  </div>
                  <span className="shrink-0 font-mono text-[10.5px] text-ink-4">1/1</span>
                </div>

                <div className="mt-1.5 flex items-center justify-between gap-2 border-b border-line-soft pb-2">
                  <div className="flex items-center gap-1">
                    <span className="flex size-5 items-center justify-center rounded-pill bg-surface-3 text-[10px] font-semibold text-ink-2">
                      {zh ? "陈" : "A"}
                    </span>
                    <AgentMark agentId="ag-beacon" name="Beacon" size={20} showTitle={false} />
                    <AgentMark agentId="ag-atlas" name="Atlas" size={20} expression="working" showTitle={false} />
                    <AgentMark agentId="ag-forge" name="Forge" size={20} expression="working" showTitle={false} />
                  </div>
                  <span className="font-mono text-[10.5px] text-sky">● acme-payments</span>
                </div>

                <div className="console-board-scroll mt-2 flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto pr-0.5 text-[11.5px] leading-[1.55]">
                  <div>
                    <div className="flex items-center gap-1.5">
                      <AgentMark agentId="ag-atlas" name="Atlas" size={18} showTitle={false} />
                      <span className="font-semibold text-ink">Atlas</span>
                      <span className="font-mono text-[10px] text-ink-4">11:25</span>
                    </div>
                    <p className="m-0 mt-1 text-ink-2">
                      {zh
                        ? "根因在 server/pool.go：同步预热拖慢冷启动，已切异步初始化（commit a4d91c7）："
                        : "Root cause in server/pool.go: sync pool warmup slowed boot. Switched to async init (a4d91c7):"}
                    </p>
                    <div className="mt-1.5 overflow-hidden rounded-lg border border-code-line bg-code-bg font-mono text-[10px] leading-[1.5]">
                      <div className="flex items-center justify-between border-b border-code-line bg-code-head px-2.5 py-1 text-[9.5px] text-code-muted">
                        <span>&lt;&gt; diff</span>
                        <Copy className="size-2.5" aria-hidden="true" />
                      </div>
                      <div className="space-y-0.5 px-2.5 py-1.5">
                        <div className="truncate bg-code-del px-1 text-code-del-fg">
                          - if err := pool.Warmup(ctx, cfg.MaxConns); err != nil
                        </div>
                        <div className="truncate bg-code-add px-1 text-jade">
                          + go pool.WarmupAsync(bgCtx, cfg.MaxConns)
                        </div>
                        <div className="truncate bg-code-add px-1 text-jade">
                          + ready.Store(true) // /readyz &lt;12ms
                        </div>
                      </div>
                    </div>
                  </div>

                  <div>
                    <div className="flex items-center gap-1.5">
                      <AgentMark agentId="ag-forge" name="Forge" size={18} showTitle={false} />
                      <span className="font-semibold text-ink">Forge</span>
                      <span className="font-mono text-[10px] text-ink-4">11:29</span>
                    </div>
                    <p className="m-0 mt-1 text-ink-2">
                      {zh
                        ? `500 RPS 回放 0 异常（P99 19.8ms），已滚动发布 ${deployedVer} 至双集群，4/4 Pod 就绪。`
                        : `500 RPS replay 0 errors (P99 19.8ms). Rolled ${deployedVer} to both clusters — 4/4 Pods Ready.`}
                    </p>
                  </div>

                  {extraReplies.map((item, idx) => (
                    <div key={idx} className="animate-fade">
                      <span className="font-semibold text-ink">{item.author}: </span>
                      <span className="text-ink-2">{item.text}</span>
                    </div>
                  ))}
                </div>

                {/* Working inline composer */}
                <form
                  onSubmit={handleSendQuickReply}
                  className="console-inset-tile mt-2 flex items-center gap-1.5 rounded-lg border border-line px-2 py-1"
                >
                  <Paperclip className="size-3 shrink-0 text-ink-4" aria-hidden="true" />
                  <AtSign className="size-3 shrink-0 text-ink-4" aria-hidden="true" />
                  <input
                    value={draft}
                    onChange={(event) => setDraft(event.target.value)}
                    placeholder={zh ? "回复或输入 @ 提及..." : "Reply or @mention..."}
                    className="min-w-0 flex-1 bg-transparent text-[11px] text-ink placeholder:text-ink-4 focus:outline-none"
                  />
                  <button
                    type="submit"
                    aria-label={zh ? "发送消息" : "Send message"}
                    className="flex size-5 shrink-0 items-center justify-center rounded-md text-ink-3 transition-colors hover:bg-brand-solid hover:text-on-brand"
                  >
                    <ArrowUp className="size-3" aria-hidden="true" />
                  </button>
                </form>
              </div>

              {/* Right stacked live topic cards */}
              <div className="hidden min-h-0 flex-col gap-2.5 sm:flex">
                <div className="console-widget-card flex flex-1 flex-col justify-between rounded-[14px] p-3">
                  <div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="flex min-w-0 items-center gap-1.5 text-small font-semibold text-ink">
                        <span className="size-2 shrink-0 rounded-pill bg-terra animate-pulse-dot" />
                        <span className="truncate">{zh ? "账单导出异步签名链接" : "Async billing export links"}</span>
                      </span>
                      <span className="shrink-0 font-mono text-[10px] text-sky">● acme</span>
                    </div>
                    <div className="mt-2 flex items-start gap-1.5 text-[11px] leading-[1.5] text-ink-2">
                      <AgentMark agentId="ag-forge" name="Forge" size={18} showTitle={false} className="mt-0.5 shrink-0" />
                      <p className="m-0 line-clamp-3">
                        {zh
                          ? "已补齐过期令牌与跨租户越权单测，42 项回归全绿，已部署预发 staging · v29。"
                          : "Added expiry & cross-tenant boundary tests. All 42 checks green on staging · v29."}
                      </p>
                    </div>
                  </div>
                  <div className="console-inset-tile mt-2 flex items-center justify-between rounded-lg border border-line px-2 py-1 text-[10.5px] text-ink-4">
                    <span>{zh ? "回复或输入 @ 提及..." : "Reply or @mention..."}</span>
                    <ArrowUp className="size-3" aria-hidden="true" />
                  </div>
                </div>

                <div className="console-widget-card flex flex-1 flex-col justify-between rounded-[14px] p-3">
                  <div>
                    <div className="flex items-center justify-between gap-2">
                      <span className="flex min-w-0 items-center gap-1.5 text-small font-semibold text-ink">
                        <span className="size-2 shrink-0 rounded-pill bg-ok" />
                        <span className="truncate">{zh ? "sg-prod 网关延迟自动巡检" : "sg-prod gateway P99 patrol"}</span>
                      </span>
                      <span className="shrink-0 font-mono text-[10px] text-sky">● acme</span>
                    </div>
                    <div className="mt-2 flex items-start gap-1.5 text-[11px] leading-[1.5] text-ink-2">
                      <AgentMark agentId="ag-beacon" name="Beacon" size={18} showTitle={false} className="mt-0.5 shrink-0" />
                      <p className="m-0 line-clamp-3">
                        {zh
                          ? "观测 5 分钟：sg-prod 网关 P99 回落至 21ms，告警自动解除。"
                          : "Monitored 5m post-rollout: sg-prod gateway P99 settled at 21ms and alert resolved."}
                      </p>
                    </div>
                  </div>
                  <div className="console-inset-tile mt-2 flex items-center justify-between rounded-lg border border-line px-2 py-1 text-[10.5px] text-ink-4">
                    <span>{zh ? "回复或输入 @ 提及..." : "Reply or @mention..."}</span>
                    <ArrowUp className="size-3" aria-hidden="true" />
                  </div>
                </div>
              </div>
            </div>

            {/* Bottom widget row: App + Automation + Agents + Machine */}
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              {/* App card */}
              <div className="console-widget-card flex flex-col justify-between rounded-[14px] p-3">
                <div className="flex items-center gap-2">
                  <span className="flex size-7 items-center justify-center rounded-lg border border-line bg-surface-2 text-brand-500">
                    <Layers className="size-3.5" aria-hidden="true" />
                  </span>
                  <div className="min-w-0">
                    <div className="truncate text-small font-semibold text-ink">payment-api</div>
                    <div className="truncate text-[10.5px] text-ink-3">
                      {zh ? "核心订单与支付网关" : "Core checkout gateway"}
                    </div>
                  </div>
                </div>
                <div className="console-inset-tile mt-2 flex items-center justify-between rounded-lg px-2 py-1.5 font-mono text-[10px] text-ink-3">
                  <span className="inline-flex items-center gap-1 truncate">
                    <GitBranch className="size-3 shrink-0" aria-hidden="true" />
                    main · {deployedVer}
                  </span>
                  <span>:8080</span>
                </div>
                <div className="mt-2 flex items-center justify-between gap-2">
                  <span className="text-[10.5px] text-ink-4">acme-payments</span>
                  <button
                    type="button"
                    onClick={handleTriggerDeploy}
                    className="console-action-pill inline-flex items-center gap-1 rounded-pill px-2.5 py-1 text-[11px] font-medium"
                  >
                    {deploying ? (
                      <RefreshCw className="size-3 animate-spin" aria-hidden="true" />
                    ) : (
                      <Rocket className="size-3" aria-hidden="true" />
                    )}
                    <span>{deploying ? (zh ? "发布中" : "Rolling") : zh ? "发布" : "Deploy"}</span>
                  </button>
                </div>
              </div>

              {/* Automation + Forge */}
              <div className="flex flex-col gap-2.5">
                <div className="console-widget-card flex flex-1 items-center justify-between gap-2 rounded-[14px] px-3 py-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-terra-50 text-terra">
                      <Sparkles className="size-3.5" aria-hidden="true" />
                    </span>
                    <div className="min-w-0">
                      <div className="truncate text-small font-semibold text-ink">
                        {zh ? "多集群夜间延迟巡检" : "Nightly P99 Patrol"}
                      </div>
                      <div className="text-[10.5px] text-ink-3">{zh ? "定时触发 · 03:00" : "Schedule · 03:00"}</div>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <button
                      type="button"
                      role="switch"
                      aria-checked={patrolEnabled}
                      aria-label={zh ? "切换夜间巡检" : "Toggle nightly patrol"}
                      onClick={() => setPatrolEnabled((v) => !v)}
                      className={cn(
                        "relative h-5 w-9 rounded-pill transition-colors",
                        patrolEnabled ? "bg-brand-solid" : "bg-surface-3",
                      )}
                    >
                      <span
                        className={cn(
                          "absolute top-0.5 size-4 rounded-pill bg-surface shadow-xs transition-transform",
                          patrolEnabled ? "left-[18px]" : "left-0.5",
                        )}
                      />
                    </button>
                    <Play className="size-3 text-ink-3" aria-hidden="true" />
                  </div>
                </div>

                <div className="console-widget-card flex flex-1 items-center justify-between gap-2 rounded-[14px] px-3 py-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <AgentMark agentId="ag-forge" name="Forge" size={28} expression="working" showTitle={false} />
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5 text-small font-semibold text-ink">
                        <span>Forge</span>
                        <span className="size-1.5 rounded-pill bg-terra animate-pulse-dot" />
                      </div>
                      <div className="flex items-center gap-1 font-mono text-[10.5px] text-ink-3">
                        <RuntimeLogo tool="codex" className="size-3" />
                        <span className="truncate">gpt-5.3-codex</span>
                      </div>
                    </div>
                  </div>
                  <MessageSquare className="size-3.5 shrink-0 text-ink-3" aria-hidden="true" />
                </div>
              </div>

              {/* Atlas + Machine */}
              <div className="flex flex-col gap-2.5">
                <div className="console-widget-card flex flex-1 items-center justify-between gap-2 rounded-[14px] px-3 py-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <AgentMark agentId="ag-atlas" name="Atlas" size={28} expression="working" showTitle={false} />
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5 text-small font-semibold text-ink">
                        <span>Atlas</span>
                        <span className="size-1.5 rounded-pill bg-terra animate-pulse-dot" />
                      </div>
                      <div className="flex items-center gap-1 font-mono text-[10.5px] text-ink-3">
                        <RuntimeLogo tool="claude-code" className="size-3" />
                        <span className="truncate">claude-opus-4-6</span>
                      </div>
                    </div>
                  </div>
                  <MessageSquare className="size-3.5 shrink-0 text-ink-3" aria-hidden="true" />
                </div>

                <div className="console-widget-card flex flex-1 items-center justify-between gap-2 rounded-[14px] px-3 py-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="flex size-7 shrink-0 items-center justify-center rounded-lg border border-line bg-surface-2 text-ink-2">
                      <Server className="size-3.5" aria-hidden="true" />
                    </span>
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5 text-small font-semibold text-ink">
                        <span className="truncate">mac-studio-m4</span>
                        <span className="size-1.5 rounded-pill bg-ok" />
                      </div>
                      <div className="truncate font-mono text-[10.5px] text-ink-3">darwin/arm64 · v0.1.0</div>
                    </div>
                  </div>
                  <Check className="size-3.5 shrink-0 text-ok" aria-hidden="true" />
                </div>
              </div>
            </div>
          </section>

          {/* Zone 2: Live Monitoring Telemetry (switches visibly on narrow viewports via the dock) */}
          <section
            data-active={activeZone === "monitoring"}
            onClick={() => setActiveZone("monitoring")}
            className={cn(
              "console-zone-surface console-board-scroll min-h-0 flex-col gap-2.5 overflow-y-auto rounded-[20px] p-3 lg:overflow-hidden",
              activeZone === "monitoring" ? "flex" : "hidden lg:flex",
            )}
          >
            <div className="flex items-center gap-2 px-1">
              <span className="size-2 rounded-pill bg-sky" />
              <span className="text-small font-semibold text-ink">{zh ? "监控" : "Monitoring"}</span>
              <span className="font-mono text-tiny text-ink-4">8</span>
            </div>

            {/* Host CPU % area chart */}
            <div className="console-widget-card rounded-[14px] p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-small font-semibold text-ink">
                  <span className="size-1.5 rounded-pill bg-jade" />
                  {zh ? "主机 CPU 使用率" : "Host CPU %"}
                </span>
                <span className="font-mono text-small font-semibold tabular-nums text-ok">
                  {hostCpu.toFixed(1)}%
                </span>
              </div>
              <div className="mt-1 flex items-center gap-3 font-mono text-[10px] text-ink-3">
                <span className="inline-flex items-center gap-1">
                  <span className="size-1.5 rounded-pill bg-chart-1" />
                  mac-studio-m4
                </span>
                <span className="inline-flex items-center gap-1">
                  <span className="size-1.5 rounded-pill bg-jade" />
                  build-linux-02
                </span>
              </div>
              <div className="mt-1">
                <TelemetryAreaChart
                  seriesA={cpuSeriesA}
                  seriesB={cpuSeriesB}
                  colorA="var(--chart-1)"
                  colorB="var(--jade)"
                  fillId="hostCpuFill"
                  maxY={100}
                  yLabels={["100%", "50%", "0%"]}
                  showThresholds
                />
              </div>
            </div>

            {/* Cluster CPU & Memory ring gauges */}
            <div className="grid grid-cols-2 gap-2.5">
              <div className="console-widget-card rounded-[14px] p-3">
                <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-ink">
                  <span className="size-1.5 rounded-pill bg-chart-1" />
                  <span className="truncate">{zh ? "集群 CPU" : "Cluster CPU %"}</span>
                </div>
                <RingGauge value={clusterCpu} color="var(--chart-1)" />
              </div>

              <div className="console-widget-card rounded-[14px] p-3">
                <div className="flex items-center gap-1.5 text-[11.5px] font-semibold text-ink">
                  <span className="size-1.5 rounded-pill bg-sky" />
                  <span className="truncate">{zh ? "集群内存" : "Cluster Mem %"}</span>
                </div>
                <RingGauge value={clusterMem} color="var(--sky)" />
              </div>
            </div>

            {/* App CPU dual curves */}
            <div className="console-widget-card flex-1 rounded-[14px] p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 text-small font-semibold text-ink">
                  <span className="size-1.5 rounded-pill bg-terra" />
                  {zh ? "应用 CPU 用量" : "App CPU"}
                </span>
                <span className="font-mono text-small font-semibold tabular-nums text-ink">{appCpuM} m</span>
              </div>
              <div className="mt-1 flex items-center gap-3 font-mono text-[10px] text-ink-3">
                <span className="inline-flex items-center gap-1">
                  <span className="size-1.5 rounded-pill bg-terra" />
                  payment-api
                </span>
                <span className="inline-flex items-center gap-1">
                  <span className="size-1.5 rounded-pill bg-amber" />
                  billing-api
                </span>
              </div>
              <div className="mt-1">
                <TelemetryAreaChart
                  seriesA={appSeriesA}
                  seriesB={appSeriesB}
                  colorA="var(--terra)"
                  colorB="var(--amber)"
                  fillId="appCpuFill"
                  maxY={180}
                  yLabels={["180m", "90m", "0m"]}
                />
              </div>
            </div>
          </section>
        </div>

        {/* Floating ConsoleDesktopDock matching ConsolePage */}
        <div className="pointer-events-none absolute inset-x-0 bottom-3 z-20 flex justify-center px-3">
          <div className="console-dock-glass pointer-events-auto flex items-center gap-1 rounded-pill px-2 py-1.5 backdrop-blur-md">
            <button
              type="button"
              onClick={() => setActiveZone("focus")}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-tiny font-medium transition-colors",
                activeZone === "focus" ? "bg-brand-solid text-on-brand" : "text-ink-2 hover:bg-surface-3 hover:text-ink",
              )}
            >
              <span className="console-dock-pulse size-1.5 rounded-pill bg-jade" />
              <span>{zh ? "焦点" : "Focus"}</span>
              <span className="font-mono text-[10px] opacity-75">8</span>
            </button>
            <button
              type="button"
              onClick={() => setActiveZone("monitoring")}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-pill px-3 py-1 text-tiny font-medium transition-colors",
                activeZone === "monitoring"
                  ? "bg-brand-solid text-on-brand"
                  : "text-ink-2 hover:bg-surface-3 hover:text-ink",
              )}
            >
              <span className="size-1.5 rounded-pill bg-sky" />
              <span>{zh ? "监控" : "Monitoring"}</span>
              <span className="font-mono text-[10px] opacity-75">8</span>
            </button>
            <span className="hidden items-center gap-1.5 rounded-pill px-2.5 py-1 text-tiny text-ink-3 sm:inline-flex">
              <span className="size-1.5 rounded-pill bg-ok" />
              <span>{zh ? "服务与设施" : "Services & Infra"}</span>
              <span className="font-mono text-[10px]">9</span>
            </span>
            <span className="hidden items-center gap-1.5 rounded-pill px-2.5 py-1 text-tiny text-ink-3 md:inline-flex">
              <span className="size-1.5 rounded-pill bg-terra" />
              <span>{zh ? "运行概览" : "Overview"}</span>
              <span className="font-mono text-[10px]">4</span>
            </span>
            <span className="mx-1 h-3.5 w-px bg-line" aria-hidden="true" />
            <span className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 py-1 text-tiny font-medium text-ink-2">
              <Plus className="size-3" aria-hidden="true" />
              <span className="hidden sm:inline">{zh ? "添加组件" : "Add widget"}</span>
            </span>
          </div>
        </div>
      </div>
    </LiveWorkspaceFrame>
  );
}
