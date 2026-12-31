import type { ReactNode } from "react";
import { Check, ChevronRight, CircleStop, Clock, MessageSquareOff, TriangleAlert } from "lucide-react";
import { AgentMark } from "@/components/agents/AgentMark";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import type { TopicRunHistory as History } from "@/hooks/useTopicRunHistory";
import { isActiveRun, type Run } from "@/lib/conversation";
import { formatDuration } from "@/lib/conversationFormat";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { fileChangesOf } from "@/lib/reviewDelta";
import type { Directory } from "./directory";

/**
 * Every run is its own row, including no-reply, failed, and cancelled records.
 *
 * One line: who ran it, the icon that states the outcome, what came back, how long it took
 * and when. The name column stays narrow so the reply preview keeps the readable width,
 * and the full text is always in the row's accessible name and tooltip.
 */
export function TopicRunHistory({ history, directory, onOpenRun, headerAction }: {
  history: History;
  directory: Directory;
  onOpenRun: (runId: string) => void;
  headerAction?: ReactNode;
}) {
  const { t } = useI18n();
  const format = useFormat();
  return (
    <section className="detail-sec" data-slot="topic-run-history" aria-label={t("chat.run.debug")}>
      <h4>
        <span>{t("chat.run.debug")}</span>
        {headerAction ? <span className="right">{headerAction}</span> : null}
      </h4>
      {history.runs.length === 0 ? <p className="m-0 text-small text-ink-3">{t("chat.noRuns")}</p> : null}
      <div className="run-history">
        {history.runs.map((run) => {
          const agent = directory.get("agent", run.agent_id);
          const status = run.cancel_requested_at && isActiveRun(run.state) ? t("chat.run.stopping") : run.state === "succeeded" && run.result_outcome === "no_reply" ? t("chat.runChip.noReply") : t(`run.state.${run.state}`);
          const preview = run.result_preview?.trim();
          const label = [t("chat.run.debugTitle", { name: agent.name }), format.dateTime(run.created_at), status, preview].filter(Boolean).join(" · ");
          const duration = run.attempts.reduce((sum, attempt) => sum + (attempt.duration_ms ?? 0), 0);
          const changes = fileChangesOf(run)?.changes;
          const hasChanges = Boolean(changes && changes.items.length > 0);
          return (
            <button key={run.id} type="button" data-history-run={run.id} aria-label={label} title={label}
              onClick={() => onOpenRun(run.id)}
              className={cn(
                "run-row group/run h-8 w-full min-w-0 shrink-0 items-center gap-1.5 px-1.5 text-left outline-none",
                "transition-colors hover:bg-surface-3/70 focus-visible:shadow-ring",
              )}>
              <AgentMark agentId={agent.id} name={agent.name} avatar={agent.avatar} directModelTool={agent.directModelTool} size={20} />
              <span
                className={cn(
                  "truncate font-medium text-ink",
                  preview ? "max-w-12 shrink-0" : "min-w-0 flex-1",
                )}
                title={agent.name}
              >
                {agent.name}
              </span>
              {preview ? (
                <span data-slot="run-result-preview" className="min-w-0 max-w-48 flex-1 truncate text-ink-2" title={preview}>{preview}</span>
              ) : null}
              {hasChanges && changes ? (
                <span
                  data-slot="run-file-delta"
                  className="hidden flex-none items-center gap-0.5 font-mono text-[10px] tabular-nums desk:inline-flex"
                  title={t("run.outputs.fileChanges", { files: changes.items.length, added: changes.total_added, removed: changes.total_removed })}
                >
                  {changes.total_added > 0 ? <span className="text-ok">+{changes.total_added}</span> : null}
                  {changes.total_removed > 0 ? <span className="text-err">−{changes.total_removed}</span> : null}
                </span>
              ) : null}
              <RunStatus run={run} />
              <span className="flex-none truncate text-right font-mono text-micro tabular-nums text-ink-4">{duration > 0 ? formatDuration(duration) : "—"}</span>
              <time className="flex-none font-mono text-micro tabular-nums text-ink-4" dateTime={run.created_at} title={format.dateTime(run.created_at)}>{format.time(run.created_at)}</time>
              <ChevronRight className="size-3 flex-none text-ink-4 opacity-60 transition-opacity duration-150 desk:opacity-0 desk:group-hover/run:opacity-100" aria-hidden="true" />
            </button>
          );
        })}
      </div>
      {history.failed ? (
        <div className="mt-2 flex items-center gap-2">
          <p role="alert" className="m-0 text-tiny text-err">{t("chat.runs.loadFailed")}</p>
          <Button size="sm" variant="ghost" className="h-7 text-tiny" onClick={() => void history.loadMore()}>
            {t("error.retry")}
          </Button>
        </div>
      ) : null}
      <AutoLoadMore hasMore={history.hasMore && !history.failed} loading={history.loading} onLoadMore={() => void history.loadMore()} />
    </section>
  );
}

function RunStatus({ run }: { run: Run }) {
  const active = isActiveRun(run.state);
  const failed = run.state === "failed" || run.state === "unknown";
  const quiet = run.state === "succeeded" && run.result_outcome === "no_reply";
  const waiting = run.state === "queued" || run.state === "waiting";
  const stopping = active && Boolean(run.cancel_requested_at);
  if (active && !waiting && !stopping) {
    return (
      <span data-slot="run-history-status" data-state={run.state} className="flex size-3 flex-none items-center justify-center text-brand-500">
        <MosaicSpinner size={12} />
      </span>
    );
  }
  const Icon = stopping ? CircleStop : waiting ? Clock : failed ? TriangleAlert : quiet ? MessageSquareOff : run.state === "succeeded" ? Check : CircleStop;
  return <Icon data-slot="run-history-status" data-state={quiet ? "no_reply" : stopping ? "stopping" : run.state}
    className={cn("size-3 flex-none", stopping || quiet ? "text-ink-2" : waiting ? "text-warn" : failed ? "text-err" : run.state === "succeeded" ? "text-ok" : "text-ink-2")} aria-hidden="true" />;
}
