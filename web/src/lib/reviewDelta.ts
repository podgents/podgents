import { splitToolText, stepDurationMs, type RunLogStep } from "@/components/topics/runLogSteps";
import type { Run, RunAttempt, RunFileChange, RunFileChanges, RunToolCall } from "./conversation";

/** Incremental file review, checkpoint persistence, tool-call latency waterfalls, and citations. */

export interface ReviewRound { index: number; run: Run; attempt: RunAttempt; changes: RunFileChanges; completedAt: string; fileCount: number; totalAdded: number; totalRemoved: number; }
export type IncrementalFileStatus = "new" | "updated";
export type WaterfallStatus = "ok" | "error" | "running" | "denied";
export type WaterfallTimingMode = "timeline" | "duration";
export interface IncrementalFileEntry {
  path: string; fromPath?: string; added: number; removed: number; binary: boolean; untracked: boolean; status: IncrementalFileStatus;
  touches: number; roundIndices: number[]; agentIds: string[]; latestRoundIndex: number; latestRunId: string; latestAgentId: string;
  priorAdded?: number; priorRemoved?: number;
}
export interface IncrementalReviewSummary {
  mode: "incremental" | "all"; targetRound: ReviewRound | null; baselineRound: ReviewRound | null; checkpointMissing: boolean;
  upToDate: boolean; includedRounds: ReviewRound[]; files: IncrementalFileEntry[]; totalAdded: number; totalRemoved: number;
  newFileCount: number; updatedFileCount: number; truncated: boolean;
}
export interface ReviewCheckpoint { runId: string; reviewedAt: string; base?: string; reviewedRunIds?: string[]; }
export interface WaterfallItem {
  key: string; index: number; name: string; summary?: string; status: WaterfallStatus; rawStatus?: string; startMs: number;
  durationMs: number; offsetPct: number; widthPct: number; isSlow: boolean; argsDigest?: string; resultDigest?: string; output?: string;
}
export interface WaterfallSummary {
  items: WaterfallItem[]; totalSpanMs: number; totalToolMs: number; failedCount: number; slowestMs: number;
  timingMode: WaterfallTimingMode; source: "structured" | "merged" | "logs";
}

// Checkpoint localStorage & pub/sub
const CP_PREFIX = "podgents.reviewCheckpoint.";
const cpListeners = new Map<string, Set<() => void>>();

export const reviewCheckpointScope = (workspaceId: string | undefined, topicId: string): string => `${workspaceId ?? "default"}:${topicId}`;
export function readReviewCheckpoint(scope: string): ReviewCheckpoint | null {
  try {
    const raw = window.localStorage.getItem(`${CP_PREFIX}${scope}`);
    if (!raw) return null;
    const p = JSON.parse(raw) as Partial<ReviewCheckpoint>;
    if (!p || typeof p.runId !== "string" || !p.runId) return null;
    const ids = Array.isArray(p.reviewedRunIds) ? p.reviewedRunIds.filter((id): id is string => typeof id === "string" && id.length > 0) : undefined;
    return { runId: p.runId, reviewedAt: typeof p.reviewedAt === "string" ? p.reviewedAt : new Date().toISOString(), base: typeof p.base === "string" ? p.base : undefined, ...(ids?.length ? { reviewedRunIds: ids } : {}) };
  } catch { return null; }
}
export function writeReviewCheckpoint(scope: string, checkpoint: ReviewCheckpoint | null): void {
  try {
    if (checkpoint) window.localStorage.setItem(`${CP_PREFIX}${scope}`, JSON.stringify(checkpoint));
    else window.localStorage.removeItem(`${CP_PREFIX}${scope}`);
  } catch { /* Storage unavailable */ }
  cpListeners.get(scope)?.forEach((fn) => fn());
}
export function subscribeReviewCheckpoint(scope: string, listener: () => void): () => void {
  let set = cpListeners.get(scope);
  if (!set) cpListeners.set(scope, (set = new Set()));
  set.add(listener);
  return () => { const cur = cpListeners.get(scope); cur?.delete(listener); if (cur && !cur.size) cpListeners.delete(scope); };
}
export function createReviewCheckpoint(
  included: readonly ReviewRound[], targetRunId: string, prev?: ReviewCheckpoint | null, base?: string, allRounds?: readonly ReviewRound[],
): ReviewCheckpoint {
  const reviewed = new Set<string>(prev?.reviewedRunIds ?? []);
  if (prev?.runId) reviewed.add(prev.runId);
  if (!prev && allRounds?.length) {
    const idx = allRounds.findIndex((r) => r.run.id === targetRunId);
    for (let i = 0; i <= (idx >= 0 ? idx : allRounds.length - 1); i += 1) reviewed.add(allRounds[i]!.run.id);
  } else for (const r of included) reviewed.add(r.run.id);
  reviewed.add(targetRunId);
  return { runId: targetRunId, reviewedAt: new Date().toISOString(), base, reviewedRunIds: [...reviewed] };
}
export const isCheckpointOutsideWindow = (rounds: readonly ReviewRound[], cp: ReviewCheckpoint | null): boolean =>
  Boolean(cp && !rounds.some((r) => r.run.id === cp.runId));

