import type { Run, RunAttempt, RunFileChange, RunFileChanges, RunToolCall } from "./conversation";
import { splitToolText, stepDurationMs, type RunLogStep } from "@/components/topics/runLogSteps";

/**
 * Pure domain helpers for incremental change review, tool-call latency waterfalls,
 * review checkpoints, and source-attributed draft citations.
 */

export interface ReviewRound {
  /** 1-based chronological index among runs that recorded file changes in this topic. */
  index: number;
  run: Run;
  attempt: RunAttempt;
  changes: RunFileChanges;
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
  /** Most recent round index (1-based) in the active window that modified this path. */
  latestRoundIndex: number;
  /** Most recent run ID in the active window that modified this path. */
  latestRunId: string;
  /** Most recent agent ID in the active window that modified this path. */
  latestAgentId: string;
  /** Previous line additions/removals up through the baseline round, when status is "updated". */
  priorAdded?: number;
  priorRemoved?: number;
}

export interface IncrementalReviewSummary {
  mode: "incremental" | "all";
  targetRound: ReviewRound | null;
  baselineRound: ReviewRound | null;
  /** Rounds included in the current view window (chronological). */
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
}

export type WaterfallStatus = "ok" | "error" | "running" | "denied";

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
  source: "structured" | "logs";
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
    return {
      runId: parsed.runId,
      reviewedAt: typeof parsed.reviewedAt === "string" ? parsed.reviewedAt : new Date().toISOString(),
      base: typeof parsed.base === "string" ? parsed.base : undefined,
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

/** Orders topic runs chronologically and extracts rounds that carry usable file change items. */
export function buildReviewRounds(runs: readonly Run[]): ReviewRound[] {
  const sorted = [...runs].sort((a, b) => {
    const cmp = a.created_at.localeCompare(b.created_at);
    return cmp !== 0 ? cmp : a.id.localeCompare(b.id);
  });

  const rounds: ReviewRound[] = [];
  for (const run of sorted) {
    const found = fileChangesOf(run);
    if (!found) continue;
    const { attempt, changes } = found;
    // Skip unavailable snapshots that have neither items nor a clean zero-file sample.
    if (changes.reason && changes.items.length === 0) continue;
    if (changes.items.length === 0) continue;
    rounds.push({
      index: rounds.length + 1,
      run,
      attempt,
      changes,
      fileCount: changes.items.length,
      totalAdded: changes.total_added,
      totalRemoved: changes.total_removed,
    });
  }
  return rounds;
}

/** Resolves the default baseline round ID: prefers a valid saved checkpoint strictly before the target, else the immediate predecessor round. */
export function resolveDefaultBaselineId(
  rounds: readonly ReviewRound[],
  targetRunId: string | null,
  checkpoint: ReviewCheckpoint | null,
): string | null {
  if (rounds.length < 2 || !targetRunId) return null;
  const targetIdx = rounds.findIndex((round) => round.run.id === targetRunId);
  if (targetIdx <= 0) return null;

  if (checkpoint) {
    const cpIdx = rounds.findIndex((round) => round.run.id === checkpoint.runId);
    if (cpIdx >= 0 && cpIdx < targetIdx) {
      return rounds[cpIdx]!.run.id;
    }
  }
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
  existing.latestRoundIndex = round.index;
  existing.latestRunId = round.run.id;
  existing.latestAgentId = round.run.agent_id;
}

/**
 * Computes the incremental or cumulative file change view up to `targetRunId`.
 * When `mode === "incremental"` and `baselineRunId` precedes `targetRunId`, only rounds
 * strictly after the baseline are included, and files are classified as `new` vs `updated`.
 */
export function computeIncrementalReview(
  rounds: readonly ReviewRound[],
  options: {
    mode: "incremental" | "all";
    targetRunId?: string | null;
    baselineRunId?: string | null;
  },
): IncrementalReviewSummary {
  if (rounds.length === 0) {
    return {
      mode: options.mode,
      targetRound: null,
      baselineRound: null,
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

  let baselineIdx = -1;
  if (options.mode === "incremental" && options.baselineRunId) {
    const idx = rounds.findIndex((round) => round.run.id === options.baselineRunId);
    if (idx >= 0 && idx < safeTargetIdx) {
      baselineIdx = idx;
    }
  }

  const baselineRound = baselineIdx >= 0 ? rounds[baselineIdx]! : null;
  const priorRounds = baselineIdx >= 0 ? rounds.slice(0, baselineIdx + 1) : [];
  const includedRounds = baselineIdx >= 0 ? rounds.slice(baselineIdx + 1, safeTargetIdx + 1) : rounds.slice(0, safeTargetIdx + 1);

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
      addFileChangeToMap(fileMap, item, round, baselineRound ? priorFiles : null);
    }
  }

  const files = [...fileMap.values()].sort((a, b) => {
    // New files first in incremental review, then largest line delta, then path order.
    if (baselineRound && a.status !== b.status) {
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
  if (DENIED_STATUSES.has(normalized)) return "denied";
  if (failed || FAILURE_STATUSES.has(normalized)) return "error";
  if (running || RUNNING_STATUSES.has(normalized)) return "running";
  return "ok";
}

/**
 * Builds a waterfall timeline from structured `attempt.tool_calls`, falling back to
 * timestamped tool steps parsed from run logs when structured calls are not yet reported.
 */
export function buildToolWaterfall(
  toolCalls: readonly RunToolCall[],
  logSteps: readonly RunLogStep[] = [],
  runStartedAt?: string,
): WaterfallSummary {
  if (toolCalls.length > 0) {
    let cursorMs = 0;
    let totalToolMs = 0;
    let failedCount = 0;
    let slowestMs = 0;

    const rawItems = toolCalls.map((call, index) => {
      const durationMs = Math.max(0, call.duration_ms ?? 0);
      const startMs = cursorMs;
      cursorMs += Math.max(durationMs, 1);
      totalToolMs += durationMs;
      const status = normalizeWaterfallStatus(call.status);
      if (status === "error" || status === "denied") failedCount += 1;
      if (durationMs > slowestMs) slowestMs = durationMs;

      return {
        key: call.id || `tc-${index}`,
        index: index + 1,
        name: call.name?.trim() || "Tool",
        summary: call.summary?.trim() || undefined,
        status,
        rawStatus: call.status,
        startMs,
        durationMs,
        argsDigest: call.args_digest || undefined,
        resultDigest: call.result_digest || undefined,
      };
    });

    const totalSpanMs = Math.max(cursorMs, 1);
    const items: WaterfallItem[] = rawItems.map((item) => {
      const share = totalToolMs > 0 ? item.durationMs / totalToolMs : 0;
      return {
        ...item,
        offsetPct: Math.min(98, (item.startMs / totalSpanMs) * 100),
        widthPct: Math.max(2, Math.min(100, (Math.max(item.durationMs, 1) / totalSpanMs) * 100)),
        isSlow: item.durationMs > 0 && (item.durationMs >= SLOW_DURATION_MS || (rawItems.length > 1 && share >= SLOW_SHARE_RATIO)),
      };
    });

    return {
      items,
      totalSpanMs: totalToolMs > 0 ? totalToolMs : totalSpanMs,
      totalToolMs,
      failedCount,
      slowestMs,
      source: "structured",
    };
  }

  const toolSteps = logSteps.filter((step) => step.kind === "tool");
  if (toolSteps.length === 0) {
    return { items: [], totalSpanMs: 0, totalToolMs: 0, failedCount: 0, slowestMs: 0, source: "logs" };
  }

  const parsedStart = runStartedAt ? new Date(runStartedAt).getTime() : Number.NaN;
  const firstStepAt = new Date(toolSteps[0]!.at).getTime();
  const originMs = !Number.isNaN(parsedStart) ? parsedStart : !Number.isNaN(firstStepAt) ? firstStepAt : 0;

  let maxEndMs = 0;
  let totalToolMs = 0;
  let failedCount = 0;
  let slowestMs = 0;

  const rawItems = toolSteps.map((step, index) => {
    const startAt = new Date(step.at).getTime();
    const startMs = !Number.isNaN(startAt) ? Math.max(0, startAt - originMs) : index * 100;
    const durationMs = stepDurationMs(step) ?? 0;
    const endMs = startMs + Math.max(durationMs, 1);
    if (endMs > maxEndMs) maxEndMs = endMs;
    totalToolMs += durationMs;
    const running = !step.endAt && !step.failed && !step.status;
    const status = normalizeWaterfallStatus(step.status, step.failed, running);
    if (status === "error" || status === "denied") failedCount += 1;
    if (durationMs > slowestMs) slowestMs = durationMs;

    const { name, summary } = splitToolText(step.text, step.tool);
    return {
      key: step.key,
      index: index + 1,
      name: name || "Tool",
      summary,
      status,
      rawStatus: step.status,
      startMs,
      durationMs,
      output: step.result?.trim() || undefined,
    };
  });

  const totalSpanMs = Math.max(maxEndMs, 1);
  const items: WaterfallItem[] = rawItems.map((item) => {
    const share = totalToolMs > 0 ? item.durationMs / totalToolMs : 0;
    return {
      ...item,
      offsetPct: Math.min(96, (item.startMs / totalSpanMs) * 100),
      widthPct: Math.max(2, Math.min(100 - Math.min(96, (item.startMs / totalSpanMs) * 100), (Math.max(item.durationMs, totalSpanMs * 0.02) / totalSpanMs) * 100)),
      isSlow: item.durationMs > 0 && (item.durationMs >= SLOW_DURATION_MS || (rawItems.length > 1 && share >= SLOW_SHARE_RATIO)),
    };
  });

  return {
    items,
    totalSpanMs,
    totalToolMs,
    failedCount,
    slowestMs,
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

/** Formats source-attributed file citations to write back into the topic composer draft. */
export function formatFilesCitation(options: {
  files: ReadonlyArray<{ path: string; fromPath?: string; added: number; removed: number; binary?: boolean; untracked?: boolean }>;
  agentName?: string;
  roundLabel?: string;
}): string {
  const { files, roundLabel } = options;
  if (files.length === 0) return "";
  const lines = files.map((file) => {
    const pathText = file.fromPath ? `\`${file.fromPath}\` → \`${file.path}\`` : `\`${file.path}\``;
    const stats = formatFileDelta(file);
    const meta = [stats, roundLabel].filter(Boolean).join(" · ");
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
