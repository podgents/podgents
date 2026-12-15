import type { Run, RunAttempt, RunFileChange, RunFileChanges, RunToolCall } from "./conversation";
import { splitToolText, stepDurationMs, type RunLogStep } from "@/components/topics/runLogSteps";

/**
 * Pure domain helpers for incremental change review, tool-call latency waterfalls,
 * review checkpoints, and source-attributed draft citations.
 */

export interface ReviewRound {
  /** 1-based completion-order index among runs that recorded file changes in this topic. */
  index: number;
  run: Run;
  attempt: RunAttempt;
  changes: RunFileChanges;
  /** Stable completion timestamp used for ordering concurrent runs. */
  completedAt: string;
  fileCount: number;
  totalAdded: number;
  totalRemoved: number;
}

export type IncrementalFileStatus = "new" | "updated";

export interface IncrementalFileEntry {
  path: string;
  fromPath?: string;
  added: number;
  removed: number;
  binary: boolean;
  untracked: boolean;
  /** Whether the file was newly introduced after the baseline or re-edited since the baseline. */
  status: IncrementalFileStatus;
  /** Number of rounds in the active window that touched this path. */
  touches: number;
  /** Distinct chronological round indices in the active window that modified this path. */
  roundIndices: number[];
  /** Distinct agent IDs in the active window that modified this path. */
  agentIds: string[];
  /** Most recent round index (1-based) in the active window that modified this path. */
  latestRoundIndex: number;
  /** Most recent run ID in the active window that modified this path. */
  latestRunId: string;
  /** Most recent agent ID in the active window that modified this path. */
  latestAgentId: string;
  /** Previous line additions/removals up through the baseline, when status is "updated". */
  priorAdded?: number;
  priorRemoved?: number;
}

export interface IncrementalReviewSummary {
  mode: "incremental" | "all";
  targetRound: ReviewRound | null;
  baselineRound: ReviewRound | null;
  /** True when the saved review checkpoint is not present in the loaded run window. */
  checkpointMissing: boolean;
  /** True when every round up to the target has already been reviewed in the saved checkpoint. */
  upToDate: boolean;
  /** Rounds included in the current view window (completion order). */
  includedRounds: ReviewRound[];
  files: IncrementalFileEntry[];
  totalAdded: number;
  totalRemoved: number;
  newFileCount: number;
  updatedFileCount: number;
  truncated: boolean;
}

export interface ReviewCheckpoint {
  runId: string;
  reviewedAt: string;
  base?: string;
  /** Exact set of run IDs already reviewed when this checkpoint was recorded (prevents concurrent-run omissions). */
  reviewedRunIds?: string[];
}

export type WaterfallStatus = "ok" | "error" | "running" | "denied";
export type WaterfallTimingMode = "timeline" | "duration";

export interface WaterfallItem {
  key: string;
  index: number;
  name: string;
  summary?: string;
  status: WaterfallStatus;
  rawStatus?: string;
  startMs: number;
  durationMs: number;
  offsetPct: number;
  widthPct: number;
  isSlow: boolean;
  argsDigest?: string;
  resultDigest?: string;
  output?: string;
}

export interface WaterfallSummary {
  items: WaterfallItem[];
  totalSpanMs: number;
  totalToolMs: number;
  failedCount: number;
  slowestMs: number;
  /** "timeline" plots real start offsets from logs (showing concurrency); "duration" plots durations from 0%. */
  timingMode: WaterfallTimingMode;
  source: "structured" | "merged" | "logs";
}

const CHECKPOINT_PREFIX = "podgents.reviewCheckpoint.";
const FAILURE_STATUSES = new Set(["failed", "error", "errored", "timeout", "timed_out"]);
const DENIED_STATUSES = new Set(["denied", "rejected", "blocked"]);
const RUNNING_STATUSES = new Set(["running", "pending", "in_progress"]);
const SLOW_DURATION_MS = 3000;
const SLOW_SHARE_RATIO = 0.3;

const checkpointListeners = new Map<string, Set<() => void>>();

function checkpointKey(scope: string): string {
  return `${CHECKPOINT_PREFIX}${scope}`;
}

