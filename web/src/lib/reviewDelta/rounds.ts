import type { Run, RunAttempt, RunFileChange, RunFileChanges, RunToolCall } from "../conversation";
import type { IncrementalFileEntry, IncrementalReviewSummary, ReviewCheckpoint, ReviewRound } from "./types";

/** Ordering and incremental diff computation across topic runs carrying file changes. */

/** Pads RFC3339 fractional seconds to 9 digits so lexicographical comparison matches chronological order. */
function normalizeTimestamp(raw: string): string {
  return raw.replace(/(?:\.(\d+))?Z$/, (_match, fraction: string | undefined) => `.${(fraction ?? "").padEnd(9, "0")}Z`);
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

/** Resolves a stable completion timestamp for ordering runs. */
export function runCompletedAt(run: Run, attempt?: RunAttempt): string {
  return attempt?.finished_at || run.updated_at || run.created_at;
}

/** Orders topic runs by completion time (tie-broken by run ID) and extracts rounds carrying file changes. */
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

/** Resolves the default baseline round ID; returns null if the saved checkpoint is outside the loaded window. */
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

/** Computes the incremental or cumulative file change view up to `targetRunId`. */
export function computeIncrementalReview(
  rounds: readonly ReviewRound[],
  options: {
    mode: "incremental" | "all";
    targetRunId?: string | null;
    baselineRunId?: string | null;
    checkpoint?: ReviewCheckpoint | null;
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
        const cpInAll = rounds.findIndex((round) => round.run.id === checkpoint.runId);
        if (cpInAll < 0) {
          checkpointMissing = true;
          priorRounds = [];
          includedRounds = scopedRounds;
        } else {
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
