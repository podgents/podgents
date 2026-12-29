import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";

import { MessageItem } from "@/components/topics/MessageItem";
import { MessageStream } from "@/components/topics/MessageStream";
import { DEFAULT_TOOL_STALL_MS, RunActivity, TOOL_STALL_STORAGE_KEY, resolveToolStallThresholdMs } from "@/components/topics/RunActivity";
import { RunDetail } from "@/components/topics/RunDetail";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { RunLogPanel } from "@/components/topics/RunLogPanel";
import { ConclusionDialog, SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { TopicChanges } from "@/components/topics/TopicChanges";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { DiffBlockCard } from "@/components/topics/blocks/EngineeringBlocks";
import { buildDirectory } from "@/components/topics/directory";
import {
  buildRunSteps, groupRunSteps, latestRunPlan, parsePlanMarker, redactRunLogChunk,
  splitToolText, stepDurationMs, stepHaystack, stepOffset, stepToText, type RunLogStep,
} from "@/components/topics/runLogSteps";
import { useLogStream } from "@/hooks/useLogStream";
import { useTopicRun } from "@/hooks/useRunDetail";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { enqueueDraftSnippet, mergeDraftSnippet, readDraft, subscribeDraftFocus, subscribeDraftSnippet, writeDraft } from "@/lib/composerDraft";
import type { Message, Run, RunLogChunk, WorkItem } from "@/lib/conversation";
import { hasSample, logFailureTone, logReasonKey, logRetryable } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { translate } from "@/lib/i18n";
import { continueActionKey, failureReasonKey, failureStageKey } from "@/lib/messages";
import {
  buildReviewRounds, buildToolWaterfall, computeIncrementalReview, createReviewCheckpoint,
  formatDiffSnippetCitation, formatFilesCitation, formatToolCallCitation, readReviewCheckpoint,
  resolveCitationMention, resolveDefaultBaselineId, reviewCheckpointScope, subscribeReviewCheckpoint, writeReviewCheckpoint,
} from "@/lib/reviewDelta";
import { applyWorkStates, describeWork, describeWorkItems } from "@/lib/workQueue";
import { makeAgent, makeMachine, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { mockClipboard, renderApp } from "./harness";
import { typeInto } from "./editor";

const mocks = vi.hoisted(() => ({
  getRun: vi.fn(),
  cancelRun: vi.fn(),
  listTopicRuns: vi.fn(),
  listRunLogs: vi.fn(),
  streamRunLogs: vi.fn(),
  postConclusion: vi.fn(),
}));

vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({ meta: null }),
  useEventStream: () => ({ cursor: 0, events: [] }),
}));
vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [makeAgent({ id: "a1", name: "开发助手" }), makeAgent({ id: "a2", name: "前端助手" })] }),
  useMachines: () => ({ data: [] }),
  useDirectModels: () => ({ data: null }),
  useModelService: () => ({ data: null }),
}));
vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getRun: (...a: unknown[]) => mocks.getRun(...a),
    cancelRun: (...a: unknown[]) => mocks.cancelRun(...a),
    listTopicRuns: (...a: unknown[]) => mocks.listTopicRuns(...a),
    listRunLogs: (...a: unknown[]) => mocks.listRunLogs(...a),
    streamRunLogs: (...a: unknown[]) => mocks.streamRunLogs(...a),
    postConclusion: (...a: unknown[]) => mocks.postConclusion(...a),
  };
});

const noop = () => undefined;
const hold = () => new Promise<void>(() => undefined);
const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });
const renderEn = (ui: React.ReactElement) => renderApp(ui, { locale: "en", withSession: false });
const at = (sec: number) => new Date(Date.UTC(2026, 10, 9, 4, 0, sec)).toISOString();
const chunk = (id: number, stream: RunLogChunk["stream"], content: string, createdAt = at(id)): RunLogChunk => ({ id, stream, content, created_at: createdAt });

const AGENT = makeAgent({ id: "a1", name: "开发助手" });
const AGENT_2 = makeAgent({ id: "a2", name: "前端助手" });
const TOPIC = makeTopic({
  id: "t1", mode: "directed", watermark: 7,
  participants: [{ kind: "user", id: "u1", name: "陈鹏", role: "owner" }, { kind: "agent", id: "a1", name: "开发助手", role: "member" }],
});
const dir = buildDirectory(TOPIC, [], [AGENT, AGENT_2]);