/** Pads RFC3339 fractional seconds to 9 digits so lexicographical comparison matches chronological order. */
function normalizeTimestamp(raw: string): string {
  return raw.replace(/(?:\.(\d+))?Z$/, (_match, fraction: string | undefined) => `.${(fraction ?? "").padEnd(9, "0")}Z`);
}

/** Builds a storage scope key for a topic's review checkpoint. */
export function reviewCheckpointScope(workspaceId: string | undefined, topicId: string): string {
  return `${workspaceId ?? "default"}:${topicId}`;
}

/** Reads the last reviewed run checkpoint for a topic. */
export function readReviewCheckpoint(scope: string): ReviewCheckpoint | null {
  try {
    const raw = window.localStorage.getItem(checkpointKey(scope));
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<ReviewCheckpoint>;
    if (!parsed || typeof parsed.runId !== "string" || !parsed.runId) return null;
    const reviewedRunIds = Array.isArray(parsed.reviewedRunIds)
      ? parsed.reviewedRunIds.filter((id): id is string => typeof id === "string" && id.length > 0)
      : undefined;
    return {
      runId: parsed.runId,
      reviewedAt: typeof parsed.reviewedAt === "string" ? parsed.reviewedAt : new Date().toISOString(),
      base: typeof parsed.base === "string" ? parsed.base : undefined,
      ...(reviewedRunIds && reviewedRunIds.length > 0 ? { reviewedRunIds } : {}),
    };
  } catch {
    return null;
  }
}

/** Persists the last reviewed run checkpoint and notifies in-page listeners. */
export function writeReviewCheckpoint(scope: string, checkpoint: ReviewCheckpoint | null): void {
  try {
    if (checkpoint) {
      window.localStorage.setItem(checkpointKey(scope), JSON.stringify(checkpoint));
    } else {
      window.localStorage.removeItem(checkpointKey(scope));
    }
  } catch {
    /* Storage unavailable in private mode or quota exceeded */
  }
  const listeners = checkpointListeners.get(scope);
  if (listeners) {
    for (const listener of listeners) listener();
  }
}

/** Subscribes to review checkpoint updates for the given topic scope. */
export function subscribeReviewCheckpoint(scope: string, listener: () => void): () => void {
  let set = checkpointListeners.get(scope);
  if (!set) {
    set = new Set();
    checkpointListeners.set(scope, set);
  }
  set.add(listener);
  return () => {
    const current = checkpointListeners.get(scope);
    if (!current) return;
    current.delete(listener);
    if (current.size === 0) checkpointListeners.delete(scope);
  };
}

/**
 * Creates a checkpoint snapshot:
 * - On the first checkpoint (no `previous`), establishes the baseline through `targetRunId`.
 * - On subsequent checkpoints, merges only the exact `includedRounds` shown to the reviewer so
 *   skipped intermediate rounds remain unreviewed.
 */
export function createReviewCheckpoint(
  includedRounds: readonly ReviewRound[],
  targetRunId: string,
  previous?: ReviewCheckpoint | null,
  base?: string,
  allRounds?: readonly ReviewRound[],
): ReviewCheckpoint {
  const reviewed = new Set<string>(previous?.reviewedRunIds ?? []);
  if (previous?.runId) reviewed.add(previous.runId);
  if (!previous && allRounds && allRounds.length > 0) {
    const targetIdx = allRounds.findIndex((round) => round.run.id === targetRunId);
    const end = targetIdx >= 0 ? targetIdx : allRounds.length - 1;
    for (let i = 0; i <= end; i += 1) {
      reviewed.add(allRounds[i]!.run.id);
    }
  } else {
    for (const round of includedRounds) {
      reviewed.add(round.run.id);
    }
  }
  reviewed.add(targetRunId);
  return {
    runId: targetRunId,
    reviewedAt: new Date().toISOString(),
    base,
    reviewedRunIds: [...reviewed],
  };
}

