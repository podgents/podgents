import {
  CheckCircle2,
  ChevronRight,
  CircleSlash,
  Clock,
  Square,
  TriangleAlert,
  XCircle,
} from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { ErrorNotice } from "@/components/ErrorNotice";
import { useNow } from "@/hooks/useNow";
import type { AgentRunFeed } from "@/hooks/useAgentActivity";
import { formatDuration, formatTokens } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import type { StatsRunRow } from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

const ACTIVE_STATES = new Set(["running", "queued", "leased", "waiting"]);

function StateGlyph({ state }: { state: string }) {
  if (state === "running") {
    return (
      <span className="relative grid size-5 place-items-center" aria-hidden="true">
        <span className="absolute size-4 rounded-full bg-terra/15 motion-safe:animate-pulse-soft" />
        <span className="size-2 rounded-full bg-terra" />
      </span>
    );
  }
  if (state === "queued" || state === "leased" || state === "waiting") {
    return <Clock className="ic size-5 text-ink-4" aria-hidden="true" />;
  }
  if (state === "succeeded") return <CheckCircle2 className="ic size-5 text-ok" aria-hidden="true" />;
  if (state === "failed") return <XCircle className="ic size-5 text-err" aria-hidden="true" />;
  if (state === "cancelled") return <CircleSlash className="ic size-5 text-ink-4" aria-hidden="true" />;
  return <TriangleAlert className="ic size-5 text-warn" aria-hidden="true" />;
}

function tokensOf(run: StatsRunRow): string | null {
  const usage = run.usage;
  if (!usage) return null;
  const input = usage.input_including_cache ?? 0;
  const output = usage.output ?? 0;
  const total = input + output;
  if (total <= 0) return null;
  return formatTokens(total);
}

/**
 * Task history of one agent.
 *
 * Rows are the server's run records; the open runs sit on top, each in its own bordered row with
 * live elapsed time, and settled runs follow below a divider.
 * Selecting a row opens its detail; nothing is summarised beyond what the row reports.
 * When work is in flight the header carries one control that stops every open run at once.
 */
export function AgentTaskFeed({
  feed,
  onOpenRun,
  onStopAll,
  stopping = false,
}: {
  feed: AgentRunFeed;
  onOpenRun: (run: StatsRunRow) => void;
  /** Stops every run in the feed that has not settled yet. */
  onStopAll?: () => void;
  /** Set while the stop request is in flight. */
  stopping?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const hasActive = feed.active.length > 0;
  const now = useNow(hasActive);
  const history = feed.items.filter((run) => !ACTIVE_STATES.has(run.state));

  const row = (run: StatsRunRow, active: boolean) => {
    const elapsed =
      run.state === "running"
        ? formatDuration(Math.max(0, now - new Date(run.created_at).getTime()))
        : formatDuration(run.duration_ms);
    const tokens = tokensOf(run);
    const meta = [elapsed !== "—" ? elapsed : null, tokens, run.attempt_count > 1 ? t("agent.studio.tasks.attempts", { count: run.attempt_count }) : null]
      .filter(Boolean)
      .join(" · ");

    return (
      <li key={run.id}>
        <button
          type="button"
          onClick={() => onOpenRun(run)}
          className={cn(
            "group flex w-full items-center gap-3 rounded-lg text-left transition-colors duration-150",
            "hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
            active ? "border border-terra-200 bg-terra-50 px-3 py-2.5 hover:border-terra" : "px-2.5 py-2",
          )}
        >
          <StateGlyph state={run.state} />
          <span className="min-w-0 flex-1">
            <span className="flex min-w-0 items-center gap-2">
              <span className={cn("truncate text-body", active ? "font-semibold text-ink" : "font-medium text-ink-2")}>
                {run.topic_title || t("agent.studio.tasks.untitled")}
              </span>
              {active ? (
                <span className="flex-none text-micro font-medium text-terra-600">{t(`run.state.${run.state}`)}</span>
              ) : null}
            </span>
            {meta ? <span className="mt-0.5 block truncate text-micro text-ink-3">{meta}</span> : null}
          </span>
          <span className="flex-none text-micro text-ink-4">{format.relative(run.created_at)}</span>
          <ChevronRight
            className="ic h-3.5 w-3.5 flex-none text-ink-4 opacity-0 transition-opacity duration-150 group-hover:opacity-100"
            aria-hidden="true"
          />
        </button>
      </li>
    );
  };

  return (
    <section className="overflow-hidden rounded-xl border border-line bg-surface" aria-label={t("agent.studio.tasks.title")}>
      <header className="flex items-center gap-2 border-b border-line-soft px-4 py-3">
        <h2 className="m-0 text-base-lg font-semibold text-ink">{t("agent.studio.tasks.title")}</h2>
        {hasActive ? (
          <span className="inline-flex items-center gap-1.5 rounded-pill bg-terra-100 px-2 py-0.5 text-micro font-medium text-terra-600">
            {t("agent.studio.tasks.live", { count: feed.active.length })}
          </span>
        ) : null}
        {hasActive && onStopAll ? (
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto -mr-1.5 text-ink-3 hover:bg-err-bg hover:text-err"
            disabled={stopping}
            aria-busy={stopping || undefined}
            onClick={onStopAll}
          >
            {stopping ? (
              <MosaicSpinner size={12} />
            ) : (
              <Square className="size-2.5 fill-current" strokeWidth={0} aria-hidden="true" />
            )}
            {t("agent.studio.tasks.stopAll")}
          </Button>
        ) : null}
      </header>

      {feed.failure ? <ErrorNotice failure={feed.failure} onRetry={feed.reload} className="m-3" /> : null}

      {feed.loading ? (
        <div className="grid place-items-center py-10">
          <MosaicSpinner size={22} />
        </div>
      ) : feed.active.length === 0 && history.length === 0 && !feed.failure ? (
        <EmptyState who="ghost" expression="sleepy" size="sm" className="py-8" title={t("agent.studio.tasks.empty.title")} />
      ) : (
        <>
          {feed.active.length > 0 ? (
            <ul className="m-0 flex list-none flex-col gap-2 p-2">{feed.active.map((run) => row(run, true))}</ul>
          ) : null}
          {feed.active.length > 0 && history.length > 0 ? (
            <div className="mx-3 h-px flex-none bg-line-soft" aria-hidden="true" />
          ) : null}
          {history.length > 0 ? (
            <ul className="m-0 flex list-none flex-col p-2">{history.map((run) => row(run, false))}</ul>
          ) : null}
        </>
      )}

      <AutoLoadMore hasMore={feed.hasMore && !feed.loading} loading={feed.loadingMore} onLoadMore={feed.loadMore} />
    </section>
  );
}
