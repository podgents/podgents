import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { ArrowUpRight, Check, ChevronRight, CircleStop, Clock, History, Square, TriangleAlert } from "lucide-react";

import { RunPlanView } from "@/components/ai-elements/plan";
import { Reasoning, ReasoningContent, ReasoningTrigger } from "@/components/ai-elements/reasoning";
import { Shimmer } from "@/components/ai-elements/shimmer";
import { Tool, ToolBlock, ToolContent, ToolHeader } from "@/components/ai-elements/tool";
import { CollapsibleContent } from "@/components/ui/collapsible";
import { Button } from "@/components/ui/button";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import {
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from "@/components/ui/trace";
import type { ClientConfig } from "@/lib/api";
import { useI18n, type Translate } from "@/lib/i18n";
import { formatDuration, formatTokens, usageTotal } from "@/lib/conversationFormat";
import { isActiveRun, type Run, type RunState } from "@/lib/conversation";
import { cn } from "@/lib/cn";
import type { Directory } from "./directory";
import {
  buildRunSteps,
  groupRunSteps,
  latestRunPlan,
  linePreview,
  parseToolIdleMarker,
  planProgress,
  stepDurationMs,
  splitToolText,
  toolStepSilentMs,
  type ProcessBlock,
} from "./runLogSteps";
import { toolState } from "./stepState";
import { toolIcon } from "./toolIcon";
import { useRunLog, type RunLogView } from "./useRunLog";

export const DEFAULT_TOOL_STALL_MS = 10 * 60 * 1000;
export const TOOL_STALL_STORAGE_KEY = "podgents.toolStallMinutes";

function parsePositiveMinutes(raw: string | null | undefined): number | undefined {
  if (!raw) return undefined;
  const minutes = Number(raw.trim());
  if (!Number.isFinite(minutes) || minutes <= 0) return undefined;
  return Math.round(minutes * 60 * 1000);
}

/** Resolves the silence threshold for open tool steps from prop override, localStorage, env, or 10m default. */
export function resolveToolStallThresholdMs(overrideMs?: number): number {
  if (typeof overrideMs === "number" && Number.isFinite(overrideMs) && overrideMs > 0) {
    return overrideMs;
  }
  try {
    const stored = parsePositiveMinutes(window.localStorage.getItem(TOOL_STALL_STORAGE_KEY));
    if (stored !== undefined) return stored;
  } catch {
    /* Ignored when storage is unavailable */
  }
  const configured = parsePositiveMinutes(import.meta.env.VITE_PODGENTS_TOOL_STALL_MINUTES);
  return configured ?? DEFAULT_TOOL_STALL_MS;
}

/**
 * Execution process shown below a message.
 *
 * Rendered with the AI Elements Reasoning / Tool components: thinking is an
 * expandable quoted text block, and each tool call is one line of "what ran +
 * how it went + how long it took", with output shown only when expanded.
 * The card is collapsed by default; the run-log connection stays open while
 * the run is active, compressing the current thought or tool into a live
 * scrolling line in the card header until the user expands it.
 *
 * The row shows no fixed "process" label: the title is the current state
 * (thinking / waiting / failed ...); an empty title means success, since the
 * check and duration already say the rest.
 *
 * Active runs get a stop button at the end of the row: the running attempt can
 * be interrupted in place, showing "stopping..." first and settling on
 * "cancelled" once the executor closes it.
 */
export function RunActivity({
  run,
  directory,
  config,
  liveStatus,
  stallThresholdMs,
  onStop,
  onOpenRun,
  className,
}: {
  run: Run
  directory: Directory
  config?: ClientConfig
  /** Real status (wait reason) from the work item while awaiting a reply; takes precedence over the run's own state. */
  liveStatus?: string
  /** Override silence threshold (in ms) before flagging an open tool step as stalled. */
  stallThresholdMs?: number
  /** Stop this run; only applies to active runs. */
  onStop?: () => void
  /** View earlier steps in the run details; steps are not trimmed when omitted. */
  onOpenRun?: () => void
  className?: string
}) {
  const { t } = useI18n();
  const active = isActiveRun(run.state);
  // Collapsed by default, even while running: live progress rides in the header line.
  const [open, setOpen] = useState(false);
  const [snoozedUntil, setSnoozedUntil] = useState<Record<string, number>>({});
  const stopping = Boolean(run.cancel_requested_at) && active;
  const agent = directory.get("agent", run.agent_id);
  const tools = useMemo(
    () =>
      (run.attempts ?? []).reduce(
        // List responses carry only the count; run detail also carries the trace.
        (sum, item) => sum + (item.tool_call_count ?? item.tool_calls?.length ?? 0),
        0,
      ),
    [run],
  );
  const usage = usageTotal(run.usage);
  const showTokens = usage.total > 0 || run.usage?.completeness === "complete";
  const { elapsed, now } = useRunClock(run, active);
  const shownDuration = formatDuration(active ? elapsed : runDuration(run));
  const status = active ? "running" : run.state === "failed" || run.state === "unknown" ? "error" : undefined;
  const heading = runHeading(run, active, stopping, liveStatus, t);
  // Read the log even when collapsed: the header line shows what is being written.
  const log = useRunLog({
    config,
    runId: run.id,
    active,
    enabled: Boolean(config) && (active || open),
    tailLimit: 120,
  });
  // Chunks arriving from useRunLog are already redacted once on ingestion.
  const rawSteps = useMemo(() => buildRunSteps(log.chunks), [log.chunks]);
  const latestPlan = useMemo(() => latestRunPlan(rawSteps), [rawSteps]);
  const steps = useMemo(() => groupRunSteps(rawSteps), [rawSteps]);
  const processSteps = useMemo(
    () => steps.filter((block): block is Exclude<ProcessBlock, { kind: "plan" }> => block.kind !== "plan"),
    [steps],
  );
  const thresholdMs = resolveToolStallThresholdMs(stallThresholdMs);
  const latestChunkMs = useMemo(() => {
    let latest = Number.NaN;
    for (const chunk of log.chunks) {
      if (chunk.stream === "system" && parseToolIdleMarker(chunk.content) !== undefined) continue;
      const ts = new Date(chunk.created_at).getTime();
      if (!Number.isNaN(ts) && (Number.isNaN(latest) || ts > latest)) {
        latest = ts;
      }
    }
    return latest;
  }, [log.chunks]);
  const stalledSteps = useMemo(() => {
    const stalled = new Map<string, { minutes: number; idleWait?: string }>();
    if (!active || stopping || !onStop) return stalled;
    for (let index = steps.length - 1; index >= 0; index -= 1) {
      const block = steps[index];
      if (block?.kind === "note" && block.step.idleWait !== undefined) {
        if (index !== steps.length - 1) break;
        const snoozeDeadline = snoozedUntil[block.step.key];
        if (snoozeDeadline === undefined || now >= snoozeDeadline) {
          stalled.set(block.step.key, { minutes: 0, idleWait: block.step.idleWait });
        }
        break;
      }
      if (block?.kind !== "tool" || block.step.endAt) continue;
      const silentMs = toolStepSilentMs(block.step, now);
      const declaredIdle = index === steps.length - 1 && block.step.idleWait !== undefined;
      const timedOut =
        !Number.isNaN(latestChunkMs) &&
        now - latestChunkMs >= thresholdMs &&
        silentMs !== undefined &&
        silentMs >= thresholdMs;
      if (!declaredIdle && !timedOut) break;
      const snoozeDeadline = snoozedUntil[block.step.key];
      if (snoozeDeadline === undefined || now >= snoozeDeadline) {
        stalled.set(block.step.key, {
          minutes: Math.max(1, Math.floor((silentMs ?? 0) / 60_000)),
          idleWait: declaredIdle ? block.step.idleWait : undefined,
        });
      }
      break;
    }
    return stalled;
  }, [active, stopping, onStop, steps, latestChunkMs, now, thresholdMs, snoozedUntil]);
  const latestStalled = useMemo(() => {
    for (let index = steps.length - 1; index >= 0; index -= 1) {
      const block = steps[index];
      const key = block?.kind === "tool" || block?.kind === "note" ? block.step.key : undefined;
      if (!key) continue;
      const info = stalledSteps.get(key);
      if (info) return { key, ...info };
    }
    return null;
  }, [steps, stalledSteps]);
  const keepWaiting = (stepKey: string) => {
    const until = Date.now() + thresholdMs;
    setSnoozedUntil((current) => ({ ...current, [stepKey]: until }));
  };
  const live = active && !heading ? liveStep(steps) : null;
  const spoken = [
    // Success shows no text visually, but screen readers still need the outcome, not just icon color.
    // While active, screen readers hear the same line as the eye: the live line, or "thinking" when absent.
    heading?.text ??
      (live ? [live.name, live.text].filter(Boolean).join(" ") : null) ??
      (active ? t("agent.presence.thinking") : t(`run.state.${run.state}`)),
    t("chat.run.debugTitle", { name: agent.name }),
    ...(tools > 0 ? [t("chat.runChip.tools", { count: tools })] : []),
    ...(showTokens ? [t("chat.run.tokens", { value: formatTokens(usage.total) })] : []),
    shownDuration,
  ].join(" · ");

  const compactSuccess = !active && !open && run.state === "succeeded" && !heading;

  return (
    <TraceCollapsible
      open={open}
      onOpenChange={setOpen}
      className={cn(
        "run-trace-card max-w-[560px] overflow-hidden rounded-lg border border-line-soft bg-surface-2/70 text-tiny",
        compactSuccess ? "w-fit" : "w-full",
        "transition-colors duration-150 hover:border-line hover:bg-surface-2",
        "[--ink-3:var(--ink-2)] [--ink-4:var(--ink-2)] [&_svg]:size-3",
        className,
      )}
      data-run={run.id}
      data-state={run.state}
      data-active={active ? "true" : undefined}
    >
      <div className="flex min-w-0 items-center gap-0.5">
        <TraceCollapsibleTrigger
          aria-label={spoken}
          className="min-w-0 flex-1 gap-2 px-2.5 py-1.5 hover:bg-surface-3/60 group-data-[state=open]/trace:bg-surface-3/40"
        >
          <TraceLine status={status} className={cn("min-w-0 flex-1 gap-2 text-ink-3", run.state === "waiting" && "text-warn")}>
            <TraceIcon className={toneClass(run.state)}>{stateIcon(run, active, stopping)}</TraceIcon>
            {heading ? (
              <TraceTitle className={cn("font-medium", headingToneClass(heading.tone))}>{heading.text}</TraceTitle>
            ) : live ? (
              <LiveStep line={live} />
            ) : active ? (
              <TraceTitle className="font-medium text-ink-2">{t("agent.presence.thinking")}</TraceTitle>
            ) : null}
            <TraceDescription className="text-ink-3">{shownDuration}</TraceDescription>
          </TraceLine>
        </TraceCollapsibleTrigger>
        {active && onStop ? (
          <Button
            size="icon-xs"
            variant="ghost"
            className="me-1 flex-none text-ink-4 hover:text-err"
            aria-label={t("chat.run.stop")}
            title={t("chat.run.stop")}
            onClick={onStop}
          >
            <Square className="fill-current" aria-hidden="true" />
          </Button>
        ) : null}
      </div>
      {latestPlan && (active || open) ? (
        <RunPlanView
          plan={latestPlan}
          active={active}
          defaultOpen
          variant="embedded"
          className="border-t border-line-soft px-2.5 py-1.5"
        />
      ) : null}
      {!open && latestStalled ? (
        <ToolStallNotice
          minutes={latestStalled.minutes}
          idleWait={latestStalled.idleWait}
          onKeepWaiting={() => keepWaiting(latestStalled.key)}
          onCancel={onStop}
          className="border-t border-warn-line/70 bg-warn-bg/60 px-2.5 py-1.5"
        />
      ) : null}
      <CollapsibleContent className="min-w-0 overflow-hidden outline-none data-[state=open]:animate-none">
        {open && (processSteps.length > 0 || !latestPlan || log.loading || Boolean(log.failure) || Boolean(onOpenRun)) ? (
          <div
            className="flex min-w-0 flex-col gap-0.5 border-t border-line-soft px-2.5 py-2"
            data-slot="run-process"
          >
            <RunProcess
              log={log}
              steps={processSteps}
              active={active}
              stalledSteps={stalledSteps}
              onKeepWaiting={keepWaiting}
              onCancel={onStop}
              onOpenRun={onOpenRun}
            />
            {onOpenRun ? (
              <div className="mt-1 flex justify-end border-t border-line-soft/60 pt-1.5">
                <button
                  type="button"
                  data-slot="run-open-detail"
                  onClick={onOpenRun}
                  className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-micro font-medium text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
                >
                  <span>{t("chat.run.open")}</span>
                  <ArrowUpRight className="size-3" aria-hidden="true" />
                </button>
              </div>
            ) : null}
          </div>
        ) : null}
      </CollapsibleContent>
    </TraceCollapsible>
  );
}

/**
 * Live progress line in the card header: the sentence being written or the tool being run.
 * Overflowing text scrolls inward with the latest characters pinned right and the left faded out.
 */
interface LiveLine {
  /** Key changes per line (or step) so `animate-rise` fades in; in-line appends do not replay. */
  key: string
  /** Tool name; absent for reasoning and runtime notes. */
  name?: string
  /** Sentence being written for this step; empty when the tool name says enough. */
  text?: string
}

/** Newest line of the newest block: last non-empty line for reasoning, name and summary for tools. */
function liveStep(blocks: readonly ProcessBlock[]): LiveLine | null {
  const block = blocks[blocks.length - 1];
  if (!block) return null;
  if (block.kind === "reasoning") {
    const lines = block.text.split("\n");
    for (let index = lines.length - 1; index >= 0; index -= 1) {
      const text = linePreview(lines[index] ?? "");
      if (text) return { key: `${block.key}#${index}`, text };
    }
    return null;
  }
  if (block.kind === "tool") {
    const { name, summary } = splitToolText(block.step.text, block.step.tool);
    return summary ? { key: block.key, name, text: summary } : { key: block.key, name };
  }
  if (block.kind === "plan") {
    const { completed, total, activeStep } = planProgress(block.plan);
    const text = activeStep ? activeStep.activeForm || activeStep.title : `${completed}/${total}`;
    return text ? { key: block.key, text } : null;
  }
  const text = linePreview(block.step.text.replace(/^!\s*/, ""));
  return text ? { key: block.key, text } : null;
}

const LIVE_FADE = "linear-gradient(to right, transparent, #000 20px)"

function LiveStep({ line }: { line: LiveLine }) {
  const scroller = useRef<HTMLSpanElement>(null);
  const [clipped, setClipped] = useState(false);

  // Follow the text to the far right as it grows, showing the newest characters rather than the start.
  useLayoutEffect(() => {
    const node = scroller.current;
    if (!node) return;
    node.scrollLeft = node.scrollWidth;
    setClipped(node.scrollLeft > 0);
  }, [line.key, line.text]);

  return (
    <span data-slot="run-live" className="flex min-w-0 flex-1 items-baseline gap-1.5">
      <span key={line.key} className="flex min-w-0 flex-1 animate-rise items-baseline gap-1.5">
        {line.name ? (
          <span className="max-w-32 flex-none truncate font-medium text-ink-2">{line.name}</span>
        ) : null}
        <span
          ref={scroller}
          className="min-w-0 flex-1 overflow-hidden whitespace-nowrap text-ink-3"
          // Fade the left edge on overflow so clipped text has no hard cut and the newest characters stay intact.
          style={clipped ? { maskImage: LIVE_FADE, WebkitMaskImage: LIVE_FADE } : undefined}
        >
          {line.text}
        </span>
      </span>
    </span>
  );
}

/** Show only this many recent steps in the card; earlier ones live in the run details. */
const VISIBLE_STEP_LIMIT = 20;

/** Expanded process itself: logs are read by the card header, this only renders blocks. */
function RunProcess({
  log,
  steps,
  active,
  stalledSteps,
  onKeepWaiting,
  onCancel,
  onOpenRun,
}: {
  log: RunLogView
  steps: Exclude<ProcessBlock, { kind: "plan" }>[]
  active: boolean
  stalledSteps: Map<string, { minutes: number; idleWait?: string }>
  onKeepWaiting: (stepKey: string) => void
  onCancel?: () => void
  onOpenRun?: () => void
}) {
  const { t } = useI18n();
  const waiting = active && steps.length === 0;
  const hiddenSteps = onOpenRun ? Math.max(0, steps.length - VISIBLE_STEP_LIMIT) : 0;
  const visibleSteps = hiddenSteps > 0 ? steps.slice(-VISIBLE_STEP_LIMIT) : steps;

  return (
    <>
      {log.loading && steps.length === 0 ? (
        <div className="flex items-center gap-2 py-1 text-tiny text-ink-4">
          <MosaicSpinner size={12} />
          {t("common.loading")}
        </div>
      ) : null}

      {log.failure ? (
        <button type="button" className="w-fit text-left text-tiny text-err hover:underline" onClick={log.retry}>
          {log.failure}
        </button>
      ) : null}

      {waiting && !log.failure ? (
        <p className="m-0 py-1 text-tiny text-ink-4">
          <Shimmer>{t("chat.run.outputPending")}</Shimmer>
        </p>
      ) : null}

      {!log.loading && !log.failure && !waiting && steps.length === 0 ? (
        <p className="m-0 py-1 text-tiny text-ink-4">{t("chat.run.outputEmpty")}</p>
      ) : null}

      {hiddenSteps > 0 && onOpenRun ? (
        <button
          type="button"
          data-slot="run-earlier"
          aria-label={`${t("chat.run.earlierSteps", { count: hiddenSteps })} · ${t("chat.run.debug")}`}
          title={t("chat.run.debug")}
          onClick={onOpenRun}
          className="-mx-1.5 flex min-w-0 max-w-full items-center gap-1.5 rounded-md px-1.5 py-1 text-left text-ink-3 outline-none transition-colors duration-150 hover:bg-surface-2 hover:text-ink focus-visible:shadow-ring"
        >
          <span className="flex size-3 shrink-0 items-center justify-center text-ink-4 [&_svg]:size-3" aria-hidden="true">
            <History />
          </span>
          <span className="min-w-0 flex-1 truncate text-tiny font-medium text-ink-2">
            {t("chat.run.earlierSteps", { count: hiddenSteps })}
          </span>
          <ChevronRight className="size-3 shrink-0 text-ink-3" aria-hidden="true" />
        </button>
      ) : null}

      {visibleSteps.map((block, index) => {
        const key = block.kind === "tool" || block.kind === "note" ? block.step.key : "";
        return (
          <ProcessStep
            key={block.key}
            block={block}
            active={active}
            latest={index === visibleSteps.length - 1}
            stall={key ? stalledSteps.get(key) : undefined}
            onKeepWaiting={key ? () => onKeepWaiting(key) : undefined}
            onCancel={onCancel}
          />
        );
      })}
    </>
  );
}

/** One process block: reasoning, tool call, or runtime note. */
function ProcessStep({
  block,
  active,
  latest,
  stall,
  onKeepWaiting,
  onCancel,
}: {
  block: Exclude<ProcessBlock, { kind: "plan" }>
  active: boolean
  latest: boolean
  stall?: { minutes: number; idleWait?: string }
  onKeepWaiting?: () => void
  onCancel?: () => void
}) {
  const { t } = useI18n();

  if (block.kind === "reasoning") {
    const streaming = active && latest && !block.endAt;
    const raw = block.endAt ? new Date(block.endAt).getTime() - new Date(block.at).getTime() : Number.NaN;
    return (
      <Reasoning
        isStreaming={streaming}
        durationMs={Number.isNaN(raw) ? undefined : Math.max(0, raw)}
        className="w-full max-w-full"
      >
        <ReasoningTrigger className="-mx-1.5 rounded-md px-1.5 py-1 hover:bg-surface-2" preview={linePreview(block.text)} />
        <ReasoningContent>
          <div className="whitespace-pre-wrap break-words">{block.text}</div>
        </ReasoningContent>
      </Reasoning>
    );
  }

  if (block.kind === "note") {
    if (block.step.idleWait !== undefined) {
      return stall && onKeepWaiting ? (
        <ToolStallNotice
          minutes={stall.minutes}
          idleWait={stall.idleWait}
          onKeepWaiting={onKeepWaiting}
          onCancel={onCancel}
          className="rounded-md border border-warn-line/70 bg-warn-bg/60 px-2 py-1"
        />
      ) : null;
    }
    return (
      <div
        className={cn(
          "-mx-1.5 flex min-w-0 items-start gap-1.5 rounded-md px-1.5 py-1 text-tiny",
          block.step.failed ? "text-err" : "text-ink-3",
        )}
      >
        {block.step.failed ? <TriangleAlert className="ic mt-0.5 size-3.5 flex-none" aria-hidden="true" /> : null}
        <span className="whitespace-pre-wrap break-words">{block.step.text.replace(/^!\s*/, "")}</span>
      </div>
    );
  }

  const step = block.step;
  const state = toolState(step.failed, step.status, active);
  const { name, summary } = splitToolText(step.text, step.tool);
  // Do not draw an empty box without output: a running step keeps only the header.
  const result = step.result?.trim() ? step.result : null;

  return (
    <Tool state={state} className="w-full max-w-full">
      <ToolHeader
        className="-mx-1.5 rounded-md px-1.5 hover:bg-surface-2"
        icon={toolIcon(step.tool)}
        name={name || t("chat.process.tool")}
        summary={summary}
        state={state}
        durationMs={stepDurationMs(step)}
        expandable={Boolean(result)}
      />
      {stall && onKeepWaiting ? (
        <ToolStallNotice
          minutes={stall.minutes}
          idleWait={stall.idleWait}
          onKeepWaiting={onKeepWaiting}
          onCancel={onCancel}
          className="mt-1 ms-5 rounded-md border border-warn-line/70 bg-warn-bg/60 px-2 py-1"
        />
      ) : null}
      {result ? (
        <ToolContent>
          <ToolBlock
            label={state === "error" || state === "denied" ? t("chat.process.error") : t("chat.process.output")}
            value={result}
            error={state === "error" || state === "denied"}
          />
        </ToolContent>
      ) : null}
    </Tool>
  );
}

/**
 * Leading status text: the title is the state.
 *
 * Queued/waiting runs show their state; finished runs show failed, unknown,
 * cancelled, or "no reply"; active runs leave the slot to the live line
 * ("thinking" when there is no log); success shows nothing, since the check
 * and duration already say it.
 */
function runHeading(
  run: Run,
  active: boolean,
  stopping: boolean,
  liveStatus: string | undefined,
  t: Translate,
): { text: string; tone?: "warn" | "err" | "quiet" } | null {
  if (liveStatus) return { text: liveStatus, tone: "warn" };
  if (active) {
    if (stopping) return { text: t("chat.run.stopping"), tone: "quiet" };
    if (run.state === "waiting" || run.state === "queued") return { text: t(`run.state.${run.state}`), tone: "warn" };
    return null;
  }
  if (run.state === "succeeded") return run.result_outcome === "no_reply" ? { text: t("chat.runChip.noReply"), tone: "quiet" } : null;
  return {
    text: t(`run.state.${run.state}`),
    tone: run.state === "failed" || run.state === "unknown" ? "err" : "quiet",
  };
}

function headingToneClass(tone: "warn" | "err" | "quiet" | undefined): string {
  if (tone === "warn") return "text-warn";
  if (tone === "err") return "text-err";
  if (tone === "quiet") return "text-ink-3";
  return "text-ink-2";
}

function stateIcon(run: Run, active: boolean, stopping: boolean) {
  if (!active) {
    if (run.state === "succeeded") return <Check aria-hidden="true" />;
    if (run.state === "failed" || run.state === "unknown") return <TriangleAlert aria-hidden="true" />;
    return <CircleStop aria-hidden="true" />;
  }
  // No spinner before the run starts: queued/waiting use a clock, only execution animates.
  if (run.state === "waiting" || run.state === "queued") return <Clock aria-hidden="true" />;
  return <MosaicSpinner size={12} className={cn(stopping && "text-ink-4")} />;
}

function ToolStallNotice({
  minutes,
  idleWait,
  onKeepWaiting,
  onCancel,
  className,
}: {
  minutes: number
  idleWait?: string
  onKeepWaiting: () => void
  onCancel?: () => void
  className?: string
}) {
  const { t } = useI18n();
  const label =
    idleWait !== undefined && idleWait !== ""
      ? t("chat.run.toolIdleWait", { duration: idleWait })
      : t("chat.run.toolStalled", { minutes: Math.max(1, minutes) });
  return (
    <div
      data-slot="run-tool-stalled"
      className={cn("flex min-w-0 flex-wrap items-center justify-between gap-2 text-tiny animate-rise", className)}
    >
      <span className="flex min-w-0 items-center gap-1.5 text-warn">
        <TriangleAlert className="flex-none" aria-hidden="true" />
        <span className="font-medium text-ink-2">{label}</span>
      </span>
      <span className="flex flex-none items-center gap-1">
        <Button
          size="sm"
          variant="ghost"
          className="h-6 rounded-md px-2 text-tiny text-ink-2 hover:bg-surface-3"
          onClick={onKeepWaiting}
        >
          {t("chat.run.keepWaiting")}
        </Button>
        {onCancel ? (
          <Button
            size="sm"
            variant="destructive"
            className="h-6 rounded-md px-2 text-tiny"
            onClick={onCancel}
          >
            {t("chat.run.cancelRun")}
          </Button>
        ) : null}
      </span>
    </div>
  );
}

/** Live run duration and clock: ticks every second while active, server duration when finished. */
function useRunClock(run: Run, active: boolean): { elapsed: number; now: number } {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [active]);
  const started = new Date(run.attempts?.[0]?.started_at ?? run.created_at).getTime();
  if (Number.isNaN(started)) return { elapsed: 0, now };
  return { elapsed: Math.max(0, now - started), now };
}

function runDuration(run: Run): number {
  const attempts = run.attempts ?? [];
  const total = attempts.reduce((sum, item) => sum + (item.duration_ms ?? 0), 0);
  if (total > 0) return total;
  const started = new Date(attempts[0]?.started_at ?? run.created_at).getTime();
  const finished = new Date(run.updated_at).getTime();
  if (Number.isNaN(started) || Number.isNaN(finished)) return 0;
  return Math.max(0, finished - started);
}

function toneClass(state: RunState): string {
  switch (state) {
    case "succeeded":
      return "text-ok";
    case "failed":
    case "unknown":
      return "text-err";
    case "cancelled":
      return "text-ink-4";
    case "waiting":
      return "text-warn";
    default:
      return "text-brand-500";
  }
}
