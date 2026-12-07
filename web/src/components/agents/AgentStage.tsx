import { Archive, ArchiveRestore, Bot, Copy, Pause, Play, SlidersHorizontal } from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { AgentMark, ToolBadge } from "@/components/agents/AgentMark";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { GentFigure } from "@/components/gent/GentFigure";
import type { GentAnimation, GentExpression } from "@/components/gent/geometry";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { Button } from "@/components/ui/button";
import { useNow } from "@/hooks/useNow";
import { agentWho } from "@/lib/agentIdentity";
import { agentRuntimeLabel } from "@/components/agents/runtime";
import type { Agent, Machine } from "@/lib/catalog";
import { formatDuration } from "@/lib/conversationFormat";
import { useI18n, type Translate } from "@/lib/i18n";
import { formatStatsCount, formatStatsPercent, formatTokenAmount } from "@/lib/statsFormat";
import type { StatsBucket, StatsOverview } from "@/lib/stats";
import { cn } from "@/lib/cn";

/** One active run as summarised by the run feed: enough to show what the agent is doing right now. */
export interface ActiveTask {
  id: string;
  topicTitle: string;
  state: string;
  since: string;
}

interface StageState {
  expression: GentExpression;
  animation: GentAnimation;
  line: string;
  tone: "ok" | "warn" | "run" | "off";
  /** Real start instant, only while a run is in flight. */
  since?: string;
}

/**
 * The agent's current state, derived from facts only: enablement, reported blockers,
 * machine reachability and the state of its active run. Nothing here guesses progress.
 */
function stageState(agent: Agent, machine: Machine | undefined, active: ActiveTask | undefined, t: Translate): StageState {
  const blocker = agent.runtime?.blockers[0];
  if (!agent.enabled) {
    return { expression: "sleepy", animation: "", line: t("agent.studio.state.disabled"), tone: "off" };
  }
  if (blocker) {
    return { expression: "worried", animation: "", line: t(`agent.blocker.${blocker.reason}`), tone: "warn" };
  }
  const machineState = machine?.daemon_state ?? agent.runtime?.machine_state;
  if (machineState === "offline") {
    return { expression: "worried", animation: "", line: t("agent.studio.state.offline"), tone: "warn" };
  }
  if (active) {
    const topic = active.topicTitle;
    if (active.state === "running") {
      return {
        expression: "working",
        animation: "working",
        line: t("agent.studio.state.running", { topic }),
        tone: "run",
        since: active.since,
      };
    }
    // Presence parity with the animation contract: queued work sways with closed eyes, not a fake "thinking".
    return { expression: "sleepy", animation: "waiting", line: t("agent.studio.state.waiting"), tone: "run" };
  }
  return { expression: "idle", animation: "", line: t("agent.studio.state.idle"), tone: "ok" };
}

function elapsedLabel(from: string, now: number): string {
  const start = new Date(from).getTime();
  if (!Number.isFinite(start)) return "";
  return formatDuration(Math.max(0, now - start));
}

/**
 * The agent's portrait: who it is, what it is doing right now, and what it has done this week.
 *
 * The figure animates only from real state; the numbers come from the stats contract unchanged.
 */
