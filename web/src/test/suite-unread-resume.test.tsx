import { act, fireEvent, renderHook, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { useTopicReadingProgress } from "@/components/topics/stream/useTopicReadingProgress";
import { useConversation, type LoadUnreadRangeResult } from "@/hooks/useConversation";
import type { Message } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";
import { UnreadProvider, useUnread } from "@/providers/unread";
import { makeEnvelope, makeMessage, makeTopic, TEST_CONFIG, TEST_NOW } from "./fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, renderApp } from "./harness";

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

describe("UnreadProvider storage isolation, monotonic watermarks, and first-visit baseline", () => {
  beforeEach(() => {
    window.localStorage.clear();
    setDocumentVisibility("visible");
  });

  it("isolates read progress per (workspace, user, topic), ignores stale watermarks, and avoids fake unread on first visit", () => {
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

    // Observing a newer watermark then a stale lower watermark keeps the higher watermark without regressing.
    act(() => {
      result.current.observe([makeTopic({ id: "t1", watermark: 11 })]);
      result.current.observe([makeTopic({ id: "t1", watermark: 10 })]);
    });
    expect(result.current.isUnread("t1")).toBe(true);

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

    expect(result.current.reading.unreadDividerMessageId).toBe("m-6");
    expect(result.current.reading.unreadJumpTarget).toEqual({ kind: "loaded", messageId: "m-6", sequence: 6 });
    expect(result.current.reading.unreadScrollRequest?.messageId).toBe("m-6");

    // Background tab never advances read progress even after dwell time.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 6,
        maxVisibleSequence: 8,
        userDriven: false,
        didScroll: false,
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
        minVisibleSequence: 10,
        maxVisibleSequence: 12,
        userDriven: true,
        didScroll: true,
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
        minVisibleSequence: 6,
        maxVisibleSequence: 8,
        userDriven: false,
        didScroll: false,
        reachedEnd: false,
        scrollDirection: "none",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(5);

    act(() => {
      vi.advanceTimersByTime(700);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(8);
    expect(result.current.unread.isUnread("t1", 12)).toBe(true);

    // Scrolling up to older messages (#3) does not clear remaining unread (#9..#12).
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 1,
        maxVisibleSequence: 3,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(8);

    // Reaching bottom advances to #12 and clears unread.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 9,
        maxVisibleSequence: 12,
        userDriven: true,
        didScroll: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(12);
    expect(result.current.unread.isUnread("t1", 12)).toBe(false);
  });

  it("protects compact cards from non-scrolling clicks, upward scroll, and far-away unread clears", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5, t2: 10 } }));
    const nearTopic = makeTopic({ id: "t1", watermark: 8 });
    const nearMessages = makeMessages(1, 8, "t1");

    const { result: nearCard } = renderProgress({
      topic: nearTopic,
      messages: nearMessages,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
      passive: true,
    });

    // Passive dwell, zero-scroll click, and upward scroll must NOT advance unread on a card.
    act(() => {
      nearCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 5,
        maxVisibleSequence: 8,
        userDriven: false,
        didScroll: false,
        reachedEnd: true,
        scrollDirection: "none",
      });
      vi.advanceTimersByTime(2000);
      nearCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 5,
        maxVisibleSequence: 8,
        userDriven: true,
        didScroll: false,
        reachedEnd: true,
        scrollDirection: "none",
      });
      nearCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 5,
        maxVisibleSequence: 8,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(nearCard.current.unread.getReadWatermark("t1")).toBe(5);

    // Genuine downward scroll inside the card advances read progress when unread is loaded.
    act(() => {
      nearCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 5,
        maxVisibleSequence: 8,
        userDriven: true,
        didScroll: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(nearCard.current.unread.getReadWatermark("t1")).toBe(8);

    // Far-away unread on a passive card (seen=10, loaded=[151..250]) stays gated even on scrolling in the tail.
    const farTopic = makeTopic({ id: "t2", watermark: 250 });
    const farTail = makeMessages(151, 250, "t2");
    const { result: farCard } = renderProgress({
      topic: farTopic,
      messages: farTail,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
      passive: true,
    });

    act(() => {
      farCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 245,
        maxVisibleSequence: 250,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
      farCard.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 245,
        maxVisibleSequence: 250,
        userDriven: true,
        didScroll: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(farCard.current.unread.getReadWatermark("t2")).toBe(10);
  });

  it("handles withdrawn first unread messages by falling forward and converges withdrawn tails", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5 } }));
    const topic = makeTopic({ id: "t1", watermark: 10 });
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

    rerender({
      topic,
      messages: makeMessages(1, 10, "t1", [6, 7, 10]),
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });
    expect(result.current.reading.unreadDividerMessageId).toBe("m-8");

    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 7,
        maxVisibleSequence: 9,
        userDriven: true,
        didScroll: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);
  });

  it("preserves far-unread gate on request failure or topic switch and only converges on confirmed empty range", async () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 10, t2: 5 } }));
    const topic1 = makeTopic({ id: "t1", watermark: 250 });
    const topic2 = makeTopic({ id: "t2", watermark: 8 });
    const tailMessages = makeMessages(151, 250, "t1");
    const rangeMessages = makeMessages(6, 105, "t1", [11]);

    let nextResult: LoadUnreadRangeResult = { status: "error" };
    let resolveDeferred: ((r: LoadUnreadRangeResult) => void) | null = null;
    const loadRangeAfterSequence = vi.fn(async (): Promise<LoadUnreadRangeResult> => {
      if (resolveDeferred) {
        return new Promise<LoadUnreadRangeResult>((resolve) => {
          resolveDeferred = resolve;
        });
      }
      return nextResult;
    });

    const { result, rerender } = renderProgress({
      topic: topic1,
      messages: tailMessages,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
      loadRangeAfterSequence,
    });

    // 1. Network error must NOT clear farUnreadGate or mark watermark read.
    await act(async () => {
      await result.current.reading.handleJumpToUnread();
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 245,
        maxVisibleSequence: 250,
        userDriven: true,
        didScroll: true,
        reachedEnd: true,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);

    // 2. Stale response must NOT clear farUnreadGate or mark watermark read.
    nextResult = { status: "stale" };
    await act(async () => {
      await result.current.reading.handleJumpToUnread();
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);

    // 3. Switching topic mid-flight while range fetch resolves as empty must NOT mark old topic read.
    let pendingPromise!: Promise<void>;
    let finishPending!: (r: LoadUnreadRangeResult) => void;
    loadRangeAfterSequence.mockImplementationOnce(
      () =>
        new Promise<LoadUnreadRangeResult>((resolve) => {
          finishPending = resolve;
        }),
    );
    act(() => {
      pendingPromise = result.current.reading.handleJumpToUnread();
    });
    rerender({
      topic: topic2,
      messages: makeMessages(1, 8, "t2"),
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
      loadRangeAfterSequence,
    });
    await act(async () => {
      finishPending({ status: "empty" });
      await pendingPromise;
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);

    // 4. Returning to topic1 and receiving a valid found result anchors on #12 and tracks visible progress only.
    rerender({
      topic: topic1,
      messages: tailMessages,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
      loadRangeAfterSequence,
    });
    nextResult = { status: "found", message: rangeMessages.find((m) => m.sequence > 10)! };
    await act(async () => {
      await result.current.reading.handleJumpToUnread();
    });
    expect(result.current.reading.unreadScrollRequest?.messageId).toBe("m-12");

    rerender({
      topic: topic1,
      messages: rangeMessages,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: true,
      loadRangeAfterSequence,
    });
    expect(result.current.reading.unreadDividerMessageId).toBe("m-12");
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 12,
        maxVisibleSequence: 18,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "down",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(18);
  });

  it("keeps far-unread gate engaged after loadEarlier prepends first unread offscreen until first unread enters viewport", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 10 } }));
    const topic = makeTopic({ id: "t1", watermark: 180 });
    const initialTail = makeMessages(81, 180, "t1");
    const fullAfterLoadEarlier = makeMessages(1, 180, "t1");

    const { result, rerender } = renderProgress({
      topic,
      messages: initialTail,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
    });

    // User scrolls up near #81, triggering loadEarlier which prepends [1..80] (including #11) offscreen above.
    rerender({
      topic,
      messages: fullAfterLoadEarlier,
      loading: false,
      searching: false,
      hasEarlier: false,
      hasLater: false,
    });
    expect(result.current.reading.unreadJumpTarget).toEqual({ kind: "loaded", messageId: "m-11", sequence: 11 });

    // Viewport is still at #81..#85 (#11 is not visible yet); dwelling or scrolling there must NOT clear #11..#80.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 81,
        maxVisibleSequence: 85,
        userDriven: false,
        didScroll: false,
        reachedEnd: false,
        scrollDirection: "none",
      });
      vi.advanceTimersByTime(1500);
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(10);

    // Once the user scrolls up until #11 actually enters the viewport (#10..#14), gate lifts and advances only to #14.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 10,
        maxVisibleSequence: 14,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(14);
  });

  it("preserves explicit jump-to-latest intent from detached history back to the live tail and advances read watermark once end is visible", async () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 18 } }));
    const topic = makeTopic({ id: "t1", watermark: 250 });
    const detachedRange = makeMessages(6, 105, "t1");
    const liveTail = makeMessages(151, 250, "t1");
    const jumpToLatest = vi
      .fn<() => Promise<boolean>>()
      .mockResolvedValueOnce(false)
      .mockResolvedValueOnce(true);

    const { result, rerender } = renderProgress({
      topic,
      messages: detachedRange,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: true,
      jumpToLatest,
    });

    // First jump attempt fails: intent clears, watermark remains #18.
    await act(async () => {
      result.current.reading.handleJumpToLatest();
      await Promise.resolve();
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(18);

    // Retry succeeds and switches messages back to live tail [151..250] (where #19 is above window).
    await act(async () => {
      result.current.reading.handleJumpToLatest();
      await Promise.resolve();
    });
    rerender({
      topic,
      messages: liveTail,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
      jumpToLatest,
    });

    // Even though unreadJumpTarget sees remote/above (#19), explicit jump intent prevents re-gating
    // and advances read watermark to #250 once the bottom of the live window is visibly rendered.
    act(() => {
      result.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 245,
        maxVisibleSequence: 250,
        userDriven: false,
        didScroll: false,
        reachedEnd: true,
        scrollDirection: "none",
      });
    });
    expect(result.current.unread.getReadWatermark("t1")).toBe(250);
    expect(result.current.unread.isUnread("t1", 250)).toBe(false);
  });

  it("preserves far-unread gate across consecutive upward scroll frames and cancels in-flight jump-to-latest scrolls", async () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 10, t2: 18 } }));
    const topic1 = makeTopic({ id: "t1", watermark: 250 });
    const tail1 = makeMessages(151, 250, "t1");

    // Case A: on live tail [151..250] with seen=10, user clicks jump-to-latest from #170 then scrolls up for two frames.
    const { result: tailHook } = renderProgress({
      topic: topic1,
      messages: tail1,
      loading: false,
      searching: false,
      hasEarlier: true,
      hasLater: false,
    });

    act(() => {
      tailHook.current.reading.handleJumpToLatest();
      // Frame 1 upward scroll cancels jump-to-latest.
      tailHook.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 165,
        maxVisibleSequence: 170,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
      // Frame 2 consecutive upward scroll must STILL keep far-unread protection active.
      tailHook.current.reading.handleVisibleReadProgress({
        minVisibleSequence: 160,
        maxVisibleSequence: 165,
        userDriven: true,
        didScroll: true,
        reachedEnd: false,
        scrollDirection: "up",
      });
    });
    expect(tailHook.current.unread.getReadWatermark("t1")).toBe(10);

    // Case B: in detached history [6..105] with seen=18, user clicks jump-to-latest then scrolls up while request is in flight (both active pane and passive card).
    for (const passiveMode of [false, true]) {
      const topicId = passiveMode ? "t2-card" : "t2";
      window.localStorage.setItem(
        "podgents.topicRead.ws-1|u1",
        JSON.stringify({ seen: { t1: 10, [topicId]: 18 } }),
      );
      const topic2 = makeTopic({ id: topicId, watermark: 250 });
      const detached2 = makeMessages(6, 105, topicId);
      let resolveJump!: (ok: boolean) => void;
      let capturedSignal: AbortSignal | undefined;
      const jumpToLatest = vi.fn(
        (signal?: AbortSignal) => {
          capturedSignal = signal;
          return new Promise<boolean>((resolve) => {
            resolveJump = resolve;
          });
        },
      );

      const { result: detachedHook, unmount } = renderProgress({
        topic: topic2,
        messages: detached2,
        loading: false,
        searching: false,
        hasEarlier: true,
        hasLater: true,
        passive: passiveMode,
        jumpToLatest,
      });
      const nonceBefore = detachedHook.current.reading.scrollToEndNonce;

      act(() => {
        detachedHook.current.reading.handleJumpToLatest();
        // User cancels by scrolling up while jumpToLatest is still in flight.
        detachedHook.current.reading.handleVisibleReadProgress({
          minVisibleSequence: 12,
          maxVisibleSequence: 16,
          userDriven: true,
          didScroll: true,
          reachedEnd: false,
          scrollDirection: "up",
        });
      });
      expect(capturedSignal?.aborted).toBe(true);

      // Late resolve must NOT trigger deferred scrollToEnd or clear unread.
      await act(async () => {
        resolveJump(false);
        await Promise.resolve();
      });
      expect(detachedHook.current.reading.scrollToEndNonce).toBe(nonceBefore);
      expect(detachedHook.current.unread.getReadWatermark(topicId)).toBe(18);
      unmount();
    }
  });

  it("does not enter a render loop when card and drawer observe stale and fresh watermarks for the same topic", () => {
    window.localStorage.setItem("podgents.topicRead.ws-1|u1", JSON.stringify({ seen: { t1: 5 } }));
    const staleTopic = makeTopic({ id: "t1", watermark: 10 });
    const freshTopic = makeTopic({ id: "t1", watermark: 11 });
    let renderCount = 0;

    renderHook(
      () => {
        renderCount += 1;
        const card = useTopicReadingProgress({
          topic: staleTopic,
          messages: makeMessages(1, 10, "t1"),
          loading: false,
          searching: false,
          hasEarlier: false,
          hasLater: false,
          passive: true,
        });
        const drawer = useTopicReadingProgress({
          topic: freshTopic,
          messages: makeMessages(1, 11, "t1"),
          loading: false,
          searching: false,
          hasEarlier: false,
          hasLater: false,
          passive: false,
        });
        return { card, drawer };
      },
      {
        wrapper: ({ children }: { children: ReactNode }) => (
          <PreferencesProvider>
            <UnreadProvider config={TEST_CONFIG} scope="ws-1|u1" stallTimeoutMs={null} enabled={false}>
              {children}
            </UnreadProvider>
          </PreferencesProvider>
        ),
      },
    );

    expect(renderCount).toBeLessThan(10);
  });
});