// Review rounds and incremental diff
const normTs = (raw: string) => raw.replace(/(?:\.(\d+))?Z$/, (_m, f: string | undefined) => `.${(f ?? "").padEnd(9, "0")}Z`);
export function latestAttemptOf(run: Run): RunAttempt | undefined {
  const list = run.attempts ?? [];
  return (run.current_attempt_id && list.find((a) => a.attempt_id === run.current_attempt_id)) || list[list.length - 1];
}
export function fileChangesOf(run: Run): { attempt: RunAttempt; changes: RunFileChanges } | null {
  for (let i = (run.attempts?.length ?? 0) - 1; i >= 0; i -= 1) {
    const a = run.attempts![i];
    if (a?.file_changes) return { attempt: a, changes: a.file_changes };
  }
  return null;
}
export function toolCallsOf(run: Run): RunToolCall[] {
  for (let i = (run.attempts?.length ?? 0) - 1; i >= 0; i -= 1) {
    const tc = run.attempts![i]?.tool_calls;
    if (tc?.length) return tc;
  }
  return [];
}
export const runCompletedAt = (run: Run, attempt?: RunAttempt): string => attempt?.finished_at || run.updated_at || run.created_at;

export function buildReviewRounds(runs: readonly Run[]): ReviewRound[] {
  const rows: Array<{ run: Run; attempt: RunAttempt; changes: RunFileChanges; completedAt: string; key: string }> = [];
  for (const run of runs) {
    const found = fileChangesOf(run);
    if (!found || !found.changes.items.length) continue;
    const completedAt = runCompletedAt(run, found.attempt);
    rows.push({ run, attempt: found.attempt, changes: found.changes, completedAt, key: normTs(completedAt) });
  }
  rows.sort((a, b) => a.key.localeCompare(b.key) || a.run.id.localeCompare(b.run.id));
  return rows.map((c, i) => ({
    index: i + 1, run: c.run, attempt: c.attempt, changes: c.changes, completedAt: c.completedAt,
    fileCount: c.changes.items.length, totalAdded: c.changes.total_added, totalRemoved: c.changes.total_removed,
  }));
}

export function resolveDefaultBaselineId(rounds: readonly ReviewRound[], targetRunId: string | null, cp: ReviewCheckpoint | null): string | null {
  if (!rounds.length || !targetRunId) return null;
  const tIdx = rounds.findIndex((r) => r.run.id === targetRunId);
  if (tIdx < 0) return null;
  if (cp) {
    const cIdx = rounds.findIndex((r) => r.run.id === cp.runId);
    if (cIdx < 0) return null;
    if (cIdx <= tIdx) return rounds[cIdx]!.run.id;
  }
  return tIdx > 0 ? rounds[tIdx - 1]!.run.id : null;
}

