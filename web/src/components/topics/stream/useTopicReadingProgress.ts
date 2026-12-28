import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { LoadUnreadRangeResult } from "@/hooks/useConversation";
import type { Message, Topic } from "@/lib/conversation";
import { useReducedMotion } from "@/providers/preferences";
import { useUnread } from "@/providers/unread";

const OPEN_DWELL_MS = 650;

export interface VisibleReadSnapshot {
  minVisibleSequence: number;
  maxVisibleSequence: number;
  userDriven: boolean;
  didScroll: boolean;
  reachedEnd: boolean;
  scrollDirection: "up" | "down" | "none";
}

export type UnreadJumpTarget =
  | { kind: "loaded"; messageId: string; sequence: number }
  | { kind: "remote"; direction: "above" | "below"; afterSequence: number };

export interface UnreadScrollRequest {
  messageId: string;
  behavior: ScrollBehavior;
  nonce: number;
}

export interface UseTopicReadingProgressParams {
  topic: Topic | null;
  messages: Message[];
  loading: boolean;
  searching: boolean;
  hasEarlier: boolean;
  hasLater: boolean;
  /** Compact topic cards require explicit inner viewport scrolling before advancing read progress. */
  passive?: boolean;
  /** Suppresses initial unread auto-landing when an explicit jump target is active. */
  hasExternalJump?: boolean;
  loadRangeAfterSequence?: (afterSequence: number) => Promise<LoadUnreadRangeResult>;
  jumpToLatest?: (signal?: AbortSignal) => Promise<boolean | void>;
}

/**
 * Tracks strict foreground reading progress for a topic and coordinates the
 * session unread divider, initial unread landing, and jump-to-first-unread actions.
 */
