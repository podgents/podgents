import { useEffect, useState } from "react";
import {
  Activity,
  Bell,
  Boxes,
  Check,
  ChevronDown,
  ChevronRight,
  Clock,
  FileText,
  Folder,
  GitBranch,
  Globe,
  Layers,
  MessageSquare,
  Play,
  RefreshCw,
  Rocket,
  RotateCcw,
  Shield,
  Sliders,
  Sparkles,
  X,
  Zap,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { LiveWorkspaceFrame, type LiveDemoSurface } from "@/components/site/LiveWorkspaceChrome";
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/ui/timeline";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

interface ReleaseItem {
  id: string;
  version: string;
  sha: string;
  message: string;
  author: string;
  time: string;
  clusters: string[];
}

/**
 * 1:1 live vector App Delivery view matching PodGents' AppDetailPage / DeployModule.
 * Supports expanding multi-cluster targets, triggering a rolling deploy, and atomic rollback.
 */
export function LiveDeliveryDemo({ onSelectNav }: { onSelectNav?: (nav: LiveDemoSurface) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  const [releases, setReleases] = useState<ReleaseItem[]>([
    {
      id: "rel-16",
      version: "v16",
      sha: "a4d91c7",
      message: "fix(pool): switch db pool warmup to async init",
      author: "Atlas",
      time: zh ? "3分钟前" : "3 minutes ago",
      clusters: ["cn-hangzhou", "sg-prod"],
    },
    {
      id: "rel-15",
      version: "v15",
      sha: "82e10f3",
      message: "perf(pool): warm up db connections on boot",
      author: "Atlas",
      time: zh ? "45分钟前" : "45 minutes ago",
      clusters: ["cn-hangzhou", "sg-prod"],
    },
    {
      id: "rel-14",
      version: "v14",
      sha: "5b209e1",
      message: "feat(webhook): add idempotency guard for retries",
      author: "Forge",
      time: zh ? "24小时前" : "24 hours ago",
      clusters: ["cn-hangzhou", "sg-prod"],
    },
  ]);
  const [activeId, setActiveId] = useState("rel-16");
  const [expandedId, setExpandedId] = useState<string | null>("rel-16");
  const [deploying, setDeploying] = useState(false);
  const [nextVer, setNextVer] = useState(17);

  const activeRelease = releases.find((item) => item.id === activeId) ?? releases[0];

  const handleDeploy = () => {
    if (deploying) return;
    setDeploying(true);
    const verNum = nextVer;
    setNextVer((n) => n + 1);
    window.setTimeout(() => {
      const nextId = `rel-${verNum}`;
      const nextItem: ReleaseItem = {
        id: nextId,
        version: `v${verNum}`,
        sha: `d8e4${verNum}f`,
        message: "chore(pool): tune idle connection lifetime for sg-prod",
        author: "Beacon",
        time: zh ? "刚刚" : "just now",
        clusters: ["cn-hangzhou", "sg-prod"],
      };
      setReleases((prev) => [nextItem, ...prev.slice(0, 3)]);
      setActiveId(nextId);
      setExpandedId(nextId);
      setDeploying(false);
    }, 850);
  };

  const handleRollback = (targetId: string) => {
    setActiveId(targetId);
    setExpandedId(targetId);
  };

  const subtabs = [
    { id: "deploy", icon: <Rocket className="size-3.5" />, label: zh ? "发布" : "Deploy", active: true },
    { id: "deployment", icon: <Layers className="size-3.5" />, label: zh ? "部署" : "Deployment", active: false },
    { id: "config", icon: <Sliders className="size-3.5" />, label: zh ? "配置" : "Config", active: false },
    { id: "logs", icon: <FileText className="size-3.5" />, label: zh ? "日志" : "Logs", active: false },
    { id: "ingress", icon: <Globe className="size-3.5" />, label: zh ? "接入" : "Ingress", active: false },
    { id: "monitoring", icon: <Activity className="size-3.5" />, label: zh ? "监控" : "Monitoring", active: false },
    { id: "alerts", icon: <Bell className="size-3.5" />, label: zh ? "告警" : "Alerts", active: false },
  ];

  return (
    <LiveWorkspaceFrame
      activeNav="apps"
      crumbs={["acme-core", zh ? "应用" : "Apps", "payment-api"]}
      onSelectNav={onSelectNav}
    >
      <div className="console-board-scroll flex h-full flex-col gap-4 overflow-y-auto p-5">
        {/* App header card matching AppDetailPage */}
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-[16px] border border-line bg-surface px-4 py-3.5">
          <div className="flex min-w-0 flex-wrap items-center gap-2.5">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-xl border border-line bg-surface-2 text-brand-500">
              <Boxes className="size-4.5" aria-hidden="true" />
            </span>
            <span className="text-title font-bold text-ink">payment-api</span>
            <span className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-0.5 font-mono text-[11px] text-ink-3">
              <GitBranch className="size-3" aria-hidden="true" />
              github.com/acme/payment-api <strong className="text-ink">main</strong>
            </span>
            <span className="hidden items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 py-0.5 text-[11px] text-ink-3 sm:inline-flex">
              <Folder className="size-3" aria-hidden="true" />
              acme-payments
            </span>
          </div>

          <div className="flex items-center gap-2">
            <span className="inline-flex items-center gap-1.5 rounded-pill border border-ok-line bg-ok-bg px-2.5 py-1 text-tiny font-medium text-ink">
              <AgentMark agentId="ag-beacon" name="Beacon" size={18} showTitle={false} />
              <span>Beacon</span>
              <span className="size-1.5 rounded-pill bg-ok" />
            </span>
            <span className="hidden items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 py-1 text-tiny text-ink-2 sm:inline-flex">
              <Bell className="size-3" aria-hidden="true" />
              {zh ? "订阅告警" : "Subscribe Alerts"}
            </span>
            <span className="inline-flex items-center gap-1.5 rounded-lg border border-line bg-surface-2 px-2.5 py-1 font-mono text-tiny font-semibold text-ink">
              <Layers className="size-3 text-ink-3" aria-hidden="true" />
              prod
            </span>
          </div>
        </div>

        {/* Underline subtabs */}
        <div className="flex items-center gap-4 overflow-x-auto border-b border-line px-1">
          {subtabs.map((tab) => (
            <span
              key={tab.id}
              className={cn(
                "inline-flex shrink-0 items-center gap-1.5 border-b-2 pb-2.5 text-small font-medium",
                tab.active ? "border-terra text-ink" : "border-transparent text-ink-3",
              )}
            >
              {tab.icon}
              <span>{tab.label}</span>
            </span>
          ))}
        </div>

        {/* Active deployment banner */}
        {activeRelease ? (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-[14px] border border-line bg-surface px-4 py-3.5">
            <div className="flex min-w-0 items-start gap-2.5">
              <span
                className={cn(
                  "mt-1.5 size-2 shrink-0 rounded-pill",
                  deploying ? "bg-terra animate-pulse-dot" : "bg-ok",
                )}
              />
              <div className="min-w-0">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate text-body-lg font-semibold text-ink">{activeRelease.message}</span>
                  <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[11px] text-ink-2">
                    {zh ? "主干发布 · main" : "Trunk · main"}
                  </span>
                  <span className="rounded-pill bg-ok-bg px-2 py-0.5 font-mono text-[11px] font-semibold text-ok">
                    4/4
                  </span>
                </div>
                <div className="mt-1 text-tiny text-ink-3">
                  {activeRelease.author} · {activeRelease.time} · {activeRelease.version}
                </div>
              </div>
            </div>

            <button
              type="button"
              onClick={handleDeploy}
              disabled={deploying}
              className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-lg bg-brand-solid px-4 text-small font-medium text-on-brand transition-opacity hover:opacity-90 disabled:opacity-60"
            >
              {deploying ? (
                <RefreshCw className="size-3.5 animate-spin" aria-hidden="true" />
              ) : (
                <Rocket className="size-3.5" aria-hidden="true" />
              )}
              <span>{deploying ? (zh ? "滚动发布中..." : "Deploying...") : zh ? "发布" : "Deploy"}</span>
            </button>
          </div>
        ) : null}

        {/* Deploy history card */}
        <div className="shrink-0 overflow-hidden rounded-[16px] border border-line bg-surface">
          <div className="border-b border-line-soft px-4 py-3 text-body font-semibold text-ink">
            {zh ? "发布记录" : "Deploy history"}
          </div>
          <div className="divide-y divide-line-soft">
            {releases.map((rel) => {
              const isCurrent = rel.id === activeId;
              const isExpanded = rel.id === expandedId;
              return (
                <div key={rel.id} className="px-4 py-3 transition-colors hover:bg-surface-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <button
                      type="button"
                      onClick={() => setExpandedId(isExpanded ? null : rel.id)}
                      className="flex min-w-0 flex-1 items-start gap-2.5 text-left"
                    >
                      <span className="mt-1.5 size-2 shrink-0 rounded-pill bg-ok" />
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="truncate text-body font-semibold text-ink">{rel.message}</span>
                          <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[10.5px] text-ink-3">
                            {zh ? "主干发布 · main" : "Trunk · main"}
                          </span>
                          <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-[10.5px] text-ink-2">
                            {rel.sha}
                          </span>
                        </div>
                        <div className="mt-0.5 text-tiny text-ink-3">
                          {rel.author} · {rel.time}
                        </div>
                      </div>
                    </button>

                    <div className="flex shrink-0 items-center gap-2">
                      <span className="rounded-pill bg-ok-bg px-2.5 py-0.5 text-tiny font-medium text-ok">
                        {zh ? "成功" : "Succeeded"}
                      </span>
                      {!isCurrent ? (
                        <button
                          type="button"
                          onClick={() => handleRollback(rel.id)}
                          className="inline-flex items-center gap-1 rounded-lg border border-line bg-surface-2 px-2.5 py-1 text-tiny font-medium text-ink-2 transition-colors hover:border-brand-400 hover:text-ink"
                        >
                          <RotateCcw className="size-3" aria-hidden="true" />
                          <span>{zh ? "回滚到此版本" : "Rollback here"}</span>
                        </button>
                      ) : null}
                      <button
                        type="button"
                        onClick={() => setExpandedId(isExpanded ? null : rel.id)}
                        aria-label={zh ? "展开集群状态" : "Toggle cluster targets"}
                        className="text-ink-3 hover:text-ink"
                      >
                        {isExpanded ? (
                          <ChevronDown className="size-4" aria-hidden="true" />
                        ) : (
                          <ChevronRight className="size-4" aria-hidden="true" />
                        )}
                      </button>
                    </div>
                  </div>

                  {isExpanded ? (
                    <div className="mt-2.5 flex flex-wrap items-center gap-2 pl-4.5 animate-fade">
                      {rel.clusters.map((cluster) => (
                        <span
                          key={cluster}
                          className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-3 py-1 font-mono text-[11px] text-ink"
                        >
                          <span className="size-1.5 rounded-pill bg-ok" />
                          <span>{cluster}</span>
                          <span className="text-ink-4">2/2 Ready</span>
                        </span>
                      ))}
                      <span className="inline-flex items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 py-1 font-mono text-[10.5px] text-ink-3">
                        <Shield className="size-3 text-jade" aria-hidden="true" />
                        AES-256 Snapshot
                      </span>
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        </div>
      </div>
    </LiveWorkspaceFrame>
  );
}

/**
 * 1:1 live vector 24/7 Auto-Ops console matching PodGents' MonitoringPage (Auto-Ops tab) + OpsIncidentDrawer.
 * Features an animated step-by-step autonomous incident remediation replay.
 */
export function LiveAutoOpsDemo({ onSelectNav }: { onSelectNav?: (nav: LiveDemoSurface) => void }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";

  const [drawerOpen, setDrawerOpen] = useState(true);
  const [stepCount, setStepCount] = useState(3);
  const [replaying, setReplaying] = useState(false);

  const actions = [
    {
      id: "act-1",
      label: zh ? "查看实例日志" : "View instance logs",
      target: "payment-api",
      ms: "210ms",
      time: zh ? "35分钟前" : "35m ago",
    },
    {
      id: "act-2",
      label: zh ? "应用加密配置快照 max_conns=64 并滚动发布" : "Save AES-256 config (max_conns=64) & rollout",
      target: "payment-api",
      ms: "1480ms",
      time: zh ? "34分钟前" : "34m ago",
    },
    {
      id: "act-3",
      label: zh ? "回归校验双集群网关 P99 回落至 21ms" : "Verify dual-cluster gateway P99 settled at 21ms",
      target: "payment-api",
      ms: "180ms",
      time: zh ? "32分钟前" : "32m ago",
    },
  ];

  useEffect(() => {
    if (!replaying) return;
    if (stepCount >= actions.length) {
      setReplaying(false);
      return;
    }
    const timer = window.setTimeout(() => setStepCount((n) => n + 1), 650);
    return () => window.clearTimeout(timer);
  }, [replaying, stepCount, actions.length]);

  const triggerReplay = () => {
    setDrawerOpen(true);
    setStepCount(1);
    setReplaying(true);
  };

  return (
    <LiveWorkspaceFrame
      activeNav="monitoring"
      crumbs={["acme-core", zh ? "监控" : "Monitoring"]}
      onSelectNav={onSelectNav}
    >
      <div className="relative flex h-full overflow-hidden">
        {/* Main AutoOps overview surface */}
        <div className="flex min-w-0 flex-1 flex-col gap-4 overflow-y-auto p-5">
          {/* Underline tabs matching MonitoringPage */}
          <div className="flex items-center gap-5 overflow-x-auto border-b border-line px-1 text-small">
            {[
              { id: "overview", label: zh ? "概览" : "Overview", active: false },
              { id: "alerts", label: zh ? "告警" : "Alerts", active: false },
              { id: "ops", label: zh ? "自动运维" : "Auto-Ops", active: true },
              { id: "dashboards", label: zh ? "表盘" : "Dashboards", active: false },
              { id: "collectors", label: zh ? "采集配置" : "Collectors", active: false },
              { id: "metrics", label: zh ? "指标" : "Metrics", active: false },
            ].map((tab) => (
              <span
                key={tab.id}
                className={cn(
                  "shrink-0 border-b-2 pb-2.5 font-medium",
                  tab.active ? "border-terra text-ink" : "border-transparent text-ink-3",
                )}
              >
                {tab.label}
              </span>
            ))}
          </div>

          {/* 4 KPI cards */}
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            {[
              { label: zh ? "托管对象" : "Guarded objects", value: "12", tone: "text-ink" },
              { label: zh ? "进行中处置" : "Active incidents", value: "0", tone: "text-ink" },
              { label: zh ? "24h 已完成" : "Resolved (24h)", value: "9", tone: "text-ok" },
              { label: zh ? "24h 自动操作" : "Actions (24h)", value: "34", tone: "text-brand-500" },
            ].map((kpi) => (
              <div key={kpi.label} className="rounded-[14px] border border-line bg-surface px-4 py-3">
                <div className="text-tiny text-ink-3">{kpi.label}</div>
                <div className={cn("mt-1 font-mono text-[22px] font-bold tabular-nums", kpi.tone)}>
                  {kpi.value}
                </div>
              </div>
            ))}
          </div>

          {/* On-duty agents */}
          <div className="flex flex-wrap gap-2.5">
            {[
              { id: "ag-beacon", name: "Beacon", guarded: 8, actionsCount: 24 },
              { id: "ag-atlas", name: "Atlas", guarded: 4, actionsCount: 10 },
            ].map((agent) => (
              <div
                key={agent.id}
                className="flex items-center gap-2.5 rounded-[14px] border border-line bg-surface px-3.5 py-2.5"
              >
                <AgentMark agentId={agent.id} name={agent.name} size={30} showTitle={false} />
                <div>
                  <div className="flex items-center gap-1.5 text-small font-semibold text-ink">
                    <span>{agent.name}</span>
                    <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
                      {zh ? "值守中" : "Guarding"}
                    </span>
                  </div>
                  <div className="mt-0.5 text-[11px] text-ink-3">
                    {zh
                      ? `${agent.guarded} 个对象 · ${agent.actionsCount} 次操作`
                      : `${agent.guarded} guarded · ${agent.actionsCount} actions`}
                  </div>
                </div>
              </div>
            ))}
          </div>

          {/* Incident rows */}
          <div className="flex flex-col gap-2">
            <button
              type="button"
              onClick={() => setDrawerOpen(true)}
              className="flex items-center justify-between gap-3 rounded-[14px] border border-line bg-surface px-4 py-3 text-left transition-colors hover:border-brand-400"
            >
              <div className="flex min-w-0 items-center gap-3">
                <AgentMark agentId="ag-beacon" name="Beacon" size={28} showTitle={false} />
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="truncate text-body font-semibold text-ink">
                      {zh
                        ? "sg-prod 网关 P99 延迟飙升至 96ms 自动处置"
                        : "Auto-healed sg-prod gateway P99 spike (96ms)"}
                    </span>
                    <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
                      {zh ? "已完成" : "Completed"}
                    </span>
                    <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-[10.5px] text-ink-3">
                      {zh ? "应用" : "App"}
                    </span>
                  </div>
                  <div className="mt-0.5 flex items-center gap-2 text-tiny text-ink-3">
                    <span>Beacon</span>
                    <span>·</span>
                    <span className="inline-flex items-center gap-1 text-terra">
                      <Zap className="size-3" aria-hidden="true" />
                      {zh ? "3 次操作" : "3 actions"}
                    </span>
                    <span>·</span>
                    <span>{zh ? "35分钟前" : "35m ago"}</span>
                  </div>
                </div>
              </div>
              <ChevronRight className="size-4 shrink-0 text-ink-3" aria-hidden="true" />
            </button>

            <div className="flex items-center justify-between gap-3 rounded-[14px] border border-line bg-surface px-4 py-3">
              <div className="flex min-w-0 items-center gap-3">
                <AgentMark agentId="ag-beacon" name="Beacon" size={28} showTitle={false} />
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="truncate text-body font-semibold text-ink">
                      {zh
                        ? "华东集群例行巡检：4/4 节点健康，0 异常容器"
                        : "Routine cn-hangzhou patrol: 4/4 nodes healthy"}
                    </span>
                    <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
                      {zh ? "已完成" : "Completed"}
                    </span>
                  </div>
                  <div className="mt-0.5 text-tiny text-ink-3">
                    Beacon · {zh ? "2 次操作 · 2小时前" : "2 actions · 2h ago"}
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        {/* Slide-over OpsIncidentDrawer */}
        {drawerOpen ? (
          <aside className="flex w-full max-w-[460px] flex-none flex-col border-l border-line bg-surface shadow-lg animate-stage-in sm:w-[440px]">
            <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-3">
              <span className="truncate text-small font-semibold text-ink">
                {zh ? "应用 · payment-api / P99 自动处置" : "App · payment-api / Gateway P99 spike"}
              </span>
              <div className="flex items-center gap-1.5">
                <button
                  type="button"
                  onClick={triggerReplay}
                  className="inline-flex h-7 items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 text-[11px] font-medium text-ink-2 transition-colors hover:border-brand-400 hover:text-ink"
                >
                  <Play className="size-3 text-brand-500" aria-hidden="true" />
                  <span>{zh ? "重播处置" : "Replay"}</span>
                </button>
                <button
                  type="button"
                  onClick={() => setDrawerOpen(false)}
                  aria-label={zh ? "关闭处置抽屉" : "Close incident drawer"}
                  className="flex size-7 items-center justify-center rounded-pill border border-line text-ink-3 hover:text-ink"
                >
                  <X className="size-3.5" aria-hidden="true" />
                </button>
              </div>
            </div>

            <div className="console-board-scroll flex flex-1 flex-col gap-3.5 overflow-y-auto p-4">
              {/* Beacon summary card */}
              <div className="rounded-[14px] border border-ok-line bg-surface-2 p-3.5">
                <div className="flex items-center gap-3">
                  <AgentMark
                    agentId="ag-beacon"
                    name="Beacon"
                    size={38}
                    expression={replaying ? "working" : "happy"}
                    showTitle={false}
                  />
                  <div>
                    <div className="flex items-center gap-1.5 text-body font-semibold text-ink">
                      <span>Beacon</span>
                      <span className="rounded-pill bg-ok-bg px-2 py-0.5 text-[10.5px] font-medium text-ok">
                        {replaying ? (zh ? "自动处置中" : "Remediating") : zh ? "已完成" : "Completed"}
                      </span>
                      <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-[10.5px] text-ink-3">
                        {zh ? "告警触发" : "Alert"}
                      </span>
                    </div>
                    <div className="mt-1 flex items-center gap-2.5 text-tiny text-ink-3">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="size-3" aria-hidden="true" />
                        {zh ? "35分钟前" : "35m ago"}
                      </span>
                      <span className="inline-flex items-center gap-1 text-terra">
                        <Zap className="size-3" aria-hidden="true" />
                        {zh ? `${stepCount} 次操作` : `${stepCount} actions`}
                      </span>
                    </div>
                  </div>
                </div>

                <div className="mt-3 flex items-center gap-2">
                  <span className="inline-flex h-7 items-center gap-1.5 rounded-lg bg-brand-solid px-3 text-tiny font-medium text-on-brand">
                    <MessageSquare className="size-3" aria-hidden="true" />
                    {zh ? "查看完整过程" : "Full transcript"}
                  </span>
                  <span className="inline-flex h-7 items-center rounded-lg border border-line bg-surface px-3 font-mono text-tiny text-ink-2">
                    payment-api
                  </span>
                </div>
              </div>

              {/* Diagnosis card */}
              <div className="rounded-[14px] border border-line bg-surface p-3.5">
                <div className="flex items-center gap-1.5 text-tiny font-medium text-ink-3">
                  <Sparkles className="size-3 text-brand-500" aria-hidden="true" />
                  <span>{zh ? "诊断与处置结论" : "Diagnosis & resolution"}</span>
                </div>
                <p className="m-0 mt-1.5 text-small leading-[1.6] text-ink">
                  {zh
                    ? "已通过加密配置快照将 max_conns 调整至 64 并滚动生效，P99 回落至 21ms。"
                    : "Saved encrypted config snapshot (max_conns=64) and rolled out; P99 settled at 21ms."}
                </p>
              </div>

              {/* Executed actions timeline */}
              <div className="flex flex-none flex-col gap-2">
                <div className="flex items-center justify-between text-small font-semibold text-ink">
                  <span>{zh ? "执行操作明细" : "Executed actions"}</span>
                  <span className="font-mono text-tiny text-ink-4">{stepCount}</span>
                </div>

                <div className="rounded-xl border border-line bg-surface px-3.5 py-1">
                  <Timeline defaultValue={0}>
                    {actions.slice(0, stepCount).map((act, index) => (
                      <TimelineItem
                        key={act.id}
                        step={index + 1}
                        className="animate-step-reveal border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5"
                      >
                        <TimelineHeader>
                          <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.5rem)] group-data-[orientation=vertical]/timeline:translate-y-5.5" />
                          <TimelineIndicator className="flex size-5 items-center justify-center border border-ok-line bg-ok-bg/85 text-ok [&_svg]:size-[11px] [&_svg]:stroke-[2.2] group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px]">
                            <Check aria-hidden="true" />
                          </TimelineIndicator>
                          <div className="flex items-baseline justify-between gap-2">
                            <TimelineTitle className="min-w-0 truncate">{act.label}</TimelineTitle>
                            <span className="flex flex-none items-center gap-1.5 text-[10.5px] tabular-nums">
                              <span className="font-mono text-ink-3">{act.ms}</span>
                              <TimelineDate className="mb-0 inline text-[10.5px] font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto">
                                {act.time}
                              </TimelineDate>
                            </span>
                          </div>
                        </TimelineHeader>
                        <TimelineContent className="flex flex-wrap items-center gap-x-1.5 text-[10.5px] text-ink-4">
                          <span className="truncate font-mono text-ink-3">{act.target}</span>
                          <span aria-hidden="true">·</span>
                          <span>{zh ? "自动执行" : "Autonomous"}</span>
                        </TimelineContent>
                      </TimelineItem>
                    ))}
                  </Timeline>
                </div>
              </div>
            </div>
          </aside>
        ) : null}
      </div>
    </LiveWorkspaceFrame>
  );
}
