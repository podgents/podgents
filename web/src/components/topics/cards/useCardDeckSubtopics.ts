import { useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject } from "react";

import type { ClientConfig } from "@/lib/api";
import { listTopics, type SubtopicSummary, type Topic } from "@/lib/conversation";
import type { GridLayoutResult, TopicGridPreferences } from "@/lib/topicLayout";
import type { EventEnvelope } from "@contracts/event-envelope";
import { synthesizeSubtopic, type CardDeckEntry } from "./cardsGridTypes";

export interface UseCardDeckSubtopicsParams {
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number };
  topics: Topic[];
  visibleRootTopics: Topic[];
  gridPrefs: TopicGridPreferences;
  gridPrefsRef: MutableRefObject<TopicGridPreferences>;
  gridLayoutRef: MutableRefObject<GridLayoutResult>;
}

/** Manages parent-subtopic card deck expansion, subtopic hydration, SSE refreshes, and stable DOM ordering. */
export function useCardDeckSubtopics({
  config,
  stream,
  topics,
  visibleRootTopics,
  gridPrefs,
  gridPrefsRef,
  gridLayoutRef,
}: UseCardDeckSubtopicsParams) {
  const [expandedParents, setExpandedParents] = useState<string[]>([]);
  const [subtopicsByParent, setSubtopicsByParent] = useState<Record<string, Topic[]>>({});
  const [unfoldOrigins, setUnfoldOrigins] = useState<Record<string, { x: number; y: number; seq: number }>>({});

  const unfoldTimerRef = useRef<number | null>(null);
  const subtopicStreamCursorRef = useRef(0);
  const streamConnKey = `${config.baseUrl}|${config.workspaceId}|${config.token}`;
  const streamConnRef = useRef(streamConnKey);
  if (streamConnRef.current !== streamConnKey) {
    streamConnRef.current = streamConnKey;
    subtopicStreamCursorRef.current = 0;
  }
  const loadingParentsRef = useRef(new Set<string>());

  useEffect(() => {
    return () => {
      if (unfoldTimerRef.current !== null) window.clearTimeout(unfoldTimerRef.current);
    };
  }, []);

  const expandedParentSet = useMemo(() => new Set(expandedParents), [expandedParents]);

  const fetchSubtopicsForParent = useCallback(
    async (parentId: string) => {
      if (!config.workspaceId || !config.token || loadingParentsRef.current.has(parentId)) return;
      loadingParentsRef.current.add(parentId);
      try {
        const page = await listTopics(config, { parent_topic_id: parentId, limit: 100 });
        setSubtopicsByParent((current) => ({ ...current, [parentId]: page.items }));
      } catch {
        // Keep synthesized or previously cached subtopics on transient network failures.
      } finally {
        loadingParentsRef.current.delete(parentId);
      }
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  // Hydrate subtopics for any expanded parent or parent owning an independently pinned subtopic.
  const activeSubtopicParentIds = useMemo(() => {
    const ids = new Set<string>(expandedParents);
    for (const parent of visibleRootTopics) {
      if (parent.subtopics.some((sub) => Boolean(gridPrefs.pinned[sub.id]))) {
        ids.add(parent.id);
      }
    }
    return [...ids];
  }, [expandedParents, visibleRootTopics, gridPrefs.pinned]);

  useEffect(() => {
    for (const parentId of activeSubtopicParentIds) {
      if (!(parentId in subtopicsByParent)) {
        void fetchSubtopicsForParent(parentId);
      }
    }
  }, [activeSubtopicParentIds, subtopicsByParent, fetchSubtopicsForParent]);

  // Keep loaded subtopic lists fresh when SSE events arrive for expanded parents or their children.
  useEffect(() => {
    if (stream.cursor <= subtopicStreamCursorRef.current) return;
    subtopicStreamCursorRef.current = stream.cursor;
    if (activeSubtopicParentIds.length === 0) return;
    const watched = new Set<string>(activeSubtopicParentIds);
    for (const parentId of activeSubtopicParentIds) {
      for (const child of subtopicsByParent[parentId] ?? []) {
        watched.add(child.id);
      }
    }
    if (!stream.events.some((event) => event.subject?.topic_id && watched.has(event.subject.topic_id))) return;
    const timer = window.setTimeout(() => {
      for (const parentId of activeSubtopicParentIds) {
        void fetchSubtopicsForParent(parentId);
      }
    }, 600);
    return () => window.clearTimeout(timer);
  }, [streamConnKey, stream.events, stream.cursor, activeSubtopicParentIds, subtopicsByParent, fetchSubtopicsForParent]);

  // Build ordered visible deck: root topics interleaved with expanded (or independently pinned) subtopics.
  const visibleDeck = useMemo(() => {
    const items: CardDeckEntry[] = [];
    const seen = new Set<string>();
    const familyVisible = new Set<string>();

    for (const root of visibleRootTopics) {
      if (seen.has(root.id)) continue;
      seen.add(root.id);
      items.push({ topic: root });

      const isExpanded = expandedParentSet.has(root.id);
      const loadedChildren = subtopicsByParent[root.id];
      const childMap = new Map<string, Topic>();
      if (loadedChildren) {
        for (const child of loadedChildren) childMap.set(child.id, child);
      }
      for (const summary of root.subtopics) {
        if (!childMap.has(summary.id)) {
          childMap.set(summary.id, synthesizeSubtopic(root, summary));
        }
      }

      const children = [...childMap.values()].filter((child) => !child.archived_at);
      for (const child of children) {
        if (seen.has(child.id)) continue;
        const detachedPinned = Boolean(gridPrefs.pinned[child.id]);
        if (!isExpanded && !detachedPinned) continue;
        seen.add(child.id);
        familyVisible.add(root.id);
        items.push({
          topic: child,
          clusterParentId: detachedPinned ? undefined : root.id,
        });
      }
    }

    return { items, familyVisible };
  }, [visibleRootTopics, expandedParentSet, subtopicsByParent, gridPrefs.pinned]);

  const visibleTopics = useMemo(() => visibleDeck.items.map((entry) => entry.topic), [visibleDeck.items]);

  const visualIndexById = useMemo(() => {
    const indexes = new Map<string, number>();
    visibleTopics.forEach((topic, index) => indexes.set(topic.id, index));
    return indexes;
  }, [visibleTopics]);

  // Keep DOM order stable while activity or dragging moves cards visually so each card's live MessageStream preserves scroll position.
  const renderedTopics = useMemo(
    () =>
      [...visibleTopics].sort((left, right) => {
        const createdAt = left.created_at.localeCompare(right.created_at);
        return createdAt !== 0 ? createdAt : left.id.localeCompare(right.id);
      }),
    [visibleTopics],
  );

  const toggleSubtopics = useCallback(
    (parentId: string, knownSubtopics?: readonly SubtopicSummary[]) => {
      const currentlyExpanded = expandedParentSet.has(parentId);
      if (currentlyExpanded) {
        setExpandedParents((current) => current.filter((id) => id !== parentId));
        return;
      }
      const parentRect = gridLayoutRef.current.rects[parentId];
      const parentTopic = topics.find((item) => item.id === parentId);
      const summaries = knownSubtopics ?? parentTopic?.subtopics ?? [];
      if (parentRect && summaries.length > 0) {
        const nextOrigins: Record<string, { x: number; y: number; seq: number }> = {};
        summaries.forEach((sub, idx) => {
          if (!gridPrefsRef.current.pinned[sub.id]) {
            nextOrigins[sub.id] = { x: parentRect.x, y: parentRect.y, seq: idx };
          }
        });
        setUnfoldOrigins(nextOrigins);
        if (unfoldTimerRef.current !== null) window.clearTimeout(unfoldTimerRef.current);
        unfoldTimerRef.current = window.setTimeout(() => {
          unfoldTimerRef.current = null;
          setUnfoldOrigins({});
        }, 640);
      }
      setExpandedParents((current) => (current.includes(parentId) ? current : [...current, parentId]));
      void fetchSubtopicsForParent(parentId);
    },
    [expandedParentSet, topics, fetchSubtopicsForParent, gridLayoutRef, gridPrefsRef],
  );

  const registerCreatedSubtopic = useCallback(
    (parentId: string, subtopic: Topic) => {
      setExpandedParents((current) => (current.includes(parentId) ? current : [...current, parentId]));
      setSubtopicsByParent((current) => {
        const existing = current[parentId] ?? [];
        return {
          ...current,
          [parentId]: [...existing.filter((item) => item.id !== subtopic.id), subtopic],
        };
      });
      void fetchSubtopicsForParent(parentId);
    },
    [fetchSubtopicsForParent],
  );

  const refreshActiveSubtopics = useCallback(() => {
    for (const parentId of activeSubtopicParentIds) {
      void fetchSubtopicsForParent(parentId);
    }
  }, [activeSubtopicParentIds, fetchSubtopicsForParent]);

  return {
    expandedParentSet,
    unfoldOrigins,
    visibleDeck,
    visibleTopics,
    visualIndexById,
    renderedTopics,
    toggleSubtopics,
    registerCreatedSubtopic,
    refreshActiveSubtopics,
  };
}
