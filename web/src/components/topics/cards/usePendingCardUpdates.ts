import { useCallback, useEffect, useRef, useState, type MutableRefObject, type RefObject } from "react";

import type { Topic } from "@/lib/conversation";
import type { GridLayoutResult, GridRect } from "@/lib/topicLayout";
import type { PendingCardUpdate } from "./cardsGridTypes";

export interface UsePendingCardUpdatesParams {
  topics: Topic[];
  visibleRootTopics: Topic[];
  loading: boolean;
  filterSig: string;
  currentUserId: string | null;
  activeDrawerTopicId: string | null;
  rects: Record<string, GridRect>;
  gridLayoutRef: MutableRefObject<GridLayoutResult>;
  scrollerRef: RefObject<HTMLDivElement | null>;
  markRead: (topicId: string, watermark: number) => void;
}

/** Tracks off-screen topic activity while scrolled down and drives the spotlight arrival pulse. */
export function usePendingCardUpdates({
  topics,
  visibleRootTopics,
  loading,
  filterSig,
  currentUserId,
  activeDrawerTopicId,
  rects,
  gridLayoutRef,
  scrollerRef,
  markRead,
}: UsePendingCardUpdatesParams) {
  const [pendingUpdates, setPendingUpdates] = useState<PendingCardUpdate[]>([]);
  const [arrivedTopicId, setArrivedTopicId] = useState<string | null>(null);
  const arrivedTimerRef = useRef<number | null>(null);
  const seenSnapshotRef = useRef<Map<string, { watermark: number; lastSeq: number }> | null>(null);
  const lastFilterSigRef = useRef("");

  useEffect(() => {
    return () => {
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
    };
  }, []);

  // Detect new topic activity while scrolled down and show a floating top reminder.
  useEffect(() => {
    if (loading && topics.length === 0) return;
    const nextSnapshot = new Map<string, { watermark: number; lastSeq: number }>();
    for (const item of topics) {
      nextSnapshot.set(item.id, {
        watermark: item.watermark,
        lastSeq: item.last_message?.sequence ?? 0,
      });
    }

    if (seenSnapshotRef.current === null) {
      seenSnapshotRef.current = nextSnapshot;
      lastFilterSigRef.current = filterSig;
      return;
    }

    if (lastFilterSigRef.current !== filterSig) {
      lastFilterSigRef.current = filterSig;
      seenSnapshotRef.current = nextSnapshot;
      setPendingUpdates([]);
      return;
    }

    const scroller = scrollerRef.current;
    const scrollTop = scroller?.scrollTop ?? 0;
    const clientHeight = scroller?.clientHeight ?? 0;
    const prevSnapshot = seenSnapshotRef.current;
    seenSnapshotRef.current = nextSnapshot;

    if (scrollTop <= 60) return;

    const fresh: PendingCardUpdate[] = [];
    for (const topic of visibleRootTopics) {
      const prev = prevSnapshot.get(topic.id);
      if (!prev) continue;
      const lastSeq = topic.last_message?.sequence ?? 0;
      const grew = topic.watermark > prev.watermark || lastSeq > prev.lastSeq;
      if (!grew) continue;
      if (topic.last_message?.author_id === currentUserId) continue;
      if (activeDrawerTopicId === topic.id) continue;
      const rect = rects[topic.id];
      const outOfView =
        !rect ||
        rect.y + rect.height <= scrollTop + 32 ||
        (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      if (outOfView) {
        fresh.push({ id: topic.id, title: topic.title });
      }
    }

    if (fresh.length > 0) {
      setPendingUpdates((current) => {
        const seen = new Set(fresh.map((item) => item.id));
        return [...fresh, ...current.filter((item) => !seen.has(item.id))];
      });
    }
  }, [topics, visibleRootTopics, loading, filterSig, currentUserId, activeDrawerTopicId, rects, scrollerRef]);

  const handleCanvasScroll = useCallback(() => {
    if (pendingUpdates.length === 0) return;
    const scroller = scrollerRef.current;
    if (!scroller) return;
    const scrollTop = scroller.scrollTop;
    if (scrollTop <= 40) {
      setPendingUpdates([]);
      return;
    }
    const clientHeight = scroller.clientHeight;
    setPendingUpdates((current) => {
      const remaining = current.filter((item) => {
        const rect = rects[item.id];
        if (!rect) return true;
        return rect.y + rect.height <= scrollTop + 32 || (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      });
      return remaining.length === current.length ? current : remaining;
    });
  }, [pendingUpdates.length, rects, scrollerRef]);

  const spotlightTopic = useCallback(
    (topicId: string) => {
      const scroller = scrollerRef.current;
      const rect = gridLayoutRef.current.rects[topicId];
      if (scroller && rect) {
        scroller.scrollTo?.({ top: Math.max(0, rect.y - 16), behavior: "smooth" });
      }
      setArrivedTopicId(topicId);
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
      arrivedTimerRef.current = window.setTimeout(() => {
        arrivedTimerRef.current = null;
        setArrivedTopicId((current) => (current === topicId ? null : current));
      }, 1800);
    },
    [gridLayoutRef, scrollerRef],
  );

  const jumpToLatestUpdate = useCallback(() => {
    const lead = pendingUpdates[0];
    if (!lead) return;
    const target = topics.find((item) => item.id === lead.id);
    if (target) markRead(lead.id, target.watermark);
    spotlightTopic(lead.id);
    setPendingUpdates((current) => current.filter((item) => item.id !== lead.id));
  }, [pendingUpdates, markRead, topics, spotlightTopic]);

  const clearPendingUpdate = useCallback((topicId: string) => {
    setPendingUpdates((current) => current.filter((item) => item.id !== topicId));
  }, []);

  const dismissPendingUpdates = useCallback(() => {
    setPendingUpdates([]);
  }, []);

  return {
    pendingUpdates,
    arrivedTopicId,
    handleCanvasScroll,
    spotlightTopic,
    jumpToLatestUpdate,
    clearPendingUpdate,
    dismissPendingUpdates,
  };
}
