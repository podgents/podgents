import { splitToolText, stepDurationMs, type RunLogStep } from "@/components/topics/runLogSteps";
import type { RunToolCall } from "../conversation";
import type { WaterfallItem, WaterfallStatus, WaterfallSummary, WaterfallTimingMode } from "./types";

/** Tool latency waterfall builder combining structured tool_calls with timestamped log steps. */

const FAILURE_STATUSES = new Set(["failed", "error", "errored", "timeout", "timed_out"]);
const DENIED_STATUSES = new Set(["denied", "rejected", "blocked"]);
const RUNNING_STATUSES = new Set(["running", "pending", "in_progress"]);
const SLOW_DURATION_MS = 3000;
const SLOW_SHARE_RATIO = 0.3;

function normalizeWaterfallStatus(raw: string | undefined, failed?: boolean, running?: boolean): WaterfallStatus {
  const normalized = (raw ?? "").trim().toLowerCase();
  if (normalized) {
    if (DENIED_STATUSES.has(normalized)) return "denied";
    if (FAILURE_STATUSES.has(normalized)) return "error";
    if (RUNNING_STATUSES.has(normalized)) return "running";
    return "ok";
  }
  if (failed) return "error";
  if (running) return "running";
  return "ok";
}

function normalizeToolKey(name: string | undefined): string {
  return (name ?? "").trim().toLowerCase();
}

/** Checks whether same-named tool log steps overlap in time or have missing end timestamps. */
function hasOverlappingSteps(steps: readonly RunLogStep[]): boolean {
  if (steps.length <= 1) return false;
  let lastEndMs = Number.NEGATIVE_INFINITY;
  for (let i = 0; i < steps.length; i += 1) {
    const step = steps[i]!;
    const startMs = new Date(step.at).getTime();
    if (Number.isNaN(startMs)) return true;
    if (i > 0 && startMs < lastEndMs) return true;
    const endMs = step.endAt ? new Date(step.endAt).getTime() : Number.NaN;
    if (i < steps.length - 1 && Number.isNaN(endMs)) return true;
    lastEndMs = Number.isNaN(endMs) ? startMs : Math.max(lastEndMs, endMs);
  }
  return false;
}

function groupStepsByTool(toolSteps: readonly RunLogStep[]): Map<string, RunLogStep[]> {
  const stepsByName = new Map<string, RunLogStep[]>();
  for (const step of toolSteps) {
    const key = normalizeToolKey(step.tool || splitToolText(step.text, step.tool).name);
    const bucket = stepsByName.get(key) ?? [];
    bucket.push(step);
    stepsByName.set(key, bucket);
  }
  return stepsByName;
}

function resolveOriginMs(runStartedAt: string | undefined, firstStep: RunLogStep | undefined): number {
  const parsedStart = runStartedAt ? new Date(runStartedAt).getTime() : Number.NaN;
  const firstStepAt = firstStep ? new Date(firstStep.at).getTime() : Number.NaN;
  return !Number.isNaN(parsedStart) ? parsedStart : !Number.isNaN(firstStepAt) ? firstStepAt : 0;
}

function isSlowItem(durationMs: number, totalToolMs: number, itemCount: number): boolean {
  const share = totalToolMs > 0 ? durationMs / totalToolMs : 0;
  return durationMs > 0 && (durationMs >= SLOW_DURATION_MS || (itemCount > 1 && share >= SLOW_SHARE_RATIO));
}

/**
 * Builds a tool latency waterfall from structured `attempt.tool_calls` and parsed run log steps.
 * Structured status takes precedence; same-named log steps merge only when non-overlapping.
 */
