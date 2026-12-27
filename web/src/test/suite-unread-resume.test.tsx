import { act, fireEvent, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";

import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { useTopicReadingProgress } from "@/components/topics/stream/useTopicReadingProgress";
import { useConversation } from "@/hooks/useConversation";
import type { Message } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";
import { UnreadProvider, useUnread } from "@/providers/unread";
import { makeMessage, makeTopic, TEST_CONFIG } from "./fixtures";
import { installFetchMock, jsonResponse, renderApp } from "./harness";

function makeMessages(startSeq: number, endSeq: number, topicId = "t1", skipSeqs: number[] = []): Message[] {
  const skip = new Set(skipSeqs);
  const out: Message[] = [];
  for (let seq = startSeq; seq <= endSeq; seq += 1) {
    if (skip.has(seq)) continue;
    out.push(
      makeMessage({
        id: `m-${seq}`,
        topic_id: topicId,
        sequence: seq,
        author_kind: seq % 2 === 0 ? "agent" : "user",
        author_id: seq % 2 === 0 ? "a1" : "u2",
        body: `Message #${seq}`,
      }),
    );
  }
  return out;
}

function setDocumentVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    value: state,
  });
  document.dispatchEvent(new Event("visibilitychange"));
}

describe("UnreadProvider storage isolation and first-visit baseline", () => {
  beforeEach(() => {
    window.localStorage.clear();
    setDocumentVisibility("visible");
  });

  it("isolates read progress per (workspace, user, topic), preserves scopes on switch, and avoids fake unread on first visit", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 4 } }));
    window.localStorage.setItem("podgents.topicRead.ws-2|u1", JSON.stringify({ seen: { t1: 12 } }));

    let activeScope = "ws-1|u1";
    const wrapper = ({ children }: { children: ReactNode }) => (
      <UnreadProvider config={TEST_CONFIG} scope={activeScope} stallTimeoutMs={null} enabled={false}>
        {children}
      </UnreadProvider>
    );

    const { result, rerender } = renderHook(() => useUnread(), { wrapper });

    expect(result.current.getReadWatermark("t1")).toBe(4);
    expect(result.current.isUnread("t1", 6)).toBe(true);
    expect(result.current.isUnread("t1", 4)).toBe(false);

    // First-time observation of an unseen topic initializes its baseline without marking it unread.
    act(() => {
      result.current.observe([makeTopic({ id: "t-new", watermark: 9 })]);
    });
    expect(result.current.getReadWatermark("t-new")).toBe(9);
    expect(result.current.isUnread("t-new", 9)).toBe(false);

    // Empty topics tracked at watermark 0 become unread when the first message arrives.
    act(() => {
      result.current.observe([makeTopic({ id: "t-empty", watermark: 0 })]);
    });
    expect(result.current.getReadWatermark("t-empty")).toBe(0);
    expect(result.current.isUnread("t-empty", 1)).toBe(true);

    // Monotonic markRead never regresses.
    act(() => {
      result.current.markRead("t1", 8);
      result.current.markRead("t1", 3);
    });
    expect(result.current.getReadWatermark("t1")).toBe(8);

    // Switching scope reads the new scope without clobbering its stored data.
    activeScope = "ws-2|u1";
    rerender();
    expect(result.current.getReadWatermark("t1")).toBe(12);
    const rawWs2 = JSON.parse(window.localStorage.getItem("podgents.topicRead.ws-2|u1") ?? "{}") as {
      seen?: Record<string, number>;
    };
    expect(rawWs2.seen?.t1).toBe(12);
  });
});

