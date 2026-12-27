import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";

import { MonitoringFilterBar } from "@/components/monitoring/MonitoringFilterControls";
import { Composer } from "@/components/topics/Composer";
import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { MessageItem } from "@/components/topics/MessageItem";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { TopicCardComposer } from "@/components/topics/card/TopicCardComposer";
import { TopicCardHeader } from "@/components/topics/card/TopicCardHeader";
import { TopicConversationHeader } from "@/components/topics/conversation/TopicConversationHeader";
import { buildDirectory } from "@/components/topics/directory";
import { extractComposerMentions, hasComposerMention } from "@/components/topics/mentionParser";
import { CodeBlockCopyButton } from "@/components/ui/code-block";
import { useAttachmentDraft, type DraftAttachment } from "@/hooks/useAttachmentDraft";
import { useBeforeUnloadGuard } from "@/hooks/useBeforeUnloadGuard";
import {
  SSE_BACKOFF_MAX_MS,
  computeReconnectDelayMs,
  isAuthFailure,
  resetSharedEventStreams,
  useEventStream,
} from "@/hooks/useControlPlane";
import { copyTextToClipboard } from "@/lib/clipboard";
import {
  NEW_TOPIC_DRAFT,
  clearAllDrafts,
  draftAttachmentsOf,
  readDraft,
  writeDraft,
} from "@/lib/composerDraft";
import { ApiFailure } from "@/lib/errors";
import type { StreamFrame } from "@/lib/sse";
import type { EventEnvelope } from "@contracts/event-envelope";
import { editorText, typeInto } from "./editor";
import { makeAgent, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { mockObjectUrl, renderApp } from "./harness";

const apiMocks = vi.hoisted(() => ({
  streamWorkspaceEvents: vi.fn(),
  uploadFile: vi.fn(),
  fetchFileBlob: vi.fn(),
  createTopicDecision: vi.fn(),
}));

vi.mock("@/lib/api", async (orig) => ({
  ...(await orig<typeof import("@/lib/api")>()),
  streamWorkspaceEvents: (...args: unknown[]) => apiMocks.streamWorkspaceEvents(...args),
}));

vi.mock("@/lib/conversation", async (orig) => ({
  ...(await orig<typeof import("@/lib/conversation")>()),
  uploadFile: (...args: unknown[]) => apiMocks.uploadFile(...args),
  fetchFileBlob: (...args: unknown[]) => apiMocks.fetchFileBlob(...args),
  createTopicDecision: (...args: unknown[]) => apiMocks.createTopicDecision(...args),
}));

const noop = () => undefined;
const hold = () => new Promise<void>(() => undefined);
const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });

const evFrame = (seq: number, ws = "ws-1"): StreamFrame => ({
  kind: "event",
  sequence: seq,
  id: String(seq),
  envelope: {
    sequence: seq,
    event_id: `ev-${ws}-${seq}`,
    type: "message.created",
    subject: { topic_id: "topic-1" },
    workspace_id: ws,
    schema_version: "v1",
    occurred_at: "2026-12-28T00:00:00Z",
    source: { kind: "agent", id: "agent-1" },
    causality: { trace_id: `trace-${seq}` },
    payload: {},
    versions: {},
  } as EventEnvelope,
});

beforeEach(() => {
  window.localStorage.clear();
  resetSharedEventStreams();
  apiMocks.streamWorkspaceEvents.mockReset();
  apiMocks.uploadFile.mockReset();
  apiMocks.fetchFileBlob.mockReset().mockResolvedValue(new Blob(["png"], { type: "image/png" }));
  apiMocks.createTopicDecision.mockReset().mockResolvedValue({ id: "dec-1" });
  mockObjectUrl("blob:draft-");
});

