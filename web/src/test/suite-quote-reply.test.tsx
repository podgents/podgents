import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { draftQuoteFromMessage } from "@/components/topics/MessageQuoteBar";
import { useTopicPaneActions } from "@/components/topics/conversation/useTopicPaneActions";
import { useMessageJump } from "@/components/topics/useMessageJump";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import { useConversation } from "@/hooks/useConversation";
import {
  enqueueDraftQuote,
  readDraft,
  readDraftQuote,
  scopedDraftKey,
  writeDraft,
} from "@/lib/composerDraft";
import type { Message } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { makeAgent, makeEnvelope, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { renderApp } from "./harness";

const mocks = vi.hoisted(() => ({
  getTopic: vi.fn(),
  getMessage: vi.fn(),
  listMessages: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  listOperations: vi.fn(),
  postMessage: vi.fn(),
  withdrawMessage: vi.fn(),
  submitMessageInteraction: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getTopic: (...a: unknown[]) => mocks.getTopic(...a),
    getMessage: (...a: unknown[]) => mocks.getMessage(...a),
    listMessages: (...a: unknown[]) => mocks.listMessages(...a),
    listTopicWorkItems: (...a: unknown[]) => mocks.listTopicWorkItems(...a),
    listTopicRuns: (...a: unknown[]) => mocks.listTopicRuns(...a),
    listOperations: (...a: unknown[]) => mocks.listOperations(...a),
    postMessage: (...a: unknown[]) => mocks.postMessage(...a),
    withdrawMessage: (...a: unknown[]) => mocks.withdrawMessage(...a),
    submitMessageInteraction: (...a: unknown[]) => mocks.submitMessageInteraction(...a),
  };
});

const noop = () => undefined;

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  mocks.getTopic.mockResolvedValue(makeTopic({ id: "t1", watermark: 150 }));
  mocks.listMessages.mockResolvedValue({ items: [], after_sequence: 0, has_more: false });
  mocks.listTopicWorkItems.mockResolvedValue([]);
  mocks.listTopicRuns.mockResolvedValue([]);
  mocks.listOperations.mockResolvedValue([]);
});

afterEach(() => {
  vi.useRealTimers();
});