export function computeIncrementalReview(
  rounds: readonly ReviewRound[],
  options: { mode: "incremental" | "all"; targetRunId?: string | null; baselineRunId?: string | null; checkpoint?: ReviewCheckpoint | null; useCheckpoint?: boolean },
): IncrementalReviewSummary {
  if (!rounds.length) {
    return { mode: options.mode, targetRound: null, baselineRound: null, checkpointMissing: Boolean(options.checkpoint), upToDate: false, includedRounds: [], files: [], totalAdded: 0, totalRemoved: 0, newFileCount: 0, updatedFileCount: 0, truncated: false };
  }
  const foundIdx = options.targetRunId ? rounds.findIndex((r) => r.run.id === options.targetRunId) : rounds.length - 1;
  const targetIdx = foundIdx >= 0 ? foundIdx : rounds.length - 1;
  const targetRound = rounds[targetIdx]!, scoped = rounds.slice(0, targetIdx + 1);
  let baselineRound: ReviewRound | null = null, priorRounds: ReviewRound[] = [], includedRounds: ReviewRound[] = scoped, checkpointMissing = false, upToDate = false;

  if (options.mode === "incremental") {
    const cp = options.useCheckpoint ? options.checkpoint ?? null : null;
    if (cp) {
      const cpIdx = scoped.findIndex((r) => r.run.id === cp.runId);
      if (cpIdx < 0) {
        if (!rounds.some((r) => r.run.id === cp.runId)) checkpointMissing = true;
        else if (targetIdx > 0) { baselineRound = scoped[targetIdx - 1]!; priorRounds = scoped.slice(0, targetIdx); includedRounds = scoped.slice(targetIdx); }
      } else {
        baselineRound = scoped[cpIdx]!;
        if (cp.reviewedRunIds?.length) {
          const rev = new Set(cp.reviewedRunIds); rev.add(cp.runId);
          priorRounds = scoped.filter((r) => rev.has(r.run.id));
          includedRounds = scoped.filter((r) => !rev.has(r.run.id));
        } else { priorRounds = scoped.slice(0, cpIdx + 1); includedRounds = scoped.slice(cpIdx + 1); }
        upToDate = !includedRounds.length;
      }
    } else if (options.baselineRunId) {
      const idx = scoped.findIndex((r) => r.run.id === options.baselineRunId);
      if (idx >= 0 && idx < targetIdx) { baselineRound = scoped[idx]!; priorRounds = scoped.slice(0, idx + 1); includedRounds = scoped.slice(idx + 1); }
    }
  }

  const priorFiles = new Map<string, { added: number; removed: number }>();
  for (const r of priorRounds) for (const it of r.changes.items) {
    const p = priorFiles.get(it.path);
    if (p) { p.added += it.added; p.removed += it.removed; } else priorFiles.set(it.path, { added: it.added, removed: it.removed });
  }
  const fileMap = new Map<string, IncrementalFileEntry>();
  let truncated = false;
  const hasPrior = priorRounds.length > 0;
  for (const r of includedRounds) {
    if (r.changes.truncated) truncated = true;
    for (const it of r.changes.items as RunFileChange[]) {
      const ex = fileMap.get(it.path);
      if (!ex) {
        const prior = hasPrior ? priorFiles.get(it.path) : undefined;
        fileMap.set(it.path, {
          path: it.path, fromPath: it.from_path, added: it.added, removed: it.removed, binary: Boolean(it.binary), untracked: Boolean(it.untracked),
          status: prior ? "updated" : "new", touches: 1, roundIndices: [r.index], agentIds: [r.run.agent_id],
          latestRoundIndex: r.index, latestRunId: r.run.id, latestAgentId: r.run.agent_id, ...(prior ? { priorAdded: prior.added, priorRemoved: prior.removed } : {}),
        });
      } else {
        ex.added += it.added; ex.removed += it.removed; ex.binary ||= Boolean(it.binary); ex.untracked &&= Boolean(it.untracked);
        if (it.from_path && !ex.fromPath) ex.fromPath = it.from_path;
        ex.touches += 1;
        if (!ex.roundIndices.includes(r.index)) ex.roundIndices.push(r.index);
        if (!ex.agentIds.includes(r.run.agent_id)) ex.agentIds.push(r.run.agent_id);
        ex.latestRoundIndex = r.index; ex.latestRunId = r.run.id; ex.latestAgentId = r.run.agent_id;
      }
    }
  }
  const files = [...fileMap.values()].sort((a, b) =>
    (hasPrior && a.status !== b.status ? (a.status === "new" ? -1 : 1) : 0) || b.added + b.removed - (a.added + a.removed) || a.path.localeCompare(b.path),
  );
  let totalAdded = 0, totalRemoved = 0, newFileCount = 0, updatedFileCount = 0;
  for (const f of files) { totalAdded += f.added; totalRemoved += f.removed; if (f.status === "updated") updatedFileCount += 1; else newFileCount += 1; }
  return { mode: options.mode, targetRound, baselineRound, checkpointMissing, upToDate, includedRounds, files, totalAdded, totalRemoved, newFileCount, updatedFileCount, truncated };
}

