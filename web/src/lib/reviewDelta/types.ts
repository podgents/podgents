import type { Run, RunAttempt, RunFileChanges } from "../conversation";

/** Domain types for incremental file review, checkpoints, and tool-call latency waterfalls. */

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
  status: IncrementalFileStatus;
  touches: number;
  roundIndices: number[];
  agentIds: string[];
  latestRoundIndex: number;
  latestRunId: string;
  latestAgentId: string;
  priorAdded?: number;
  priorRemoved?: number;
}

export interface IncrementalReviewSummary {
  mode: "incremental" | "all";
  targetRound: ReviewRound | null;
  baselineRound: ReviewRound | null;
  checkpointMissing: boolean;
  upToDate: boolean;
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
  /** Exact set of run IDs already reviewed when this checkpoint was recorded. */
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
  timingMode: WaterfallTimingMode;
  source: "structured" | "merged" | "logs";
}