function makeRun(id: string, patch: Partial<Run> = {}): Run {
  return {
    id, topic_id: "t1", agent_id: "a1", trigger: "mention", input_watermark: 1, state: "running",
    created_at: at(0), updated_at: at(30),
    attempts: [{ attempt_id: `att-${id}`, attempt_no: 1, state: patch.state === "succeeded" ? "succeeded" : "running", tool: "claude-code", created_at: at(0), started_at: at(0) }],
    ...patch,
  } as Run;
}

function makeChangedRun(id: string, createdAt: string, items: Array<{ path: string; added: number; removed: number; untracked?: boolean }>, opts: { finishedAt?: string; agentId?: string; reason?: string; truncated?: boolean; toolCalls?: NonNullable<Run["attempts"][number]["tool_calls"]> } = {}): Run {
  const finishedAt = opts.finishedAt ?? createdAt;
  return makeRun(id, {
    agent_id: opts.agentId ?? "a1", state: "succeeded", created_at: createdAt, updated_at: finishedAt,
    attempts: [{
      attempt_id: `att-${id}`, attempt_no: 1, state: "succeeded", tool: "claude-code", created_at: createdAt, finished_at: finishedAt, duration_ms: 12000,
      tool_calls: opts.toolCalls,
      file_changes: {
        base: "git:abc", reason: opts.reason, items,
        total_added: items.reduce((s, i) => s + i.added, 0),
        total_removed: items.reduce((s, i) => s + i.removed, 0),
        truncated: Boolean(opts.truncated), sampled_files: items.length,
      },
    }],
  });
}

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  mocks.listRunLogs.mockResolvedValue({ items: [], last_id: 0, has_more: false });
  mocks.streamRunLogs.mockImplementation(() => hold());
  mocks.listTopicRuns.mockResolvedValue([]);
  mocks.cancelRun.mockResolvedValue({ run: null, settled: true });
});

afterEach(() => {
  window.localStorage.removeItem(TOOL_STALL_STORAGE_KEY);
  vi.unstubAllGlobals();
});

