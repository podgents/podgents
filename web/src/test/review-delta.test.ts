import { beforeEach, describe, expect, it, vi } from "vitest";

import { enqueueDraftSnippet, mergeDraftSnippet, readDraft, subscribeDraftSnippet, writeDraft } from "@/lib/composerDraft";
import type { Run } from "@/lib/conversation";
import {
  buildReviewRounds,
  buildToolWaterfall,
  computeIncrementalReview,
  createReviewCheckpoint,
  formatDiffSnippetCitation,
  formatFilesCitation,
  formatToolCallCitation,
  readReviewCheckpoint,
  resolveCitationMention,
  resolveDefaultBaselineId,
  reviewCheckpointScope,
  subscribeReviewCheckpoint,
  writeReviewCheckpoint,
} from "@/lib/reviewDelta";
import type { RunLogStep } from "@/components/topics/runLogSteps";

function makeRun(
  id: string,
  createdAt: string,
  items: Array<{ path: string; added: number; removed: number; untracked?: boolean; from_path?: string }>,
  options: {
    finishedAt?: string;
    agentId?: string;
    reason?: string;
    truncated?: boolean;
  } = {},
): Run {
  const total_added = items.reduce((sum, item) => sum + item.added, 0);
  const total_removed = items.reduce((sum, item) => sum + item.removed, 0);
  const finishedAt = options.finishedAt ?? createdAt;
  return {
    id,
    topic_id: "topic-1",
    agent_id: options.agentId ?? "agent-1",
    trigger: "mention",
    input_watermark: 1,
    state: "succeeded",
    created_at: createdAt,
    updated_at: finishedAt,
    attempts: [
      {
        attempt_id: `att-${id}`,
        attempt_no: 1,
        state: "succeeded",
        tool: "claude-code",
        created_at: createdAt,
        finished_at: finishedAt,
        file_changes: {
          base: "git:abc1234",
          reason: options.reason,
          items,
          total_added,
          total_removed,
          truncated: Boolean(options.truncated),
          sampled_files: items.length,
        },
      },
    ],
  } as Run;
}

