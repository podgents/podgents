import type { ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, renderHook, screen, waitFor } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { draftQuoteFromMessage } from "@/components/topics/MessageQuoteBar";
import { useMessageJump } from "@/components/topics/useMessageJump";
import { buildDirectory } from "@/components/topics/directory";
import { ToastProvider } from "@/components/ui/toast";
import { useConversation } from "@/hooks/useConversation";
import {
  enqueueDraftQuote,
  readDraft,
  readDraftQuote,
  writeDraft,
} from "@/lib/composerDraft";
import type { Message } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { makeAgent, makeEnvelope, makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { renderApp } from "./harness";

const mocks = vi.hoisted(() => ({
  getTopic: vi.fn(),
  listMessages: vi.fn(),
  listTopicWorkItems: vi.fn(),
  listTopicRuns: vi.fn(),
  listOperations: vi.fn(),
  postMessage: vi.fn(),
  withdrawMessage: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getTopic: (...a: unknown[]) => mocks.getTopic(...a),
    listMessages: (...a: unknown[]) => mocks.listMessages(...a),
    listTopicWorkItems: (...a: unknown[]) => mocks.listTopicWorkItems(...a),
    listTopicRuns: (...a: unknown[]) => mocks.listTopicRuns(...a),
    listOperations: (...a: unknown[]) => mocks.listOperations(...a),
    postMessage: (...a: unknown[]) => mocks.postMessage(...a),
    withdrawMessage: (...a: unknown[]) => mocks.withdrawMessage(...a),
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

    // Sending passes replyToMessageId with empty mentions (original @Architect must NOT trigger mention).
    const sendBtn = screen.getByRole("button", { name: "Send" });
    fireEvent.click(sendBtn);

    await waitFor(() => {
      expect(onSend).toHaveBeenCalledWith("Existing draft text", [], undefined, "m-orig");
    });
    expect(readDraftQuote("t1")).toBeNull();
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
      if (opts?.toSequence === 100) {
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

    // Range fetch must stay bounded at toSequence=100 (never fetching >120 or advancing real-time cursor).
    expect(mocks.listMessages).toHaveBeenCalledWith(
      TEST_CONFIG,
      "t1",
      expect.objectContaining({ afterSequence: 4, toSequence: 100, limit: 200 }),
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