describe("Run log steps, process blocks, plans, live header, and stall warnings", () => {
  it("parses run steps, concurrent tool pairing, continuations, process blocks, offsets, and plan markers", () => {
    const steps = buildRunSteps([
      chunk(1, "system", "开始执行（claude-code）", at(0)),
      chunk(2, "assistant", "先看组件。", at(1)),
      chunk(3, "assistant", "再跑测试。", at(2)),
      chunk(4, "tool", "→ Read: a.go", at(6)),
      chunk(5, "tool", "→ Read: b.go", at(7)),
      chunk(6, "tool", "← Read（succeeded）\n  package a", at(10)),
      chunk(7, "tool", "← Read（failed）\n  missing", at(12)),
      chunk(8, "system", "! exit 1", at(13)),
    ]);
    expect(steps[3]).toMatchObject({ kind: "tool", text: "Read: a.go", status: "succeeded", result: "package a" });
    expect(steps[4]).toMatchObject({ kind: "tool", text: "Read: b.go", status: "failed", failed: true });
    expect(steps[5]).toMatchObject({ kind: "note", failed: true });
    expect(buildRunSteps([chunk(1, "tool", "→ Bash: git log", at(0)), chunk(2, "tool", "← Bash（succeeded）\n  a", at(1)), chunk(3, "tool", "  b", at(2))])[0]?.result).toBe("a\nb");
    expect(stepDurationMs(steps[3]!)).toBe(4000);
    expect(stepOffset(at(65), at(0))).toBe("+01:05");
    expect(splitToolText("Bash: go test", "Bash")).toEqual({ name: "Bash", summary: "go test" });
    expect(splitToolText("Read", "Read")).toEqual({ name: "Read" });

    const blocks = groupRunSteps(buildRunSteps([chunk(1, "assistant", "一", at(0)), chunk(2, "assistant", "二", at(2)), chunk(3, "tool", "→ Bash: ls", at(6))]));
    expect(blocks[0]).toMatchObject({ kind: "reasoning", text: "一\n\n二", endAt: at(6) });

    // Plan marker parsing + credential redaction.
    const raw = chunk(1, "system", `!plan:{"steps":[{"title":"Check ${"TOK"}${"EN"}: secret","status":"completed"},{"title":"Build","status":"in_progress","active_form":"Building"}]}`);
    const planSteps = buildRunSteps([redactRunLogChunk(raw), redactRunLogChunk(chunk(2, "system", "!plan:{broken"))]);
    expect(planSteps).toHaveLength(1);
    expect(latestRunPlan(planSteps)?.steps[0]?.title).toBe("Check [REDACTED CREDENTIAL]");
    expect(stepHaystack(planSteps[0]!)).toContain("building");
    expect(stepToText(planSteps[0]!)).toContain("Plan (1/2)");
    expect(parsePlanMarker("!plan:{}")).toBeUndefined();
  });

  it("tracks live header line, renders live/settled plans in RunActivity and RunLogPanel, and surfaces stall/tool_idle notices", async () => {
    // Live line + live plan SSE update + collapsed reasoning/tool trace.
    let push: ((c: RunLogChunk) => void) | null = null;
    mocks.streamRunLogs.mockImplementation((_c: unknown, _id: unknown, o: { onChunk: (c: RunLogChunk) => void }) => { push = o.onChunk; return hold(); });
    mocks.listRunLogs.mockResolvedValue({
      items: [
        chunk(1, "system", '!plan:{"steps":[{"title":"Inspect","status":"completed"},{"title":"Build","status":"in_progress","active_form":"Building"}]}'),
        chunk(2, "assistant", "第一句。\n第二句。"),
        chunk(3, "tool", "→ Bash: go test ./..."),
        chunk(4, "tool", "← Bash（succeeded）\n  ok  web"),
      ],
      last_id: 4, has_more: false,
    });
    const liveView = renderZh(<RunActivity run={makeRun("r-live")} directory={dir} config={TEST_CONFIG} />);
    await waitFor(() => expect(liveView.container.querySelector('[data-slot="run-live"]')).toHaveTextContent("go test ./..."));
    expect(within(liveView.container.querySelector('[data-slot="run-plan"]') as HTMLElement).getByText("1/2")).toBeInTheDocument();
    act(() => push?.(chunk(5, "system", '!plan:{"steps":[{"title":"Inspect","status":"completed"},{"title":"Build","status":"completed"}]}')));
    await waitFor(() => expect(within(liveView.container.querySelector('[data-slot="run-plan"]') as HTMLElement).getByText("2/2")).toBeInTheDocument());

    fireEvent.click(liveView.container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement);
    expect(liveView.container.querySelector('[data-slot="ai-reasoning-trigger"]')).toHaveAttribute("aria-expanded", "false");
    liveView.unmount();

    // RunLogPanel pins latest plan and renders collapsible checkpoints.
    const logView = renderZh(<RunLogPanel run={makeRun("r-done", { state: "succeeded" })} config={TEST_CONFIG} active={false} />);
    await waitFor(() => expect(logView.container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const cpTriggers = screen.getByTestId("run-log").querySelectorAll('[data-slot="ai-plan-trigger"]');
    expect(cpTriggers).toHaveLength(1);
    fireEvent.click(cpTriggers[0]!);
    expect(cpTriggers[0]).toHaveAttribute("aria-expanded", "true");
    logView.unmount();

    // Stall threshold + silent stall warning + immediate !tool_idle signal cleared on resumed output.
    expect(resolveToolStallThresholdMs()).toBe(DEFAULT_TOOL_STALL_MS);
    window.localStorage.setItem(TOOL_STALL_STORAGE_KEY, "5");
    expect(resolveToolStallThresholdMs()).toBe(300_000);

    const staleAt = new Date(Date.now() - 12 * 60_000).toISOString();
    mocks.listRunLogs.mockResolvedValue({ items: [chunk(1, "tool", "→ run_command: verify.mjs", staleAt)], last_id: 1, has_more: false });
    const onStop = vi.fn();
    const stallView = renderZh(<RunActivity run={makeRun("r-stall")} directory={dir} config={TEST_CONFIG} onStop={onStop} />);
    await waitFor(() => expect(screen.getByText(/该命令已 12 分钟无输出/)).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "取消运行" }));
    expect(onStop).toHaveBeenCalledOnce();
    fireEvent.click(screen.getByRole("button", { name: "继续等待" }));
    expect(screen.queryByText(/无输出/)).toBeNull();
    stallView.unmount();

    const nowIso = new Date(Date.now() - 5_000).toISOString();
    let pushIdle: ((c: RunLogChunk) => void) | null = null;
    mocks.streamRunLogs.mockImplementation((_c: unknown, _id: unknown, o: { onChunk: (c: RunLogChunk) => void }) => { pushIdle = o.onChunk; return hold(); });
    mocks.listRunLogs.mockResolvedValue({ items: [chunk(1, "tool", "→ run_command: watch", nowIso), chunk(2, "system", "!tool_idle:24h0m0s", nowIso)], last_id: 2, has_more: false });
    renderZh(<RunActivity run={makeRun("r-idle")} directory={dir} config={TEST_CONFIG} onStop={noop} />);
    await waitFor(() => expect(screen.getByText(/该命令进入空闲等待，最长 24h0m0s/)).toBeInTheDocument());
    act(() => pushIdle?.(chunk(3, "tool", "  resumed", new Date().toISOString())));
    await waitFor(() => expect(screen.queryByText(/该命令进入空闲等待/)).toBeNull());
  });
});