describe("useTopicReadingProgress strict foreground semantics", () => {
  beforeEach(() => {
    window.localStorage.clear();
    setDocumentVisibility("visible");
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
    setDocumentVisibility("visible");
  });

  function renderProgress(initialParams: Parameters<typeof useTopicReadingProgress>[0], scope = "ws-1|u1") {
    return renderHook(
      (props: Parameters<typeof useTopicReadingProgress>[0]) => ({
        reading: useTopicReadingProgress(props),
        unread: useUnread(),
      }),
      {
        initialProps: initialParams,
        wrapper: ({ children }: { children: ReactNode }) => (
          <PreferencesProvider>
            <UnreadProvider config={TEST_CONFIG} scope={scope} stallTimeoutMs={null} enabled={false}>
              {children}
            </UnreadProvider>
          </PreferencesProvider>
        ),
      },
    );
  }

  it("never creates fake unread on first visit", () => {
    const topic = makeTopic({ id: "t-first", watermark: 10 });
    const messages = makeMessages(1, 10, "t-first");
    const { result } = renderProgress({
      topic,
      messages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });

    expect(result.current.unread.getReadWatermark("t-first")).toBe(10);
    expect(result.current.reading.unreadDividerMessageId).toBeNull();
    expect(result.current.reading.unreadJumpTarget).toBeNull();
  });

  it("holds unread while hidden, searching, or right on open, and advances strictly to visible foreground messages", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5 } }));
    const topic = makeTopic({ id: "t1", watermark: 12 });
    const messages = makeMessages(1, 12, "t1");

    setDocumentVisibility("hidden");
    const { result, rerender } = renderProgress({
      topic,
      messages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });

    // Divider anchors to first unread message ID (#6) and initial scroll targets it.
    expect(result.current.reading.unreadDividerMessageId).toBe("m-6");
    expect(result.current.reading.unreadJumpTarget).toEqual({ kind: "loaded", messageId: "m-6", sequence: 6 });
    expect(result.current.reading.unreadScrollRequest?.messageId).toBe("m-6");

    // Background tab never advances read progress even after dwell time.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 8,
        userDriven: false,
        reachedEnd: false,
        scrollDirection: "none",
      });
      vi.advanceTimersByTime(1500);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(5);

    // Search mode blocks read advancement and hides unread chrome.
    setDocumentVisibility("visible");
    rerender({
      topic,
      messages,
      loading: false,
      searching: true,
      hasEarlier: false,
      hasLater: false,
    });
    expect(result.current.reading.unreadDividerMessageId).toBeNull();
    expect(result.current.reading.unreadJumpTarget).toBeNull();
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 12,
        userDriven: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
      vi.advanceTimersByTime(1500);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(5);

    // Leaving search and dwelling in foreground advances strictly to what is visible (#8), not watermark (#12).
    rerender({
      topic,
      messages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 8,
        userDriven: false,
        reachedEnd: false,
        scrollDirection: "none",
      });
    });
    // Not cleared immediately at t=0.
    expect(result.current.unread.getReadWatermark("t1")).toBe(5);

    act(() => {
      vi.advanceTimersByTime(700);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(8);
    expect(result.current.unread.isUnread("t1", 12)).toBe(true);

    // Scrolling up to older messages (#3) does not clear remaining unread (#9..#12).
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 3,
        userDriven: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(8);

    // Reaching bottom advances to #12 and clears unread.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 12,
        userDriven: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(12);
    expect(result.current.unread.isUnread("t1", 12)).toBe(false);
  });

  it("never passively advances unread on compact cards without explicit user scrolling", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5 } }));
    const topic = makeTopic({ id: "t1", watermark: 8 });
    const messages = makeMessages(1, 8, "t1");

    const { result } = renderProgress({
      topic,
      messages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
      passive: true,
    });

    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 8,
        userDriven: false,
        reachedEnd: true,
        scrollDirection: "none",
      });
      vi.advanceTimersByTime(2000);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(5);

    // Explicit user scrolling inside the card viewport advances read progress.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 8,
        userDriven: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(8);
  });

  it("handles withdrawn first unread messages by falling forward and converges withdrawn tails", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5 } }));
    const topic = makeTopic({ id: "t1", watermark: 10 });
    // Sequence #6 and trailing #10 were withdrawn.
    const messages = makeMessages(1, 10, "t1", [6, 10]);

    const { result, rerender } = renderProgress({
      topic,
      messages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });

    expect(result.current.reading.unreadDividerMessageId).toBe("m-7");
    expect(result.current.reading.unreadJumpTarget).toEqual({ kind: "loaded", messageId: "m-7", sequence: 7 });

    // If #7 is also withdrawn mid-session, divider falls forward to #8.
    rerender({
      topic,
      messages: makeMessages(1, 10, "t1", [6, 7, 10]),
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });
    expect(result.current.reading.unreadDividerMessageId).toBe("m-8");

    // Reaching #9 (the final non-withdrawn message) converges to watermark #10.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 9,
        userDriven: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);
  });

  it("guards far-away unread from passive clearing and loads the range on jump without advancing to watermark", async () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 10 } }));
    const topic = makeTopic({ id: "t1", watermark: 250 });
    const tailMessages = makeMessages(151, 250, "t1");
    const rangeMessages = makeMessages(6, 105, "t1", [11]);
    const loadRangeAfterSequence = vi.fn(async () => rangeMessages.find((m) => m.sequence > 10) ?? null);

    const { result, rerender } = renderProgress({
      topic,
      messages: tailMessages,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
      loadRangeAfterSequence,
    });

    expect(result.current.reading.unreadJumpTarget).toEqual({
      kind: "remote",
      direction: "above",
      afterSequence: 10,
    });

    // Passive dwell and upward scrolling in the latest tail must NOT mark #250 as read.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 250,
        userDriven: false,
        reachedEnd: true,
        scrollDirection: "none",
      });
      vi.advanceTimersByTime(1500);
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 200,
        userDriven: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);

    // Jumping to first unread loads the range around #10 and anchors on #12 (since #11 was withdrawn).
    await act(async () => {
      await result.current.reading.handleJumpToUnread();
    });
    expect(loadRangeAfterSequence).toHaveBeenCalledWith(10);
    expect(result.current.reading.unreadScrollRequest?.messageId).toBe("m-12");

    rerender({
      topic,
      messages: rangeMessages,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: true,
      loadRangeAfterSequence,
    });
    expect(result.current.reading.unreadDividerMessageId).toBe("m-12");

    // Viewing #12..#18 in detached mode advances read only to #18, never jumping to watermark #250.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        maxVisibleSequence: 18,
        userDriven: true,
        reachedEnd: false,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(18);
  });
});