/** Selects the primary attempt for a run: prefers current_attempt_id, otherwise the last attempt. */
export function latestAttemptOf(run: Run): RunAttempt | undefined {
  const attempts = run.attempts ?? [];
  if (attempts.length === 0) return undefined;
  if (run.current_attempt_id) {
    const matched = attempts.find((item) => item.attempt_id === run.current_attempt_id);
    if (matched) return matched;
  }
  return attempts[attempts.length - 1];
}

/** Returns the latest attempt that reported file_changes along with those stats. */
export function fileChangesOf(run: Run): { attempt: RunAttempt; changes: RunFileChanges } | null {
  const attempts = run.attempts ?? [];
  for (let i = attempts.length - 1; i >= 0; i -= 1) {
    const attempt = attempts[i];
    if (attempt?.file_changes) {
      return { attempt, changes: attempt.file_changes };
    }
  }
  return null;
}

/** Returns structured tool calls from the latest attempt that recorded them. */
export function toolCallsOf(run: Run): RunToolCall[] {
  const attempts = run.attempts ?? [];
  for (let i = attempts.length - 1; i >= 0; i -= 1) {
    const attempt = attempts[i];
    if (attempt?.tool_calls && attempt.tool_calls.length > 0) {
      return attempt.tool_calls;
    }
  }
  return [];
}

/** Resolves a stable completion timestamp for ordering runs so late-finishing concurrent runs appear after earlier completions. */
export function runCompletedAt(run: Run, attempt?: RunAttempt): string {
  return attempt?.finished_at || run.updated_at || run.created_at;
}

/** Orders topic runs by completion time (tie-broken by run ID) and extracts rounds carrying file change items. */
export function buildReviewRounds(runs: readonly Run[]): ReviewRound[] {
  const candidates: Array<{ run: Run; attempt: RunAttempt; changes: RunFileChanges; completedAt: string }> = [];
  for (const run of runs) {
    const found = fileChangesOf(run);
    if (!found) continue;
    const { attempt, changes } = found;
    if (changes.items.length === 0) continue;
    candidates.push({
      run,
      attempt,
      changes,
      completedAt: runCompletedAt(run, attempt),
    });
  }

  candidates.sort((a, b) => {
    const cmp = normalizeTimestamp(a.completedAt).localeCompare(normalizeTimestamp(b.completedAt));
    return cmp !== 0 ? cmp : a.run.id.localeCompare(b.run.id);
  });

  return candidates.map((entry, idx) => ({
    index: idx + 1,
    run: entry.run,
    attempt: entry.attempt,
    changes: entry.changes,
    completedAt: entry.completedAt,
    fileCount: entry.changes.items.length,
    totalAdded: entry.changes.total_added,
    totalRemoved: entry.changes.total_removed,
  }));
}

/** Reports whether the saved review checkpoint falls outside the currently loaded rounds window. */
export function isCheckpointOutsideWindow(
  rounds: readonly ReviewRound[],
  checkpoint: ReviewCheckpoint | null,
): boolean {
  if (!checkpoint) return false;
  return !rounds.some((round) => round.run.id === checkpoint.runId);
}

/** Resolves the default baseline round ID: returns null if the saved checkpoint is outside the loaded window (never silently drops intermediate rounds). */
export function resolveDefaultBaselineId(
  rounds: readonly ReviewRound[],
  targetRunId: string | null,
  checkpoint: ReviewCheckpoint | null,
): string | null {
  if (rounds.length === 0 || !targetRunId) return null;
  const targetIdx = rounds.findIndex((round) => round.run.id === targetRunId);
  if (targetIdx < 0) return null;

  if (checkpoint) {
    const cpIdx = rounds.findIndex((round) => round.run.id === checkpoint.runId);
    if (cpIdx < 0) return null;
    if (cpIdx <= targetIdx) return rounds[cpIdx]!.run.id;
  }

  if (targetIdx === 0) return null;
  return rounds[targetIdx - 1]!.run.id;
}