export function buildToolWaterfall(
  toolCalls: readonly RunToolCall[],
  logSteps: readonly RunLogStep[] = [],
  runStartedAt?: string,
): WaterfallSummary {
  const toolSteps = logSteps.filter((step) => step.kind === "tool");

  if (toolCalls.length > 0) {
    const stepsByName = groupStepsByTool(toolSteps);
    const structuredCountByName = new Map<string, number>();
    for (const call of toolCalls) {
      const key = normalizeToolKey(call.name?.trim() || "Tool");
      structuredCountByName.set(key, (structuredCountByName.get(key) ?? 0) + 1);
    }

    const ambiguousTools = new Set<string>();
    for (const [key, bucket] of stepsByName.entries()) {
      if (bucket.length !== (structuredCountByName.get(key) ?? 0) || hasOverlappingSteps(bucket)) {
        ambiguousTools.add(key);
      }
    }

    const originMs = resolveOriginMs(runStartedAt, toolSteps[0]);
    let matchedTimelineCount = 0;
    let totalToolMs = 0;
    let failedCount = 0;
    let slowestMs = 0;
    let maxEndMs = 0;

    const rawItems = toolCalls.map((call, index) => {
      const name = call.name?.trim() || "Tool";
      const toolKey = normalizeToolKey(name);
      const bucket = !ambiguousTools.has(toolKey) ? stepsByName.get(toolKey) : undefined;
      const matchedStep = bucket && bucket.length > 0 ? bucket.shift() : undefined;

      const structuredDuration = Math.max(0, call.duration_ms ?? 0);
      const logDuration = matchedStep ? (stepDurationMs(matchedStep) ?? 0) : 0;
      const durationMs = structuredDuration > 0 ? structuredDuration : logDuration;

      let startMs = 0;
      let hasTimestamp = false;
      if (matchedStep) {
        const atMs = new Date(matchedStep.at).getTime();
        if (!Number.isNaN(atMs)) {
          startMs = Math.max(0, atMs - originMs);
          hasTimestamp = true;
          matchedTimelineCount += 1;
        }
      }

      if (hasTimestamp) {
        const endMs = startMs + Math.max(durationMs, 1);
        if (endMs > maxEndMs) maxEndMs = endMs;
      }

      totalToolMs += durationMs;
      const status = normalizeWaterfallStatus(call.status, matchedStep?.failed);
      if (status === "error" || status === "denied") failedCount += 1;
      if (durationMs > slowestMs) slowestMs = durationMs;

      const parsedLogText = matchedStep ? splitToolText(matchedStep.text, matchedStep.tool) : null;
      return {
        key: call.id || `tc-${index}`,
        index: index + 1,
        name,
        summary: call.summary?.trim() || parsedLogText?.summary || undefined,
        status,
        rawStatus: call.status || matchedStep?.status,
        startMs,
        durationMs,
        argsDigest: call.args_digest || undefined,
        resultDigest: call.result_digest || undefined,
        output: matchedStep?.result?.trim() || undefined,
      };
    });

    const hasFullTimeline = matchedTimelineCount === rawItems.length && maxEndMs > 0;
    const timingMode: WaterfallTimingMode = hasFullTimeline ? "timeline" : "duration";
    const totalSpanMs = hasFullTimeline ? Math.max(maxEndMs, 1) : Math.max(slowestMs, 1);

    const items: WaterfallItem[] = rawItems.map((item) => {
      const isSlow = isSlowItem(item.durationMs, totalToolMs, rawItems.length);
      if (hasFullTimeline) {
        const offsetPct = Math.min(96, (item.startMs / totalSpanMs) * 100);
        const widthPct =
          item.durationMs > 0
            ? Math.max(2, Math.min(100 - offsetPct, (item.durationMs / totalSpanMs) * 100))
            : 2;
        return { ...item, offsetPct, widthPct, isSlow };
      }

      const widthPct =
        item.durationMs > 0 && slowestMs > 0
          ? Math.max(3, Math.min(100, (item.durationMs / slowestMs) * 100))
          : 0;
      return { ...item, startMs: 0, offsetPct: 0, widthPct, isSlow };
    });

    return {
      items,
      totalSpanMs: hasFullTimeline ? maxEndMs : totalToolMs,
      totalToolMs,
      failedCount,
      slowestMs,
      timingMode,
      source: matchedTimelineCount > 0 ? "merged" : "structured",
    };
  }

  if (toolSteps.length === 0) {
    return {
      items: [],
      totalSpanMs: 0,
      totalToolMs: 0,
      failedCount: 0,
      slowestMs: 0,
      timingMode: "timeline",
      source: "logs",
    };
  }

  const stepsByName = groupStepsByTool(toolSteps);
  const ambiguousLogTools = new Set<string>();
  for (const [key, bucket] of stepsByName.entries()) {
    if (hasOverlappingSteps(bucket)) ambiguousLogTools.add(key);
  }

  const originMs = resolveOriginMs(runStartedAt, toolSteps[0]);
  let maxEndMs = 0;
  let totalToolMs = 0;
  let failedCount = 0;
  let slowestMs = 0;

  const rawItems = toolSteps.map((step, index) => {
    const { name, summary } = splitToolText(step.text, step.tool);
    const toolKey = normalizeToolKey(step.tool || name);
    const ambiguous = ambiguousLogTools.has(toolKey);
    const startAt = new Date(step.at).getTime();
    const startMs = !Number.isNaN(startAt) ? Math.max(0, startAt - originMs) : index * 100;

    if (ambiguous) {
      if (startMs > maxEndMs) maxEndMs = startMs;
      return {
        key: step.key,
        index: index + 1,
        name: name || "Tool",
        summary,
        status: "ok" as WaterfallStatus,
        rawStatus: undefined,
        startMs,
        durationMs: 0,
        ambiguous: true,
        output: undefined,
      };
    }

    const durationMs = stepDurationMs(step) ?? 0;
    const endMs = startMs + Math.max(durationMs, 1);
    if (endMs > maxEndMs) maxEndMs = endMs;
    totalToolMs += durationMs;
    const running = !step.endAt && !step.failed && !step.status;
    const status = normalizeWaterfallStatus(step.status, step.failed, running);
    if (status === "error" || status === "denied") failedCount += 1;
    if (durationMs > slowestMs) slowestMs = durationMs;

    return {
      key: step.key,
      index: index + 1,
      name: name || "Tool",
      summary,
      status,
      rawStatus: step.status,
      startMs,
      durationMs,
      ambiguous: false,
      output: step.result?.trim() || undefined,
    };
  });

  const totalSpanMs = Math.max(maxEndMs, 1);
  const items: WaterfallItem[] = rawItems.map((item) => {
    const offsetPct = Math.min(96, (item.startMs / totalSpanMs) * 100);
    return {
      key: item.key,
      index: item.index,
      name: item.name,
      summary: item.summary,
      status: item.status,
      rawStatus: item.rawStatus,
      startMs: item.startMs,
      durationMs: item.durationMs,
      output: item.output,
      offsetPct,
      widthPct: item.ambiguous
        ? 0
        : Math.max(2, Math.min(100 - offsetPct, (Math.max(item.durationMs, totalSpanMs * 0.02) / totalSpanMs) * 100)),
      isSlow: !item.ambiguous && isSlowItem(item.durationMs, totalToolMs, rawItems.length),
    };
  });

  return {
    items,
    totalSpanMs: maxEndMs,
    totalToolMs,
    failedCount,
    slowestMs,
    timingMode: "timeline",
    source: "logs",
  };
}
