import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import { useEventStream } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { listTopics, type Topic } from "@/lib/conversation";

/** The badge reads the first page only: enough to know whether topics have new messages. */
const TOPIC_PAGE_SIZE = 50;
/** Read watermarks live in this browser; the server keeps none, so hints stay local. */
const STORAGE_PREFIX = "podgents.topicRead";

interface UnreadValue {
  /** Topics with new messages: the list watermark passed the local read watermark. */
  unread: ReadonlySet<string>;
  count: number;
  /** Compares with the given watermark (the list one is most accurate) or the locally fetched one. */
  isUnread: (topicId: string, watermark?: number) => boolean;
  /** Marks a topic read at its current watermark. */
  markRead: (topicId: string, watermark: number) => void;
  /** Registers the list once: a topic first seen starts at that watermark, so no phantom dot. */
  observe: (topics: readonly Topic[]) => void;
}

interface Store {
  /** Last read message per topic (topic watermark). */
  seen: Record<string, number>;
  /** Current watermark per topic, fetched here when no list is present. */
  watermarks: Record<string, number>;
}

const IDLE: UnreadValue = {
  unread: new Set<string>(),
  count: 0,
  isUnread: () => false,
  markRead: () => undefined,
  observe: () => undefined,
};

const UnreadContext = createContext<UnreadValue>(IDLE);

/**
 * The app-wide answer to "which topic has new messages".
 *
 * It combines the list watermark (a server fact) with the local read watermark.
 * Opening a topic marks it read; other topics only need a watermark increase.
 * Off the topic page it fetches one page so the sidebar still hints.
 */
export function UnreadProvider({
  config,
  scope,
  currentTopicId,
  stallTimeoutMs,
  enabled,
  children,
}: {
  config: ClientConfig;
  /** Scope of read watermarks (workspace and user): switching resets them. */
  scope: string;
  /** The open topic never hints new messages. */
  currentTopicId: string | null;
  /** Half-open connection watchdog, sharing the heartbeat period the instance sends. */
  stallTimeoutMs: number | null;
  /** The topic page already streams events, so no extra connection is opened. */
  enabled: boolean;
  children: ReactNode;
}) {
  const [store, setStore] = useState<Store>(() => ({ seen: readSeen(scope), watermarks: {} }));
  // Other pages have no event stream, so open one here.
  const stream = useEventStream(config, enabled && Boolean(config.workspaceId && config.token), { stallTimeoutMs });
  const cursorRef = useRef(0);
  const scopeRef = useRef(scope);

  // A workspace or user switch resets read watermarks and voids the old list.
  useEffect(() => {
    if (scopeRef.current === scope) return;
    scopeRef.current = scope;
    cursorRef.current = 0;
    setStore({ seen: readSeen(scope), watermarks: {} });
  }, [scope]);

  // Persist read watermarks so a refresh remembers where you were.
  useEffect(() => {
    writeSeen(scope, store.seen);
  }, [scope, store.seen]);

  const observe = useCallback((topics: readonly Topic[]) => {
    if (topics.length === 0) return;
    setStore((current) => {
      let seen = current.seen;
      let watermarks = current.watermarks;
      let changed = false;
      for (const topic of topics) {
        if (watermarks[topic.id] !== topic.watermark) {
          if (watermarks === current.watermarks) watermarks = { ...watermarks };
          watermarks[topic.id] = topic.watermark;
          changed = true;
        }
        if (seen[topic.id] === undefined) {
          if (seen === current.seen) seen = { ...seen };
          seen[topic.id] = topic.watermark;
          changed = true;
        }
      }
      return changed ? { seen, watermarks } : current;
    });
  }, []);

  const markRead = useCallback((topicId: string, watermark: number) => {
    setStore((current) => {
      const seen = current.seen[topicId];
      if (seen !== undefined && watermark <= seen) return current;
      if (seen === undefined && watermark <= 0) return current;
      return { ...current, seen: { ...current.seen, [topicId]: watermark } };
    });
  }, []);

  const reload = useCallback(async () => {
    if (!enabled || !config.workspaceId || !config.token) return;
    try {
      const page = await listTopics(config, { limit: TOPIC_PAGE_SIZE });
      observe(page.items);
    } catch {
      // The badge is a hint: if unreadable, show nothing and leave the page alone.
    }
  }, [enabled, config.baseUrl, config.workspaceId, config.token, observe]);

  useEffect(() => {
    void reload();
  }, [reload]);

  // Refetch watermarks on topic events, debounced to merge bursts.
  const { events, cursor } = stream;
  useEffect(() => {
    if (!enabled || cursor <= cursorRef.current) return;
    cursorRef.current = cursor;
    if (!events.some((event) => event.subject?.topic_id)) return;
    const timer = window.setTimeout(() => void reload(), 600);
    return () => window.clearTimeout(timer);
  }, [events, cursor, enabled, reload]);

  const value = useMemo<UnreadValue>(() => {
    const unread = new Set<string>();
    for (const [topicId, watermark] of Object.entries(store.watermarks)) {
      if (topicId === currentTopicId) continue;
      const seen = store.seen[topicId];
      if (seen !== undefined && watermark > seen) unread.add(topicId);
    }
    return {
      unread,
      count: unread.size,
      isUnread: (topicId: string, watermark?: number) => {
        if (topicId === currentTopicId) return false;
        if (watermark === undefined) return unread.has(topicId);
        const seen = store.seen[topicId];
        return seen !== undefined && watermark > seen;
      },
      markRead,
      observe,
    };
  }, [store, currentTopicId, markRead, observe]);

  return <UnreadContext.Provider value={value}>{children}</UnreadContext.Provider>;
}

/** Without a provider (standalone lists, tests) it neither hints nor throws. */
export function useUnread(): UnreadValue {
  return useContext(UnreadContext);
}

function storageKey(scope: string): string {
  return `${STORAGE_PREFIX}.${scope}`;
}

function readSeen(scope: string): Record<string, number> {
  try {
    const raw = window.localStorage.getItem(storageKey(scope));
    if (!raw) return {};
    const parsed = JSON.parse(raw) as { seen?: Record<string, unknown> };
    const seen: Record<string, number> = {};
    for (const [topicId, value] of Object.entries(parsed.seen ?? {})) {
      if (typeof value === "number" && Number.isFinite(value) && value > 0) seen[topicId] = value;
    }
    return seen;
  } catch {
    return {};
  }
}

function writeSeen(scope: string, seen: Record<string, number>) {
  try {
    window.localStorage.setItem(storageKey(scope), JSON.stringify({ seen }));
  } catch {
    /* Private mode: hints live only for this session */
  }
}