describe("useConversation range loading without advancing live cursor", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("loads a far-away unread range in detached mode without advancing delta cursor, supports loadLater and jumpToLatest", async () => {
    const allMessages = makeMessages(1, 250, "t1", [11]);
    let watermark = 250;
    const messageCalls: string[] = [];

    const fetcher = installFetchMock([
      [/\/topics\/t1$/, () => jsonResponse(makeTopic({ id: "t1", watermark }))],
      [
        /\/topics\/t1\/messages(\?|$)/,
        (call) => {
          messageCalls.push(call.url);
          const url = new URL(call.url);
          const after = Number(url.searchParams.get("after_sequence") ?? "0");
          const to = Number(url.searchParams.get("to_sequence") ?? "0");
          const limit = Number(url.searchParams.get("limit") ?? "100");
          const filtered = allMessages.filter(
            (m) => m.sequence > after && (to <= 0 || m.sequence <= to),
          );
          const items = filtered.slice(0, limit);
          return jsonResponse({
            items,
            after_sequence: items.at(-1)?.sequence ?? after,
            has_more: filtered.length > limit,
          });
        },
      ],
      [/\/topics\/t1\/work-items$/, () => jsonResponse([])],
      [/\/topics\/t1\/runs(\?|$)/, () => jsonResponse([])],
    ]);
    try {

    const stream = { events: [], cursor: 0, status: "open", attempts: 1, resetReason: null };
    const { result } = renderHook(() => useConversation(TEST_CONFIG, "t1", stream));

    await waitFor(() => expect(result.current.messages).toHaveLength(100));
    expect(result.current.messages[0]?.sequence).toBe(151);
    expect(result.current.hasEarlier).toBe(true);
    expect(result.current.hasLater).toBe(false);

    // Jump to far unread after sequence 10: fetches [6..105], skips withdrawn #11 -> returns #12.
    let firstUnreadId: string | null = null;
    await act(async () => {
      const firstUnread = await result.current.actions.loadRangeAfterSequence(10);
      firstUnreadId = firstUnread?.id ?? null;
    });
    expect(firstUnreadId).toBe("m-12");
    expect(result.current.hasLater).toBe(true);
    expect(result.current.messages[0]?.sequence).toBe(6);

    // Delta sync while detached updates topic watermark without querying messages from seq 105.
    const callsBeforeDelta = messageCalls.length;
    watermark = 251;
    allMessages.push(makeMessage({ id: "m-251", topic_id: "t1", sequence: 251, body: "Message #251" }));
    await act(async () => {
      await result.current.actions.sync("delta");
    });
    expect(messageCalls.length).toBe(callsBeforeDelta);
    expect(result.current.topic?.watermark).toBe(251);
    expect(result.current.hasLater).toBe(true);

    // loadLater extends downward from the detached range.
    await act(async () => {
      await result.current.actions.loadLater();
    });
    expect(result.current.messages.length).toBeGreaterThan(150);

    // jumpToLatest exits detached mode and restores the live tail.
    await act(async () => {
      await result.current.actions.jumpToLatest();
    });
    expect(result.current.hasLater).toBe(false);
    expect(result.current.messages.at(-1)?.sequence).toBe(251);
    } finally {
      fetcher.restore();
    }
  });
});

describe("MessageStream unread divider and jump controls", () => {
  it("renders the unread divider above the anchored message and shows top jump pill for remote unread", async () => {
    const topic = makeTopic({ id: "t1", watermark: 10 });
    const messages = makeMessages(1, 5, "t1");
    const directory = buildDirectory(topic, [], []);
    const onJumpToUnread = vi.fn();

    renderApp(
      <MessageStream
        topic={topic}
        messages={messages}
        workStates={[]}
        runs={[]}
        operations={[]}
        directory={directory}
        currentUserId="u1"
        decidingId={null}
        decideFailure={null}
        onDecide={vi.fn()}
        onOpenSubtopic={vi.fn()}
        onDownload={vi.fn()}
        onPreviewAttachment={vi.fn()}
        hasEarlier={true}
        loadingEarlier={false}
        onLoadEarlier={vi.fn()}
        unreadDividerMessageId="m-3"
        unreadJumpTarget={{ kind: "remote", direction: "above", afterSequence: 0 }}
        onJumpToUnread={onJumpToUnread}
      />,
      { locale: "zh-CN", withSession: false },
    );

    expect(screen.getByRole("separator", { name: "未读消息" })).toBeInTheDocument();
    const jumpBtn = await screen.findByRole("button", { name: "跳至首条未读" });
    expect(jumpBtn).toHaveAttribute("data-direction", "start");
    fireEvent.click(jumpBtn);
    expect(onJumpToUnread).toHaveBeenCalledTimes(1);
  });
});