// Tool latency waterfall
const FAIL_ST = new Set(["failed", "error", "errored", "timeout", "timed_out"]);
const DENY_ST = new Set(["denied", "rejected", "blocked"]);
const RUN_ST = new Set(["running", "pending", "in_progress"]);
const toolKey = (name?: string) => (name ?? "").trim().toLowerCase();
const normStatus = (raw?: string, failed?: boolean, running?: boolean): WaterfallStatus => {
  const s = (raw ?? "").trim().toLowerCase();
  return s ? (DENY_ST.has(s) ? "denied" : FAIL_ST.has(s) ? "error" : RUN_ST.has(s) ? "running" : "ok") : failed ? "error" : running ? "running" : "ok";
};
const isSlow = (dur: number, total: number, n: number) => dur > 0 && (dur >= 3000 || (n > 1 && total > 0 && dur / total >= 0.3));

function hasOverlap(steps: readonly RunLogStep[]): boolean {
  let lastEnd = -Infinity;
  for (let i = 0; i < steps.length; i += 1) {
    const start = Date.parse(steps[i]!.at);
    if (Number.isNaN(start) || (i > 0 && start < lastEnd)) return true;
    const end = steps[i]!.endAt ? Date.parse(steps[i]!.endAt!) : NaN;
    if (i < steps.length - 1 && Number.isNaN(end)) return true;
    lastEnd = Number.isNaN(end) ? start : Math.max(lastEnd, end);
  }
  return false;
}