function addFileChangeToMap(
  map: Map<string, IncrementalFileEntry>,
  item: RunFileChange,
  round: ReviewRound,
  priorMap: Map<string, { added: number; removed: number }> | null,
) {
  const existing = map.get(item.path);
  const prior = priorMap?.get(item.path);
  if (!existing) {
    map.set(item.path, {
      path: item.path,
      fromPath: item.from_path,
      added: item.added,
      removed: item.removed,
      binary: Boolean(item.binary),
      untracked: Boolean(item.untracked),
      status: prior ? "updated" : "new",
      touches: 1,
      roundIndices: [round.index],
      agentIds: [round.run.agent_id],
      latestRoundIndex: round.index,
      latestRunId: round.run.id,
      latestAgentId: round.run.agent_id,
      ...(prior ? { priorAdded: prior.added, priorRemoved: prior.removed } : {}),
    });
    return;
  }

  existing.added += item.added;
  existing.removed += item.removed;
  existing.binary = existing.binary || Boolean(item.binary);
  existing.untracked = existing.untracked && Boolean(item.untracked);
  if (item.from_path && !existing.fromPath) existing.fromPath = item.from_path;
  existing.touches += 1;
  if (!existing.roundIndices.includes(round.index)) existing.roundIndices.push(round.index);
  if (!existing.agentIds.includes(round.run.agent_id)) existing.agentIds.push(round.run.agent_id);
  existing.latestRoundIndex = round.index;
  existing.latestRunId = round.run.id;
  existing.latestAgentId = round.run.agent_id;
}

/**
 * Computes the incremental or cumulative file change view up to `targetRunId`.
 *
 * When `checkpoint` is active in incremental mode:
 * - If the checkpoint is outside the loaded run window, `checkpointMissing` is flagged and all loaded rounds
 *   up to the target are shown rather than silently falling back to the previous round.
 * - If the checkpoint records `reviewedRunIds`, every round not in that set is included in the delta so
 *   concurrent runs that started earlier and finished later are never missed.
 */