export function AgentStage({
  agent,
  machine,
  active,
  overview,
  statsFailure = false,
  buckets,
  canManage,
  pendingChanges = 0,
  duplicating = false,
  onConfigure,
  onOpenBot,
  onToggleEnabled,
  onToggleArchived,
  onDuplicate,
}: {
  agent: Agent;
  machine?: Machine;
  active?: ActiveTask;
  overview: StatsOverview | null;
  /** Week stats could not be read: say so instead of showing an empty week. */
  statsFailure?: boolean;
  buckets: StatsBucket[];
  canManage: boolean;
  /** Unsaved config edits: shown next to the settings entry so they are not forgotten in the closed drawer. */
  pendingChanges?: number;
  /** Set while the copy request is in flight. */
  duplicating?: boolean;
  onConfigure: () => void;
  /** Navigate to the dedicated Bot workbench when Bot mode is enabled. */
  onOpenBot?: () => void;
  onToggleEnabled: () => void;
  /** Archive a live agent or restore an archived one; both only move it in or out of the list. */
  onToggleArchived: () => void;
  /** Copy the saved configuration into a new agent. */
  onDuplicate: () => void;
}) {
  const { t, locale } = useI18n();
  const state = stageState(agent, machine, active, t);
  const runtimeState = machine?.daemon_state ?? agent.runtime?.machine_state;
  const runtimeLabel = agentRuntimeLabel(agent, machine?.name, t);
  const now = useNow(Boolean(state.since));
  const botEnabled = Boolean(agent.bot?.enabled && !agent.archived_at);
  const showBotEntry = botEnabled && agent.can_use && Boolean(onOpenBot);

  return (
    <section className="relative overflow-hidden rounded-xl border border-line bg-surface" aria-label={agent.name}>
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0 bg-[radial-gradient(90%_120%_at_12%_0%,var(--sage-100),transparent_62%)]"
      />
      <div className="relative flex flex-col gap-4 p-4 desk:flex-row desk:items-center desk:gap-6 desk:p-6">
        <div className="relative flex flex-none items-center gap-4 desk:w-[168px] desk:justify-center">
          <div className="relative">
            {agent.avatar ? (
              <EntityAvatar
                value={agent.avatar}
                name={agent.name}
                size={112}
                fallback={<AgentMark agentId={agent.id} name={agent.name} size={112} />}
              />
            ) : (
              <GentFigure
                who={agentWho(agent.id)}
                expression={state.expression}
                animation={state.animation}
                width={118}
                className="ts-anim-hover"
              />
            )}
          </div>
        </div>

        <div className="min-w-0 flex-1">
          {/* The speech bubble carries the only status line on this page. */}
          <div className="mb-3 inline-flex max-w-full items-start gap-2 rounded-xl rounded-bl-sm border border-line bg-surface px-3 py-1.5 text-mini text-ink-2 shadow-xs">
            <StatusDot tone={state.tone} className="mt-1.5" />
            <span className="line-clamp-2">{state.line}</span>
            {state.since ? (
              <span className="mono flex-none text-micro text-ink-3">{elapsedLabel(state.since, now)}</span>
            ) : null}
          </div>

          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-2">
            <h1 className="m-0 min-w-0 break-words text-heading-sm font-bold tracking-[-0.01em] text-ink desk:text-heading">{agent.name}</h1>
            <span className={cn("rounded-pill px-2 py-0.5 text-micro font-medium", agent.public ? "bg-sage-100 text-brand-500" : "bg-surface-3 text-ink-3")}>
              {t(agent.public ? "agents.public" : "agents.private")}
            </span>
            {botEnabled && agent.bot ? (
              <BotStateBadge state={agent.bot.state} nextWakeAt={agent.bot.next_wake_at} showNextWake={false} />
            ) : null}
            {agent.enabled ? null : (
              <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-micro font-medium text-ink-3">
                {t("agent.status.disabled")}
              </span>
            )}
            {agent.archived_at ? (
              <span className="rounded-pill bg-surface-3 px-2 py-0.5 text-micro font-medium text-ink-3">
                {t("agent.status.archived")}
              </span>
            ) : null}
          </div>

          {agent.description ? <p className="m-0 mt-1 line-clamp-2 text-body text-ink-2">{agent.description}</p> : null}

          <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-2 text-mini text-ink-3">
            <ToolBadge tool={agent.tool} />
            <span className="mono truncate">{agent.model || t("agent.meta.defaultModel")}</span>
            {agent.runtime_kind !== "official" && (machine?.id || agent.machine_id) ? (
              <EntityLink
                kind="machine"
                id={machine?.id ?? agent.machine_id}
                name={runtimeLabel}
                variant="inline"
                className="gap-1.5 text-ink-3"
                icon={<StatusDot tone={runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn"} />}
              />
            ) : (
              <span className="inline-flex min-w-0 items-center gap-1.5">
                <StatusDot tone={runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn"} />
                <span className="truncate">{runtimeLabel}</span>
              </span>
            )}
            {agent.runtime_pool && agent.runtime_pool.slots.length > 1 ? (
              <span className="rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-micro text-ink-2 ring-1 ring-line-soft">
                {t("agent.pool.backupBadge", { count: agent.runtime_pool.slots.length - 1 })}
              </span>
            ) : null}
            {agent.runtime?.blockers.length ? (
              <span className="text-warn">{t(`agent.blocker.${agent.runtime?.blockers[0]?.reason}`)}</span>
            ) : null}
          </div>
        </div>

        {canManage || showBotEntry ? (
          <div className="flex w-full flex-none flex-wrap items-center gap-2 self-start desk:w-auto desk:self-center">
            {showBotEntry && onOpenBot ? (
              <Button variant="primary" onClick={onOpenBot}>
                <Bot className="ic" aria-hidden="true" />
                {t("bot.openWorkbenchFull")}
              </Button>
            ) : null}
            {canManage && pendingChanges > 0 ? (
              <button
                type="button"
                onClick={onConfigure}
                className="inline-flex h-8 items-center gap-1.5 rounded-pill border border-warn-line bg-warn-bg px-2.5 text-micro font-medium text-warn transition-colors duration-150 hover:border-amber focus-visible:outline-none focus-visible:shadow-ring"
              >
                {t("agent.studio.pending", { count: pendingChanges })}
              </button>
            ) : null}
            {canManage ? (
              <>
                <Button onClick={onConfigure}>
                  <SlidersHorizontal className="ic" aria-hidden="true" />
                  {t("agent.studio.configure")}
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("common.duplicate")}
                  title={t("common.duplicate")}
                  onClick={onDuplicate}
                  disabled={duplicating}
                >
                  <Copy className="ic" aria-hidden="true" />
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t(agent.enabled ? "agent.action.disable" : "agent.action.enable")}
                  title={t(agent.enabled ? "agent.action.disable" : "agent.action.enable")}
                  onClick={onToggleEnabled}
                >
                  {agent.enabled ? <Pause className="ic" aria-hidden="true" /> : <Play className="ic" aria-hidden="true" />}
                </Button>
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t(agent.archived_at ? "agent.action.restore" : "agent.action.archive")}
                  title={t(agent.archived_at ? "agent.action.restore" : "agent.action.archive")}
                  onClick={onToggleArchived}
                >
                  {agent.archived_at ? <ArchiveRestore className="ic" aria-hidden="true" /> : <Archive className="ic" aria-hidden="true" />}
                </Button>
              </>
            ) : null}
          </div>
        ) : null}
      </div>

      <div className="relative flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-line-soft px-5 py-3">
        {statsFailure ? (
          <span className="text-mini text-ink-3">{t("agent.studio.vitals.unavailable")}</span>
        ) : overview ? (
          overview.runs.total > 0 ? (
            <>
              <span className="text-micro font-medium uppercase tracking-wide text-ink-4">{t("agent.studio.vitals.window")}</span>
              <Metric value={formatStatsCount(overview.runs.total, locale)} label={t("agent.studio.vitals.runs")} />
              <Metric value={formatStatsPercent(overview.runs.success_rate, locale, 0)} label={t("agent.studio.vitals.success")} />
              <Metric value={formatDuration(overview.runs.run_ms.ms)} label={t("agent.studio.vitals.duration")} />
              <Metric value={formatTokenAmount(overview.runs.tokens.total, locale)} label={t("agent.studio.vitals.tokens")} />
              <RunSparkline buckets={buckets} className="ml-auto" />
            </>
          ) : (
            <span className="text-mini text-ink-3">{t("agent.studio.vitals.empty")}</span>
          )
        ) : (
          <span className="text-mini text-ink-4">{t("agent.studio.vitals.window")}</span>
        )}
      </div>
    </section>
  );
}

function Metric({ value, label }: { value: string; label: string }) {
  return (
    <span className="inline-flex items-baseline gap-1.5">
      <b className="text-body-lg font-semibold tabular-nums text-ink">{value}</b>
      <span className="text-micro text-ink-3">{label}</span>
    </span>
  );
}

/** Runs per day of the current window: real bucket values, no smoothing or interpolation. */
function RunSparkline({ buckets, className }: { buckets: StatsBucket[]; className?: string }) {
  if (buckets.length === 0) return null;
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.runs));

  return (
    <span className={cn("inline-flex h-6 flex-none items-end gap-[3px]", className)} aria-hidden="true">
      {buckets.map((bucket) => (
        <span key={bucket.start} className="relative flex h-full w-[5px] items-end rounded-[2px] bg-sunken" title={`${bucket.label}: ${bucket.runs}`}>
          <span
            className="w-full rounded-[2px] bg-sage motion-safe:animate-grow-w"
            style={{ height: `${bucket.runs === 0 ? 0 : Math.max(12, (bucket.runs / peak) * 100)}%` }}
          />
        </span>
      ))}
    </span>
  );
}
