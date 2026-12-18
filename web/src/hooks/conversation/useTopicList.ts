import { useCallback, useEffect, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { listTopics, type Topic } from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import type { EventEnvelope } from "@contracts/event-envelope";
import { useMinimumVisible } from "../useMinimumVisible";
import { isReady, toFailure, TOPIC_PAGE_SIZE } from "./helpers";

interface TopicListState {
  topics: Topic[];
  loading: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  loadingMore: boolean;
  reload: () => Promise<void>;
  loadMore: () => Promise<void>;
  /** Remove a topic locally: it no longer belongs to the list after archiving; don't wait for the next full refresh. */
  remove: (id: string) => void;
}

/** Server-side list scope the rail can narrow: the running filter changes which rows the first page contains. */
export interface TopicListOptions {
  /** Only topics with an agent executing right now; queued and waiting runs are not included. */
  running?: boolean;
}

/**
 * Topic list: root topics, refreshed on events (new messages in other topics also update summaries).
 * The list is display-only; visibility and membership still come from the control plane scoped to the caller.
 */
export function useTopicList(
  config: ClientConfig,
  events: readonly EventEnvelope[],
  streamCursor: number,
  options: TopicListOptions = {},
): TopicListState {
  const running = options.running ?? false;
  const [topics, setTopics] = useState<Topic[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  /** Observer callbacks can arrive before the state above commits; the ref keeps one request in flight. */
  const loadingMoreRef = useRef(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const nextCursorRef = useRef<string | null>(null);
  const cursorRef = useRef(0);
  /** Number of loaded pages; refresh merges summaries without resetting the next-page cursor back to page two. */
  const loadedPagesRef = useRef(1);
  /** List scope (workspace, credentials and the running filter); cursor and page count reset when it changes. */
  const scopeRef = useRef("");
  /** Latest request; a response that arrives after a newer reload must not touch the list. */
  const requestRef = useRef(0);

  /** Load the first page; event refreshes also use this, merging summaries with already-loaded pages instead of dropping later pages. */
  const reload = useCallback(async () => {
    if (!isReady(config)) return;
    const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${running ? "running" : "all"}`;
    if (scopeRef.current !== scope) {
      scopeRef.current = scope;
      loadedPagesRef.current = 1;
      nextCursorRef.current = null;
      setTopics([]);
      setHasMore(false);
    }
    const request = ++requestRef.current;
    setLoading(true);
    try {
      const page = await listTopics(config, { limit: TOPIC_PAGE_SIZE, running: running || undefined });
      if (request !== requestRef.current) return;
      if (running) {
        // The running view is a live snapshot: replacing is safer than merging rows whose run just ended.
        loadedPagesRef.current = 1;
        nextCursorRef.current = page.next_cursor ?? null;
        setHasMore(page.has_more);
        setTopics(page.items);
      } else {
        // Accept the first-page cursor only while still on page one; keep the deeper cursor
        // after loading another page, or the next request would restart from page two.
        if (loadedPagesRef.current <= 1) {
          nextCursorRef.current = page.next_cursor ?? null;
          setHasMore(page.has_more);
        }
        setTopics((current) => {
          if (current.length === 0) return page.items;
          const seen = new Set(page.items.map((item) => item.id));
          return [...page.items, ...current.filter((item) => !seen.has(item.id))];
        });
      }
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(toFailure(error));
    } finally {
      if (request === requestRef.current) setLoading(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, running]);

  /** Next topic page: consumes the server's next_cursor instead of computing offsets locally. */
  const loadMore = useCallback(async () => {
    const cursor = nextCursorRef.current;
    if (!isReady(config) || !cursor || loadingMoreRef.current) return;
    const request = requestRef.current;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    try {
      const page = await listTopics(config, { limit: TOPIC_PAGE_SIZE, cursor, running: running || undefined });
      if (request !== requestRef.current) return;
      loadedPagesRef.current += 1;
      nextCursorRef.current = page.next_cursor ?? null;
      setHasMore(page.has_more);
      setTopics((current) => {
        const seen = new Set(current.map((item) => item.id));
        return [...current, ...page.items.filter((item) => !seen.has(item.id))];
      });
      setFailure(null);
    } catch (error) {
      if (request !== requestRef.current) return;
      setFailure(toFailure(error));
    } finally {
      loadingMoreRef.current = false;
      setLoadingMore(false);
    }
  }, [config.baseUrl, config.workspaceId, config.token, running]);

  useEffect(() => {
    void reload();
  }, [reload]);

  // Refresh summaries on new topic events; debounce bursts.
  useEffect(() => {
    if (streamCursor <= cursorRef.current) return;
    cursorRef.current = streamCursor;
    if (!events.some((event) => event.subject?.topic_id)) return;
    const timer = window.setTimeout(() => void reload(), 600);
    return () => window.clearTimeout(timer);
  }, [events, streamCursor, reload]);

  // Minimum display time for skeletons/inline spinners.
  const loadingVisible = useMinimumVisible(loading);
  const loadingMoreVisible = useMinimumVisible(loadingMore);
  // A page refreshed after archiving omits the topic, but merging keeps the copy from older pages; remove it explicitly so archived rows don't linger.
  const remove = useCallback((id: string) => {
    setTopics((current) => current.filter((item) => item.id !== id));
  }, []);
  return { topics, loading: loadingVisible, failure, hasMore, loadingMore: loadingMoreVisible, reload, loadMore, remove };
}