describe("reviewDelta core", () => {
  beforeEach(() => {
    window.localStorage.clear();
  });

  it("orders rounds by completion time so a late-finishing concurrent run is never missed", () => {
    // Run A starts earlier (10:00) but finishes later (10:15) than Run B (starts 10:02, finishes 10:05).
    const runB = makeRun("run-b", "2026-12-14T10:02:00Z", [{ path: "web/b.ts", added: 10, removed: 2 }], {
      finishedAt: "2026-12-14T10:05:00Z",
    });
    const runA = makeRun("run-a", "2026-12-14T10:00:00Z", [{ path: "web/a.ts", added: 20, removed: 0, untracked: true }], {
      finishedAt: "2026-12-14T10:15:00Z",
    });
    const unavailable = makeRun("run-c", "2026-12-14T10:20:00Z", [], { reason: "not_git_worktree" });

    // User marks reviewed when only Run B has completed.
    const roundsBeforeA = buildReviewRounds([runB]);
    const checkpoint = createReviewCheckpoint(roundsBeforeA, "run-b");

    // Then Run A completes later: it must sort after B and surface as unreviewed delta.
    const roundsAfterA = buildReviewRounds([runB, unavailable, runA]);
    expect(roundsAfterA.map((r) => [r.index, r.run.id])).toEqual([
      [1, "run-b"],
      [2, "run-a"],
    ]);

    const delta = computeIncrementalReview(roundsAfterA, {
      mode: "incremental",
      targetRunId: "run-a",
      checkpoint,
      useCheckpoint: true,
    });
    expect(delta.upToDate).toBe(false);
    expect(delta.includedRounds.map((r) => r.run.id)).toEqual(["run-a"]);
    expect(delta.files.map((f) => f.path)).toEqual(["web/a.ts"]);
  });

  it("retains partial sampled runs when truncated is true with non-empty items", () => {
    const truncatedRun = makeRun("run-trunc", "2026-12-14T10:00:00Z", [{ path: "a.ts", added: 5, removed: 1 }], {
      reason: "too_many_files",
      truncated: true,
    });
    const rounds = buildReviewRounds([truncatedRun]);
    expect(rounds).toHaveLength(1);
    const summary = computeIncrementalReview(rounds, { mode: "all", targetRunId: "run-trunc" });
    expect(summary.truncated).toBe(true);
    expect(summary.files).toHaveLength(1);
  });

  it("computes incremental delta classifying new vs re-edited files since baseline", () => {
    const r1 = makeRun("run-1", "2026-12-14T10:00:00Z", [
      { path: "server/api.go", added: 40, removed: 5 },
      { path: "web/App.tsx", added: 12, removed: 3 },
    ]);
    const r2 = makeRun("run-2", "2026-12-14T10:10:00Z", [
      { path: "web/App.tsx", added: 8, removed: 2 },
      { path: "web/Review.tsx", added: 95, removed: 0, untracked: true },
    ]);
    const rounds = buildReviewRounds([r1, r2]);

    const delta = computeIncrementalReview(rounds, {
      mode: "incremental",
      targetRunId: "run-2",
      baselineRunId: "run-1",
    });

    expect(delta.baselineRound?.run.id).toBe("run-1");
    expect(delta.includedRounds.map((r) => r.run.id)).toEqual(["run-2"]);
    expect(delta.newFileCount).toBe(1);
    expect(delta.updatedFileCount).toBe(1);
    expect(delta.totalAdded).toBe(103);
    expect(delta.totalRemoved).toBe(2);
    expect(delta.files.map((f) => [f.path, f.status, f.added, f.removed])).toEqual([
      ["web/Review.tsx", "new", 95, 0],
      ["web/App.tsx", "updated", 8, 2],
    ]);

    const all = computeIncrementalReview(rounds, {
      mode: "all",
      targetRunId: "run-2",
      baselineRunId: null,
    });
    expect(all.files).toHaveLength(3);
    const appFile = all.files.find((f) => f.path === "web/App.tsx");
    expect(appFile?.added).toBe(20);
    expect(appFile?.roundIndices).toEqual([1, 2]);
  });

  it("flags checkpointMissing instead of silently falling back when baseline falls out of loaded window", () => {
    const r2 = makeRun("run-2", "2026-12-14T10:10:00Z", [{ path: "b.ts", added: 1, removed: 0 }]);
    const r3 = makeRun("run-3", "2026-12-14T10:20:00Z", [{ path: "c.ts", added: 1, removed: 0 }]);
    const rounds = buildReviewRounds([r2, r3]);
    const oldCheckpoint = { runId: "run-0-evicted", reviewedAt: "2026-12-14T09:00:00Z", reviewedRunIds: ["run-0-evicted"] };

    expect(resolveDefaultBaselineId(rounds, "run-3", oldCheckpoint)).toBeNull();

    const summary = computeIncrementalReview(rounds, {
      mode: "incremental",
      targetRunId: "run-3",
      checkpoint: oldCheckpoint,
      useCheckpoint: true,
    });
    expect(summary.checkpointMissing).toBe(true);
    expect(summary.baselineRound).toBeNull();
    // Includes all loaded rounds rather than silently hiding run-2.
    expect(summary.includedRounds.map((r) => r.run.id)).toEqual(["run-2", "run-3"]);
  });

  it("persists review checkpoints with reviewedRunIds and notifies subscribers", () => {
    const scope = reviewCheckpointScope("ws-1", "topic-1");
    const listener = vi.fn();
    const unsub = subscribeReviewCheckpoint(scope, listener);

    writeReviewCheckpoint(scope, {
      runId: "run-1",
      reviewedAt: "2026-12-14T10:00:00Z",
      base: "git:abc",
      reviewedRunIds: ["run-0", "run-1"],
    });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(readReviewCheckpoint(scope)?.reviewedRunIds).toEqual(["run-0", "run-1"]);

    writeReviewCheckpoint(scope, null);
    expect(readReviewCheckpoint(scope)).toBeNull();
    unsub();
  });

  it("merges log timestamps into structured tool_calls and avoids fabricating serial timelines without timestamps", () => {
    // Structured tool_calls without duration_ms (e.g. Claude adapter) recover real duration & concurrency from log steps.
    const logSteps: RunLogStep[] = [
      {
        key: "c1",
        kind: "tool",
        at: "2026-12-14T10:00:01.000Z",
        endAt: "2026-12-14T10:00:03.000Z",
        text: "Read: a.ts",
        tool: "Read",
        status: "succeeded",
        failed: false,
        lines: 2,
      },
      {
        key: "c2",
        kind: "tool",
        at: "2026-12-14T10:00:01.500Z",
        endAt: "2026-12-14T10:00:04.500Z",
        text: "Grep: delta",
        tool: "Grep",
        status: "succeeded",
        failed: false,
        lines: 2,
      },
    ];
    const merged = buildToolWaterfall(
      [
        { id: "tc-1", name: "Read", status: "succeeded", args_digest: "a.ts" },
        { id: "tc-2", name: "Grep", status: "succeeded", args_digest: "delta" },
      ],
      logSteps,
      "2026-12-14T10:00:00.000Z",
    );
    expect(merged.source).toBe("merged");
    expect(merged.timingMode).toBe("timeline");
    expect(merged.items[0]?.durationMs).toBe(2000);
    expect(merged.items[1]?.durationMs).toBe(3000);
    // Parallel calls overlap on the real timeline: second starts before first ends.
    expect(merged.items[1]!.startMs).toBeLessThan(merged.items[0]!.startMs + merged.items[0]!.durationMs);

    // Structured calls without log timestamps plot from 0% as duration comparison, not a fake serial staircase.
    const durationOnly = buildToolWaterfall([
      { id: "c1", name: "Read", status: "ok", duration_ms: 200, summary: "src/app.tsx" },
      { id: "c2", name: "Bash", status: "failed", duration_ms: 4200, summary: "npm test" },
    ]);
    expect(durationOnly.source).toBe("structured");
    expect(durationOnly.timingMode).toBe("duration");
    expect(durationOnly.totalToolMs).toBe(4400);
    expect(durationOnly.failedCount).toBe(1);
    expect(durationOnly.items[0]?.offsetPct).toBe(0);
    expect(durationOnly.items[1]?.offsetPct).toBe(0);
    expect(durationOnly.items[1]?.widthPct).toBe(100);
    expect(durationOnly.items[1]?.isSlow).toBe(true);
  });

  it("keeps skipped intermediate rounds unreviewed when marking a narrowed baseline slice reviewed", () => {
    const r1 = makeRun("run-1", "2026-12-14T10:00:00Z", [{ path: "a.ts", added: 1, removed: 0 }]);
    const r2 = makeRun("run-2", "2026-12-14T10:10:00Z", [{ path: "b.ts", added: 2, removed: 0 }]);
    const r3 = makeRun("run-3", "2026-12-14T10:20:00Z", [{ path: "c.ts", added: 3, removed: 0 }]);
    const rounds = buildReviewRounds([r1, r2, r3]);

    const cp1 = createReviewCheckpoint([rounds[0]!], "run-1");
    // Reviewer manually picks "since #2" and inspects only #3, then clicks mark reviewed.
    const narrowed = computeIncrementalReview(rounds, {
      mode: "incremental",
      targetRunId: "run-3",
      baselineRunId: "run-2",
    });
    expect(narrowed.includedRounds.map((r) => r.run.id)).toEqual(["run-3"]);

    const cpAfter3 = createReviewCheckpoint(narrowed.includedRounds, "run-3", cp1);
    expect(cpAfter3.reviewedRunIds).toEqual(["run-1", "run-3"]);

    // Returning to default checkpoint-based incremental view must still surface #2 as unreviewed.
    const remaining = computeIncrementalReview(rounds, {
      mode: "incremental",
      targetRunId: "run-3",
      checkpoint: cpAfter3,
      useCheckpoint: true,
    });
    expect(remaining.upToDate).toBe(false);
    expect(remaining.includedRounds.map((r) => r.run.id)).toEqual(["run-2"]);
    expect(remaining.files.map((f) => f.path)).toEqual(["b.ts"]);
  });

  it("trusts structured terminal status and refuses log pairing when same-named tool calls overlap", () => {
    // Two concurrent Bash calls: second fails at 10:00:02 while first succeeds at 10:00:04.
    // FIFO log pairing attached the failure output to the first log step; waterfall must not swap status/output/timing.
    const overlappingLogs: RunLogStep[] = [
      {
        key: "c1",
        kind: "tool",
        at: "2026-12-14T10:00:01.000Z",
        endAt: "2026-12-14T10:00:02.000Z",
        text: "Bash: cmd-1",
        tool: "Bash",
        status: "failed",
        result: "error from cmd-2",
        failed: true,
        lines: 2,
      },
      {
        key: "c2",
        kind: "tool",
        at: "2026-12-14T10:00:01.200Z",
        endAt: "2026-12-14T10:00:04.000Z",
        text: "Bash: cmd-2",
        tool: "Bash",
        status: "succeeded",
        result: "ok from cmd-1",
        failed: false,
        lines: 2,
      },
    ];

    const waterfall = buildToolWaterfall(
      [
        { id: "b1", name: "Bash", status: "succeeded", duration_ms: 3000, summary: "cmd-1" },
        { id: "b2", name: "Bash", status: "failed", duration_ms: 800, summary: "cmd-2" },
      ],
      overlappingLogs,
      "2026-12-14T10:00:00.000Z",
    );

    expect(waterfall.failedCount).toBe(1);
    expect(waterfall.items[0]?.status).toBe("ok");
    expect(waterfall.items[1]?.status).toBe("error");
    expect(waterfall.items[0]?.output).toBeUndefined();
    expect(waterfall.items[1]?.output).toBeUndefined();
    expect(waterfall.items[0]?.durationMs).toBe(3000);
    expect(waterfall.items[1]?.durationMs).toBe(800);
    expect(waterfall.timingMode).toBe("duration");

    // Pure log-only branch (active run with empty tool_calls) also drops ambiguous outcomes/timing/output for overlapping same-named calls.
    const readStep: RunLogStep = {
      key: "c0",
      kind: "tool",
      at: "2026-12-14T10:00:00.200Z",
      endAt: "2026-12-14T10:00:00.700Z",
      text: "Read: index.ts",
      tool: "Read",
      status: "succeeded",
      result: "file body",
      failed: false,
      lines: 2,
    };
    const logsOnly = buildToolWaterfall([], [readStep, ...overlappingLogs], "2026-12-14T10:00:00.000Z");
    expect(logsOnly.source).toBe("logs");
    expect(logsOnly.failedCount).toBe(0);
    expect(logsOnly.totalToolMs).toBe(500);
    // Non-overlapping Read retains full duration and output.
    expect(logsOnly.items[0]?.durationMs).toBe(500);
    expect(logsOnly.items[0]?.output).toBe("file body");
    // Overlapping Bash calls keep start metadata only, without misattributed failure/output/duration.
    expect(logsOnly.items[1]?.summary).toBe("cmd-1");
    expect(logsOnly.items[1]?.startMs).toBe(1000);
    expect(logsOnly.items[1]?.status).toBe("ok");
    expect(logsOnly.items[1]?.durationMs).toBe(0);
    expect(logsOnly.items[1]?.widthPct).toBe(0);
    expect(logsOnly.items[1]?.output).toBeUndefined();
    expect(logsOnly.items[2]?.summary).toBe("cmd-2");
    expect(logsOnly.items[2]?.status).toBe("ok");
    expect(logsOnly.items[2]?.durationMs).toBe(0);
    expect(logsOnly.items[2]?.output).toBeUndefined();
  });

  it("attributes each cited file to its own rounds and suppresses single-agent @mention on mixed-author selections", () => {
    const resolveName = (id: string) => (id === "agent-a" ? "Alpha" : id === "agent-b" ? "Beta" : undefined);
    const mixedFiles = [
      { path: "server/api.go", added: 12, removed: 2, roundIndices: [1], agentIds: ["agent-a"] },
      { path: "web/App.tsx", added: 20, removed: 5, roundIndices: [1, 2], agentIds: ["agent-a", "agent-b"] },
    ];

    expect(resolveCitationMention(mixedFiles, resolveName)).toBeUndefined();
    const mixedCitation = formatFilesCitation({ files: mixedFiles, resolveAgentName: resolveName });
    expect(mixedCitation).toContain("`server/api.go` (+12 -2 · #1 · Alpha)");
    expect(mixedCitation).toContain("`web/App.tsx` (+20 -5 · #1,#2 · Alpha, Beta)");

    const singleAgentFiles = [{ path: "web/Review.tsx", added: 42, removed: 8, roundIndices: [2], agentIds: ["agent-b"] }];
    expect(resolveCitationMention(singleAgentFiles, resolveName)).toBe("Beta");
    const singleCitation = formatFilesCitation({ files: singleAgentFiles, resolveAgentName: resolveName });
    expect(singleCitation).toContain("`web/Review.tsx` (+42 -8 · #2)");

    const diffCitation = formatDiffSnippetCitation({
      path: "web/Review.tsx",
      hunkHeader: "@@ -10,4 +10,6 @@",
      lines: ["+const next = computeDelta();"],
    });
    expect(diffCitation).toContain("```diff");

    const toolCitation = formatToolCallCitation({
      name: "Bash",
      summary: "npm test",
      durationText: "4.2s",
      status: "error",
    });
    expect(toolCitation).toContain("`Bash`: npm test (4.2s · error)");

    const merged = mergeDraftSnippet("@Beta 先看下这里", { text: diffCitation, mentionName: "Beta" });
    expect(merged.match(/@Beta/g)).toHaveLength(1);

    writeDraft("topic-x", "已有草稿");
    enqueueDraftSnippet("topic-x", { text: singleCitation });
    expect(readDraft("topic-x")).toContain("已有草稿");
    expect(readDraft("topic-x")).toContain("web/Review.tsx");

    const onSnippet = vi.fn();
    const unsub = subscribeDraftSnippet("topic-x", onSnippet);
    enqueueDraftSnippet("topic-x", { text: toolCitation, mentionName: "Beta" });
    expect(onSnippet).toHaveBeenCalledWith({ text: toolCitation, mentionName: "Beta" });
    unsub();
  });
});