describe("Message quote reply, draft preservation, withdrawal redaction, and jump-to-original", () => {
  const agent = makeAgent({ id: "a1", name: "Architect" });
  const topic = makeTopic({
    id: "t1",
    participants: [
      { kind: "user", id: "u1", name: "Alice", role: "owner" },
      { kind: "user", id: "u2", name: "Bob", role: "member" },
      { kind: "agent", id: "a1", name: "Architect", role: "member" },
    ],
  });
  const directory = buildDirectory(
    topic,
    [
      { user_id: "u1", display_name: "Alice", role: "superadmin", app_ids: [] },
      { user_id: "u2", display_name: "Bob", role: "member", app_ids: [] },
    ],
    [agent],
  );

  it("attaches quote locator to active draft without overwriting text or propagating mentions/attachments", async () => {
    writeDraft("t1", "Existing draft text");
    const onSend = vi.fn().mockResolvedValue(true);

    renderApp(
      <Composer
        directory={directory}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        draftId="t1"
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
      { locale: "en", withSession: false },
    );

    const original = makeMessage({
      id: "m-orig",
      sequence: 4,
      author_kind: "agent",
      author_id: "a1",
      body: "Ping @Architect and check [spec.pdf](attachment:11111111-2222-3333-4444-555555555555)",
      mentions: ["a1"],
      attachments: [
        {
          file_id: "11111111-2222-3333-4444-555555555555",
          name: "spec.pdf",
          content_type: "application/pdf",
          size_bytes: 1200,
          status: "attached",
        },
      ],
    });

    act(() => {
      enqueueDraftQuote("t1", draftQuoteFromMessage(original, "Architect"));
    });

    // Quote preview appears with clean excerpt (no raw attachment: URL) and preserves existing draft text.
    const preview = screen.getByText(/spec\.pdf/);
    expect(preview.textContent).not.toContain("attachment:");
    expect(screen.getByText("#4")).toBeInTheDocument();
    expect(readDraft("t1")).toBe("Existing draft text");

    // localStorage must persist ONLY locator fields (messageId + sequence), never author or excerpt.
    const rawStored = window.localStorage.getItem("podgents.draftQuote.t1");
    expect(rawStored).toBe(JSON.stringify({ messageId: "m-orig", sequence: 4 }));

    // Sending passes replyToMessageId with empty mentions (original @Architect must NOT trigger mention).
    const sendBtn = screen.getByRole("button", { name: "Send" });
    fireEvent.click(sendBtn);

    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("Existing draft text", [], undefined, "m-orig");
    });
    expect(readDraftQuote("t1")).toBeNull();
  });

  it("strips legacy cached preview from localStorage and clears withdrawn quote on live revalidation", async () => {
    const scope = { workspaceId: TEST_CONFIG.workspaceId };
    const storageKey = `podgents.draftQuote.${scopedDraftKey("t1", scope)}`;
    window.localStorage.setItem(
      storageKey,
      JSON.stringify({
        messageId: "m-withdrawn",
        sequence: 7,
        authorName: "StaleAuthor",
        excerpt: "Stale secret excerpt",
      }),
    );

    mocks.getMessage.mockRejectedValueOnce(
      new ApiFailure({ code: "not_found", message_key: "error.not_found", retryable: false, schema_version: "v1", details: {} }),
    );

    renderApp(
      <Composer
        config={TEST_CONFIG}
        topicId="t1"
        directory={directory}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        draftId="t1"
        onSend={vi.fn()}
        onOpenSubtopic={noop}
      />,
      { locale: "en", withSession: false },
    );

    // Stale cached author and excerpt must never render.
    expect(screen.queryByText("StaleAuthor")).not.toBeInTheDocument();
    expect(screen.queryByText("Stale secret excerpt")).not.toBeInTheDocument();

    await waitFor(() => {
      expect(mocks.getMessage).toHaveBeenCalledWith(TEST_CONFIG, "t1", "m-withdrawn", expect.any(AbortSignal));
      expect(window.localStorage.getItem(storageKey)).toBeNull();
    });
  });

  it("preserves a newly selected quote B when an earlier send with quote A completes", async () => {
    writeDraft("t1", "Reply A");
    let resolveSend!: (ok: boolean) => void;
    const onSend = vi.fn().mockImplementation(
      () =>
        new Promise<boolean>((resolve) => {
          resolveSend = resolve;
        }),
    );

    renderApp(
      <Composer
        directory={directory}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        draftId="t1"
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
      { locale: "en", withSession: false },
    );

    const msgA = makeMessage({ id: "m-a", sequence: 1, body: "First message A" });
    const msgB = makeMessage({ id: "m-b", sequence: 2, body: "Second message B" });

    act(() => {
      enqueueDraftQuote("t1", draftQuoteFromMessage(msgA, "Alice"));
    });
    expect(screen.getByText("First message A")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    expect(onSend).toHaveBeenCalledWith("Reply A", [], undefined, "m-a");

    // User switches to quoting B before A's request finishes.
    act(() => {
      enqueueDraftQuote("t1", draftQuoteFromMessage(msgB, "Bob"));
    });
    expect(screen.getByText("Second message B")).toBeInTheDocument();

    await act(async () => {
      resolveSend(true);
      await Promise.resolve();
    });

    // Quote B must stay active after A finishes.
    expect(screen.getByText("Second message B")).toBeInTheDocument();
    expect(readDraftQuote("t1")?.messageId).toBe("m-b");
  });

  it("sanitizes stale in-flight listMessages responses that resolve after SSE withdrawal", async () => {
    let resolveEarlier!: (v: { items: Message[]; after_sequence: number; has_more: boolean }) => void;
    const initialMsg = makeMessage({ id: "m-50", sequence: 50, body: "Latest message" });
    const staleEarlierMsg = makeMessage({
      id: "m-20",
      sequence: 20,
      body: "Earlier reply to #10",
      quote: {
        message_id: "m-10",
        sequence: 10,
        author_kind: "user",
        author_id: "u1",
        author_name: "Alice",
        excerpt: "Secret before withdraw",
      },
    });

    mocks.listMessages.mockImplementation((_cfg: unknown, _tid: string, opts: { afterSequence?: number }) => {
      if (opts?.afterSequence === 0) {
        return new Promise((resolve) => {
          resolveEarlier = resolve;
        });
      }
      return Promise.resolve({ items: [initialMsg], after_sequence: 50, has_more: false });
    });

    const initialStream = { events: [] as ReturnType<typeof makeEnvelope>[], cursor: 0, status: "open", attempts: 1, resetReason: null };
    const { result, rerender } = renderHook(
      ({ stream }) => useConversation(TEST_CONFIG, "t1", stream),
      { initialProps: { stream: initialStream } },
    );

    await waitFor(() => {
      expect(result.current.messages.map((m) => m.id)).toEqual(["m-50"]);
    });

    // Start loading earlier messages (which will return a stale preview of m-10).
    let loadPromise!: Promise<void>;
    act(() => {
      loadPromise = result.current.actions.loadEarlier();
    });

    // While loadEarlier is still in flight, SSE reports m-10 was withdrawn.
    rerender({
      stream: {
        ...initialStream,
        cursor: 1,
        events: [
          makeEnvelope({
            sequence: 1,
            type: "message.withdrawn",
            subject: { topic_id: "t1", message_id: "m-10" },
          }),
        ],
      },
    });

    // Now the stale earlier response resolves containing m-10's old preview and m-10 itself.
    await act(async () => {
      resolveEarlier({
        items: [makeMessage({ id: "m-10", sequence: 10, body: "Secret before withdraw" }), staleEarlierMsg],
        after_sequence: 20,
        has_more: false,
      });
      await loadPromise;
    });

    expect(result.current.messages.find((m) => m.id === "m-10")).toBeUndefined();
    const m20 = result.current.messages.find((m) => m.id === "m-20");
    expect(m20?.quote).toEqual({ withdrawn: true });
  });

  it("blocks sending while verifying a restored quote, supports retry and dismiss", async () => {
    const scope = { workspaceId: TEST_CONFIG.workspaceId };
    writeDraft("t1", "Follow-up reply", scope);
    window.localStorage.setItem(`podgents.draftQuote.${scopedDraftKey("t1", scope)}`, JSON.stringify({ messageId: "m-9", sequence: 9 }));

    let rejectFirst!: (err: unknown) => void;
    let callCount = 0;
    mocks.getMessage.mockImplementation(() => {
      callCount += 1;
      if (callCount === 1) {
        return new Promise((_resolve, reject) => {
          rejectFirst = reject;
        });
      }
      return Promise.resolve(makeMessage({ id: "m-9", sequence: 9, author_kind: "agent", author_id: "a1", body: "Verified live quote #9" }));
    });

    const onSend = vi.fn().mockResolvedValue(true);
    renderApp(
      <Composer
        config={TEST_CONFIG}
        topicId="t1"
        directory={directory}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        draftId="t1"
        onSend={onSend}
        onOpenSubtopic={noop}
      />,
      { locale: "en", withSession: false },
    );

    // During verification: placeholder shows #9 + dismiss button, and Send is disabled.
    expect(screen.getByText("#9")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove quote" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    // Transient error keeps Send disabled and exposes Retry.
    await act(async () => {
      rejectFirst(new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: {} }));
      await Promise.resolve();
    });
    const retryBtn = await screen.findByRole("button", { name: "Retry" });
    expect(screen.getByRole("button", { name: "Send" })).toBeDisabled();

    // Clicking Retry hydrates live preview and unlocks Send with replyToMessageId.
    fireEvent.click(retryBtn);
    await waitFor(() => {
      expect(screen.getByText("Verified live quote #9")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Send" })).not.toBeDisabled();
    });

    fireEvent.click(screen.getByRole("button", { name: "Send" }));
    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("Follow-up reply", [], undefined, "m-9");
    });
  });

  it("restores only an unverified quote locator when withdrawing a reply so withdrawn targets re-verify", async () => {
    const scope = { workspaceId: TEST_CONFIG.workspaceId };
    const replyB = makeMessage({
      id: "m-b",
      sequence: 6,
      body: "Reply B",
      quote: {
        message_id: "m-a",
        sequence: 1,
        author_kind: "user",
        author_id: "u2",
        author_name: "Bob",
        excerpt: "Original A withdrawn in flight",
      },
    });
    mocks.getMessage.mockRejectedValueOnce(
      new ApiFailure({ code: "not_found", message_key: "error.not_found", retryable: false, schema_version: "v1", details: {} }),
    );
    const withdrawSpy = vi.fn().mockResolvedValue(replyB);
    const wrapper = ({ children }: { children: ReactNode }) => (
      <PreferencesProvider>
        <I18nProvider preferred="en">
          <ToastProvider>{children}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    );

    renderApp(
      <Composer
        config={TEST_CONFIG}
        topicId="t1"
        directory={directory}
        presence={new Map()}
        sending={false}
        failure={null}
        attachments={[]}
        onUpload={async () => undefined}
        onRemoveAttachment={noop}
        draftId="t1"
        draftScope={scope}
        onSend={vi.fn()}
        onOpenSubtopic={noop}
      />,
      { locale: "en", withSession: false },
    );

    const { result } = renderHook(
      () =>
        useTopicPaneActions({
          config: TEST_CONFIG,
          draftKey: scopedDraftKey("t1", scope),
          draftScope: scope,
          topic,
          activeRuns: [],
          workStates: [],
          conversation: {
            actions: { send: vi.fn(), withdraw: withdrawSpy, submitInteraction: vi.fn(), decide: vi.fn(), sync: vi.fn(), refreshOperations: vi.fn(), loadEarlier: vi.fn(), loadUntilSequence: vi.fn() },
            operations: [],
            runs: [],
          } as unknown as ReturnType<typeof useConversation>,
          attachmentDraft: { items: [], reset: noop, removeSubmitted: noop } as unknown as Parameters<typeof useTopicPaneActions>[0]["attachmentDraft"],
          topicDecisions: { reload: noop } as unknown as Parameters<typeof useTopicPaneActions>[0]["topicDecisions"],
        }),
      { wrapper },
    );

    await act(async () => {
      await result.current.withdrawUserMessage(replyB);
    });

    // Stale author/excerpt from replyB.quote must never render; live getMessage 404 clears the locator.
    expect(screen.queryByText("Original A withdrawn in flight")).not.toBeInTheDocument();
    await waitFor(() => {
      expect(mocks.getMessage).toHaveBeenCalledWith(TEST_CONFIG, "t1", "m-a", expect.any(AbortSignal));
      expect(readDraftQuote("t1", scope)).toBeNull();
    });
  });

  it("drops late send and submitInteraction responses after switching to another topic", async () => {
    let resolveSend!: (m: Message) => void;
    let resolveInteract!: (r: { interaction: unknown; message: Message; reply_message?: Message }) => void;

    mocks.getTopic.mockImplementation(async (_cfg: unknown, tid: string) => makeTopic({ id: tid, watermark: tid === "t1" ? 50 : 2 }));
    mocks.listMessages.mockImplementation(async (_cfg: unknown, tid: string) =>
      tid === "t1"
        ? { items: [makeMessage({ id: "t1-m1", topic_id: "t1", sequence: 1, body: "T1 msg" })], after_sequence: 1, has_more: false }
        : { items: [makeMessage({ id: "t2-m1", topic_id: "t2", sequence: 2, body: "T2 msg" })], after_sequence: 2, has_more: false },
    );
    mocks.postMessage.mockImplementation(
      () =>
        new Promise<Message>((resolve) => {
          resolveSend = resolve;
        }),
    );
    mocks.submitMessageInteraction.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveInteract = resolve;
        }),
    );

    const stream = { events: [] as ReturnType<typeof makeEnvelope>[], cursor: 0, status: "open", attempts: 1, resetReason: null };
    const { result, rerender } = renderHook(
      ({ tid }) => useConversation(TEST_CONFIG, tid, stream),
      { initialProps: { tid: "t1" } },
    );

    await waitFor(() => {
      expect(result.current.messages.map((m) => m.id)).toEqual(["t1-m1"]);
    });

    // Fire send and submitInteraction on t1, then immediately switch to t2 before they resolve.
    let sendPromise!: Promise<Message>;
    let interactPromise!: Promise<unknown>;
    act(() => {
      sendPromise = result.current.actions.send("Late reply on t1", { replyToMessageId: "t1-m1" });
      interactPromise = result.current.actions.submitInteraction("t1-m1", "blk_1", { ok: true });
    });

    rerender({ tid: "t2" });
    await waitFor(() => {
      expect(result.current.messages.map((m) => m.id)).toEqual(["t2-m1"]);
    });

    // Resolve stale t1 responses with high sequence and quote preview; t2 state must remain untouched.
    await act(async () => {
      resolveSend(
        makeMessage({
          id: "t1-m99",
          topic_id: "t1",
          sequence: 99,
          body: "Leaked from t1",
          quote: { message_id: "t1-m1", sequence: 1, author_name: "SecretT1", excerpt: "Private T1 excerpt" },
        }),
      );
      resolveInteract({
        interaction: { id: "int-1" },
        message: makeMessage({ id: "t1-m1", topic_id: "t1", sequence: 1, body: "T1 msg" }),
        reply_message: makeMessage({ id: "t1-m100", topic_id: "t1", sequence: 100, body: "Interaction from t1" }),
      });
      await Promise.all([sendPromise, interactPromise]);
    });

    expect(result.current.messages.map((m) => m.id)).toEqual(["t2-m1"]);
    expect(result.current.messages.map((m) => m.sequence)).toEqual([2]);
  });

  it("ignores stale interrupt-send sync and withdraw draft restore after switching topics in split view", async () => {
    let resolvePost!: (m: Message) => void;
    let resolveWithdraw!: (m: Message) => void;
    const resetAttachments = vi.fn();
    const reloadDecisions = vi.fn();

    const topic1 = makeTopic({ id: "t1", title: "Topic A", watermark: 10 });
    const topic2 = makeTopic({ id: "t2", title: "Topic B", watermark: 2 });
    const t1Msg = makeMessage({
      id: "t1-m10",
      topic_id: "t1",
      sequence: 10,
      body: "Withdrawn body from t1",
      quote: {
        message_id: "t1-m1",
        sequence: 1,
        author_kind: "user",
        author_id: "u1",
        author_name: "Alice",
        excerpt: "Private quote from t1",
      },
    });
    const t2Msg = makeMessage({ id: "t2-m2", topic_id: "t2", sequence: 2, body: "Topic B message" });

    mocks.getTopic.mockImplementation(async (_cfg: unknown, tid: string) => (tid === "t1" ? topic1 : topic2));
    mocks.listMessages.mockImplementation(async (_cfg: unknown, tid: string) =>
      tid === "t1"
        ? { items: [t1Msg], after_sequence: 10, has_more: false }
        : { items: [t2Msg], after_sequence: 2, has_more: false },
    );
    mocks.postMessage.mockImplementation(
      () =>
        new Promise<Message>((resolve) => {
          resolvePost = resolve;
        }),
    );
    mocks.withdrawMessage.mockImplementation(
      () =>
        new Promise<Message>((resolve) => {
          resolveWithdraw = resolve;
        }),
    );

    const stream = { events: [] as ReturnType<typeof makeEnvelope>[], cursor: 0, status: "open", attempts: 1, resetReason: null };
    const latest: {
      conv?: ReturnType<typeof useConversation>;
      actions?: ReturnType<typeof useTopicPaneActions>;
    } = {};

    function SplitSwitchHarness({ activeTopicId }: { activeTopicId: string }) {
      const scope = { workspaceId: TEST_CONFIG.workspaceId };
      const conv = useConversation(TEST_CONFIG, activeTopicId, stream);
      const actions = useTopicPaneActions({
        config: TEST_CONFIG,
        draftKey: scopedDraftKey(activeTopicId, scope),
        draftScope: scope,
        topic: conv.topic,
        activeRuns: [],
        workStates: [],
        conversation: conv,
        attachmentDraft: { items: [], reset: resetAttachments, removeSubmitted: noop } as unknown as Parameters<typeof useTopicPaneActions>[0]["attachmentDraft"],
        topicDecisions: { reload: reloadDecisions } as unknown as Parameters<typeof useTopicPaneActions>[0]["topicDecisions"],
      });
      latest.conv = conv;
      latest.actions = actions;
      return (
        <Composer
          config={TEST_CONFIG}
          topicId={activeTopicId}
          directory={directory}
          presence={new Map()}
          sending={actions.sending}
          failure={actions.sendError}
          attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={noop}
          draftId={activeTopicId}
          onSend={actions.send}
          restoreDraftRequest={actions.restoreDraftRequest}
          onOpenSubtopic={noop}
        />
      );
    }

    const { rerender } = renderApp(<SplitSwitchHarness activeTopicId="t1" />, { locale: "en", withSession: false });
    await waitFor(() => {
      expect(latest.conv?.topic?.id).toBe("t1");
      expect(latest.conv?.messages.map((m) => m.id)).toEqual(["t1-m10"]);
    });

    // 1. Trigger interrupt-mode quoted send AND withdraw on t1, then switch to t2 before either settles.
    let sendPromise!: Promise<boolean>;
    let withdrawPromise!: Promise<void>;
    act(() => {
      sendPromise = latest.actions!.send("Urgent follow-up on t1", [], "interrupt", "t1-m1");
      withdrawPromise = latest.actions!.withdrawUserMessage(t1Msg);
    });

    rerender(<SplitSwitchHarness activeTopicId="t2" />);
    await waitFor(() => {
      expect(latest.conv?.topic?.id).toBe("t2");
      expect(latest.conv?.messages.map((m) => m.id)).toEqual(["t2-m2"]);
    });

    const listCallsBeforeResolve = mocks.listMessages.mock.calls.filter((c) => c[1] === "t1").length;

    // 2. Resolve both stale t1 mutations after t2 is active.
    await act(async () => {
      resolvePost(
        makeMessage({
          id: "t1-m11",
          topic_id: "t1",
          sequence: 11,
          body: "Urgent follow-up on t1",
          quote: { message_id: "t1-m1", sequence: 1, author_name: "Alice", excerpt: "Private quote from t1" },
        }),
      );
      resolveWithdraw(t1Msg);
      await Promise.all([sendPromise, withdrawPromise]);
    });

    // t1's interrupt sync must NOT fire or mix t1 messages/quotes into t2; t2's empty draft must stay empty.
    expect(mocks.listMessages.mock.calls.filter((c) => c[1] === "t1").length).toBe(listCallsBeforeResolve);
    expect(latest.conv?.messages.map((m) => m.id)).toEqual(["t2-m2"]);
    expect(resetAttachments).not.toHaveBeenCalled();
    expect(reloadDecisions).not.toHaveBeenCalled();
    expect(readDraft("t2")).toBe("");
    expect(readDraftQuote("t2")).toBeNull();
    expect(screen.queryByText("Withdrawn body from t1")).not.toBeInTheDocument();
  });

  it("renders quote action for both human and agent messages, unified action menu, and redacted quote states", () => {
    const onQuoteReply = vi.fn();
    const onJumpToQuote = vi.fn();
    const humanMsg = makeMessage({
      id: "m-human",
      sequence: 2,
      author_kind: "user",
      author_id: "u2",
      body: "Agreed with the index plan",
      quote: {
        message_id: "m-1",
        sequence: 1,
        author_kind: "agent",
        author_id: "a1",
        author_name: "Architect",
        excerpt: "Add composite index on workspace_id",
      },
    });
    const withdrawnQuoteMsg = makeMessage({
      id: "m-withdrawn-q",
      sequence: 3,
      author_kind: "agent",
      author_id: "a1",
      body: "Follow-up after withdrawal",
      quote: { withdrawn: true },
    });

    renderApp(
      <>
        <MessageItem
          message={humanMsg}
          directory={directory}
          currentUserId="u1"
          runs={[]}
          onDownload={noop}
          onQuoteReply={onQuoteReply}
          onJumpToQuote={onJumpToQuote}
          onRecordDecision={noop}
        />
        <MessageItem
          message={withdrawnQuoteMsg}
          directory={directory}
          currentUserId="u1"
          runs={[]}
          onDownload={noop}
          onQuoteReply={onQuoteReply}
          onJumpToQuote={onJumpToQuote}
        />
      </>,
      { locale: "en", withSession: false },
    );

    // Clicking inline quote reply button works for both human and agent messages.
    const quoteButtons = screen.getAllByRole("button", { name: "Quote reply" });
    expect(quoteButtons).toHaveLength(2);
    fireEvent.click(quoteButtons[0]!);
    fireEvent.click(quoteButtons[1]!);
    expect(onQuoteReply).toHaveBeenCalledTimes(2);
    expect(onQuoteReply).toHaveBeenNthCalledWith(1, humanMsg);
    expect(onQuoteReply).toHaveBeenNthCalledWith(2, withdrawnQuoteMsg);

    // Unified touch/mobile menu trigger exists for both messages.
    expect(screen.getAllByRole("button", { name: "Message actions" })).toHaveLength(2);

    // Clicking live quote card triggers jump; withdrawn quote card is non-interactive and hides content.
    const jumpBtn = screen.getByRole("button", { name: "Jump to message #1" });
    fireEvent.click(jumpBtn);
    expect(onJumpToQuote).toHaveBeenCalledWith(humanMsg.quote);
    expect(screen.getByText("Original message withdrawn")).toBeInTheDocument();
  });

  it("jumps to distant quoted original without advancing real-time cursor and redacts quotes on SSE withdrawal", async () => {
    const windowMsgs: Message[] = [
      makeMessage({ id: "m-101", sequence: 101, body: "Recent context" }),
      makeMessage({
        id: "m-120",
        sequence: 120,
        body: "Referring back to #5",
        quote: {
          message_id: "m-5",
          sequence: 5,
          author_kind: "user",
          author_id: "u1",
          author_name: "Alice",
          excerpt: "Original decision #5",
        },
      }),
    ];
    const distantOriginal = makeMessage({ id: "m-5", sequence: 5, body: "Original decision #5" });

    mocks.listMessages.mockImplementation(async (_cfg: unknown, _tid: string, opts: { afterSequence?: number; toSequence?: number }) => {
      if (opts?.toSequence === 50) {
        return { items: [distantOriginal], after_sequence: 5, has_more: false };
      }
      return { items: windowMsgs, after_sequence: 120, has_more: false };
    });

    const initialStream = { events: [] as ReturnType<typeof makeEnvelope>[], cursor: 0, status: "open", attempts: 1, resetReason: null };
    const wrapper = ({ children }: { children: ReactNode }) => (
      <PreferencesProvider>
        <I18nProvider preferred="en">
          <ToastProvider>{children}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    );
    const { result, rerender } = renderHook(
      ({ stream }) => {
        const conv = useConversation(TEST_CONFIG, "t1", stream);
        const jump = useMessageJump({
          messages: conv.messages,
          loadUntilSequence: conv.actions.loadUntilSequence,
        });
        return { conv, jump };
      },
      { initialProps: { stream: initialStream }, wrapper },
    );

    await waitFor(() => {
      expect(result.current.conv.messages.map((m) => m.sequence)).toEqual([101, 120]);
    });

    // Jump to distant quoted message #5; watermark is 150, current window ends at 120.
    await act(async () => {
      await result.current.jump.jumpToMessage({ messageId: "m-5", sequence: 5 });
    });

    // Range fetch must stay bounded at toSequence=50 (never fetching >120 or advancing real-time cursor).
    expect(mocks.listMessages).toHaveBeenCalledWith(
      TEST_CONFIG,
      "t1",
      expect.objectContaining({ afterSequence: 4, toSequence: 50, limit: 200 }),
    );
    expect(result.current.conv.messages.map((m) => m.sequence)).toEqual([5, 101, 120]);
    expect(result.current.jump.highlightedMessageId).toBe("m-5");
    expect(result.current.jump.jumpTarget?.messageId).toBe("m-5");

    // Stage m-5 in composer draft quote, then emit SSE message.withdrawn for m-5.
    enqueueDraftQuote("t1", draftQuoteFromMessage(distantOriginal, "Alice"));
    expect(readDraftQuote("t1")?.messageId).toBe("m-5");

    rerender({
      stream: {
        ...initialStream,
        cursor: 1,
        events: [
          makeEnvelope({
            sequence: 1,
            type: "message.withdrawn",
            subject: { topic_id: "t1", message_id: "m-5" },
          }),
        ],
      },
    });

    await waitFor(() => {
      const m120 = result.current.conv.messages.find((m) => m.id === "m-120");
      expect(m120?.quote).toEqual({ withdrawn: true });
    });
    expect(readDraftQuote("t1")).toBeNull();
  });
});
