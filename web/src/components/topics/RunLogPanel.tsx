import { useEffect, useMemo, useState } from "react";
import { ChevronDown, Download, MessageSquareText, Search, X } from "lucide-react";

import { RunPlanView } from "@/components/ai-elements/plan";
import { Reasoning, ReasoningTrigger } from "@/components/ai-elements/reasoning";
import { Tool, ToolBlock, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { CollapsibleContent } from "@/components/ui/collapsible";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@/components/ui/message-scroller";
import { Segmented } from "@/components/ui/segmented";
import { useI18n } from "@/lib/i18n";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { cn } from "@/lib/cn";
import { useFormat } from "@/lib/useFormat";
import type { ClientConfig } from "@/lib/api";
import { listRunLogs, type Run, type RunLogChunk } from "@/lib/conversation";
import {
  buildRunSteps,
  latestRunPlan,
  linePreview,
  redactRunLogChunk,
  splitToolText,
  stepDurationMs,
  stepHaystack,
  stepOffset,
  stepToText,
  type RunLogStep,
} from "./runLogSteps";
import { toolState } from "./stepState";
import { toolIcon } from "./toolIcon";
import { useRunLog } from "./useRunLog";

/** Export page size: fetch the full log by cursor paging, independent of what the page has rendered. */
const EXPORT_PAGE_SIZE = 500;
/** Maximum steps rendered at once: long runs rely on this cap to bound render cost. */
const RENDER_STEP_LIMIT = 600;

type RunLogFilter = "all" | "assistant" | "tool" | "failed";

/**
 * Run transcript.
 *
 * Assistant text and expandable tool rows form a continuous transcript; search,
 * filtering, and export stay in the same toolbar.
 * Each step shows its time once; tool output expands on demand.
 * Following and reconnection are handled by `useRunLog`, scrolling by `MessageScroller`;
 * this component only renders.
 */
export function RunLogPanel({
  run,
  config,
  active,
  onStepsChange,
  className,
}: {
  run: Run
  config: ClientConfig
  active: boolean
  onStepsChange?: (steps: readonly RunLogStep[]) => void
  className?: string
}) {
  const { t } = useI18n();
  const format = useFormat();
  const log = useRunLog({ config, runId: run.id, active, full: true });
  const [query, setQuery] = useState("");
  const [streamFilter, setStreamFilter] = useState<RunLogFilter>("all");
  const [exporting, setExporting] = useState(false);
  // Minimum display time for the export spinner.
  const exportingVisible = useMinimumVisible(exporting, MIN_ACTION_MS);
  const [exportFailure, setExportFailure] = useState<string | null>(null);
  const [showAllSteps, setShowAllSteps] = useState(false);

  // Chunks arriving from useRunLog are already redacted once on ingestion.
  const steps = useMemo(() => buildRunSteps(log.chunks), [log.chunks]);
  const latestPlan = useMemo(() => latestRunPlan(steps), [steps]);
  useEffect(() => {
    onStepsChange?.(steps);
  }, [steps, onStepsChange]);
  const trimmedQuery = query.trim().toLowerCase();
  const filtering = streamFilter !== "all" || trimmedQuery.length > 0;
  const visibleSteps = useMemo(() => {
    if (!filtering) return steps;
    return steps.filter((step) => {
      if (streamFilter === "failed" && !step.failed) return false;
      if (streamFilter === "assistant" && step.kind !== "assistant") return false;
      if (streamFilter === "tool" && step.kind === "assistant") return false;
      return trimmedQuery.length === 0 || stepHaystack(step).includes(trimmedQuery);
    });
  }, [steps, streamFilter, trimmedQuery, filtering]);
  // Render only the latest segment by default: following looks at the tail anyway; click to see earlier steps or export the full text.
  const renderedSteps = useMemo(() => {
    if (showAllSteps || visibleSteps.length <= RENDER_STEP_LIMIT) return visibleSteps;
    return visibleSteps.slice(-RENDER_STEP_LIMIT);
  }, [visibleSteps, showAllSteps]);
  const hiddenSteps = visibleSteps.length - renderedSteps.length;
  const startedAt = run.attempts?.[0]?.started_at ?? run.created_at;

  /**
   * Export the whole log: page through from 0 by cursor, independent of what the page has rendered.
   * The server keeps all chunks from one attempt, so the export matches playback.
   */
  const downloadLog = async () => {
    if (exporting) return;
    setExporting(true);
    setExportFailure(null);
    try {
      const all: RunLogChunk[] = [];
      let after = 0;
      for (;;) {
        const page = await listRunLogs(config, run.id, { after, limit: EXPORT_PAGE_SIZE });
        all.push(...page.items);
        if (!page.has_more || page.items.length === 0) break;
        after = page.last_id;
      }
      const text = buildRunSteps(all.map(redactRunLogChunk))
        .map(stepToText)
        .join("\n\n");
      const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
      const link = document.createElement("a");
      link.href = url;
      const stamp = (run.created_at ?? "").slice(0, 19).replace(/[:T]/g, "-");
      link.download = `run-log${stamp ? `-${stamp}` : ""}.txt`;
      link.click();
      URL.revokeObjectURL(url);
    } catch {
      setExportFailure(t("chat.run.downloadFailed"));
    } finally {
      setExporting(false);
    }
  };

  return (
    <div className={cn("flex min-h-0 flex-col", className)}>
      <div className="flex flex-none flex-wrap items-center gap-1.5 px-4 py-2">
        <InputGroup className="h-8 min-w-[150px] flex-1 rounded-md bg-surface-2 desk:h-7">
          <InputGroupInput
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("chat.run.search")}
            aria-label={t("chat.run.search")}
            className="h-8 text-[16px] desk:h-7 desk:text-tiny"
          />
          <InputGroupAddon align="inline-start" className="py-0 ps-2 [&_svg]:size-3.5"><Search className="ic text-ink-3" aria-hidden="true" /></InputGroupAddon>
          {query ? (
            <InputGroupButton onClick={() => setQuery("")} aria-label={t("common.clear")} size="icon-xs" className="me-0.5">
              <X className="ic" aria-hidden="true" />
            </InputGroupButton>
          ) : null}
        </InputGroup>
        <Segmented
          size="sm"
          value={streamFilter}
          onValueChange={setStreamFilter}
          label={t("chat.run.filterLabel")}
          options={[
            { value: "all", label: t("chat.run.filter.all") },
            { value: "assistant", label: t("chat.run.filter.assistant") },
            { value: "tool", label: t("chat.run.filter.tool") },
            { value: "failed", label: t("chat.run.filter.failed") },
          ]}
        />
        <Button
          size="icon-sm"
          variant="ghost"
          onClick={() => void downloadLog()}
          disabled={exporting || log.chunks.length === 0}
          aria-label={t("chat.run.download")}
          title={t("chat.run.download")}
          className="ms-auto"
        >
          {exportingVisible ? <MosaicSpinner size={14} /> : <Download className="ic" aria-hidden="true" />}
        </Button>
      </div>

      {exportFailure ? <p className="m-0 px-4 pb-1.5 text-tiny text-err">{exportFailure}</p> : null}

      {latestPlan && !filtering ? (
        <RunPlanView
          plan={latestPlan}
          active={active}
          defaultOpen={active || latestPlan.steps.length <= 6}
          variant="embedded"
          className="flex-none border-y border-line-soft bg-surface-2/40 px-4 py-2"
        />
      ) : null}

      <MessageScrollerProvider autoScroll defaultScrollPosition="end">
        <MessageScroller className="min-h-0 flex-1 rounded-none border-0 bg-surface">
          <MessageScrollerViewport aria-label={t("chat.run.log")} data-testid="run-log" className="px-0 py-0">
            <MessageScrollerContent className="gap-0.5 px-4 pt-1 pb-3">
              {hiddenSteps > 0 ? (
                <MessageScrollerItem messageId="earlier-steps">
                  <div className="py-1">
                    <Button size="sm" variant="ghost" onClick={() => setShowAllSteps(true)} className="-ms-1.5 text-tiny text-ink-4">
                      {t("chat.run.earlierHidden", { count: hiddenSteps })}
                    </Button>
                  </div>
                </MessageScrollerItem>
              ) : null}

              {renderedSteps.length > 0 ? (
                renderedSteps.map((step) => (
                  <MessageScrollerItem key={step.key} messageId={step.key}>
                    <RunLogStepRow step={step} active={active} startedAt={startedAt} clock={format.time(step.at)} />
                  </MessageScrollerItem>
                ))
              ) : (
                <MessageScrollerItem messageId="empty">
                  <Empty className="py-8">
                    <EmptyHeader>
                      <EmptyTitle className="text-mini">
                        {log.loading ? (
                          <span className="inline-flex items-center gap-2">
                            <MosaicSpinner size={12} />
                            {t("common.loading")}
                          </span>
                        ) : filtering ? (
                          t("chat.run.noMatch")
                        ) : active ? (
                          t("chat.run.outputPending")
                        ) : (
                          t("chat.run.outputEmpty")
                        )}
                      </EmptyTitle>
                      {!log.loading && !filtering && active ? (
                        <EmptyDescription className="text-tiny">{t("chat.run.live")}</EmptyDescription>
                      ) : null}
                    </EmptyHeader>
                  </Empty>
                </MessageScrollerItem>
              )}
            </MessageScrollerContent>
          </MessageScrollerViewport>
          <MessageScrollerButton>
            <ChevronDown className="ic" aria-hidden="true" />
            <span className="sr-only">{t("chat.jumpToLatest")}</span>
          </MessageScrollerButton>
        </MessageScroller>
      </MessageScrollerProvider>

      <div className="flex flex-none items-center justify-between gap-2 border-t border-line-soft px-4 py-1.5">
        <span className="text-micro text-ink-3" aria-live="polite">
          {filtering ? t("chat.run.matchCount", { count: visibleSteps.length }) : t("chat.run.stepCount", { count: steps.length })}
        </span>
        {active && !log.failure ? <span className="flex items-center gap-1.5 text-micro text-brand-500"><span className="size-1.5 animate-pulse rounded-full bg-current" />{t("chat.run.live")}</span> : null}
        {log.failure ? (
          <button type="button" className="text-tiny text-err hover:underline" onClick={log.retry}>
            {log.failure}
          </button>
        ) : null}
      </div>
    </div>
  );
}