describe("useConversation range loading and detached window contiguity", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("keeps detached range contiguous across out-of-window interactions and form replies, without skipping sequences on loadLater", async () => {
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
      [
        /\/topics\/t1\/messages\/m-230$/,
        () => jsonResponse(makeMessage({ id: "m-230", topic_id: "t1", sequence: 230, body: "Updated #230" })),
      ],
      [
        /\/topics\/t1\/messages\/m-50\/interactions\/blk-1\/submit$/,
        () =>
          jsonResponse({
            interaction: { id: "i-1", block_id: "blk-1", user_id: "u1", payload: { choice: "ok" }, created_at: TEST_NOW },
            message: makeMessage({ id: "m-50", topic_id: "t1", sequence: 50, body: "Message #50 submitted" }),
            reply_message: makeMessage({ id: "m-251", topic_id: "t1", sequence: 251, body: "Reply #251" }),
          }),
      ],
      [/\/topics\/t1\/work-items$/, () => jsonResponse([])],
      [/\/topics\/t1\/runs(\?|$)/, () => jsonResponse([])],
    ]);

    try {
      const initialStream = { events: [] as EventEnvelope[], cursor: 0, status: "open", attempts: 1, resetReason: null };
      const { result, rerender } = renderHook(
        ({ stream }) => useConversation(TEST_CONFIG, "t1", stream),
        { initialProps: { stream: initialStream } },
      );

      await waitFor(() => expect(result.current.messages).toHaveLength(100));
      expect(result.current.messages[0]?.sequence).toBe(151);

      // Jump to far unread after sequence 10: fetches [6..106] (skipping withdrawn #11 -> returns #12).
      let rangeResult!: LoadUnreadRangeResult;
      await act(async () => {
        rangeResult = await result.current.actions.loadRangeAfterSequence(10);
      });
      expect(rangeResult).toEqual({
        status: "found",
        message: expect.objectContaining({ id: "m-12", sequence: 12 }),
      });
      expect(result.current.hasLater).toBe(true);
      const windowEndBefore = result.current.messages.at(-1)?.sequence ?? 0;
      expect(windowEndBefore).toBe(106);

      // Out-of-window message.interacted for #230 must NOT pollute the detached window.
      rerender({
        stream: {
          events: [
            makeEnvelope({
              type: "message.interacted",
              sequence: 1,
              topicId: "t1",
              subject: { message_id: "m-230" },
            }),
          ],
          cursor: 1,
          status: "open",
          attempts: 1,
          resetReason: null,
        },
      });
      await act(async () => {
        await Promise.resolve();
      });
      expect(result.current.messages.some((m) => m.id === "m-230")).toBe(false);

      // Submitting an interaction inside the detached window updates #50 in-place without merging out-of-window reply #251.
      watermark = 251;
      allMessages.push(makeMessage({ id: "m-251", topic_id: "t1", sequence: 251, body: "Reply #251" }));
      await act(async () => {
        await result.current.actions.submitInteraction("m-50", "blk-1", { choice: "ok" });
      });
      expect(result.current.messages.find((m) => m.id === "m-50")?.body).toBe("Message #50 submitted");
      expect(result.current.messages.some((m) => m.id === "m-251")).toBe(false);

      // Delta sync while detached updates topic watermark without fetching messages from windowEnd.
      const callsBeforeDelta = messageCalls.length;
      await act(async () => {
        await result.current.actions.sync("delta");
      });
      expect(messageCalls.length).toBe(callsBeforeDelta);
      expect(result.current.topic?.watermark).toBe(251);

      // loadLater advances contiguously from windowEnd (106), never skipping #107..229!
      await act(async () => {
        await result.current.actions.loadLater();
      });
      expect(messageCalls.at(-1)).toContain("after_sequence=106");
      expect(result.current.messages.some((m) => m.sequence === 107)).toBe(true);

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

  it("ignores stale live delta responses after switching to detached window and preserves detached paging when jumpToLatest fails", async () => {
    const allMessages = makeMessages(1, 250, "t1");
    let watermark = 250;
    let holdLiveDelta = false;
    let releaseLiveDelta: (() => void) | null = null;
    let failNextFullTopic = false;
    const messageCalls: string[] = [];

    const fetcher = installFetchMock([
      [
        /\/topics\/t1$/,
        () => {
          if (failNextFullTopic) {
            failNextFullTopic = false;
            return apiErrorResponse("unavailable", "error.unavailable", 503);
          }
          return jsonResponse(makeTopic({ id: "t1", watermark }));
        },
      ],
      [
        /\/topics\/t1\/messages(\?|$)/,
        async (call) => {
          messageCalls.push(call.url);
          const url = new URL(call.url);
          const after = Number(url.searchParams.get("after_sequence") ?? "0");
          const limit = Number(url.searchParams.get("limit") ?? "100");
          if (holdLiveDelta && (after === 250 || after === 151)) {
            holdLiveDelta = false;
            await new Promise<void>((resolve) => {
              releaseLiveDelta = resolve;
            });
          }
          const filtered = allMessages.filter((m) => m.sequence > after);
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
      const stream = { events: [] as EventEnvelope[], cursor: 0, status: "open", attempts: 1, resetReason: null };
      const { result } = renderHook(() => useConversation(TEST_CONFIG, "t1", stream));

      await waitFor(() => expect(result.current.messages).toHaveLength(100));
      expect(result.current.messages[0]?.sequence).toBe(151);

      // Start an in-flight live delta sync while still on the live tail.
      watermark = 251;
      allMessages.push(makeMessage({ id: "m-251", topic_id: "t1", sequence: 251, body: "Message #251" }));
      holdLiveDelta = true;
      let deltaPromise!: Promise<boolean>;
      act(() => {
        deltaPromise = result.current.actions.sync("delta");
      });
      await waitFor(() => expect(releaseLiveDelta).not.toBeNull());

      // Switch to detached history window [6..105] BEFORE the live delta resolves.
      await act(async () => {
        const res = await result.current.actions.loadRangeAfterSequence(10);
        expect(res.status).toBe("found");
      });
      expect(result.current.hasLater).toBe(true);
      expect(result.current.messages.at(-1)?.sequence).toBe(105);

      // Now let the stale live delta resolve: it must NOT merge #251 or clear hasLater.
      await act(async () => {
        releaseLiveDelta?.();
        await deltaPromise;
      });
      expect(result.current.hasLater).toBe(true);
      expect(result.current.messages.some((m) => m.sequence === 251)).toBe(false);
      expect(result.current.messages.at(-1)?.sequence).toBe(105);

      // Fail jumpToLatest once: detached paging and retry must both stay intact!
      failNextFullTopic = true;
      let jumpOk = true;
      await act(async () => {
        jumpOk = await result.current.actions.jumpToLatest();
      });
      expect(jumpOk).toBe(false);
      expect(result.current.hasLater).toBe(true);

      // Abort an in-flight jumpToLatest mid-request: delayed response must NOT replace #6..105 or clear hasLater!
      releaseLiveDelta = null;
      holdLiveDelta = true;
      const cancelController = new AbortController();
      let cancelledJumpPromise!: Promise<boolean>;
      act(() => {
        cancelledJumpPromise = result.current.actions.jumpToLatest(cancelController.signal);
      });
      await waitFor(() => expect(releaseLiveDelta).not.toBeNull());
      cancelController.abort();
      let cancelledOk = true;
      await act(async () => {
        releaseLiveDelta?.();
        cancelledOk = await cancelledJumpPromise;
      });
      expect(cancelledOk).toBe(false);
      expect(result.current.hasLater).toBe(true);
      expect(result.current.messages.some((m) => m.sequence === 12)).toBe(true);
      expect(result.current.messages.some((m) => m.sequence === 16)).toBe(true);
      expect(result.current.messages.at(-1)?.sequence).toBe(105);

      // loadLater still works from windowEndSeq=105 after the cancelled jumpToLatest.
      await act(async () => {
        await result.current.actions.loadLater();
      });
      expect(messageCalls.at(-1)).toContain("after_sequence=105");
      expect(result.current.messages.some((m) => m.sequence === 106)).toBe(true);

      // Retrying jumpToLatest now succeeds and restores the live tail.
      await act(async () => {
        jumpOk = await result.current.actions.jumpToLatest();
      });
      expect(jumpOk).toBe(true);
      expect(result.current.hasLater).toBe(false);
      expect(result.current.messages.at(-1)?.sequence).toBe(251);
    } finally {
      fetcher.restore();
    }
  });
});

describe("MessageStream unread divider, jump controls, and single-consumption scroll anchor", () => {
  it("renders the unread divider and consumes unreadScrollRequest once without re-scrolling on composer resize or search toggle", async () => {
    const topic = makeTopic({ id: "t1", watermark: 10 });
    const messages = makeMessages(1, 5, "t1");
    const directory = buildDirectory(topic, [], []);
    const onJumpToUnread = vi.fn();
    const scrollIntoViewSpy = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollIntoViewSpy;

    try {
      const baseProps = {
        topic,
        messages,
        workStates: [],
        runs: [],
        operations: [],
        directory,
        currentUserId: "u1",
        decidingId: null,
        decideFailure: null,
        onDecide: vi.fn(),
        onOpenSubtopic: vi.fn(),
        onDownload: vi.fn(),
        onPreviewAttachment: vi.fn(),
        hasEarlier: true,
        loadingEarlier: false,
        onLoadEarlier: vi.fn(),
        unreadDividerMessageId: "m-3",
        unreadJumpTarget: { kind: "remote" as const, direction: "above" as const, afterSequence: 0 },
        onJumpToUnread,
        unreadScrollRequest: { messageId: "m-3", behavior: "auto" as const, nonce: 1 },
        bottomInset: 64,
      };

      const view = renderApp(<MessageStream {...baseProps} />, { locale: "zh-CN", withSession: false });

      expect(screen.getByRole("separator", { name: "未读消息" })).toBeInTheDocument();
      const jumpBtn = await screen.findByRole("button", { name: "跳至首条未读" });
      expect(jumpBtn).toHaveAttribute("data-direction", "start");
      fireEvent.click(jumpBtn);
      expect(onJumpToUnread).toHaveBeenCalledTimes(1);

      // Let the initial rAF scroll run once.
      await new Promise((r) => setTimeout(r, 40));
      const initialCalls = scrollIntoViewSpy.mock.calls.length;

      // Resizing the composer (bottomInset) or toggling search/divider must NOT re-trigger the consumed nonce.
      view.rerender(<MessageStream {...baseProps} bottomInset={140} unreadDividerMessageId={null} />);
      view.rerender(<MessageStream {...baseProps} bottomInset={180} unreadDividerMessageId="m-3" />);
      await new Promise((r) => setTimeout(r, 40));
      expect(scrollIntoViewSpy.mock.calls.length).toBe(initialCalls);
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });
});