export function computeIncrementalReview(
  rounds: readonly ReviewRound[],
  options: {
    mode: "incremental" | "all";
    targetRunId?: string | null;
    baselineRunId?: string | null;
    checkpoint?: ReviewCheckpoint | null;
    /** When true and no explicit baselineRunId override is set, evaluates against `checkpoint` membership. */
    useCheckpoint?: boolean;
  },
): IncrementalReviewSummary {
  if (rounds.length === 0) {
    return {
      mode: options.mode,
      targetRound: null,
      baselineRound: null,
      checkpointMissing: Boolean(options.checkpoint),
      upToDate: false,
      includedRounds: [],
      files: [],
      totalAdded: 0,
      totalRemoved: 0,
      newFileCount: 0,
      updatedFileCount: 0,
      truncated: false,
    };
  }

  const targetIdx = options.targetRunId
    ? rounds.findIndex((round) => round.run.id === options.targetRunId)
    : rounds.length - 1;
  const safeTargetIdx = targetIdx >= 0 ? targetIdx : rounds.length - 1;
  const targetRound = rounds[safeTargetIdx]!;
  const scopedRounds = rounds.slice(0, safeTargetIdx + 1);

  let baselineRound: ReviewRound | null = null;
  let priorRounds: ReviewRound[] = [];
  let includedRounds: ReviewRound[] = scopedRounds;
  let checkpointMissing = false;
  let upToDate = false;

  if (options.mode === "incremental") {
    const checkpoint = options.checkpoint ?? null;
    const usingCheckpoint = Boolean(options.useCheckpoint && checkpoint);

    if (usingCheckpoint && checkpoint) {
      const cpIdx = scopedRounds.findIndex((round) => round.run.id === checkpoint.runId);
      if (cpIdx < 0) {
        // Checkpoint is outside the loaded window (or after the inspected run): never silently fall back.
        const cpInAll = rounds.findIndex((round) => round.run.id === checkpoint.runId);
        if (cpInAll < 0) {
          checkpointMissing = true;
          priorRounds = [];
          includedRounds = scopedRounds;
        } else {
          // Inspected run is older than the checkpoint: compare against its immediate predecessor if any.
          const fallbackIdx = safeTargetIdx > 0 ? safeTargetIdx - 1 : -1;
          baselineRound = fallbackIdx >= 0 ? scopedRounds[fallbackIdx]! : null;
          priorRounds = fallbackIdx >= 0 ? scopedRounds.slice(0, fallbackIdx + 1) : [];
          includedRounds = fallbackIdx >= 0 ? scopedRounds.slice(fallbackIdx + 1) : scopedRounds;
        }
      } else {
        baselineRound = scopedRounds[cpIdx]!;
        if (checkpoint.reviewedRunIds && checkpoint.reviewedRunIds.length > 0) {
          const reviewedSet = new Set(checkpoint.reviewedRunIds);
          reviewedSet.add(checkpoint.runId);
          priorRounds = scopedRounds.filter((round) => reviewedSet.has(round.run.id));
          includedRounds = scopedRounds.filter((round) => !reviewedSet.has(round.run.id));
        } else {
          priorRounds = scopedRounds.slice(0, cpIdx + 1);
          includedRounds = scopedRounds.slice(cpIdx + 1);
        }
        upToDate = includedRounds.length === 0;
      }
    } else if (options.baselineRunId) {
      const idx = scopedRounds.findIndex((round) => round.run.id === options.baselineRunId);
      if (idx >= 0 && idx < safeTargetIdx) {
        baselineRound = scopedRounds[idx]!;
        priorRounds = scopedRounds.slice(0, idx + 1);
        includedRounds = scopedRounds.slice(idx + 1);
      }
    }
  }

  const priorFiles = new Map<string, { added: number; removed: number }>();
  for (const round of priorRounds) {
    for (const item of round.changes.items) {
      const prev = priorFiles.get(item.path);
      if (prev) {
        prev.added += item.added;
        prev.removed += item.removed;
      } else {
        priorFiles.set(item.path, { added: item.added, removed: item.removed });
      }
    }
  }

  const fileMap = new Map<string, IncrementalFileEntry>();
  let truncated = false;
  for (const round of includedRounds) {
    if (round.changes.truncated) truncated = true;
    for (const item of round.changes.items) {
      addFileChangeToMap(fileMap, item, round, priorRounds.length > 0 ? priorFiles : null);
    }
  }

  const files = [...fileMap.values()].sort((a, b) => {
    if (priorRounds.length > 0 && a.status !== b.status) {
      return a.status === "new" ? -1 : 1;
    }
    const deltaDiff = b.added + b.removed - (a.added + a.removed);
    if (deltaDiff !== 0) return deltaDiff;
    return a.path.localeCompare(b.path);
  });

  let totalAdded = 0;
  let totalRemoved = 0;
  let newFileCount = 0;
  let updatedFileCount = 0;
  for (const file of files) {
    totalAdded += file.added;
    totalRemoved += file.removed;
    if (file.status === "updated") updatedFileCount += 1;
    else newFileCount += 1;
  }

  return {
    mode: options.mode,
    targetRound,
    baselineRound,
    checkpointMissing,
    upToDate,
    includedRounds,
    files,
    totalAdded,
    totalRemoved,
    newFileCount,
    updatedFileCount,
    truncated,
  };
}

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

/**
 * Checks whether same-named tool log steps overlap in time or have missing end timestamps.
 * Overlapping same-named calls cannot be paired reliably via FIFO log order.
 */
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

/**
 * Builds a tool latency waterfall by combining structured `attempt.tool_calls` with
 * timestamped tool steps parsed from run logs.
 *
 * - Structured terminal status always takes precedence over log heuristics.
 * - Same-named log steps are merged only when they are strictly non-overlapping and match
 *   the structured call count for that tool name; otherwise log timing/output is skipped to
 *   avoid swapping concurrent results.
 * - When only structured durations are available without reliable timestamps, bars are plotted
 *   from 0% (`timingMode: "duration"`) instead of fabricating a serial timeline.
 */
