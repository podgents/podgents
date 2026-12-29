import { useMemo } from "react";
import { ArrowUpRight } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { RunPlanView } from "@/components/ai-elements/plan";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import { isActiveRun, type Run } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Directory } from "./directory";
import { buildRunSteps, latestRunPlan } from "./runLogSteps";
import { useRunLog } from "./useRunLog";

function sortRunsNewestFirst(runs: readonly Run[]): Run[] {
  if (runs.length <= 1) return [...runs];
  const timestamp = (run: Run) =>
    run.created_at.replace(/(?:\.(\d+))?Z$/, (_match, fraction: string | undefined) => `.${(fraction ?? "").padEnd(9, "0")}Z`);
  return [...runs].sort((a, b) => timestamp(b).localeCompare(timestamp(a)) || b.id.localeCompare(a.id));
}

/**
 * Selects runs whose live or latest settled execution plan should surface in free mode:
 * all active runs while work is in flight, or the latest substantive settled run when idle
 * (skipped in compact tiled cards to avoid fetching logs for idle cards).
 */
export function selectFreeModePlanRuns(runs: readonly Run[], includeLatestSettled: boolean): Run[] {
  const ordered = sortRunsNewestFirst(runs);
  const active = ordered.filter((run) => isActiveRun(run.state));
  if (active.length > 0) return active;
  if (!includeLatestSettled || ordered.length === 0) return [];
  const latestSubstantive = ordered.find((run) => run.result_outcome !== "no_reply") ?? ordered[0];
  return latestSubstantive ? [latestSubstantive] : [];
}

/**
 * Outer plan dock for free-mode topics.
 *
 * Free mode omits inline RunActivity cards from the message stream so chat reads like a
 * conversation; this dock surfaces runtime plan checklists right above the composer without
 * requiring users to open Run Detail. Renders nothing when no tracked run has emitted a plan.
 */
export function FreeModePlanDock({
  runs,
  directory,
  config,
  onOpenRun,
  compact = false,
  includeLatestSettled = !compact,
  className,
}: {
  runs: readonly Run[]
  directory: Directory
  config?: ClientConfig
  onOpenRun?: (runId: string) => void
  /** Tighter strip layout for tiled TopicCard surfaces. */
  compact?: boolean
  /** Whether to check the most recent settled run when no run is active. */
  includeLatestSettled?: boolean
  className?: string
}) {
  const trackedRuns = useMemo(
    () => selectFreeModePlanRuns(runs, includeLatestSettled),
    [runs, includeLatestSettled],
  );

  if (!config || trackedRuns.length === 0) return null;

  return (
    <div
      data-slot="free-mode-plan-dock"
      data-compact={compact ? "true" : undefined}
      className={cn(
        "empty:hidden",
        compact
          ? "flex flex-none flex-col divide-y divide-line-soft border-t border-line-soft bg-surface-2/60"
          : "flex w-full flex-col gap-1.5 bg-surface px-4 pb-1.5 pt-1 desk:px-6",
        className,
      )}
    >
      {trackedRuns.map((run) => (
        <FreeModeRunPlanRow
          key={run.id}
          run={run}
          directory={directory}
          config={config}
          compact={compact}
          onOpenRun={onOpenRun}
        />
      ))}
    </div>
  );
}

function FreeModeRunPlanRow({
  run,
  directory,
  config,
  compact,
  onOpenRun,
}: {
  run: Run
  directory: Directory
  config: ClientConfig
  compact: boolean
  onOpenRun?: (runId: string) => void
}) {
  const { t } = useI18n();
  const active = isActiveRun(run.state);
  const agent = directory.get("agent", run.agent_id);
  const log = useRunLog({
    config,
    runId: run.id,
    active,
    enabled: true,
    tailLimit: 120,
  });
  const plan = useMemo(() => latestRunPlan(buildRunSteps(log.chunks)), [log.chunks]);

  if (!plan) return null;

  const openAction = onOpenRun ? (
    <button
      type="button"
      data-slot="free-mode-plan-open"
      aria-label={t("chat.run.open")}
      title={t("chat.run.open")}
      onClick={() => onOpenRun(run.id)}
      className="flex size-5 flex-none cursor-pointer items-center justify-center rounded-md text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
    >
      <ArrowUpRight className="size-3" aria-hidden="true" />
    </button>
  ) : null;

  return (
    <RunPlanView
      key={`${run.id}:${active ? "active" : "settled"}`}
      plan={plan}
      active={active}
      defaultOpen={active && !compact}
      variant="embedded"
      leading={<AgentMark agentId={run.agent_id} name={agent.name} avatar={agent.avatar} directModelTool={agent.directModelTool} size={16} />}
      label={agent.name}
      action={openAction}
      listClassName={compact ? "max-h-[120px]" : "max-h-[168px]"}
      className={cn(
        "animate-rise",
        compact
          ? "px-3 py-1.5"
          : "mx-auto w-full max-w-[780px] rounded-2xl border border-line-soft bg-surface-2/60 px-3.5 py-2",
      )}
    />
  );
}