export function buildToolWaterfall(toolCalls: readonly RunToolCall[], logSteps: readonly RunLogStep[] = [], runStartedAt?: string): WaterfallSummary {
  const toolSteps = logSteps.filter((s) => s.kind === "tool");
  if (!toolCalls.length && !toolSteps.length) {
    return { items: [], totalSpanMs: 0, totalToolMs: 0, failedCount: 0, slowestMs: 0, timingMode: "timeline", source: "logs" };
  }
  const byName = new Map<string, RunLogStep[]>();
  for (const s of toolSteps) {
    const k = toolKey(s.tool || splitToolText(s.text, s.tool).name);
    (byName.get(k) ?? byName.set(k, []).get(k)!).push(s);
  }
  const pStart = runStartedAt ? Date.parse(runStartedAt) : NaN, firstAt = toolSteps[0] ? Date.parse(toolSteps[0].at) : NaN;
  const originMs = !Number.isNaN(pStart) ? pStart : !Number.isNaN(firstAt) ? firstAt : 0;
  let totalToolMs = 0, failedCount = 0, slowestMs = 0, maxEndMs = 0, matched = 0;
  type RawEntry = Omit<WaterfallItem, "offsetPct" | "widthPct" | "isSlow"> & { amb?: boolean };
  let raw: RawEntry[];
  let source: WaterfallSummary["source"];

  if (toolCalls.length > 0) {
    const counts = new Map<string, number>();
    for (const c of toolCalls) { const k = toolKey(c.name?.trim() || "Tool"); counts.set(k, (counts.get(k) ?? 0) + 1); }
    const amb = new Set<string>();
    for (const [k, l] of byName) if (l.length !== (counts.get(k) ?? 0) || hasOverlap(l)) amb.add(k);
    const cursors = new Map<string, number>();
    raw = toolCalls.map((call, idx) => {
      const name = call.name?.trim() || "Tool", k = toolKey(name);
      const list = !amb.has(k) ? byName.get(k) : undefined, pos = cursors.get(k) ?? 0;
      const step = list && pos < list.length ? list[pos] : undefined;
      if (step) cursors.set(k, pos + 1);
      const durationMs = Math.max(0, call.duration_ms ?? 0) || (step ? stepDurationMs(step) ?? 0 : 0);
      const at = step ? Date.parse(step.at) : NaN;
      const startMs = !Number.isNaN(at) ? Math.max(0, at - originMs) : 0;
      if (!Number.isNaN(at)) { matched += 1; maxEndMs = Math.max(maxEndMs, startMs + Math.max(durationMs, 1)); }
      totalToolMs += durationMs;
      const status = normStatus(call.status, step?.failed);
      if (status === "error" || status === "denied") failedCount += 1;
      if (durationMs > slowestMs) slowestMs = durationMs;
      return {
        key: call.id || `tc-${idx}`, index: idx + 1, name, summary: call.summary?.trim() || (step ? splitToolText(step.text, step.tool).summary : undefined) || undefined,
        status, rawStatus: call.status || step?.status, startMs, durationMs, argsDigest: call.args_digest || undefined,
        resultDigest: call.result_digest || undefined, output: step?.result?.trim() || undefined,
      };
    });
    source = matched > 0 ? "merged" : "structured";
  } else {
    const ambSet = new Set<string>();
    for (const [k, l] of byName) if (hasOverlap(l)) ambSet.add(k);
    raw = toolSteps.map((step, idx) => {
      const { name, summary } = splitToolText(step.text, step.tool), amb = ambSet.has(toolKey(step.tool || name));
      const at = Date.parse(step.at), startMs = !Number.isNaN(at) ? Math.max(0, at - originMs) : idx * 100;
      if (amb) { maxEndMs = Math.max(maxEndMs, startMs); return { key: step.key, index: idx + 1, name: name || "Tool", summary, status: "ok", startMs, durationMs: 0, amb: true }; }
      const durationMs = stepDurationMs(step) ?? 0;
      maxEndMs = Math.max(maxEndMs, startMs + Math.max(durationMs, 1));
      totalToolMs += durationMs;
      const status = normStatus(step.status, step.failed, !step.endAt && !step.failed && !step.status);
      if (status === "error" || status === "denied") failedCount += 1;
      if (durationMs > slowestMs) slowestMs = durationMs;
      return { key: step.key, index: idx + 1, name: name || "Tool", summary, status, rawStatus: step.status, startMs, durationMs, output: step.result?.trim() || undefined };
    });
    source = "logs";
  }

  const isLogOnly = source === "logs";
  const timeline = isLogOnly || (matched === raw.length && maxEndMs > 0);
  const span = timeline ? Math.max(maxEndMs, 1) : Math.max(slowestMs, 1);
  const items: WaterfallItem[] = raw.map(({ amb, ...it }) => {
    const slow = !amb && isSlow(it.durationMs, totalToolMs, raw.length);
    if (!timeline) {
      const widthPct = it.durationMs > 0 && slowestMs > 0 ? Math.max(3, Math.min(100, (it.durationMs / slowestMs) * 100)) : 0;
      return { ...it, startMs: 0, offsetPct: 0, widthPct, isSlow: slow };
    }
    const offsetPct = Math.min(96, (it.startMs / span) * 100);
    const widthPct = amb ? 0 : isLogOnly
      ? Math.max(2, Math.min(100 - offsetPct, (Math.max(it.durationMs, span * 0.02) / span) * 100))
      : it.durationMs > 0 ? Math.max(2, Math.min(100 - offsetPct, (it.durationMs / span) * 100)) : 2;
    return { ...it, offsetPct, widthPct, isSlow: slow };
  });
  return { items, totalSpanMs: timeline ? maxEndMs : totalToolMs, totalToolMs, failedCount, slowestMs, timingMode: timeline ? "timeline" : "duration", source };
}