afterEach(() => {
  resetSharedEventStreams();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("Draft isolation and local attachment recovery", () => {
  it("isolates drafts by (userId, workspaceId, topicId/new-topic) and clears on sign-out", () => {
    writeDraft("topic-1", "User A WS1", { userId: "u1", workspaceId: "ws-1" });
    writeDraft("topic-1", "User A WS2", { userId: "u1", workspaceId: "ws-2" });
    writeDraft("topic-1", "User B WS1", { userId: "u2", workspaceId: "ws-1" });
    writeDraft(NEW_TOPIC_DRAFT, "New topic WS1", { userId: "u1", workspaceId: "ws-1" });

    expect(readDraft("topic-1", { userId: "u1", workspaceId: "ws-1" })).toBe("User A WS1");
    expect(readDraft("topic-1", { userId: "u1", workspaceId: "ws-2" })).toBe("User A WS2");
    expect(readDraft("topic-1", { userId: "u2", workspaceId: "ws-1" })).toBe("User B WS1");
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-2" })).toBe("");
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u2", workspaceId: "ws-1" })).toBe("");

    clearAllDrafts();
    expect(readDraft("topic-1", { userId: "u1", workspaceId: "ws-1" })).toBe("");
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-1" })).toBe("");
  });

  it("switches NewTopicStage draft text when workspace or user changes", () => {
    writeDraft(NEW_TOPIC_DRAFT, "空间一草稿", { userId: "u1", workspaceId: "ws-1" });
    writeDraft(NEW_TOPIC_DRAFT, "空间二草稿", { userId: "u1", workspaceId: "ws-2" });

    const { rerender } = renderZh(
      <NewTopicStage
        config={{ ...TEST_CONFIG, workspaceId: "ws-1" }}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={noop}
      />,
    );
    expect(editorText(screen.getByRole("textbox"))).toBe("空间一草稿");

    rerender(
      <NewTopicStage
        config={{ ...TEST_CONFIG, workspaceId: "ws-2" }}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={noop}
      />,
    );
    expect(editorText(screen.getByRole("textbox"))).toBe("空间二草稿");

    rerender(
      <NewTopicStage
        config={{ ...TEST_CONFIG, workspaceId: "ws-1" }}
        currentUserId="u2"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={noop}
      />,
    );
    expect(editorText(screen.getByRole("textbox"))).toBe("");
  });

  it("restores draft-* placeholders as failed reselect-required instead of ready", () => {
    const items = draftAttachmentsOf("看图 ![shot.png](attachment:draft-abc123) 和 [spec.md](attachment:file-real-1)");
    expect(items).toEqual([
      {
        id: "draft-abc123",
        name: "shot.png",
        contentType: "image/*",
        status: "failed",
        reselectRequired: true,
      },
      {
        id: "file-real-1",
        name: "spec.md",
        contentType: undefined,
        status: "ready",
      },
    ]);
  });

  it("blocks sending on failed uploads and supports in-place retry and removal", async () => {
    const file = new File(["png"], "broken.png", { type: "image/png" });
    apiMocks.uploadFile
      .mockRejectedValueOnce(new Error("network"))
      .mockResolvedValueOnce({ id: "file-ok-1", name: "broken.png", content_type: "image/png", size_bytes: 3 });

    const { result } = renderHook(() => useAttachmentDraft(TEST_CONFIG));
    await act(async () => {
      await result.current.upload([file]);
    });
    expect(result.current.items[0]?.status).toBe("failed");
    const failedId = result.current.items[0]!.id;

    const onSend = vi.fn();
    const onRetry = vi.fn((id: string) => result.current.retry(id));
    const onRemove = vi.fn();
    const dir = buildDirectory(makeTopic({ id: "t1", participants: [] }), [], []);

    const view = renderZh(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={result.current.items}
        onUpload={async () => undefined}
        onRetryAttachment={onRetry}
        onRemoveAttachment={onRemove}
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
    );

    const sendBtn = screen.getByRole("button", { name: "发送" });
    expect(sendBtn).toBeDisabled();
    expect(screen.getByRole("alert")).toHaveTextContent("broken.png");
    expect(screen.getByRole("alert")).toHaveTextContent("上传失败");

    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(result.current.items[0]?.status).toBe("ready"));
    expect(onRetry).toHaveBeenCalledWith(failedId);
    expect(result.current.items[0]?.id).toBe("file-ok-1");

    view.rerender(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={result.current.items}
        onUpload={async () => undefined}
        onRetryAttachment={onRetry}
        onRemoveAttachment={onRemove}
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
    );
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("button", { name: "发送" })).not.toBeDisabled();

    // Expired local draft attachment shows reselect and remove actions.
    const expired: DraftAttachment[] = [
      { id: "draft-old", name: "stale.pdf", status: "failed", reselectRequired: true },
    ];
    view.rerender(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={expired}
        onUpload={async () => undefined}
        onRemoveAttachment={onRemove}
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
    );
    expect(screen.getByRole("button", { name: "发送" })).toBeDisabled();
    expect(screen.getByRole("alert")).toHaveTextContent("已失效，请重选");
    fireEvent.click(screen.getByRole("button", { name: "重选" }));
    expect(onRemove).toHaveBeenCalledWith("draft-old");
  });
});

