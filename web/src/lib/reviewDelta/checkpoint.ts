import type { ReviewCheckpoint, ReviewRound } from "./types";

/** Local persistence and pub/sub helpers for per-topic incremental review checkpoints. */

const CHECKPOINT_PREFIX = "podgents.reviewCheckpoint.";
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

/** Creates a checkpoint snapshot establishing or advancing the reviewed run set. */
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

/** Reports whether the saved review checkpoint falls outside the currently loaded rounds window. */
export function isCheckpointOutsideWindow(
  rounds: readonly ReviewRound[],
  checkpoint: ReviewCheckpoint | null,
): boolean {
  if (!checkpoint) return false;
  return !rounds.some((round) => round.run.id === checkpoint.runId);
}