export function buildToolWaterfall(
  toolCalls: readonly RunToolCall[],
  logSteps: readonly RunLogStep[] = [],
  runStartedAt?: string,
): WaterfallSummary {
  const toolSteps = logSteps.filter((step) => step.kind === "tool");

  if (toolCalls.length > 0) {
    const stepsByName = new Map<string, RunLogStep[]>();
    for (const step of toolSteps) {
      const key = normalizeToolKey(step.tool || splitToolText(step.text, step.tool).name);
      const bucket = stepsByName.get(key) ?? [];
      bucket.push(step);
      stepsByName.set(key, bucket);
    }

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

    const parsedStart = runStartedAt ? new Date(runStartedAt).getTime() : Number.NaN;
    const firstStepAt = toolSteps[0] ? new Date(toolSteps[0].at).getTime() : Number.NaN;
    const originMs = !Number.isNaN(parsedStart) ? parsedStart : !Number.isNaN(firstStepAt) ? firstStepAt : 0;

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
        hasTimestamp,
        argsDigest: call.args_digest || undefined,
        resultDigest: call.result_digest || undefined,
        output: matchedStep?.result?.trim() || undefined,
      };
    });

    const hasFullTimeline = matchedTimelineCount === rawItems.length && maxEndMs > 0;
    const timingMode: WaterfallTimingMode = hasFullTimeline ? "timeline" : "duration";
    const totalSpanMs = hasFullTimeline ? Math.max(maxEndMs, 1) : Math.max(slowestMs, 1);

    const items: WaterfallItem[] = rawItems.map((item) => {
      const share = totalToolMs > 0 ? item.durationMs / totalToolMs : 0;
      const isSlow =
        item.durationMs > 0 &&
        (item.durationMs >= SLOW_DURATION_MS || (rawItems.length > 1 && share >= SLOW_SHARE_RATIO));

      if (hasFullTimeline) {
        const offsetPct = Math.min(96, (item.startMs / totalSpanMs) * 100);
        const widthPct =
          item.durationMs > 0
            ? Math.max(2, Math.min(100 - offsetPct, (item.durationMs / totalSpanMs) * 100))
            : 2;
        return {
          key: item.key,
          index: item.index,
          name: item.name,
          summary: item.summary,
          status: item.status,
          rawStatus: item.rawStatus,
          startMs: item.startMs,
          durationMs: item.durationMs,
          offsetPct,
          widthPct,
          isSlow,
          argsDigest: item.argsDigest,
          resultDigest: item.resultDigest,
          output: item.output,
        };
      }

      const widthPct =
        item.durationMs > 0 && slowestMs > 0
          ? Math.max(3, Math.min(100, (item.durationMs / slowestMs) * 100))
          : 0;
      return {
        key: item.key,
        index: item.index,
        name: item.name,
        summary: item.summary,
        status: item.status,
        rawStatus: item.rawStatus,
        startMs: 0,
        durationMs: item.durationMs,
        offsetPct: 0,
        widthPct,
        isSlow,
        argsDigest: item.argsDigest,
        resultDigest: item.resultDigest,
        output: item.output,
      };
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

  const stepsByName = new Map<string, RunLogStep[]>();
  for (const step of toolSteps) {
    const key = normalizeToolKey(step.tool || splitToolText(step.text, step.tool).name);
    const bucket = stepsByName.get(key) ?? [];
    bucket.push(step);
    stepsByName.set(key, bucket);
  }
  const ambiguousLogTools = new Set<string>();
  for (const [key, bucket] of stepsByName.entries()) {
    if (hasOverlappingSteps(bucket)) ambiguousLogTools.add(key);
  }

  const parsedStart = runStartedAt ? new Date(runStartedAt).getTime() : Number.NaN;
  const firstStepAt = new Date(toolSteps[0]!.at).getTime();
  const originMs = !Number.isNaN(parsedStart) ? parsedStart : !Number.isNaN(firstStepAt) ? firstStepAt : 0;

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
      // Overlapping same-named log calls cannot reliably attribute FIFO results; keep start info only.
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
    const share = totalToolMs > 0 ? item.durationMs / totalToolMs : 0;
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
      isSlow: !item.ambiguous && item.durationMs > 0 && (item.durationMs >= SLOW_DURATION_MS || (rawItems.length > 1 && share >= SLOW_SHARE_RATIO)),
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

/** Splits a repository-relative path into directory prefix and file name for compact display. */
export function splitFilePath(filePath: string): { dir: string; name: string } {
  const slash = filePath.lastIndexOf("/");
  if (slash < 0) return { dir: "", name: filePath };
  return { dir: filePath.slice(0, slash + 1), name: filePath.slice(slash + 1) };
}

/** Formats concise line-delta text for a single file change. */
export function formatFileDelta(file: { added: number; removed: number; binary?: boolean; untracked?: boolean }): string {
  if (file.binary) return "binary";
  const parts: string[] = [];
  if (file.added > 0 || file.removed === 0) parts.push(`+${file.added}`);
  if (file.removed > 0) parts.push(`-${file.removed}`);
  return parts.join(" ");
}

/** Formats distinct round indices as `#2` or `#1,#2`. */
export function formatRoundIndices(indices: readonly number[]): string | undefined {
  if (indices.length === 0) return undefined;
  return indices.map((n) => `#${n}`).join(",");
}

/**
 * Returns the single agent name to auto-mention when every cited file belongs exclusively
 * to one agent; returns undefined for mixed-author selections so no one is mis-attributed.
 */
export function resolveCitationMention(
  files: ReadonlyArray<{ agentIds?: readonly string[] }>,
  resolveAgentName?: (agentId: string) => string | undefined,
): string | undefined {
  if (!resolveAgentName) return undefined;
  const distinct = new Set<string>();
  for (const file of files) {
    for (const id of file.agentIds ?? []) {
      if (id) distinct.add(id);
    }
  }
  if (distinct.size !== 1) return undefined;
  const [onlyId] = distinct;
  return onlyId ? resolveAgentName(onlyId) : undefined;
}

/** Formats source-attributed file citations with per-file round and author provenance. */
export function formatFilesCitation(options: {
  files: ReadonlyArray<{
    path: string;
    fromPath?: string;
    added: number;
    removed: number;
    binary?: boolean;
    untracked?: boolean;
    roundIndices?: readonly number[];
    agentIds?: readonly string[];
  }>;
  roundLabel?: string;
  resolveAgentName?: (agentId: string) => string | undefined;
}): string {
  const { files, roundLabel, resolveAgentName } = options;
  if (files.length === 0) return "";

  const allAgents = new Set<string>();
  for (const file of files) {
    for (const id of file.agentIds ?? []) {
      if (id) allAgents.add(id);
    }
  }
  const mixedAuthors = allAgents.size > 1;

  const lines = files.map((file) => {
    const pathText = file.fromPath ? `\`${file.fromPath}\` → \`${file.path}\`` : `\`${file.path}\``;
    const stats = formatFileDelta(file);
    const roundsText = file.roundIndices && file.roundIndices.length > 0 ? formatRoundIndices(file.roundIndices) : roundLabel;
    const authorsText =
      mixedAuthors && resolveAgentName && file.agentIds && file.agentIds.length > 0
        ? file.agentIds
            .map((id) => resolveAgentName(id))
            .filter((name): name is string => Boolean(name))
            .join(", ")
        : undefined;
    const meta = [stats, roundsText, authorsText].filter(Boolean).join(" · ");
    return `> ${pathText}${meta ? ` (${meta})` : ""}`;
  });
  return `${lines.join("\n")}\n\n`;
}

/** Formats a selected diff code snippet with file path and optional hunk header for topic composer citation. */
export function formatDiffSnippetCitation(options: {
  path: string;
  lines: readonly string[];
  hunkHeader?: string;
}): string {
  const { path, lines, hunkHeader } = options;
  const header = hunkHeader ? `> \`${path}\` · \`${hunkHeader.trim()}\`` : `> \`${path}\``;
  if (lines.length === 0) return `${header}\n\n`;
  return `${header}\n\`\`\`diff\n${lines.join("\n")}\n\`\`\`\n\n`;
}

/** Formats a single tool call citation with duration and summary for targeted feedback. */
export function formatToolCallCitation(options: {
  name: string;
  summary?: string;
  durationText?: string;
  status?: WaterfallStatus;
}): string {
  const parts = [`\`${options.name}\``];
  if (options.summary) parts.push(options.summary);
  const tail = [options.durationText, options.status && options.status !== "ok" ? options.status : undefined]
    .filter(Boolean)
    .join(" · ");
  return `> ${parts.join(": ")}${tail ? ` (${tail})` : ""}\n\n`;
}