describe("RunDetail data, stop/copy, run history rail, TopicDetail summary, failure notes, and log streams", () => {
  it("loads/aborts useTopicRun, copies run ID and handles stop in RunDetailDialog, and paginates TopicRunHistory", async () => {
    mocks.getRun.mockResolvedValueOnce(makeRun("hist", { state: "succeeded" }));
    const { result, rerender, unmount } = renderHook(({ id }) => useTopicRun(TEST_CONFIG, "t1", id), { initialProps: { id: "hist" } });
    await waitFor(() => expect(result.current.run?.id).toBe("hist"));

    mocks.getRun.mockResolvedValueOnce(makeRun("wrong", { topic_id: "other" }));
    rerender({ id: "wrong" });
    await waitFor(() => expect(result.current.missing).toBe(true));
    unmount();

    // RunDetailDialog: full ID copy, stop + reload, focus safety, failure toast.
    const writeText = mockClipboard();
    const fullId = "5f0c6f2e-9a1d-4c7b-8f10-2d3c4b5a6e7f";
    mocks.getRun.mockResolvedValue(makeRun(fullId, { state: "running" }));
    const dlg = renderZh(<RunDetailDialog topicId="t1" runId={fullId} config={TEST_CONFIG} onClose={noop} />);
    const dialog = await screen.findByRole("dialog", { name: "开发助手 的运行" });
    fireEvent.keyDown(dialog, { key: "Enter" });
    expect(mocks.cancelRun).not.toHaveBeenCalled();

    fireEvent.mouseDown(within(dialog).getByRole("tab", { name: "运行信息" }), { button: 0, ctrlKey: false });
    expect(within(dialog).getByText(fullId)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "复制" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith(fullId));

    fireEvent.click(within(dialog).getByRole("button", { name: "停止这次执行" }));
    await waitFor(() => expect(mocks.cancelRun).toHaveBeenCalledWith(TEST_CONFIG, fullId));
    dlg.unmount();

    // TopicRunHistory icons, sanitized preview, and useTopicRunHistory pagination/gap-heal/abort.
    const histRun = (n: number, state: Run["state"] = "succeeded") => makeRun(`run-${String(n).padStart(3, "0")}`, { state, created_at: new Date(Date.UTC(2026, 10, 9, 8, 0, n)).toISOString() });
    const onOpen = vi.fn();
    const preview = "核对完毕。<img src=x> 长摘要";
    const hView = renderZh(<TopicRunHistory history={{ runs: [histRun(7, "running"), histRun(6, "failed"), { ...histRun(5), result_preview: preview }, { ...histRun(4), result_outcome: "no_reply" }], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }} directory={dir} onOpenRun={onOpen} />);
    expect(hView.container.querySelector('[data-slot="run-result-preview"] img')).toBeNull();
    expect(hView.container.querySelector('[data-state="no_reply"]')).toHaveClass("lucide-message-square-off");
    fireEvent.click(screen.getByRole("button", { name: /核对完毕/ }));
    expect(onOpen).toHaveBeenCalledWith("run-005");
    hView.unmount();

    const recent = Array.from({ length: 30 }, (_, i) => histRun(60 - i));
    mocks.listTopicRuns.mockResolvedValueOnce(Array.from({ length: 30 }, (_, i) => histRun(31 - i)));
    const histHook = renderHook(({ latest }) => useTopicRunHistory(TEST_CONFIG, "t1", latest), { initialProps: { latest: recent } });
    await act(async () => histHook.result.current.loadMore());
    expect(histHook.result.current.runs).toHaveLength(59);
    histHook.rerender({ latest: Array.from({ length: 30 }, (_, i) => histRun(100 - i)) });
    expect(histHook.result.current.hasMore).toBe(true);
  });

  it("verifies failure/log reason copy, work queue states, failure notes, TopicDetail inline edits, and useLogStream", async () => {
    expect(hasSample({ source: "k8s", stale: false, cpu_millicores: 0 }, "cpu")).toBe(true);
    expect(hasSample({ source: "k8s", stale: true, cpu_millicores: 5 }, "cpu")).toBe(false);
    expect([logReasonKey("forbidden"), logReasonKey("log_forbidden")]).toEqual(["apps.ops.logError.reason.log_forbidden", "apps.ops.logError.reason.log_forbidden"]);
    expect(translate("en", logReasonKey("log_stream_timeout"))).not.toBe(translate("en", logReasonKey("log_stream_truncated")));
    expect([logRetryable("log_stream_broken", false), logRetryable("log_forbidden", true), logRetryable("log_stream_truncated", null)]).toEqual([false, true, true]);
    expect([logFailureTone("log_stream_canceled"), logFailureTone("log_stream_truncated"), logFailureTone("log_stream_timeout")]).toEqual(["neutral", "warn", "err"]);
    expect([failureStageKey("tool"), failureReasonKey("tool_timeout"), continueActionKey("retry_run")]).toEqual(["run.failureStage.tool", "run.failureReason.tool_timeout", "run.continue.retry_run"]);

    const wi: WorkItem = { id: "w1", workspace_id: "w1", topic_id: "t1", round_id: "r1", agent_id: "a1", source_event_key: "m1", triggers: ["mention"], trigger_message_id: "m1", input_watermark: 1, origin_user_id: "u1", state: "pending", created_at: at(0) };
    const offline = makeMachine({ id: "m1", daemon_state: "offline" });
    const online = makeMachine({ id: "m1", daemon_state: "online" });
    expect(describeWork(wi, undefined, AGENT, offline)).toMatchObject({ phase: "waiting", reasonKey: "chat.wait.machine_offline" });
    expect(describeWork(wi, undefined, AGENT, online)).toMatchObject({ phase: "waiting", reasonKey: "chat.wait.capacity" });
    expect(describeWork(wi, makeRun("r1"), AGENT, offline).phase).toBe("working");
    expect(describeWork(wi, undefined, { ...AGENT, enabled: false }, online).reasonKey).toBe("chat.wait.agent_disabled");
    expect(describeWorkItems([wi], [makeRun("r1", { work_item_id: "w1", state: "queued" })], [AGENT], [online])[0]?.reasonKey).toBe("chat.wait.capacity");
    expect(applyWorkStates(new Map([["a1", { agentId: "a1", state: "done", sequence: 1, eventType: "run.succeeded" }]]), [describeWork(wi, undefined, AGENT, offline)]).get("a1")?.state).toBe("waiting");

    // Failure note retry rules in MessageStream.
    const onRetry = vi.fn();
    const failNote = (patch: Record<string, unknown>, id = "mf1"): Message =>
      makeMessage({ id, author_kind: "agent", author_id: "a1", body: "failed", meta: { type: "run_failed", run_id: "r1", agent_id: "a1", outcome: "failed", failure_stage: "tool", failure_reason: "tool_idle_timeout", failure_detail: "疑似命令挂死，最后输出于 2026-11-20 14:35:10", can_retry: true, ...patch } as never });
    const noteView = renderEn(<MessageStream topic={TOPIC} messages={[failNote({}, "m1"), failNote({}, "m2")]} workStates={[]} runs={[makeRun("r1", { state: "failed" })]} operations={[]} directory={dir} currentUserId="u1" decidingId={null} decideFailure={null} onDecide={noop} onRetryRun={onRetry} retryingRunId={null} onOpenSubtopic={noop} onDownload={noop} onPreviewAttachment={noop} hasEarlier={false} loadingEarlier={false} onLoadEarlier={noop} />);
    expect(screen.getAllByText(/Command may have hung, last output at 2026-11-20 14:35:10/).length).toBeGreaterThan(0);
    expect(screen.getAllByRole("button", { name: "Retry" })).toHaveLength(1);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(onRetry).toHaveBeenCalledWith("r1");
    noteView.unmount();

    // MessageItem omits delivery labels; TopicDetail keeps run history last, hides watermark, supports inline edits & subtopic lock.
    const onOwner = vi.fn();
    const onVis = vi.fn();
    const detailView = renderZh(
      <>
        <MessageItem message={makeMessage({ id: "u-msg" })} directory={dir} currentUserId="u1" runs={[]} onDownload={noop} />
        <TopicDetail topic={TOPIC} directory={dir} runs={[]} runHistory={{ runs: [], hasMore: false, loading: false, failed: false, loadMore: async () => undefined }} onOpenRun={noop} canManage people={[{ kind: "user", id: "u1", name: "陈鹏" }, { kind: "agent", id: "a1", name: "开发助手" }]} projects={[{ id: "p1", name: "运维" }]} onStatusChange={noop} onOwnerChange={onOwner} onVisibilityChange={onVis} onOpenSubtopic={noop} onInvite={noop} onConclusion={noop} />
      </>,
    );
    expect(detailView.container.querySelector('[data-slot="message-delivery"]')).toBeNull();
    expect(detailView.container.querySelector('[data-slot="topic-detail"]')?.lastElementChild).toHaveAttribute("data-slot", "topic-run-history");
    expect(screen.queryByText("消息水位")).toBeNull();
    const ownerBtn = screen.getByRole("button", { name: /^负责人/ });
    ownerBtn.focus();
    fireEvent.keyDown(ownerBtn, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: /开发助手/ }));
    expect(onOwner).toHaveBeenCalledWith({ kind: "agent", id: "a1" });
    detailView.unmount();

    // SubtopicDialog required validation & ConclusionDialog actionable forbidden error.
    const subView = renderZh(<SubtopicDialog open config={TEST_CONFIG} topic={TOPIC} agents={[AGENT]} members={[]} onClose={noop} onCreated={noop} />);
    fireEvent.click(screen.getByRole("button", { name: "创建子话题" }));
    await waitFor(() => expect(document.querySelectorAll("[data-invalid]")).toHaveLength(2));
    subView.unmount();

    mocks.postConclusion.mockRejectedValueOnce(new ApiFailure({ code: "forbidden", message_key: "error.forbidden", retryable: false, schema_version: "v1", details: { reason: "not_participant" } }));
    const conclView = renderZh(<ConclusionDialog open config={TEST_CONFIG} subtopicId="t1" onClose={noop} onPosted={noop} />);
    typeInto(screen.getByRole("textbox"), "结论");
    fireEvent.click(screen.getByRole("button", { name: "回传结论" }));
    expect(await screen.findByText(/只有子话题成员可以回传结论/)).toBeInTheDocument();
    conclView.unmount();

    // useLogStream preserves lines/retention on broken SSE frame and handles eof cleanly.
    const enc = new TextEncoder();
    const makeSse = (frames: string[]) => {
      const q = frames.map((f) => enc.encode(f));
      return { ok: true, status: 200, body: { getReader: () => ({ read: async () => (q.length ? { value: q.shift(), done: false } : { value: undefined, done: true }), cancel: async () => undefined }) }, json: async () => ({}) } as unknown as Response;
    };
    vi.stubGlobal("fetch", vi.fn(async () => makeSse([
      `event: line\nid: 1\ndata: ${JSON.stringify({ timestamp: "2026-11-05T01:00:00Z", text: "first line" })}\n\n`,
      `event: error\ndata: ${JSON.stringify({ reason: "log_stream_broken", code: "unavailable", retryable: true, detail: "EOF", retention_note: "保留24h" })}\n\n`,
    ])));
    const ls = renderHook(() => useLogStream(TEST_CONFIG, { appId: "a", environmentId: "e", pod: "p", query: { tail: 50 } }, true));
    await waitFor(() => expect(ls.result.current.status).toBe("error"));
    expect(ls.result.current.lines.map((l) => l.text)).toEqual(["first line"]);
    expect(ls.result.current.retention).toBe("保留24h");
  });
});

