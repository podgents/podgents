import { useCallback, useEffect, useRef, useState } from "react";

import type { PageMeta } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { MIN_ACTION_MS, useMinimumVisible } from "./useMinimumVisible";

interface PagedListState<T> {
  items: T[];
  loading: boolean;
  loadingMore: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  /** Collection totals from the first page; empty when the endpoint does not declare them. */
  counts: Record<string, number>;
  reload: () => void;
  loadMore: () => void;
}

interface PageShape<T> {
  data: T[];
  page: PageMeta;
}

const WINDOW = 50;

/**
 * Shared paged list.
 *
 * - Requests a window with `limit=50` and reads `X-PodGents-Has-More` / `X-PodGents-Next-Cursor`;
 * - When the endpoint has no paging headers yet (no `Has-More`), falls back to a full read
 *   without `limit`; never truncates a collection without a "has more" signal to 50 items;
 * - Next-page requests only consume the cursor sent by the server and never compute positions themselves.
 */
export function usePagedList<T>(
  key: string,
  load: (window: { limit?: number; cursor?: string }, signal?: AbortSignal) => Promise<PageShape<T>>,
  enabled = true,
): PagedListState<T> {
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [loadingMore, setLoadingMore] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [hasMore, setHasMore] = useState(false);
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [tick, setTick] = useState(0);
  const cursorRef = useRef<string | null>(null);
  const generationRef = useRef(0);
  /** In-flight guard for callers that can request the next page in the same frame. */
  const loadingMoreRef = useRef(false);

  const loadRef = useRef(load);
  loadRef.current = load;

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      return;
    }
    const generation = generationRef.current + 1;
    generationRef.current = generation;
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    setCounts({});
    setLoadingMore(false);
    loadingMoreRef.current = false;
    cursorRef.current = null;

    (async () => {
      const first = await loadRef.current({ limit: WINDOW }, controller.signal);
      if (controller.signal.aborted || generation !== generationRef.current) return;
      if (first.page.declared) {
        cursorRef.current = first.page.nextCursor;
        setItems(first.data);
        setHasMore(first.page.hasMore);
        setCounts(first.page.counts ?? {});
      } else {
        // Legacy endpoint: no paging declared, so read everything; don't treat a missing "has more" signal as "only 50 items".
        const full = await loadRef.current({}, controller.signal);
        if (controller.signal.aborted || generation !== generationRef.current) return;
        cursorRef.current = full.page.nextCursor;
        setItems(full.data);
        setHasMore(full.page.hasMore);
        setCounts(full.page.counts ?? {});
      }
      setLoading(false);
    })().catch((error: unknown) => {
      if (controller.signal.aborted || generation !== generationRef.current) return;
      setFailure(error instanceof ApiFailure ? error : null);
      setLoading(false);
    });

    return () => controller.abort();
    // key covers all request inputs; load is kept current via ref.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, tick]);

  const reload = useCallback(() => setTick((value) => value + 1), []);

  const loadMore = useCallback(() => {
    const cursor = cursorRef.current;
    if (!cursor || loadingMoreRef.current) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    const generation = generationRef.current;
    loadRef.current({ limit: WINDOW, cursor })
      .then((page) => {
        if (generation !== generationRef.current) return;
        cursorRef.current = page.page.nextCursor;
        setHasMore(page.page.hasMore);
        setItems((current) => {
          const seen = new Set(current.map((item) => JSON.stringify(item)));
          return [...current, ...page.data.filter((item) => !seen.has(JSON.stringify(item)))];
        });
        setFailure(null);
      })
      .catch((error: unknown) => {
        if (generation !== generationRef.current) return;
        setFailure(error instanceof ApiFailure ? error : null);
      })
      .finally(() => {
        loadingMoreRef.current = false;
        if (generation === generationRef.current) setLoadingMore(false);
      });
  }, []);

  // Minimum display time for the skeleton and next-page spinner.
  const loadingVisible = useMinimumVisible(loading);
  const loadingMoreVisible = useMinimumVisible(loadingMore, MIN_ACTION_MS);
  return { items, loading: loadingVisible, loadingMore: loadingMoreVisible, failure, hasMore, counts, reload, loadMore };
}