/**
 * One step row: when, what, how long.
 *
 * Assistant steps are body text; tool steps reuse AI Elements' `Tool`,
 * output collapsed by default, failed steps marked red. The right side is the offset from run start.
 */
function RunLogStepRow({
  step,
  active,
  startedAt,
  clock,
}: {
  step: RunLogStep
  active: boolean
  startedAt?: string
  clock: string
}) {
  const offset = stepOffset(step.at, startedAt);
  return (
    <div data-step={step.key} className={cn("flex min-w-0 items-baseline gap-2", step.failed && "-mx-1.5 rounded-md bg-err-bg px-1.5 py-0.5")}>
      <div className="min-w-0 flex-1">
        {step.kind === "assistant" ? <OutputStep step={step} /> : null}

        {step.kind === "note" ? (
          <p className={cn("m-0 whitespace-pre-wrap break-words text-tiny", step.failed ? "text-err" : "text-ink-3")}>
            {step.text.replace(/^!\s*/, "")}
          </p>
        ) : null}

        {step.kind === "tool" ? <ToolStep step={step} active={active} /> : null}

        {step.kind === "plan" && step.plan ? (
          <RunPlanView plan={step.plan} active={false} defaultOpen={false} variant="row" />
        ) : null}
      </div>

      <span className="flex-none text-micro text-ink-3 tabular-nums" title={clock}>{offset}</span>
    </div>
  );
}