describe("Incremental review delta, tool waterfall, citations, and UI", () => {
  it("computes completion-ordered rounds, deltas, checkpoints, overlap-safe waterfalls, and draft citations", () => {
    const runB = makeChangedRun("run-b", "2026-12-14T10:02:00Z", [{ path: "web/b.ts", added: 10, removed: 2 }], { finishedAt: "2026-12-14T10:05:00Z" });
    const runA = makeChangedRun("run-a", "2026-12-14T10:00:00Z", [{ path: "web/a.ts", added: 20, removed: 0, untracked: true }], { finishedAt: "2026-12-14T10:15:00Z" });
    const cp = createReviewCheckpoint(buildReviewRounds([runB]), "run-b");
    const rounds = buildReviewRounds([runB, runA]);
    expect(rounds.map((r) => r.run.id)).toEqual(["run-b", "run-a"]);
    const delta = computeIncrementalReview(rounds, { mode: "incremental", targetRunId: "run-a", checkpoint: cp, useCheckpoint: true });
    expect([delta.upToDate, delta.files.map((f) => f.path)]).toEqual([false, ["web/a.ts"]]);

    // Evicted baseline flags checkpointMissing rather than silently falling back.
    const evicted = { runId: "run-0", reviewedAt: "2026-12-14T09:00:00Z", reviewedRunIds: ["run-0"] };
    expect(resolveDefaultBaselineId(rounds, "run-a", evicted)).toBeNull();
    expect(computeIncrementalReview(rounds, { mode: "incremental", targetRunId: "run-a", checkpoint: evicted, useCheckpoint: true }).checkpointMissing).toBe(true);

    // Checkpoint storage + subscriber notifications.
    const scope = reviewCheckpointScope("ws-1", "t1");
    const sub = vi.fn();
    const unsub = subscribeReviewCheckpoint(scope, sub);
    writeReviewCheckpoint(scope, cp);
    expect(sub).toHaveBeenCalledOnce();
    expect(readReviewCheckpoint(scope)?.runId).toBe("run-b");
    unsub();

    // Waterfall: merged timeline vs overlapping same-named tool protection vs duration-only.
    const overlapLogs: RunLogStep[] = [
      { key: "c1", kind: "tool", at: "2026-12-14T10:00:01.000Z", endAt: "2026-12-14T10:00:02.000Z", text: "Bash: cmd-1", tool: "Bash", status: "failed", result: "err2", failed: true, lines: 2 },
      { key: "c2", kind: "tool", at: "2026-12-14T10:00:01.200Z", endAt: "2026-12-14T10:00:04.000Z", text: "Bash: cmd-2", tool: "Bash", status: "succeeded", result: "ok1", failed: false, lines: 2 },
    ];
    const wf = buildToolWaterfall([{ id: "b1", name: "Bash", status: "succeeded", duration_ms: 3000, summary: "cmd-1" }, { id: "b2", name: "Bash", status: "failed", duration_ms: 800, summary: "cmd-2" }], overlapLogs, "2026-12-14T10:00:00.000Z");
    expect([wf.timingMode, wf.items[0]?.status, wf.items[1]?.status, wf.items[0]?.output]).toEqual(["duration", "ok", "error", undefined]);
    const logsOnly = buildToolWaterfall([], overlapLogs, "2026-12-14T10:00:00.000Z");
    expect([logsOnly.source, logsOnly.failedCount, logsOnly.items[0]?.durationMs]).toEqual(["logs", 0, 0]);

    // Multi-author citations & draft snippet enqueue.
    const resolveName = (id: string) => (id === "a1" ? "Alpha" : "Beta");
    const mixed = [{ path: "a.go", added: 12, removed: 2, roundIndices: [1], agentIds: ["a1"] }, { path: "b.tsx", added: 20, removed: 5, roundIndices: [1, 2], agentIds: ["a1", "a2"] }];
    expect(resolveCitationMention(mixed, resolveName)).toBeUndefined();
    expect(formatFilesCitation({ files: mixed, resolveAgentName: resolveName })).toContain("`b.tsx` (+20 -5 · #1,#2 · Alpha, Beta)");
    const diffCite = formatDiffSnippetCitation({ path: "b.tsx", hunkHeader: "@@ -1 +1 @@", lines: ["+x"] });
    const toolCite = formatToolCallCitation({ name: "Bash", summary: "test", durationText: "4.2s", status: "error" });
    expect(mergeDraftSnippet("@Beta hi", { text: diffCite, mentionName: "Beta" }).match(/@Beta/g)).toHaveLength(1);
    writeDraft("tx", "已有");
    enqueueDraftSnippet("tx", { text: diffCite });
    expect(readDraft("tx")).toContain("```diff");
    const onSnip = vi.fn();
    const unsubSnip = subscribeDraftSnippet("tx", onSnip);
    enqueueDraftSnippet("tx", { text: toolCite, mentionName: "Beta" });
    expect(onSnip).toHaveBeenCalledWith({ text: toolCite, mentionName: "Beta" });
    unsubSnip();
  });

  it("renders RunDetail Changes/Tools tabs, TopicChanges, DiffBlockCard line quoting, and baseline pagination in RunDetailDialog", async () => {
    const r1 = makeChangedRun("run-1", "2026-12-14T10:00:00Z", [{ path: "server/handler.go", added: 30, removed: 4 }, { path: "web/App.tsx", added: 15, removed: 2 }], { finishedAt: "2026-12-14T10:02:00Z" });
    const r2 = makeChangedRun("run-2", "2026-12-14T10:15:00Z", [{ path: "web/App.tsx", added: 9, removed: 3 }, { path: "web/Review.tsx", added: 88, removed: 0, untracked: true }], {
      finishedAt: "2026-12-14T10:18:00Z",
      toolCalls: [{ id: "tc1", name: "Read", status: "ok", duration_ms: 350, summary: "web/App.tsx" }, { id: "tc2", name: "Bash", status: "failed", duration_ms: 4800, summary: "npm test", args_digest: "sha256:abc" }],
    });

    const onQuote = vi.fn();
    const onReviewed = vi.fn();
    const rd = renderZh(<RunDetail run={r2} topicRuns={[r2, r1]} config={TEST_CONFIG} agentName={AGENT.name} onQuoteToDraft={onQuote} onReviewed={onReviewed} onBack={noop} onReload={noop} onStop={noop} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: /变更/ }), { button: 0, ctrlKey: false });
    expect(await screen.findByText("Review.tsx")).toBeInTheDocument();
    expect(screen.getByText("新改")).toBeInTheDocument();
    expect(screen.getByText("复改")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "web/Review.tsx" }));
    fireEvent.click(screen.getByRole("button", { name: "引用到草稿" }));
    expect(onQuote).toHaveBeenCalledWith(expect.objectContaining({ mentionName: "开发助手" }));
    fireEvent.click(screen.getByRole("button", { name: "标记已审" }));
    expect(onReviewed).toHaveBeenCalledOnce();

    fireEvent.mouseDown(screen.getByRole("tab", { name: /工具耗时/ }), { button: 0, ctrlKey: false });
    expect(await screen.findByText("2 次")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "失败" }));
    fireEvent.click(screen.getByRole("button", { name: /Bash/ }));
    expect(screen.getByText("sha256:abc")).toBeInTheDocument();
    rd.unmount();

    // TopicChanges baseline warning + DiffBlockCard shift-select quoting.
    writeReviewCheckpoint(reviewCheckpointScope("ws-1", "t1"), { runId: "run-0", reviewedAt: "2026-12-14T09:00:00Z", reviewedRunIds: ["run-0"] });
    const onLoadMore = vi.fn();
    const tc = renderZh(<TopicChanges topicId="t1" workspaceId="ws-1" runs={[r2, r1]} directory={dir} hasMoreHistory onLoadMoreHistory={onLoadMore} onOpenRun={noop} onQuoteToDraft={noop} />);
    expect(screen.getByText(/已审基线超出已加载范围/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "加载更早" }));
    expect(onLoadMore).toHaveBeenCalledOnce();
    tc.unmount();

    const onDiffQuote = vi.fn();
    const diffView = renderZh(
      <DiffBlockCard authorName="开发助手" onQuoteToDraft={onDiffQuote} block={{ id: "d1", type: "diff", title: "Patch", files: [{ path: "web/src/lib/reviewDelta.ts", patch: "@@ -10,3 +10,5 @@\n const base = 1;\n+const a = 2;\n+return a;" }] }} />,
    );
    fireEvent.click(screen.getByText("+const a = 2;"));
    fireEvent.click(screen.getByText("+return a;"), { shiftKey: true });
    fireEvent.click(await screen.findByRole("button", { name: "引用 2 行" }));
    await waitFor(() => expect(onDiffQuote).toHaveBeenCalledWith(expect.objectContaining({ mentionName: "开发助手", text: expect.stringContaining("+return a;") })));
    diffView.unmount();

    // RunDetailDialog paginates runs to recover baseline and focuses composer on quote close.
    const page1 = Array.from({ length: 30 }, (_, i) => ({ ...r2, id: i === 0 ? r2.id : `run-mid-${i}`, created_at: `2026-12-14T10:${String(59 - i).padStart(2, "0")}:00Z` }));
    mocks.getRun.mockResolvedValue(r2);
    mocks.listTopicRuns.mockReset().mockImplementation(async (_c: unknown, _t: unknown, _l: unknown, _s: unknown, beforeId?: string) => (beforeId === "run-mid-29" ? [r1] : page1));
    writeReviewCheckpoint(reviewCheckpointScope("ws-1", "t1"), { runId: r1.id, reviewedAt: "2026-12-14T10:02:00Z", reviewedRunIds: [r1.id] });
    const draftFocus = vi.fn();
    const unsubFocus = subscribeDraftFocus("t1", draftFocus);
    const onClose = vi.fn();
    renderZh(<RunDetailDialog topicId="t1" runId={r2.id} config={TEST_CONFIG} initialTab="changes" onClose={onClose} />);
    await waitFor(() => expect(mocks.listTopicRuns).toHaveBeenCalledWith(TEST_CONFIG, "t1", 30, expect.anything(), "run-mid-29"));
    expect(screen.queryByText(/已审基线超出已加载范围/)).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "引用 web/Review.tsx" }));
    expect(onClose).toHaveBeenCalledOnce();
    await waitFor(() => expect(draftFocus).toHaveBeenCalled());
    unsubFocus();
  });
});