// Citations & display helpers
export const splitFilePath = (p: string): { dir: string; name: string } => {
  const i = p.lastIndexOf("/");
  return i < 0 ? { dir: "", name: p } : { dir: p.slice(0, i + 1), name: p.slice(i + 1) };
};
export const formatFileDelta = (f: { added: number; removed: number; binary?: boolean; untracked?: boolean }): string =>
  f.binary ? "binary" : [f.added > 0 || f.removed === 0 ? `+${f.added}` : "", f.removed > 0 ? `-${f.removed}` : ""].filter(Boolean).join(" ");
export const formatRoundIndices = (indices: readonly number[]): string | undefined => indices.length ? indices.map((n) => `#${n}`).join(",") : undefined;
export function resolveCitationMention(files: ReadonlyArray<{ agentIds?: readonly string[] }>, resolveAgentName?: (id: string) => string | undefined): string | undefined {
  if (!resolveAgentName) return undefined;
  const distinct = new Set<string>();
  for (const f of files) for (const id of f.agentIds ?? []) if (id) distinct.add(id);
  return distinct.size === 1 ? resolveAgentName([...distinct][0]!) : undefined;
}
export function formatFilesCitation(options: {
  files: ReadonlyArray<{ path: string; fromPath?: string; added: number; removed: number; binary?: boolean; untracked?: boolean; roundIndices?: readonly number[]; agentIds?: readonly string[] }>;
  roundLabel?: string; resolveAgentName?: (id: string) => string | undefined;
}): string {
  const { files, roundLabel, resolveAgentName } = options;
  if (!files.length) return "";
  const agents = new Set<string>();
  for (const f of files) for (const id of f.agentIds ?? []) if (id) agents.add(id);
  const mixed = agents.size > 1;
  return `${files.map((f) => {
    const p = f.fromPath ? `\`${f.fromPath}\` → \`${f.path}\`` : `\`${f.path}\``;
    const rounds = f.roundIndices?.length ? formatRoundIndices(f.roundIndices) : roundLabel;
    const authors = mixed && resolveAgentName && f.agentIds?.length ? f.agentIds.map(resolveAgentName).filter(Boolean).join(", ") : undefined;
    const meta = [formatFileDelta(f), rounds, authors].filter(Boolean).join(" · ");
    return `> ${p}${meta ? ` (${meta})` : ""}`;
  }).join("\n")}\n\n`;
}
export function formatDiffSnippetCitation(o: { path: string; lines: readonly string[]; hunkHeader?: string }): string {
  const header = o.hunkHeader ? `> \`${o.path}\` · \`${o.hunkHeader.trim()}\`` : `> \`${o.path}\``;
  return o.lines.length ? `${header}\n\`\`\`diff\n${o.lines.join("\n")}\n\`\`\`\n\n` : `${header}\n\n`;
}
export function formatToolCallCitation(o: { name: string; summary?: string; durationText?: string; status?: WaterfallStatus }): string {
  const head = o.summary ? `\`${o.name}\`: ${o.summary}` : `\`${o.name}\``;
  const tail = [o.durationText, o.status && o.status !== "ok" ? o.status : undefined].filter(Boolean).join(" · ");
  return `> ${head}${tail ? ` (${tail})` : ""}\n\n`;
}