export function useTopicReadingProgress({
  topic,
  messages,
  loading,
  searching,
  hasEarlier,
  hasLater,
  passive = false,
  hasExternalJump = false,
  loadRangeAfterSequence,
  jumpToLatest,
}: UseTopicReadingProgressParams) {
  const { getReadWatermark, markRead, observe } = useUnread();
  const reducedMotion = useReducedMotion();

  const [sessionFloor, setSessionFloor] = useState<number | null>(null);
  const [latchedAnchorId, setLatchedAnchorId] = useState<string | null>(null);
  const [jumpingToUnread, setJumpingToUnread] = useState(false);
  const [unreadScrollRequest, setUnreadScrollRequest] = useState<UnreadScrollRequest | null>(null);
  const [scrollToEndNonce, setScrollToEndNonce] = useState(0);

  const initializedTopicIdRef = useRef<string | null>(null);
  const lastObservedWatermarkRef = useRef<number>(-1);
  const initialLandedRef = useRef(false);
  const farUnreadGateRef = useRef(false);
  const explicitJumpToLatestRef = useRef(false);
  const jumpToLatestGenRef = useRef(0);
  const jumpToLatestAbortRef = useRef<AbortController | null>(null);
  const openSettledRef = useRef(false);
  const dwellTimerRef = useRef<number | null>(null);
  const latestSnapshotRef = useRef<VisibleReadSnapshot | null>(null);
  const pendingScrollToEndRef = useRef(false);
  const searchingRef = useRef(searching);
  searchingRef.current = searching;
  const topicRef = useRef(topic);
  topicRef.current = topic;
  const activeTopicIdRef = useRef<string | null>(topic?.id ?? null);
  activeTopicIdRef.current = topic?.id ?? null;
  const passiveRef = useRef(passive);
  passiveRef.current = passive;
  const hasLaterRef = useRef(hasLater);
  hasLaterRef.current = hasLater;
  const sessionFloorRef = useRef(sessionFloor);
  sessionFloorRef.current = sessionFloor;

  const topicId = topic?.id ?? null;
  const topicWatermark = topic?.watermark ?? 0;
  const currentRead = topicId ? getReadWatermark(topicId) : undefined;

  const clearDwellTimer = useCallback(() => {
    if (dwellTimerRef.current !== null) {
      window.clearTimeout(dwellTimerRef.current);
      dwellTimerRef.current = null;
    }
  }, []);

  const cancelPendingJumpToLatest = useCallback(() => {
    jumpToLatestAbortRef.current?.abort();
    jumpToLatestAbortRef.current = null;
    explicitJumpToLatestRef.current = false;
    pendingScrollToEndRef.current = false;
    jumpToLatestGenRef.current += 1;
  }, []);

  useEffect(() => () => {
    clearDwellTimer();
    cancelPendingJumpToLatest();
  }, [clearDwellTimer, cancelPendingJumpToLatest]);
  useEffect(() => {
    if (searching) clearDwellTimer();
  }, [searching, clearDwellTimer]);

  // Initialize reading baseline per topic without creating fake unread on first visit,
  // and capture mid-session unread arrivals when the user is scrolled up or in background.
  useEffect(() => {
    const currentTopic = topicRef.current;
    if (!topicId || !currentTopic) {
      clearDwellTimer();
      cancelPendingJumpToLatest();
      initializedTopicIdRef.current = null;
      lastObservedWatermarkRef.current = -1;
      initialLandedRef.current = false;
      farUnreadGateRef.current = false;
      openSettledRef.current = false;
      latestSnapshotRef.current = null;
      setSessionFloor(null);
      setLatchedAnchorId(null);
      setUnreadScrollRequest(null);
      return;
    }

    if (initializedTopicIdRef.current !== topicId) {
      clearDwellTimer();
      cancelPendingJumpToLatest();
      initializedTopicIdRef.current = topicId;
      lastObservedWatermarkRef.current = topicWatermark;
      initialLandedRef.current = false;
      farUnreadGateRef.current = false;
      latestSnapshotRef.current = null;
      setLatchedAnchorId(null);
      setUnreadScrollRequest(null);

      const saved = getReadWatermark(topicId);
      observe([currentTopic]);

      if (saved !== undefined && topicWatermark > saved) {
        setSessionFloor(saved);
        openSettledRef.current = false;
      } else {
        setSessionFloor(null);
        openSettledRef.current = !passiveRef.current;
      }
      return;
    }

    if (topicWatermark <= lastObservedWatermarkRef.current) return;
    lastObservedWatermarkRef.current = topicWatermark;
    observe([currentTopic]);
    const latestRead = getReadWatermark(topicId);
    if (sessionFloorRef.current === null && latestRead !== undefined && topicWatermark > latestRead) {
      const hidden = typeof document !== "undefined" && document.visibilityState !== "visible";
      const readingLiveBottom =
        !hidden && !passiveRef.current && !searchingRef.current && !hasLaterRef.current && Boolean(latestSnapshotRef.current?.reachedEnd);
      if (!readingLiveBottom) {
        setSessionFloor(latestRead);
      }
    }
  }, [topicId, topicWatermark, getReadWatermark, observe, clearDwellTimer, cancelPendingJumpToLatest]);

  // Resolve the visual unread divider anchor by message ID, falling forward if withdrawn.
  const unreadDividerMessageId = useMemo(() => {
    if (!topic || searching || sessionFloor === null || messages.length === 0) return null;
    const coversBoundary = !hasEarlier || (messages[0]?.sequence ?? Infinity) <= sessionFloor + 1;
    if (!coversBoundary) return null;
    if (latchedAnchorId) {
      const existing = messages.find((m) => m.id === latchedAnchorId && m.sequence > sessionFloor);
      if (existing) return existing.id;
    }
    return messages.find((m) => m.sequence > sessionFloor)?.id ?? null;
  }, [topic, searching, sessionFloor, messages, hasEarlier, latchedAnchorId]);

  useEffect(() => {
    if (unreadDividerMessageId && unreadDividerMessageId !== latchedAnchorId) {
      setLatchedAnchorId(unreadDividerMessageId);
    }
  }, [unreadDividerMessageId, latchedAnchorId]);

  // Resolve the active jump-to-first-unread target from the live read watermark.
  const unreadJumpTarget = useMemo<UnreadJumpTarget | null>(() => {
    if (!topic || searching || currentRead === undefined || topic.watermark <= currentRead) return null;
    const oldestSeq = messages[0]?.sequence ?? Infinity;
    const newestSeq = messages[messages.length - 1]?.sequence ?? 0;

    if (hasEarlier && oldestSeq > currentRead + 1) {
      return { kind: "remote", direction: "above", afterSequence: currentRead };
    }
    if (hasLater && newestSeq <= currentRead) {
      return { kind: "remote", direction: "below", afterSequence: currentRead };
    }

    const firstUnread = messages.find((m) => m.sequence > currentRead);
    if (firstUnread) {
      return { kind: "loaded", messageId: firstUnread.id, sequence: firstUnread.sequence };
    }
    if (hasLater) {
      return { kind: "remote", direction: "below", afterSequence: currentRead };
    }
    return null;
  }, [topic, searching, currentRead, messages, hasEarlier, hasLater]);

  const unreadTargetIsLatest = Boolean(
    unreadJumpTarget?.kind === "loaded" &&
      !hasLater &&
      messages.length > 0 &&
      unreadJumpTarget.messageId === messages[messages.length - 1]?.id,
  );

  // Land directly on the first unread message once when opening a topic with loaded unread messages,
  // and always engage the far-unread gate (including on passive cards) when first unread lies outside the window.
  useEffect(() => {
    if (!topic || loading || messages.length === 0 || initialLandedRef.current) return;
    if (searching) return;

    initialLandedRef.current = true;
    if (unreadJumpTarget?.kind === "remote" && unreadJumpTarget.direction === "above") {
      farUnreadGateRef.current = true;
      return;
    }
    if (passive || hasExternalJump) return;

    if (unreadJumpTarget?.kind === "loaded") {
      setLatchedAnchorId(unreadJumpTarget.messageId);
      setUnreadScrollRequest((prev) => ({
        messageId: unreadJumpTarget.messageId,
        behavior: "auto",
        nonce: (prev?.nonce ?? 0) + 1,
      }));
    }
  }, [topic, loading, messages.length, searching, passive, hasExternalJump, unreadJumpTarget]);

  // Engage far-unread protection whenever the unread boundary lies above the loaded window;
  // it clears only when the first unread actually enters the viewport or on explicit jump.
  useEffect(() => {
    if (explicitJumpToLatestRef.current) return;
    if (unreadJumpTarget?.kind === "remote" && unreadJumpTarget.direction === "above") {
      farUnreadGateRef.current = true;
    }
  }, [unreadJumpTarget]);

  const commitVisibleRead = useCallback(
    (snapshot: VisibleReadSnapshot) => {
      if (!topic || searching || searchingRef.current || snapshot.maxVisibleSequence <= 0) return;
      if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
      if (explicitJumpToLatestRef.current && snapshot.userDriven && snapshot.scrollDirection === "up") {
        cancelPendingJumpToLatest();
        if (unreadJumpTarget?.kind === "remote" && unreadJumpTarget.direction === "above") {
          farUnreadGateRef.current = true;
        }
        return;
      }
      if (passive && (!snapshot.userDriven || !snapshot.didScroll || snapshot.scrollDirection !== "down")) return;
      if (explicitJumpToLatestRef.current) {
        if (hasLater || !snapshot.reachedEnd) return;
        explicitJumpToLatestRef.current = false;
        farUnreadGateRef.current = false;
        openSettledRef.current = true;
      } else if (farUnreadGateRef.current) {
        const firstUnreadEnteredView =
          unreadJumpTarget?.kind === "loaded" &&
          snapshot.minVisibleSequence > 0 &&
          snapshot.minVisibleSequence <= unreadJumpTarget.sequence &&
          snapshot.maxVisibleSequence >= unreadJumpTarget.sequence;
        if (!firstUnreadEnteredView) return;
        farUnreadGateRef.current = false;
      }

      if (!openSettledRef.current) {
        if (snapshot.userDriven && snapshot.didScroll) {
          clearDwellTimer();
          openSettledRef.current = true;
        } else {
          if (dwellTimerRef.current === null) {
            dwellTimerRef.current = window.setTimeout(() => {
              dwellTimerRef.current = null;
              if (searchingRef.current) return;
              if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
              if (farUnreadGateRef.current) return;
              openSettledRef.current = true;
              if (latestSnapshotRef.current) {
                commitVisibleRead({ ...latestSnapshotRef.current, userDriven: false, didScroll: false });
              }
            }, OPEN_DWELL_MS);
          }
          return;
        }
      }

      let targetSeq = snapshot.maxVisibleSequence;
      const lastLoadedSeq = messages[messages.length - 1]?.sequence ?? 0;
      if (!hasLater && snapshot.reachedEnd && lastLoadedSeq > 0 && targetSeq >= lastLoadedSeq && topic.watermark > targetSeq) {
        targetSeq = topic.watermark;
      }
      markRead(topic.id, targetSeq);
    },
    [topic, searching, passive, hasLater, messages, unreadJumpTarget, markRead, clearDwellTimer, cancelPendingJumpToLatest],
  );

  const handleVisibleReadProgress = useCallback(
    (snapshot: VisibleReadSnapshot) => {
      if (searching || searchingRef.current) return;
      latestSnapshotRef.current = snapshot;
      commitVisibleRead(snapshot);
    },
    [searching, commitVisibleRead],
  );

  // Pause dwell timers when the tab hides and re-evaluate visible progress on return to foreground.
  useEffect(() => {
    if (!topicId) return;
    const onVisibilityOrFocus = () => {
      if (document.visibilityState !== "visible") {
        clearDwellTimer();
        return;
      }
      if (latestSnapshotRef.current) {
        commitVisibleRead({ ...latestSnapshotRef.current, userDriven: false, didScroll: false });
      }
    };
    document.addEventListener("visibilitychange", onVisibilityOrFocus);
    window.addEventListener("focus", onVisibilityOrFocus);
    return () => {
      document.removeEventListener("visibilitychange", onVisibilityOrFocus);
      window.removeEventListener("focus", onVisibilityOrFocus);
    };
  }, [topicId, clearDwellTimer, commitVisibleRead]);

  // Complete deferred scroll-to-end once jumping back from a detached range finishes loading.
  useEffect(() => {
    if (!pendingScrollToEndRef.current || hasLater || loading || messages.length === 0) return;
    pendingScrollToEndRef.current = false;
    setScrollToEndNonce((n) => n + 1);
  }, [hasLater, loading, messages.length]);

  const handleJumpToUnread = useCallback(async () => {
    if (!topic || !unreadJumpTarget || jumpingToUnread) return;
    cancelPendingJumpToLatest();
    if (unreadJumpTarget.kind === "loaded") {
      farUnreadGateRef.current = false;
      setLatchedAnchorId(unreadJumpTarget.messageId);
      setUnreadScrollRequest((prev) => ({
        messageId: unreadJumpTarget.messageId,
        behavior: reducedMotion ? "auto" : "smooth",
        nonce: (prev?.nonce ?? 0) + 1,
      }));
      return;
    }

    if (!loadRangeAfterSequence) return;
    const requestTopicId = topic.id;
    const requestWatermark = topic.watermark;
    const afterSequence = unreadJumpTarget.afterSequence;
    setJumpingToUnread(true);
    try {
      const result = await loadRangeAfterSequence(afterSequence);
      if (activeTopicIdRef.current !== requestTopicId) return;
      if (result.status === "found") {
        farUnreadGateRef.current = false;
        setSessionFloor(afterSequence);
        setLatchedAnchorId(result.message.id);
        setUnreadScrollRequest((prev) => ({
          messageId: result.message.id,
          behavior: "auto",
          nonce: (prev?.nonce ?? 0) + 1,
        }));
      } else if (result.status === "empty") {
        farUnreadGateRef.current = false;
        if (typeof document === "undefined" || document.visibilityState === "visible") {
          markRead(requestTopicId, requestWatermark);
        }
      }
    } finally {
      setJumpingToUnread(false);
    }
  }, [topic, unreadJumpTarget, jumpingToUnread, reducedMotion, loadRangeAfterSequence, markRead, cancelPendingJumpToLatest]);

  const handleJumpToLatest = useCallback(() => {
    jumpToLatestAbortRef.current?.abort();
    jumpToLatestAbortRef.current = null;
    const jumpGen = ++jumpToLatestGenRef.current;
    explicitJumpToLatestRef.current = true;
    if (hasLater && jumpToLatest) {
      const requestTopicId = topic?.id ?? null;
      const controller = new AbortController();
      jumpToLatestAbortRef.current = controller;
      pendingScrollToEndRef.current = true;
      void jumpToLatest(controller.signal).then((ok) => {
        if (jumpToLatestAbortRef.current === controller) jumpToLatestAbortRef.current = null;
        if (activeTopicIdRef.current !== requestTopicId || jumpToLatestGenRef.current !== jumpGen || controller.signal.aborted) return;
        if (ok === false) {
          explicitJumpToLatestRef.current = false;
          pendingScrollToEndRef.current = false;
        }
      });
    }
  }, [topic?.id, hasLater, jumpToLatest]);

  return {
    currentReadWatermark: currentRead,
    unreadDividerMessageId,
    unreadJumpTarget,
    unreadTargetIsLatest,
    jumpingToUnread,
    unreadScrollRequest,
    scrollToEndNonce,
    handleVisibleReadProgress,
    handleJumpToUnread,
    handleJumpToLatest,
  };
}
