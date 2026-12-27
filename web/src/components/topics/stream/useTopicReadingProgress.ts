import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { Message, Topic } from "@/lib/conversation";
import { useReducedMotion } from "@/providers/preferences";
import { useUnread } from "@/providers/unread";

const OPEN_DWELL_MS = 650;

export interface VisibleReadSnapshot {
  maxVisibleSequence: number;
  userDriven: boolean;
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
  loadRangeAfterSequence?: (afterSequence: number) => Promise<Message | null>;
  jumpToLatest?: () => Promise<void>;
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
  const initialLandedRef = useRef(false);
  const farUnreadGateRef = useRef(false);
  const openSettledRef = useRef(false);
  const dwellTimerRef = useRef<number | null>(null);
  const latestSnapshotRef = useRef<VisibleReadSnapshot | null>(null);
  const pendingScrollToEndRef = useRef(false);
  const searchingRef = useRef(searching);
  searchingRef.current = searching;

  const topicId = topic?.id ?? null;
  const topicWatermark = topic?.watermark ?? 0;
  const currentRead = topicId ? getReadWatermark(topicId) : undefined;

  const clearDwellTimer = useCallback(() => {
    if (dwellTimerRef.current !== null) {
      window.clearTimeout(dwellTimerRef.current);
      dwellTimerRef.current = null;
    }
  }, []);

  useEffect(() => () => clearDwellTimer(), [clearDwellTimer]);
  useEffect(() => {
    if (searching) clearDwellTimer();
  }, [searching, clearDwellTimer]);

  // Initialize reading baseline per topic without creating fake unread on first visit,
  // and capture mid-session unread arrivals when the user is scrolled up or in background.
  useEffect(() => {
    if (!topic) {
      clearDwellTimer();
      initializedTopicIdRef.current = null;
      initialLandedRef.current = false;
      farUnreadGateRef.current = false;
      openSettledRef.current = false;
      latestSnapshotRef.current = null;
      pendingScrollToEndRef.current = false;
      setSessionFloor(null);
      setLatchedAnchorId(null);
      setUnreadScrollRequest(null);
      return;
    }

    if (initializedTopicIdRef.current !== topic.id) {
      clearDwellTimer();
      initializedTopicIdRef.current = topic.id;
      initialLandedRef.current = false;
      farUnreadGateRef.current = false;
      latestSnapshotRef.current = null;
      pendingScrollToEndRef.current = false;
      setLatchedAnchorId(null);
      setUnreadScrollRequest(null);

      const saved = getReadWatermark(topic.id);
      observe([topic]);

      if (saved !== undefined && topic.watermark > saved) {
        setSessionFloor(saved);
        openSettledRef.current = false;
      } else {
        setSessionFloor(null);
        openSettledRef.current = !passive;
      }
      return;
    }

    observe([topic]);
    const latestRead = getReadWatermark(topic.id);
    if (sessionFloor === null && latestRead !== undefined && topic.watermark > latestRead) {
      const hidden = typeof document !== "undefined" && document.visibilityState !== "visible";
      const readingLiveBottom = !hidden && !passive && !searching && !hasLater && Boolean(latestSnapshotRef.current?.reachedEnd);
      if (!readingLiveBottom) {
        setSessionFloor(latestRead);
      }
    }
  }, [topic, topicId, topicWatermark, passive, searching, hasLater, sessionFloor, getReadWatermark, observe, clearDwellTimer]);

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
  // or engage the far-unread gate when the first unread lies outside the initial window.
  useEffect(() => {
    if (!topic || loading || messages.length === 0 || initialLandedRef.current) return;
    if (searching) return;

    initialLandedRef.current = true;
    if (passive || hasExternalJump) return;

    if (unreadJumpTarget?.kind === "loaded") {
      setLatchedAnchorId(unreadJumpTarget.messageId);
      setUnreadScrollRequest((prev) => ({
        messageId: unreadJumpTarget.messageId,
        behavior: "auto",
        nonce: (prev?.nonce ?? 0) + 1,
      }));
    } else if (unreadJumpTarget?.kind === "remote" && unreadJumpTarget.direction === "above") {
      farUnreadGateRef.current = true;
    }
  }, [topic, loading, messages.length, searching, passive, hasExternalJump, unreadJumpTarget]);

  const commitVisibleRead = useCallback(
    (snapshot: VisibleReadSnapshot) => {
      if (!topic || searching || searchingRef.current || snapshot.maxVisibleSequence <= 0) return;
      if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
      if (passive && !snapshot.userDriven) return;

      if (farUnreadGateRef.current) {
        if (snapshot.userDriven && snapshot.reachedEnd && snapshot.scrollDirection === "down") {
          farUnreadGateRef.current = false;
          openSettledRef.current = true;
        } else {
          return;
        }
      }

      if (!openSettledRef.current) {
        if (snapshot.userDriven) {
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
                commitVisibleRead({ ...latestSnapshotRef.current, userDriven: false });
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
    [topic, searching, passive, hasLater, messages, markRead, clearDwellTimer],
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
        commitVisibleRead({ ...latestSnapshotRef.current, userDriven: false });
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
    setJumpingToUnread(true);
    try {
      const first = await loadRangeAfterSequence(unreadJumpTarget.afterSequence);
      farUnreadGateRef.current = false;
      if (first) {
        setSessionFloor(unreadJumpTarget.afterSequence);
        setLatchedAnchorId(first.id);
        setUnreadScrollRequest((prev) => ({
          messageId: first.id,
          behavior: "auto",
          nonce: (prev?.nonce ?? 0) + 1,
        }));
      } else if (typeof document === "undefined" || document.visibilityState === "visible") {
        markRead(topic.id, topic.watermark);
      }
    } finally {
      setJumpingToUnread(false);
    }
  }, [topic, unreadJumpTarget, jumpingToUnread, reducedMotion, loadRangeAfterSequence, markRead]);

  const handleJumpToLatest = useCallback(() => {
    farUnreadGateRef.current = false;
    openSettledRef.current = true;
    if (hasLater && jumpToLatest) {
      pendingScrollToEndRef.current = true;
      void jumpToLatest();
    }
  }, [hasLater, jumpToLatest]);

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
