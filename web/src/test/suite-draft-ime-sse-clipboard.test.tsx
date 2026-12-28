import { isolateHistory, undo } from "@codemirror/commands";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor, within } from "@testing-library/react";

import { MonitoringFilterBar } from "@/components/monitoring/MonitoringFilterControls";
import { Composer } from "@/components/topics/Composer";
import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { MessageItem } from "@/components/topics/MessageItem";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { TopicCardComposer } from "@/components/topics/card/TopicCardComposer";
import { TopicCardHeader } from "@/components/topics/card/TopicCardHeader";
import { TopicConversationHeader } from "@/components/topics/conversation/TopicConversationHeader";
import { useTopicPaneActions } from "@/components/topics/conversation/useTopicPaneActions";
import { buildDirectory } from "@/components/topics/directory";
import { extractComposerMentions, hasComposerMention, shiftBoundMentions } from "@/components/topics/mentionParser";
import { CodeBlockCopyButton } from "@/components/ui/code-block";
import { useAttachmentDraft, type DraftAttachment } from "@/hooks/useAttachmentDraft";
import { useBeforeUnloadGuard } from "@/hooks/useBeforeUnloadGuard";
import { useConversation, useTopicList } from "@/hooks/useConversation";
import {
  SSE_BACKOFF_MAX_MS,
  SSE_STABLE_OPEN_MS,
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
  enqueueDraftSnippet,
  readDraft,
  scopedDraftKey,
  writeDraft,
} from "@/lib/composerDraft";
import { ApiFailure } from "@/lib/errors";
import type { StreamFrame } from "@/lib/sse";
import type { EventEnvelope } from "@contracts/event-envelope";
import { editorOf, editorText, typeInto } from "./editor";
import { makeAgent, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { mockObjectUrl, renderApp } from "./harness";

const apiMocks = vi.hoisted(() => ({
  streamWorkspaceEvents: vi.fn(),
  uploadFile: vi.fn(),
  fetchFileBlob: vi.fn(),
  createTopicDecision: vi.fn(),
  listTopics: vi.fn(),
  getTopic: vi.fn(),
  listMessages: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  postMessage: vi.fn(),
  createTopic: vi.fn(),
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
  listTopics: (...args: unknown[]) => apiMocks.listTopics(...args),
  getTopic: (...args: unknown[]) => apiMocks.getTopic(...args),
  listMessages: (...args: unknown[]) => apiMocks.listMessages(...args),
  listTopicWorkItems: (...args: unknown[]) => apiMocks.listTopicWorkItems(...args),
  listTopicRuns: (...args: unknown[]) => apiMocks.listTopicRuns(...args),
  postMessage: (...args: unknown[]) => apiMocks.postMessage(...args),
  createTopic: (...args: unknown[]) => apiMocks.createTopic(...args),
}));

const noop = () => undefined;
const hold = () => new Promise<void>(() => undefined);
const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });

const evFrame = (seq: number, ws = "ws-1"): Extract<StreamFrame, { kind: "event" }> => ({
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
  apiMocks.getTopic.mockReset();
  apiMocks.listMessages.mockReset().mockResolvedValue({ items: [], has_more: false });
  apiMocks.listTopicWorkItems.mockReset().mockResolvedValue([]);
  apiMocks.listTopicRuns.mockReset().mockResolvedValue([]);
  apiMocks.postMessage.mockReset();
  apiMocks.createTopic.mockReset();
  apiMocks.listTopics.mockReset().mockResolvedValue({ items: [], has_more: false });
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

  it("resets NewTopicDialog body/attachments when switching between empty workspaces and isolates CodeMirror undo history", async () => {
    apiMocks.uploadFile.mockResolvedValue({ id: "file-ws-a", name: "a.txt", content_type: "text/plain", size_bytes: 2 });
    const baseProps = {
      open: true,
      currentUserId: "u1",
      agents: [],
      members: [],
      groups: [],
      projects: [],
      onClose: noop,
      onCreated: noop,
    };

    const dialog = renderZh(<NewTopicDialog {...baseProps} config={{ ...TEST_CONFIG, workspaceId: "ws-a" }} />);
    typeInto(screen.getByRole("textbox"), "空间A输入内容");
    const fileInput = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(fileInput, { target: { files: [new File(["hi"], "a.txt", { type: "text/plain" })] } });
    await waitFor(() => expect(editorText(screen.getByRole("textbox"))).toContain("attachment:file-ws-a"));

    // Switch from ws-a to ws-b (both initially empty): ws-b must start clean and undo cannot bring back ws-a.
    dialog.rerender(<NewTopicDialog {...baseProps} config={{ ...TEST_CONFIG, workspaceId: "ws-b" }} />);
    const editorB = screen.getByRole("textbox");
    expect(editorText(editorB)).toBe("");
    act(() => { undo(editorOf(editorB)); });
    expect(editorText(editorB)).toBe("");

    // Close and reopen in ws-a restores ws-a's saved draft.
    dialog.rerender(<NewTopicDialog {...baseProps} open={false} config={{ ...TEST_CONFIG, workspaceId: "ws-a" }} />);
    dialog.rerender(<NewTopicDialog {...baseProps} open config={{ ...TEST_CONFIG, workspaceId: "ws-a" }} />);
    expect(editorText(screen.getByRole("textbox"))).toContain("空间A输入内容");
    dialog.unmount();

    // Composer also resets undo history when switching draft keys.
    const dir = buildDirectory(makeTopic({ id: "t1", participants: [] }), [], []);
    const comp = renderZh(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        draftId="t-a"
        draftScope={{ userId: "u1", workspaceId: "ws-a" }}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        onSend={noop}
        onOpenSubtopic={noop}
      />,
    );
    typeInto(screen.getByRole("textbox"), "旧话题草稿");
    comp.rerender(
      <Composer
        directory={dir}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        draftId="t-b"
        draftScope={{ userId: "u1", workspaceId: "ws-b" }}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        onSend={noop}
        onOpenSubtopic={noop}
      />,
    );
    const compEditorB = screen.getByRole("textbox");
    expect(editorText(compEditorB)).toBe("");
    act(() => { undo(editorOf(compEditorB)); });
    expect(editorText(compEditorB)).toBe("");
    comp.unmount();
  });

  it("blocks sending when draft-* attachment references are pasted or restored via undo and lets user remove them", () => {
    const dir = buildDirectory(makeTopic({ id: "t-paste", participants: [] }), [], []);
    const onSend = vi.fn();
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
    typeInto(editor, "看图 ![stale.png](attachment:draft-pasted99)");
    act(() => {
      editorOf(editor).dispatch({ annotations: isolateHistory.of("full") });
    });
    expect(screen.getByRole("button", { name: "发送" })).toBeDisabled();
    expect(screen.getByRole("alert")).toHaveTextContent("stale.png");
    expect(screen.getByRole("alert")).toHaveTextContent("已失效，请重选");

    // Removing via the recovery strip clears the markdown ref from the editor and re-enables send.
    fireEvent.click(within(screen.getByRole("alert")).getByRole("button", { name: "移除 stale.png" }));
    expect(editorText(editor)).not.toContain("attachment:draft-pasted99");
    expect(screen.queryByRole("alert")).toBeNull();
    expect(screen.getByRole("button", { name: "发送" })).not.toBeDisabled();

    // Undoing the removal re-introduces draft-pasted99 and blocks send again immediately.
    act(() => { undo(editorOf(editor)); });
    expect(editorText(editor)).toContain("attachment:draft-pasted99");
    expect(screen.getByRole("button", { name: "发送" })).toBeDisabled();
    expect(screen.getByRole("alert")).toHaveTextContent("stale.png");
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

  it("isolates parent attachment draft and withdrawn restore request across topic loading unmount/remount and late async callbacks", async () => {
    let resolveLateUpload: ((v: { id: string; name: string; content_type: string; size_bytes: number }) => void) | null = null;
    let resolveLateWithdraw: (() => void) | null = null;
    const withdrawSpy = vi.fn<() => Promise<unknown>>();
    const topicA = makeTopic({ id: "topic-a", title: "A", participants: [] });
    const topicB = makeTopic({ id: "topic-b", title: "B", participants: [] });
    const dirA = buildDirectory(topicA, [], []);
    const dirB = buildDirectory(topicB, [], []);

    function SplitPaneHarness({ topicId, loading }: { topicId: string; loading: boolean }) {
      const topic = loading ? null : (topicId === "topic-a" ? topicA : topicB);
      const draftScope = { userId: "u1", workspaceId: TEST_CONFIG.workspaceId };
      const draftKey = scopedDraftKey(topicId, draftScope);
      const attachmentDraft = useAttachmentDraft(TEST_CONFIG, draftKey);
      const conversationStub = {
        topic,
        messages: [],
        workItems: [],
        runs: [],
        operations: [],
        loading,
        failure: null,
        hasEarlier: false,
        loadingEarlier: false,
        presence: new Map(),
        actions: {
          send: vi.fn().mockResolvedValue(makeMessage({ id: "m-sent" })),
          withdraw: withdrawSpy,
          submitInteraction: vi.fn(),
          decide: vi.fn(),
          sync: vi.fn(),
          refreshOperations: vi.fn(),
          loadEarlier: vi.fn(),
          loadUntilSequence: vi.fn(),
        },
      } as unknown as Parameters<typeof useTopicPaneActions>[0]["conversation"];
      const decisionsStub = { reload: vi.fn() } as unknown as Parameters<typeof useTopicPaneActions>[0]["topicDecisions"];
      const actions = useTopicPaneActions({
        config: TEST_CONFIG,
        draftKey,
        topic,
        activeRuns: [],
        workStates: [],
        conversation: conversationStub,
        attachmentDraft,
        topicDecisions: decisionsStub,
      });

      return (
        <div>
          <button
            type="button"
            onClick={() => void actions.withdrawUserMessage(makeMessage({ id: "m-a", topic_id: topicId, body: "A 的撤回正文" }))}
          >
            撤回测试
          </button>
          {topic ? (
            <Composer
              directory={topic.id === "topic-a" ? dirA : dirB}
              presence={new Map()}
              sending={actions.sending}
              failure={actions.sendError}
              attachments={attachmentDraft.items}
              onUpload={attachmentDraft.upload}
              onRetryAttachment={attachmentDraft.retry}
              onRemoveAttachment={attachmentDraft.remove}
              onRestoreAttachments={attachmentDraft.restore}
              onSend={actions.send}
              onOpenSubtopic={noop}
              draftId={topic.id}
              draftScope={draftScope}
              restoreDraftRequest={actions.restoreDraftRequest}
            />
          ) : (
            <div data-testid="loading-pane">loading</div>
          )}
        </div>
      );
    }

    // 1. In topic A: upload an unsent attachment AND withdraw a message.
    apiMocks.uploadFile.mockResolvedValueOnce({ id: "file-from-a", name: "from-a.txt", content_type: "text/plain", size_bytes: 1 });
    withdrawSpy.mockResolvedValueOnce(makeMessage({ id: "m-a", topic_id: "topic-a", body: "A 的撤回正文" }));
    const view = renderZh(<SplitPaneHarness topicId="topic-a" loading={false} />);
    const fileA = new File(["a"], "from-a.txt", { type: "text/plain" });
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, { target: { files: [fileA] } });
    await waitFor(() => expect(screen.getByText("from-a.txt")).toBeInTheDocument());

    // Clear editor text so withdraw restores into empty composer, then withdraw in topic A.
    const editorA = screen.getByRole("textbox");
    act(() => {
      editorOf(editorA).dispatch({ changes: { from: 0, to: editorOf(editorA).state.doc.length, insert: "" } });
    });
    fireEvent.click(screen.getByRole("button", { name: "撤回测试" }));
    await waitFor(() => expect(editorText(editorA)).toBe("A 的撤回正文"));

    // 2. Switch to empty topic B through a loading state (Composer unmounts during loading, then mounts fresh).
    view.rerender(<SplitPaneHarness topicId="topic-b" loading={true} />);
    expect(screen.getByTestId("loading-pane")).toBeInTheDocument();
    view.rerender(<SplitPaneHarness topicId="topic-b" loading={false} />);
    const editorB = screen.getByRole("textbox");
    expect(editorText(editorB)).toBe("");
    expect(screen.queryByText("from-a.txt")).not.toBeInTheDocument();
    expect(readDraft("topic-b", { userId: "u1", workspaceId: TEST_CONFIG.workspaceId })).toBe("");

    // 3. Switch back to A, start an in-flight upload and in-flight withdraw, then switch to B before either finishes.
    view.rerender(<SplitPaneHarness topicId="topic-a" loading={false} />);
    apiMocks.uploadFile.mockImplementationOnce(
      () => new Promise((resolve) => { resolveLateUpload = resolve; }),
    );
    withdrawSpy.mockImplementationOnce(
      () => new Promise((resolve) => { resolveLateWithdraw = () => resolve(makeMessage({ id: "m-a", topic_id: "topic-a", body: "A 的撤回正文" })); }),
    );
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [new File(["late"], "late-a.txt", { type: "text/plain" })] },
    });
    fireEvent.click(screen.getByRole("button", { name: "撤回测试" }));

    view.rerender(<SplitPaneHarness topicId="topic-b" loading={true} />);
    view.rerender(<SplitPaneHarness topicId="topic-b" loading={false} />);
    await act(async () => {
      resolveLateUpload?.({ id: "file-late-a", name: "late-a.txt", content_type: "text/plain", size_bytes: 4 });
      resolveLateWithdraw?.();
      await Promise.resolve();
    });
    expect(editorText(screen.getByRole("textbox"))).toBe("");
    expect(screen.queryByText("late-a.txt")).not.toBeInTheDocument();
    expect(readDraft("topic-b", { userId: "u1", workspaceId: TEST_CONFIG.workspaceId })).toBe("");
  });

  it("preserves topic A uploaded draft attachment across real useConversation A -> B -> A switches and blocks late send/create writes", async () => {
    const topicA = makeTopic({ id: "topic-a", title: "A", participants: [] });
    const topicB = makeTopic({ id: "topic-b", title: "B", participants: [] });
    const dirA = buildDirectory(topicA, [], []);
    const dirB = buildDirectory(topicB, [], []);
    const idleStream = { events: [] as EventEnvelope[], cursor: 0, status: "open", attempts: 1, resetReason: null };

    apiMocks.getTopic.mockImplementation(async (_cfg: unknown, id: string) => (id === "topic-a" ? topicA : topicB));
    apiMocks.uploadFile.mockResolvedValueOnce({ id: "file-keep-a", name: "keep-a.txt", content_type: "text/plain", size_bytes: 5 });

    const latestConv: { current: ReturnType<typeof useConversation> | null } = { current: null };
    function LivePaneHarness({ topicId }: { topicId: string }) {
      const draftScope = { userId: "u1", workspaceId: TEST_CONFIG.workspaceId };
      const draftKey = scopedDraftKey(topicId, draftScope);
      const conversation = useConversation(TEST_CONFIG, topicId, idleStream);
      latestConv.current = conversation;
      const attachmentDraft = useAttachmentDraft(TEST_CONFIG, draftKey);
      const topic = conversation.topic?.id === topicId ? conversation.topic : null;
      return topic ? (
        <Composer
          directory={topic.id === "topic-a" ? dirA : dirB}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={attachmentDraft.items}
          onUpload={attachmentDraft.upload}
          onRetryAttachment={attachmentDraft.retry}
          onRemoveAttachment={attachmentDraft.remove}
          onRestoreAttachments={attachmentDraft.restore}
          onSend={async () => true}
          onOpenSubtopic={noop}
          draftId={topic.id}
          draftScope={draftScope}
        />
      ) : (
        <div data-testid="conv-loading">loading</div>
      );
    }

    // 1. Load topic A, upload an unsent attachment, switch directly to B (without manual loading flag), then back to A.
    const pane = renderZh(<LivePaneHarness topicId="topic-a" />);
    await waitFor(() => expect(screen.getByRole("textbox")).toBeInTheDocument());
    fireEvent.change(document.querySelector('input[type="file"]') as HTMLInputElement, {
      target: { files: [new File(["hello"], "keep-a.txt", { type: "text/plain" })] },
    });
    await waitFor(() => expect(screen.getByText("keep-a.txt")).toBeInTheDocument());
    await waitFor(() => expect(readDraft("topic-a", { userId: "u1", workspaceId: TEST_CONFIG.workspaceId })).toContain("file-keep-a"));

    // Switch directly to B: stale topic A editor must stop mounting on the first frame so A's draft is never wiped.
    pane.rerender(<LivePaneHarness topicId="topic-b" />);
    await waitFor(() => expect(screen.getByRole("textbox")).toBeInTheDocument());
    expect(editorText(screen.getByRole("textbox"))).toBe("");
    expect(screen.queryByText("keep-a.txt")).not.toBeInTheDocument();
    expect(readDraft("topic-a", { userId: "u1", workspaceId: TEST_CONFIG.workspaceId })).toContain("file-keep-a");

    // Switch back to A: uploaded attachment is still intact and ready.
    pane.rerender(<LivePaneHarness topicId="topic-a" />);
    await waitFor(() => expect(screen.getByText("keep-a.txt")).toBeInTheDocument());
    expect(editorText(screen.getByRole("textbox"))).toContain("attachment:file-keep-a");

    // 2. Late postMessage from topic A must not merge into topic B's messages after switching.
    let resolveLatePost: ((m: ReturnType<typeof makeMessage>) => void) | null = null;
    apiMocks.postMessage.mockImplementationOnce(
      () => new Promise((resolve) => { resolveLatePost = resolve; }),
    );
    const pendingSend = latestConv.current!.actions.send("from A late");
    pane.rerender(<LivePaneHarness topicId="topic-b" />);
    await waitFor(() => expect(latestConv.current?.topic?.id).toBe("topic-b"));
    await act(async () => {
      resolveLatePost?.(makeMessage({ id: "m-late-a", topic_id: "topic-a", body: "from A late", sequence: 99 }));
      await pendingSend;
    });
    expect(latestConv.current?.messages).toEqual([]);
    pane.unmount();

    // 3. Late createTopic from workspace A must not clear workspace B's editor/attachments or call onCreated.
    const cfgA = { ...TEST_CONFIG, workspaceId: "ws-a" };
    const cfgB = { ...TEST_CONFIG, workspaceId: "ws-b" };
    let resolveStageCreate: ((t: ReturnType<typeof makeTopic>) => void) | null = null;
    apiMocks.createTopic.mockImplementationOnce(
      () => new Promise((resolve) => { resolveStageCreate = resolve; }),
    );
    const onCreatedStage = vi.fn();
    const stageView = renderZh(
      <NewTopicStage
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={onCreatedStage}
      />,
    );
    typeInto(screen.getByRole("textbox"), "ws-a topic");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(1));

    stageView.rerender(
      <NewTopicStage
        config={cfgB}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={onCreatedStage}
      />,
    );
    typeInto(screen.getByRole("textbox"), "ws-b active draft");
    await act(async () => {
      resolveStageCreate?.(makeTopic({ id: "t-created-a" }));
      await Promise.resolve();
    });
    expect(editorText(screen.getByRole("textbox"))).toBe("ws-b active draft");
    expect(onCreatedStage).not.toHaveBeenCalled();
    stageView.unmount();

    // Same late createTopic guard for NewTopicDialog.
    window.localStorage.clear();
    let resolveDialogCreate: ((t: ReturnType<typeof makeTopic>) => void) | null = null;
    apiMocks.createTopic.mockImplementationOnce(
      () => new Promise((resolve) => { resolveDialogCreate = resolve; }),
    );
    const onCreatedDialog = vi.fn();
    const dialogView = renderZh(
      <NewTopicDialog
        open
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={onCreatedDialog}
      />,
    );
    typeInto(screen.getByRole("textbox"), "dialog ws-a");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(2));

    dialogView.rerender(
      <NewTopicDialog
        open
        config={cfgB}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={onCreatedDialog}
      />,
    );
    typeInto(screen.getByRole("textbox"), "dialog ws-b draft");
    await act(async () => {
      resolveDialogCreate?.(makeTopic({ id: "t-created-dialog-a" }));
      await Promise.resolve();
    });
    expect(editorText(screen.getByRole("textbox"))).toBe("dialog ws-b draft");
    expect(onCreatedDialog).not.toHaveBeenCalled();
    dialogView.unmount();

    // 4. Close/unmount NewTopicDialog after submit, reopen a fresh instance and type a new draft:
    // late resolution of the unmounted instance's createTopic must not wipe the new persisted draft or call onCreated.
    window.localStorage.clear();
    let resolveUnmountedCreate: ((t: ReturnType<typeof makeTopic>) => void) | null = null;
    apiMocks.createTopic.mockImplementationOnce(
      () => new Promise((resolve) => { resolveUnmountedCreate = resolve; }),
    );
    const onCreatedOld = vi.fn();
    const firstDialog = renderZh(
      <NewTopicDialog
        open
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={onCreatedOld}
      />,
    );
    typeInto(screen.getByRole("textbox"), "old submitted draft");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(3));
    // Simulate NewTopicButton unmounting NewTopicDialog directly on close (open stays true on the unmounted instance).
    firstDialog.unmount();

    // Reopen fresh dialog in the same workspace and replace draft with newer text.
    const onCreatedNew = vi.fn();
    const secondDialog = renderZh(
      <NewTopicDialog
        open
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={onCreatedNew}
      />,
    );
    const reopenedEditor = screen.getByRole("textbox");
    act(() => {
      editorOf(reopenedEditor).dispatch({
        changes: { from: 0, to: editorOf(reopenedEditor).state.doc.length, insert: "fresh reopened draft" },
      });
    });
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-a" })).toBe("fresh reopened draft");

    await act(async () => {
      resolveUnmountedCreate?.(makeTopic({ id: "t-old-unmounted" }));
      await Promise.resolve();
    });
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-a" })).toBe("fresh reopened draft");
    expect(editorText(reopenedEditor)).toBe("fresh reopened draft");
    expect(onCreatedOld).not.toHaveBeenCalled();
    expect(onCreatedNew).not.toHaveBeenCalled();
    secondDialog.unmount();

    // 5. Same instance stays open while createTopic is in flight and user keeps typing:
    // late resolution must not clear the newly typed editor/draft in either NewTopicDialog or NewTopicStage.
    window.localStorage.clear();
    let resolveSameDialog: ((t: ReturnType<typeof makeTopic>) => void) | null = null;
    apiMocks.createTopic.mockImplementationOnce(
      () => new Promise((resolve) => { resolveSameDialog = resolve; }),
    );
    const sameDialog = renderZh(
      <NewTopicDialog
        open
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={noop}
      />,
    );
    typeInto(screen.getByRole("textbox"), "initial text");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(4));
    typeInto(screen.getByRole("textbox"), " + continued typing");
    await act(async () => {
      resolveSameDialog?.(makeTopic({ id: "t-same-dialog" }));
      await Promise.resolve();
    });
    expect(editorText(screen.getByRole("textbox"))).toBe("initial text + continued typing");
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-a" })).toBe("initial text + continued typing");
    sameDialog.unmount();

    // Reopening restores the preserved continued draft.
    const restoredDialog = renderZh(
      <NewTopicDialog
        open
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onClose={noop}
        onCreated={noop}
      />,
    );
    expect(editorText(screen.getByRole("textbox"))).toBe("initial text + continued typing");
    restoredDialog.unmount();

    // Same check for NewTopicStage.
    window.localStorage.clear();
    let resolveSameStage: ((t: ReturnType<typeof makeTopic>) => void) | null = null;
    apiMocks.createTopic.mockImplementationOnce(
      () => new Promise((resolve) => { resolveSameStage = resolve; }),
    );
    const sameStage = renderZh(
      <NewTopicStage
        config={cfgA}
        currentUserId="u1"
        agents={[]}
        members={[]}
        groups={[]}
        projects={[]}
        onCreated={noop}
      />,
    );
    typeInto(screen.getByRole("textbox"), "stage initial");
    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));
    await waitFor(() => expect(apiMocks.createTopic).toHaveBeenCalledTimes(5));
    typeInto(screen.getByRole("textbox"), " + more");
    await act(async () => {
      resolveSameStage?.(makeTopic({ id: "t-same-stage" }));
      await Promise.resolve();
    });
    expect(editorText(screen.getByRole("textbox"))).toBe("stage initial + more");
    expect(readDraft(NEW_TOPIC_DRAFT, { userId: "u1", workspaceId: "ws-a" })).toBe("stage initial + more");
    sameStage.unmount();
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

    // Position-bound explicit mention honors picked IDs even when names collide or form a prefix.
    expect(
      extractComposerMentions("@Alex 请看下", participants, [{ start: 0, length: 5, id: "a-alex", name: "Alex" }]),
    ).toEqual(["a-alex"]);
    expect(
      extractComposerMentions("@Gemini Neon 请看", participants, [{ start: 0, length: 7, id: "a-short", name: "Gemini" }]),
    ).toEqual(["a-short"]);
    expect(
      extractComposerMentions("@Alex @Alex 请看", participants, [
        { start: 0, length: 5, id: "u-alex", name: "Alex" },
        { start: 6, length: 5, id: "a-alex", name: "Alex" },
      ]),
    ).toEqual(["u-alex", "a-alex"]);
    // Inline code containing emoji (surrogate pair) must preserve UTF-16 offsets for subsequent bound mentions.
    const emojiPrefix = "`😀` ";
    expect(
      extractComposerMentions(`${emojiPrefix}@Alex 请看`, participants, [
        { start: emojiPrefix.length, length: 5, id: "a-alex", name: "Alex" },
      ]),
    ).toEqual(["a-alex"]);
    expect(
      shiftBoundMentions([{ start: 0, length: 7, id: "a-short", name: "Gemini" }], "@Gemini ", "前缀 @Gemini "),
    ).toEqual([{ start: 3, length: 7, id: "a-short", name: "Gemini" }]);
    expect(hasComposerMention("> @Gemini\nhello", "Gemini", participants)).toBe(false);
    expect(hasComposerMention("@Gemini Neon hello", "Gemini", participants)).toBe(false);
    expect(hasComposerMention("@Gemini hello", "Gemini", participants)).toBe(true);
  });

  it("keeps exact position-bound picks for short-prefix and multiple duplicate-name mentions in Composer", async () => {
    const topic = makeTopic({
      id: "t-dup",
      mode: "directed",
      participants: [
        { kind: "user", id: "u-alex", name: "Alex", role: "member" },
        { kind: "agent", id: "a-alex", name: "Alex", role: "member" },
        { kind: "agent", id: "a-short", name: "Gemini", role: "member" },
        { kind: "agent", id: "a-long", name: "Gemini Neon", role: "member" },
      ],
    });
    const dir = buildDirectory(topic, [], [
      makeAgent({ id: "a-alex", name: "Alex" }),
      makeAgent({ id: "a-short", name: "Gemini" }),
      makeAgent({ id: "a-long", name: "Gemini Neon" }),
    ]);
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
        draftId="t-dup"
        draftScope={{ userId: "u1", workspaceId: TEST_CONFIG.workspaceId }}
      />,
    );

    const editor = screen.getByRole("textbox");
    // 1. Pick short name `Gemini`, then type `Neon 请看` -> must still route to `a-short`, NOT `a-long`.
    typeInto(editor, "@");
    const opts1 = within(screen.getByRole("listbox")).getAllByRole("option");
    fireEvent.mouseDown(opts1[2]!);
    typeInto(editor, "Neon 请看");
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("@Gemini Neon 请看", ["a-short"]));
    await waitFor(() => expect(screen.getByRole("button", { name: "发送" })).toBeDisabled());

    // 2. Pick both duplicate-name participants `Alex` (user + agent) -> must send both IDs.
    onSend.mockClear();
    typeInto(editor, "@");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[0]!);
    typeInto(editor, "@");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[1]!);
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("@Alex @Alex ", ["u-alex", "a-alex"]));
    await waitFor(() => expect(screen.getByRole("button", { name: "发送" })).toBeDisabled());

    // 3. Pick user `Alex` then agent `Alex`, delete the FIRST `@Alex ` via CodeMirror change -> must send ONLY agent ID.
    onSend.mockClear();
    typeInto(editor, "@");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[0]!);
    typeInto(editor, "@");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[1]!);
    expect(editorText(editor)).toBe("@Alex @Alex ");
    act(() => {
      editorOf(editor).dispatch({ changes: { from: 0, to: 6, insert: "" } });
    });
    expect(editorText(editor)).toBe("@Alex ");
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("@Alex ", ["a-alex"]));
    await waitFor(() => expect(screen.getByRole("button", { name: "发送" })).toBeDisabled());

    // 4. Inline code with emoji before picking the second duplicate-name participant -> UTF-16 offset must stay aligned.
    onSend.mockClear();
    typeInto(editor, "`😀` @");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[1]!);
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("`😀` @Alex ", ["a-alex"]));
    await waitFor(() => expect(screen.getByRole("button", { name: "发送" })).toBeDisabled());

    // 5. Programmatic edits (rich-text bold + quoted snippet with prepended mention) preserve the 2nd Alex binding.
    onSend.mockClear();
    typeInto(editor, "@");
    fireEvent.mouseDown(within(screen.getByRole("listbox")).getAllByRole("option")[1]!);
    typeInto(editor, "重点");
    act(() => {
      const view = editorOf(editor);
      view.dispatch({ selection: { anchor: 6, head: 8 } });
    });
    fireEvent.click(screen.getByRole("button", { name: "文字格式" }));
    fireEvent.click(screen.getByLabelText("粗体"));
    expect(editorText(editor)).toBe("@Alex **重点**");

    act(() => {
      enqueueDraftSnippet("t-dup", { text: "> 引用上下文", mentionName: "Gemini" }, { userId: "u1", workspaceId: TEST_CONFIG.workspaceId });
    });
    expect(editorText(editor)).toContain("@Gemini @Alex **重点**");
    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledWith("@Gemini @Alex **重点**\n\n> 引用上下文\n", ["a-short", "a-alex"]));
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
        navigation={{ position: 0, count: 0, loading: false, failed: false, move: noop, retry: noop }}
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

    // Repeated short-lived open -> closed (immediate EOF without frames) must still back off exponentially.
    apiMocks.streamWorkspaceEvents.mockReset().mockImplementation((_cfg: unknown, opts: { onStatus?: (s: string) => void }) => {
      opts.onStatus?.("open");
      opts.onStatus?.("closed");
      return Promise.resolve();
    });

    const h3 = renderHook(() => useEventStream(TEST_CONFIG, true));
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(1);
    await act(async () => { vi.advanceTimersByTime(1000); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    // Second immediate EOF backs off to 2000ms (not reset back to 1000ms).
    await act(async () => { vi.advanceTimersByTime(1500); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    await act(async () => { vi.advanceTimersByTime(600); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(3);
    h3.unmount();

    // A connection that stays open >= SSE_STABLE_OPEN_MS resets backoff cleanly on later close.
    let closeFn: (() => void) | null = null;
    apiMocks.streamWorkspaceEvents.mockReset().mockImplementation((_cfg: unknown, opts: { onStatus?: (s: string) => void }) => {
      opts.onStatus?.("open");
      closeFn = () => opts.onStatus?.("closed");
      return hold();
    });
    const h4 = renderHook(() => useEventStream(TEST_CONFIG, true));
    await act(async () => { vi.advanceTimersByTime(SSE_STABLE_OPEN_MS + 100); });
    await act(async () => { closeFn?.(); });
    await act(async () => { vi.advanceTimersByTime(1100); });
    expect(apiMocks.streamWorkspaceEvents).toHaveBeenCalledTimes(2);
    h4.unmount();
  });

  it("resets consumer topic-list stream cursor when switching workspaces so lower sequences refresh the list", async () => {
    vi.useFakeTimers();
    const evA = [evFrame(500, "ws-a").envelope as EventEnvelope];
    const evB = [evFrame(1, "ws-b").envelope as EventEnvelope];

    const { rerender, unmount } = renderHook(
      ({ cfg, events, cursor }) => useTopicList(cfg, events, cursor),
      { initialProps: { cfg: { baseUrl: "", workspaceId: "ws-a", token: "tok-1" }, events: evA, cursor: 500 } },
    );
    await act(async () => { vi.advanceTimersByTime(700); });
    expect(apiMocks.listTopics).toHaveBeenCalled();

    apiMocks.listTopics.mockClear();
    // Switch to ws-b where cursor starts at 1 (< 500): listTopics must still reload for ws-b!
    rerender({ cfg: { baseUrl: "", workspaceId: "ws-b", token: "tok-1" }, events: [], cursor: 0 });
    await act(async () => { await Promise.resolve(); });
    const callsAfterSwitch = apiMocks.listTopics.mock.calls.length;

    rerender({ cfg: { baseUrl: "", workspaceId: "ws-b", token: "tok-1" }, events: evB, cursor: 1 });
    await act(async () => { vi.advanceTimersByTime(700); });
    expect(apiMocks.listTopics.mock.calls.length).toBeGreaterThan(callsAfterSwitch);
    unmount();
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