describe("Mention longest-prefix parsing, quote safety, IME guards, and beforeunload", () => {
  it("resolves longest-prefix boundary-safe mentions, ignores quotes/code, and honors explicit picks", () => {
    const participants = [
      { id: "a-short", name: "Gemini" },
      { id: "a-long", name: "Gemini Neon" },
      { id: "a-pi", name: "Pi" },
      { id: "a-dev-short", name: "开发" },
      { id: "a-dev-long", name: "开发助手" },
      { id: "u-alex", name: "Alex" },
      { id: "a-alex", name: "Alex" },
    ];

    expect(extractComposerMentions("@Gemini Neon 请看下", participants)).toEqual(["a-long"]);
    expect(extractComposerMentions("@Gemini 请看下", participants)).toEqual(["a-short"]);
    expect(extractComposerMentions("@Pipeline 跑一下，联系 ops@Pi.dev", participants)).toEqual([]);
    expect(extractComposerMentions("@Pi请看下，@开发，帮确认一下，不要误伤@开发同学", participants)).toEqual([
      "a-pi",
      "a-dev-short",
    ]);
    expect(extractComposerMentions("@开发助手 帮我看下", participants)).toEqual(["a-dev-long"]);

    const withQuote = [
      "> @Gemini 之前说过这个方案",
      "> > @Pi 也不需要再唤醒",
      "不要再用 `@开发` 了",
      "```ts",
      "// @Gemini Neon in code block",
      "```",
      "参考 https://example.com/@Pi 和 [文档](https://example.com/@Gemini)",
      "",
      "@开发助手 请接手处理",
    ].join("\n");
    expect(extractComposerMentions(withQuote, participants)).toEqual(["a-dev-long"]);

    // Duplicate display name honors explicit user pick.
    expect(extractComposerMentions("@Alex 请看下", participants, new Map([["Alex", "a-alex"]]))).toEqual(["a-alex"]);
    expect(hasComposerMention("> @Gemini\nhello", "Gemini", participants)).toBe(false);
    expect(hasComposerMention("@Gemini Neon hello", "Gemini", participants)).toBe(false);
    expect(hasComposerMention("@Gemini hello", "Gemini", participants)).toBe(true);
  });

  it("keeps explicitly chosen duplicate-name participant when submitting directed Composer input", async () => {
    const topic = makeTopic({
      id: "t-dup",
      mode: "directed",
      participants: [
        { kind: "user", id: "u-alex", name: "Alex", role: "member" },
        { kind: "agent", id: "a-alex", name: "Alex", role: "member" },
      ],
    });
    const dir = buildDirectory(topic, [], [makeAgent({ id: "a-alex", name: "Alex" })]);
    const onSend = vi.fn().mockResolvedValue(true);
    renderZh(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
    );

    const editor = screen.getByRole("textbox");
    typeInto(editor, "@");
    const listbox = screen.getByRole("listbox");
    const options = within(listbox).getAllByRole("option");
    // Second option is the Agent named Alex.
    fireEvent.mouseDown(options[1]!);
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("@Alex ", ["a-alex"]));
  });

  it("ignores Enter while IME is composing (isComposing and Safari keyCode 229) across inputs", () => {
    const topic = makeTopic({
      id: "t-ime",
      title: "原标题",
      participants: [{ kind: "agent", id: "a1", name: "开发助手", role: "member" }],
    });
    const dir = buildDirectory(topic, [], [makeAgent({ id: "a1", name: "开发助手" })]);

    // 1. Composer mention panel
    const compView = renderZh(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        onSend={noop}
        onOpenSubtopic={noop}
      />,
    );
    const editor = screen.getByRole("textbox");
    typeInto(editor, "@");
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    fireEvent.keyDown(editor, { key: "Enter", isComposing: true });
    expect(editorText(editor)).not.toContain("@开发助手");
    // Re-trigger @ and verify Safari keyCode 229 also does not select candidate.
    typeInto(editor, "@");
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    fireEvent.keyDown(editor, { key: "Enter", keyCode: 229 });
    expect(editorText(editor)).not.toContain("@开发助手");
    // Real non-composing Enter selects candidate.
    typeInto(editor, "@");
    expect(screen.getByRole("listbox")).toBeInTheDocument();
    fireEvent.keyDown(editor, { key: "Enter" });
    expect(editorText(editor)).toContain("@开发助手 ");
    compView.unmount();

    // 2. TopicConversationHeader rename input
    const onCommitConvTitle = vi.fn();
    const convHead = renderZh(
      <TopicConversationHeader
        showNewStage={false}
        embedded
        compactRail={false}
        compactDetail={false}
        railOpen={false}
        topic={topic}
        parentTopicId={null}
        currentUserId="u1"
        canManage
        statusUpdating={false}
        renaming
        titleDraft="新标题"
        userParticipants={[]}
        agentParticipants={[]}
        directory={dir}
        presence={new Map()}
        latestRunByAgent={new Map()}
        runs={[]}
        cancellingAll={false}
        hasStageAgents={false}
        stageButtonPressed={false}
        stageHasLiveDot={false}
        stageHasPendingTakeover={false}
        decisionsOpen={false}
        activeDecisionCount={0}
        searching={false}
        query=""
        filteredCount={0}
        totalMessageCount={0}
        detailActive={false}
        waitingDetail={() => undefined}
        onSelectTopic={noop}
        onTitleDraftChange={noop}
        onStartRename={noop}
        onCancelRename={noop}
        onCommitTitle={onCommitConvTitle}
        onChangeStatus={noop}
        onOpenRun={noop}
        onCancelAll={noop}
        onToggleStage={noop}
        onOpenDecisions={noop}
        onToggleSearch={noop}
        onQueryChange={noop}
        onCloseSearch={noop}
        onToggleDetail={noop}
      />,
    );
    const convRename = screen.getByRole("textbox", { name: "重命名话题" });
    fireEvent.keyDown(convRename, { key: "Enter", keyCode: 229 });
    expect(onCommitConvTitle).not.toHaveBeenCalled();
    fireEvent.keyDown(convRename, { key: "Enter" });
    expect(onCommitConvTitle).toHaveBeenCalledTimes(1);
    convHead.unmount();

    // 3. TopicCardHeader rename input
    const onCommitCardTitle = vi.fn();
    const cardHead = renderZh(
      <TopicCardHeader
        topic={topic}
        embedded
        canManage
        isSubtopicCard={false}
        pinned={false}
        archived={false}
        unread={false}
        detailOpen={false}
        positionPinned={false}
        hasCustomSize={false}
        canSpanWide={false}
        currentSize={null}
        reserveWidgetChrome={false}
        draggable={false}
        renaming
        titleDraft="卡片标题"
        busyAction={false}
        directory={dir}
        presence={new Map()}
        userParticipants={[]}
        agentParticipants={[]}
        visibleAgents={[]}
        foldedAgentCount={0}
        latestRunByAgent={new Map()}
        hasCancelAll={false}
        cancellingAll={false}
        subtopics={[]}
        onPointerDown={noop}
        onAcknowledge={noop}
        onTitleDraftChange={noop}
        onStartRename={noop}
        onCancelRename={noop}
        onCommitTitle={onCommitCardTitle}
        onChangeStatus={noop}
        onTogglePinned={noop}
        onToggleArchive={noop}
        onOpenFocus={noop}
        onOpenDetail={noop}
        onOpenSubtopicDialog={noop}
        onCancelAll={noop}
        onOpenRun={noop}
        onOpenSubtopic={noop}
        onMentionAgent={noop}
      />,
    );
    const cardRename = screen.getByRole("textbox", { name: "重命名话题" });
    fireEvent.keyDown(cardRename, { key: "Enter", keyCode: 229 });
    expect(onCommitCardTitle).not.toHaveBeenCalled();
    fireEvent.keyDown(cardRename, { key: "Enter" });
    expect(onCommitCardTitle).toHaveBeenCalledTimes(1);
    cardHead.unmount();

    // 4. TopicCardComposer quick-reply input
    const onSubmitQuick = vi.fn(async () => undefined);
    const cardComp = renderZh(
      <TopicCardComposer
        topic={topic}
        config={TEST_CONFIG}
        directory={dir}
        presence={new Map()}
        composerWrapRef={{ current: null }}
        quickFileRef={{ current: null }}
        composerActive={false}
        autoMention={false}
        mentionRequest={null}
        quickDraft="中文输入中"
        sending={false}
        sendError={null}
        activeRunCount={0}
        attachments={[]}
        restoreDraftRequest={null}
        onQuickDraftChange={noop}
        onAcknowledge={noop}
        onExpandComposer={noop}
        onCollapseComposer={noop}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        onRestoreAttachments={noop}
        onAttachExisting={noop}
        onPreviewAttachment={noop}
        onSend={async () => true}
        onSubmitQuickReply={onSubmitQuick}
        onStopActiveRuns={noop}
        canInterrupt={() => false}
        onSubmitted={noop}
        onOpenSubtopicDialog={noop}
      />,
    );
    const quickInput = screen.getByRole("textbox");
    fireEvent.keyDown(quickInput, { key: "Enter", keyCode: 229 });
    expect(onSubmitQuick).not.toHaveBeenCalled();
    fireEvent.keyDown(quickInput, { key: "Enter" });
    expect(onSubmitQuick).toHaveBeenCalledTimes(1);
    cardComp.unmount();

    // 5. DecisionEditorDialog title input
    const decView = renderZh(
      <DecisionEditorDialog
        open
        config={TEST_CONFIG}
        topicId="t-ime"
        topicTitle="测试"
        currentUserId="u1"
        people={[]}
        decision={null}
        draft={{ title: "初稿", sourceMessageId: "", sourceSequence: 0, sourceExcerpt: "", references: [] }}
        onClose={noop}
        onSaved={noop}
        onDeleted={noop}
      />,
    );
    const decTitle = screen.getByLabelText("决定内容");
    fireEvent.keyDown(decTitle, { key: "Enter", keyCode: 229 });
    expect(apiMocks.createTopicDecision).not.toHaveBeenCalled();
    decView.unmount();

    // 6. MonitoringFilterControls label input
    const onFilterChange = vi.fn();
    const monView = renderZh(
      <MonitoringFilterBar targets={{ clusters: [], machines: [], apps: [] }} value={{}} onChange={onFilterChange} />,
    );
    fireEvent.click(screen.getByRole("button", { name: /标签/ }));
    const labelInput = screen.getByPlaceholderText(/key=value/i);
    fireEvent.change(labelInput, { target: { value: "env=prod" } });
    fireEvent.keyDown(labelInput, { key: "Enter", keyCode: 229 });
    expect(onFilterChange).not.toHaveBeenCalled();
    fireEvent.keyDown(labelInput, { key: "Enter" });
    expect(onFilterChange).toHaveBeenCalledWith({ labels: { env: ["prod"] } });
    monView.unmount();
  });

  it("registers and clears beforeunload guard via useBeforeUnloadGuard", () => {
    const { rerender, unmount } = renderHook(({ dirty }) => useBeforeUnloadGuard(dirty), {
      initialProps: { dirty: false },
    });

    const cleanEvt = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(cleanEvt);
    expect(cleanEvt.defaultPrevented).toBe(false);

    rerender({ dirty: true });
    const dirtyEvt = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(dirtyEvt);
    expect(dirtyEvt.defaultPrevented).toBe(true);

    unmount();
    const afterEvt = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(afterEvt);
    expect(afterEvt.defaultPrevented).toBe(false);
  });
});

