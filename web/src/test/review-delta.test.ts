import { beforeEach, describe, expect, it, vi } from "vitest";

import { enqueueDraftSnippet, mergeDraftSnippet, readDraft, subscribeDraftSnippet, writeDraft } from "@/lib/composerDraft";
import type { Run } from "@/lib/conversation";
import {
  buildReviewRounds,
  buildToolWaterfall,
  computeIncrementalReview,
  formatDiffSnippetCitation,
  formatFilesCitation,
  formatToolCallCitation,
  readReviewCheckpoint,
  resolveDefaultBaselineId,
  reviewCheckpointScope,
  subscribeReviewCheckpoint,
  writeReviewCheckpoint,
} from "@/lib/reviewDelta";
import type { RunLogStep } from "@/components/topics/runLogSteps";

function makeRun(id: string, createdAt: string, items: Array<{ path: string; added: number; removed: number; untracked?: boolean; from_path?: string }>, reason?: string): Run {
  const total_added = items.reduce((sum, item) => sum + item.added, 0);
  const total_removed = items.reduce((sum, item) => sum + item.removed, 0);
  return {
    id,
    topic_id: "topic-1",
    agent_id: "agent-1",
    trigger: "mention",
    input_watermark: 1,
    state: "succeeded",
    created_at: createdAt,
    updated_at: createdAt,
    attempts: [
      {
        attempt_id: `att-${id}`,
        attempt_no: 1,
        state: "succeeded",
        tool: "claude-code",
        created_at: createdAt,
        file_changes: {
          base: "git:abc1234",
          reason,
          items,
          total_added,
          total_removed,
          truncated: false,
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

  it("orders rounds chronologically and skips runs without usable file changes", () => {
    const r2 = makeRun("run-2", "2026-12-14T10:10:00Z", [{ path: "web/b.ts", added: 10, removed: 2 }]);
    const r1 = makeRun("run-1", "2026-12-14T10:00:00Z", [{ path: "web/a.ts", added: 20, removed: 0, untracked: true }]);
    const unavailable = makeRun("run-3", "2026-12-14T10:20:00Z", [], "not_git_worktree");

    const rounds = buildReviewRounds([r2, unavailable, r1]);
    expect(rounds.map((r) => [r.index, r.run.id])).toEqual([
      [1, "run-1"],
      [2, "run-2"],
    ]);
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
    expect(all.files.find((f) => f.path === "web/App.tsx")?.added).toBe(20);
  });

  it("prefers saved review checkpoint before target as default baseline", () => {
    const r1 = makeRun("run-1", "2026-12-14T10:00:00Z", [{ path: "a.ts", added: 1, removed: 0 }]);
    const r2 = makeRun("run-2", "2026-12-14T10:10:00Z", [{ path: "b.ts", added: 1, removed: 0 }]);
    const r3 = makeRun("run-3", "2026-12-14T10:20:00Z", [{ path: "c.ts", added: 1, removed: 0 }]);
    const rounds = buildReviewRounds([r1, r2, r3]);

    expect(resolveDefaultBaselineId(rounds, "run-3", null)).toBe("run-2");
    expect(resolveDefaultBaselineId(rounds, "run-3", { runId: "run-1", reviewedAt: "2026-12-14T10:05:00Z" })).toBe("run-1");
    expect(resolveDefaultBaselineId(rounds, "run-1", { runId: "run-2", reviewedAt: "2026-12-14T10:15:00Z" })).toBeNull();
  });

  it("persists review checkpoints and notifies subscribers", () => {
    const scope = reviewCheckpointScope("ws-1", "topic-1");
    const listener = vi.fn();
    const unsub = subscribeReviewCheckpoint(scope, listener);

    writeReviewCheckpoint(scope, { runId: "run-1", reviewedAt: "2026-12-14T10:00:00Z", base: "git:abc" });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(readReviewCheckpoint(scope)?.runId).toBe("run-1");

    writeReviewCheckpoint(scope, null);
    expect(readReviewCheckpoint(scope)).toBeNull();
    unsub();
  });

  it("builds a waterfall from structured tool_calls and falls back to run log steps", () => {
    const structured = buildToolWaterfall([
      { id: "c1", name: "Read", status: "ok", duration_ms: 200, summary: "src/app.tsx" },
      { id: "c2", name: "Bash", status: "failed", duration_ms: 4200, summary: "npm test" },
    ]);

    expect(structured.source).toBe("structured");
    expect(structured.totalToolMs).toBe(4400);
    expect(structured.failedCount).toBe(1);
    expect(structured.items[1]?.status).toBe("error");
    expect(structured.items[1]?.isSlow).toBe(true);
    expect(structured.items[1]!.offsetPct).toBeGreaterThan(0);

    const logSteps: RunLogStep[] = [
      {
        key: "c1",
        kind: "tool",
        at: "2026-12-14T10:00:01.000Z",
        endAt: "2026-12-14T10:00:02.500Z",
        text: "Bash: go test ./...",
        tool: "Bash",
        status: "succeeded",
        failed: false,
        lines: 2,
      },
    ];
    const fromLogs = buildToolWaterfall([], logSteps, "2026-12-14T10:00:00.000Z");
    expect(fromLogs.source).toBe("logs");
    expect(fromLogs.items).toHaveLength(1);
    expect(fromLogs.items[0]?.durationMs).toBe(1500);
    expect(fromLogs.items[0]?.summary).toBe("go test ./...");
  });

  it("formats citations and merges them into drafts without overwriting or duplicating mentions", () => {
    const filesCitation = formatFilesCitation({
      files: [{ path: "web/Review.tsx", added: 42, removed: 8 }],
      roundLabel: "#2",
    });
    expect(filesCitation).toContain("`web/Review.tsx` (+42 -8 · #2)");

    const diffCitation = formatDiffSnippetCitation({
      path: "web/Review.tsx",
      hunkHeader: "@@ -10,4 +10,6 @@",
      lines: ["+const next = computeDelta();"],
    });
    expect(diffCitation).toContain("```diff");
    expect(diffCitation).toContain("@@ -10,4 +10,6 @@");

    const toolCitation = formatToolCallCitation({
      name: "Bash",
      summary: "npm test",
      durationText: "4.2s",
      status: "error",
    });
    expect(toolCitation).toContain("`Bash`: npm test (4.2s · error)");

    const merged1 = mergeDraftSnippet("", { text: filesCitation, mentionName: "Neon" });
    expect(merged1).toContain("@Neon ");
    expect(merged1).toContain("`web/Review.tsx`");

    const merged2 = mergeDraftSnippet("@Neon 先看下这里", { text: diffCitation, mentionName: "Neon" });
    expect(merged2.match(/@Neon/g)).toHaveLength(1);
    expect(merged2).toContain("先看下这里");
    expect(merged2).toContain("```diff");

    // Unmounted draft falls back to localStorage; mounted subscriber receives directly.
    writeDraft("topic-x", "已有草稿");
    enqueueDraftSnippet("topic-x", { text: filesCitation });
    expect(readDraft("topic-x")).toContain("已有草稿");
    expect(readDraft("topic-x")).toContain("web/Review.tsx");

    const onSnippet = vi.fn();
    const unsub = subscribeDraftSnippet("topic-x", onSnippet);
    enqueueDraftSnippet("topic-x", { text: toolCitation, mentionName: "Neon" });
    expect(onSnippet).toHaveBeenCalledWith({ text: toolCitation, mentionName: "Neon" });
    unsub();
  });
});
