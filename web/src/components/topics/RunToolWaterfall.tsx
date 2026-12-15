import { useMemo, useState } from "react";
import { ChevronDown, ChevronRight, MessageSquareQuote, TriangleAlert } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Segmented } from "@/components/ui/segmented";
import { cn } from "@/lib/cn";
import { formatDuration } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import {
  formatToolCallCitation,
  type WaterfallItem,
  type WaterfallSummary,
} from "@/lib/reviewDelta";
import { toolIcon } from "./toolIcon";

type WaterfallFilter = "all" | "slow" | "failed";

/**
 * Tool-call latency waterfall for run detail.
 *
 * Plots each tool invocation along a normalized timeline with duration bars,
 * slow/error highlights, expandable call digests, and one-click citation back to the topic draft.
 */
export function RunToolWaterfall({
  waterfall,
  agentName,
  onQuoteToDraft,
  className,
}: {
  waterfall: WaterfallSummary;
  agentName?: string;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
  className?: string;
}) {
  const { t } = useI18n();
  const [filter, setFilter] = useState<WaterfallFilter>("all");
  const [expandedKey, setExpandedKey] = useState<string | null>(null);

  const visibleItems = useMemo(() => {
    if (filter === "failed") {
      return waterfall.items.filter((item) => item.status === "error" || item.status === "denied");
    }
    if (filter === "slow") {
      return [...waterfall.items].sort((a, b) => b.durationMs - a.durationMs);
    }
    return waterfall.items;
  }, [waterfall.items, filter]);

  if (waterfall.items.length === 0) {
    return (
      <div className={cn("grid min-h-0 flex-1 place-items-center p-6", className)}>
        <Empty className="py-6">
          <EmptyHeader>
            <EmptyTitle className="text-mini">{t("run.waterfall.empty")}</EmptyTitle>
          </EmptyHeader>
        </Empty>
      </div>
    );
  }

  const quoteItem = (item: WaterfallItem) => {
    if (!onQuoteToDraft) return;
    onQuoteToDraft({
      mentionName: agentName,
      text: formatToolCallCitation({
        name: item.name,
        summary: item.summary,
        durationText: item.durationMs > 0 ? formatDuration(item.durationMs) : undefined,
        status: item.status,
      }),
    });
  };

  return (
    <div data-slot="run-tool-waterfall" className={cn("flex min-h-0 flex-1 flex-col", className)}>
      <div className="flex flex-none flex-wrap items-center gap-2 border-b border-line-soft px-4 py-2">
        <div className="flex min-w-0 items-center gap-2 font-mono text-micro tabular-nums text-ink-3">
          <span className="font-medium text-ink">{t("run.waterfall.calls", { count: waterfall.items.length })}</span>
          {waterfall.totalToolMs > 0 ? (
            <span>
              ·{" "}
              {waterfall.timingMode === "duration"
                ? t("run.waterfall.durationTotal", { value: formatDuration(waterfall.totalToolMs) })
                : formatDuration(waterfall.totalToolMs)}
            </span>
          ) : null}
          {waterfall.failedCount > 0 ? (
            <>
              <span aria-hidden="true">·</span>
              <span className="inline-flex items-center gap-1 font-medium text-err">
                <TriangleAlert className="size-3" aria-hidden="true" />
                <span>{t("run.waterfall.failed", { count: waterfall.failedCount })}</span>
              </span>
            </>
          ) : null}
        </div>
        <Segmented
          size="sm"
          value={filter}
          onValueChange={setFilter}
          label={t("run.tab.tools")}
          className="ms-auto"
          options={[
            { value: "all", label: t("run.waterfall.filter.all") },
            { value: "slow", label: t("run.waterfall.filter.slow") },
            ...(waterfall.failedCount > 0
              ? [{ value: "failed" as const, label: t("run.waterfall.filter.failed") }]
              : []),
          ]}
        />
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-2 desk:px-4">
        {visibleItems.length === 0 ? (
          <div className="py-8 text-center text-tiny text-ink-3">{t("run.waterfall.empty")}</div>
        ) : (
          <div className="flex flex-col gap-1">
            {visibleItems.map((item) => {
              const expanded = expandedKey === item.key;
              const hasDetails = Boolean(item.summary || item.argsDigest || item.resultDigest || item.output);
              const barTone =
                item.status === "error" || item.status === "denied"
                  ? "bg-err"
                  : item.status === "running"
                    ? "bg-brand-500 animate-pulse"
                    : item.isSlow
                      ? "bg-amber"
                      : "bg-brand-500";

              return (
                <div
                  key={item.key}
                  data-waterfall-item={item.key}
                  data-status={item.status}
                  className={cn(
                    "group/wf rounded-lg border border-transparent transition-colors",
                    expanded ? "border-line-soft bg-surface-2" : "hover:bg-surface-2",
                    (item.status === "error" || item.status === "denied") && !expanded && "bg-err-bg",
                  )}
                >
                  <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1 px-2 py-1.5 desk:grid-cols-[minmax(0,220px)_minmax(0,1fr)_auto] desk:gap-x-3">
                    <button
                      type="button"
                      disabled={!hasDetails}
                      aria-expanded={hasDetails ? expanded : undefined}
                      onClick={() => hasDetails && setExpandedKey((curr) => (curr === item.key ? null : item.key))}
                      className={cn(
                        "flex min-w-0 items-center gap-1.5 text-left outline-none focus-visible:shadow-ring",
                        hasDetails ? "cursor-pointer" : "cursor-default",
                      )}
                    >
                      <span className="flex size-3.5 flex-none items-center justify-center text-ink-4">
                        {hasDetails ? (
                          expanded ? (
                            <ChevronDown className="size-3" aria-hidden="true" />
                          ) : (
                            <ChevronRight className="size-3" aria-hidden="true" />
                          )
                        ) : null}
                      </span>
                      <span
                        className={cn(
                          "flex size-3.5 flex-none items-center justify-center [&_svg]:size-3.5",
                          item.status === "error" || item.status === "denied" ? "text-err" : "text-ink-3",
                        )}
                      >
                        {toolIcon(item.name)}
                      </span>
                      <span className="flex-none font-mono text-tiny font-medium text-ink">{item.name}</span>
                      {item.summary ? (
                        <span className="min-w-0 flex-1 truncate text-tiny text-ink-3" title={item.summary}>
                          {item.summary}
                        </span>
                      ) : null}
                    </button>

                    <div className="col-span-2 flex items-center px-5 desk:col-span-1 desk:px-0">
                      <div className="relative h-2 w-full overflow-hidden rounded-full bg-surface-3" aria-hidden="true">
                        {item.widthPct > 0 ? (
                          <span
                            className={cn("absolute top-0 bottom-0 min-w-[6px] rounded-full transition-all", barTone)}
                            style={{
                              left: filter === "slow" || waterfall.timingMode === "duration" ? "0%" : `${item.offsetPct}%`,
                              width: `${filter === "slow" && waterfall.slowestMs > 0 ? Math.max(3, (item.durationMs / waterfall.slowestMs) * 100) : item.widthPct}%`,
                            }}
                          />
                        ) : null}
                      </div>
                    </div>

                    <div className="col-start-2 row-start-1 flex items-center justify-end gap-1 desk:col-start-3">
                      <span
                        className={cn(
                          "font-mono text-micro tabular-nums",
                          item.status === "error" || item.status === "denied"
                            ? "font-medium text-err"
                            : item.isSlow
                              ? "font-medium text-warn"
                              : "text-ink-3",
                        )}
                      >
                        {item.durationMs > 0 ? formatDuration(item.durationMs) : "—"}
                      </span>
                      {onQuoteToDraft ? (
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t("run.changes.quote")}
                          title={t("run.changes.quote")}
                          onClick={() => quoteItem(item)}
                          className="size-6 text-ink-4 opacity-100 transition-opacity hover:text-ink desk:opacity-0 desk:group-hover/wf:opacity-100 desk:focus-visible:opacity-100"
                        >
                          <MessageSquareQuote className="size-3.5" aria-hidden="true" />
                        </Button>
                      ) : null}
                    </div>
                  </div>

                  {expanded && hasDetails ? (
                    <div className="flex flex-col gap-1.5 border-t border-line-soft px-3 py-2 text-tiny">
                      {item.summary ? (
                        <div className="break-words font-mono text-micro text-ink-2">{item.summary}</div>
                      ) : null}
                      {item.argsDigest ? (
                        <div className="flex items-baseline gap-2">
                          <span className="flex-none text-micro text-ink-4">{t("run.waterfall.args")}</span>
                          <code className="min-w-0 break-all font-mono text-micro text-ink-3">{item.argsDigest}</code>
                        </div>
                      ) : null}
                      {item.resultDigest ? (
                        <div className="flex items-baseline gap-2">
                          <span className="flex-none text-micro text-ink-4">{t("run.waterfall.result")}</span>
                          <code className="min-w-0 break-all font-mono text-micro text-ink-3">{item.resultDigest}</code>
                        </div>
                      ) : null}
                      {item.output ? (
                        <pre className="m-0 max-h-36 overflow-auto rounded-md bg-surface px-2.5 py-2 font-mono text-micro leading-relaxed text-ink-2">
                          {item.output}
                        </pre>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