describe("Shared workspace SSE stream", () => {
  it("shares one SSE connection across concurrent subscribers and closes only when the last unmounts", async () => {
    let streamOpts: { signal: AbortSignal; afterSequence?: number; onStatus?: (s: string) => void; onFrame?: (f: StreamFrame) => void } | null = null;
    apiMocks.streamWorkspaceEvents.mockImplementation((_cfg: unknown, opts: typeof streamOpts) => {
      streamOpts = opts;
      opts?.onStatus?.("open");
      return hold();
    });

    const h1 = renderHook(() => useEventStream(TEST_CONFIG, true));
    const h2 = renderHook(() => useEventStream(TEST_CONFIG, true));

    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    expect(h1.result.current.status).toBe("open");
    expect(h2.result.current.status).toBe("open");

    await act(async () => {
      streamOpts?.onFrame?.(evFrame(1));
      streamOpts?.onFrame?.(evFrame(2));
    });
    expect(h1.result.current.cursor).toBe(2);
    expect(h2.result.current.cursor).toBe(2);
    expect(h2.result.current.events.map((e) => e.sequence)).toEqual([1, 2]);

    h1.unmount();
    expect(streamOpts!.signal.aborted).toBe(false);

    h2.unmount();
    expect(streamOpts!.signal.aborted).toBe(true);
  });

  it("resets cursor and events when switching workspace or token", async () => {
    const calls: Array<{ workspaceId?: string; token?: string; afterSequence?: number; onFrame?: (f: StreamFrame) => void; onStatus?: (s: string) => void }> = [];
    apiMocks.streamWorkspaceEvents.mockImplementation((cfg: { workspaceId?: string; token?: string }, opts: { afterSequence?: number; onFrame?: (f: StreamFrame) => void; onStatus?: (s: string) => void }) => {
      calls.push({ workspaceId: cfg.workspaceId, token: cfg.token, afterSequence: opts.afterSequence, onFrame: opts.onFrame, onStatus: opts.onStatus });
      opts.onStatus?.("open");
      return hold();
    });

    const { result, rerender, unmount } = renderHook(({ cfg }) => useEventStream(cfg, true), {
      initialProps: { cfg: { baseUrl: "", workspaceId: "ws-1", token: "tok-1" } },
    });

    await act(async () => {
      calls[0]?.onFrame?.(evFrame(42, "ws-1"));
    });
    expect(result.current.cursor).toBe(42);
    expect(result.current.events).toHaveLength(1);

    // Switch workspace: cursor resets to 0 and old events do not leak.
    rerender({ cfg: { baseUrl: "", workspaceId: "ws-2", token: "tok-1" } });
    expect(calls[1]?.workspaceId).toBe("ws-2");
    expect(calls[1]?.afterSequence).toBe(0);
    expect(result.current.cursor).toBe(0);
    expect(result.current.events).toEqual([]);

    await act(async () => {
      calls[1]?.onFrame?.(evFrame(7, "ws-2"));
    });
    expect(result.current.cursor).toBe(7);

    // Switch account token: cursor resets to 0 as well.
    rerender({ cfg: { baseUrl: "", workspaceId: "ws-2", token: "tok-2" } });
    expect(calls[2]?.token).toBe("tok-2");
    expect(calls[2]?.afterSequence).toBe(0);
    expect(result.current.cursor).toBe(0);
    unmount();
  });

  it("uses jittered exponential backoff on transient failures and stops retrying on 401/403", async () => {
    expect(computeReconnectDelayMs(1, () => 0)).toBe(750);
    expect(computeReconnectDelayMs(1, () => 1)).toBe(1250);
    expect(computeReconnectDelayMs(2, () => 0.5)).toBe(2000);
    expect(computeReconnectDelayMs(3, () => 0.5)).toBe(4000);
    expect(computeReconnectDelayMs(10, () => 1)).toBe(SSE_BACKOFF_MAX_MS);

    expect(isAuthFailure(new ApiFailure({ code: "unauthorized", message_key: "error.unauthorized", retryable: false, schema_version: "v1" }))).toBe(true);
    expect(isAuthFailure(new ApiFailure({ code: "forbidden", message_key: "error.forbidden", retryable: false, schema_version: "v1" }))).toBe(true);
    expect(isAuthFailure(new ApiFailure({ code: "internal_error", message_key: "error.internal_error", retryable: true, schema_version: "v1", details: { status: 401 } }))).toBe(true);
    expect(isAuthFailure(new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { status: 503 } }))).toBe(false);

    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0.5);

    // Transient failures back off: 1000ms, then 2000ms.
    apiMocks.streamWorkspaceEvents.mockImplementation((_cfg: unknown, opts: { onStatus?: (s: string, f?: ApiFailure) => void }) => {
      opts.onStatus?.("error", new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1" }));
      return Promise.resolve();
    });

    const h1 = renderHook(() => useEventStream(TEST_CONFIG, true));
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    await act(async () => { vi.advanceTimersByTime(900); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    await act(async () => { vi.advanceTimersByTime(200); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    await act(async () => { vi.advanceTimersByTime(1800); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    await act(async () => { vi.advanceTimersByTime(300); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(3);
    h1.unmount();

    // 401/403 credential failure stops automatic retries completely.
    apiMocks.streamWorkspaceEvents.mockReset().mockImplementation((_cfg: unknown, opts: { onFailure?: (f: ApiFailure) => void }) => {
      opts.onFailure?.(new ApiFailure({ code: "unauthorized", message_key: "error.unauthorized", retryable: false, schema_version: "v1", details: { status: 401 } }));
      return Promise.resolve();
    });

    const h2 = renderHook(() => useEventStream(TEST_CONFIG, true));
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    expect(h2.result.current.status).toBe("error");
    await act(async () => { vi.advanceTimersByTime(60_000); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    h2.unmount();
  });
});

describe("LAN-safe unified clipboard utility", () => {
  it("falls back to execCommand when navigator.clipboard is unavailable or rejected and reports failure cleanly", async () => {
    // 1. Insecure HTTP LAN: navigator.clipboard is undefined, execCommand succeeds.
    const execMock = vi.fn(() => true);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    Object.defineProperty(document, "execCommand", { configurable: true, value: execMock });

    expect(await copyTextToClipboard("http://192.168.1.10:8080")).toBe(true);
    expect(execMock).toHaveBeenCalledWith("copy");

    // 2. navigator.clipboard.writeText rejects -> falls back to execCommand.
    execMock.mockClear();
    Object.defineProperty(navigator, "clipboard", {
      configurable: true,
      value: { writeText: vi.fn().mockRejectedValue(new Error("NotAllowedError")) },
    });
    expect(await copyTextToClipboard("secret-token")).toBe(true);
    expect(execMock).toHaveBeenCalledWith("copy");

    // 3. Both clipboard API and execCommand fail -> returns false and component shows failure feedback without marking copied.
    execMock.mockReturnValue(false);
    expect(await copyTextToClipboard("cannot-copy")).toBe(false);

    const codeBtnView = renderZh(<CodeBlockCopyButton value="echo hello" />);
    const copyBtn = screen.getByRole("button", { name: "复制" });
    fireEvent.click(copyBtn);
    await waitFor(() => expect(screen.getByText("复制失败，请手动复制")).toBeInTheDocument());
    expect(copyBtn).not.toHaveAttribute("data-copied");
    codeBtnView.unmount();

    // 4. MessageItem copies via LAN execCommand fallback when navigator.clipboard is absent.
    execMock.mockReturnValue(true);
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: undefined });
    const dir = buildDirectory(makeTopic({ id: "t-copy", participants: [] }), [], []);
    renderZh(
      <MessageItem
        message={makeMessage({ body: "局域网复制内容" })}
        directory={dir}
        currentUserId="u1"
        runs={[]}
        onDownload={noop}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "复制" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "已复制" })).toBeInTheDocument());
  });
});