/**
 * Assistant output: collapsed to one line, expand to read the full text.
 *
 * Transcript body may be a whole JSON blob or long paragraphs, so it cannot be laid out flat in the list;
 * the row uses the same syntax as tool and reasoning rows (icon + name + one-line preview + chevron).
 */
function OutputStep({ step }: { step: RunLogStep }) {
  const { t } = useI18n();

  return (
    <Reasoning className="w-full max-w-full">
      <ReasoningTrigger
        className="-mx-1.5 rounded-md px-1.5 hover:bg-surface-2"
        icon={<MessageSquareText className="size-3 shrink-0 text-ink-4" aria-hidden="true" />}
        label={t("chat.process.output")}
        preview={linePreview(step.text)}
      />
      <CollapsibleContent data-slot="ai-reasoning-content" className="min-w-0 overflow-hidden outline-none">
        <div className="my-1 ms-5 animate-rise whitespace-pre-wrap break-words text-mini leading-relaxed text-ink-2">{step.text}</div>
      </CollapsibleContent>
    </Reasoning>
  );
}

function ToolStep({ step, active }: { step: RunLogStep; active: boolean }) {
  const { t } = useI18n();
  const state = toolState(step.failed, step.status, active);
  const collapsible = Boolean(step.result?.trim());
  const [open, setOpen] = useState(false);

  const { name, summary } = splitToolText(step.text, step.tool);
  const header = (
    <ToolHeader
      icon={toolIcon(step.tool)}
      name={name}
      summary={summary}
      state={state}
      durationMs={stepDurationMs(step)}
      expandable={collapsible}
      className="-mx-1.5 w-full rounded-md px-1.5 hover:bg-surface-2"
    />
  );

  if (!collapsible) return <Tool state={state}>{header}</Tool>;

  return (
    <Tool state={state} open={open} onOpenChange={setOpen}>
      {header}
      <ToolContent>
        <ToolBlock label={step.failed ? t("chat.process.error") : t("chat.process.output")} value={step.result ?? ""} error={step.failed} />
      </ToolContent>
    </Tool>
  );
}


