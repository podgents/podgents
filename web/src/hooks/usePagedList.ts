import { useCallback, useEffect, useRef, useState } from "react";
import type { PageMeta } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { MIN_ACTION_MS, useMinimumVisible } from "./useMinimumVisible";

const WINDOW = 50;

/** Cursor-paged list with legacy full-read fallback when paging headers are undeclared. */
export function usePagedList<T>(key: string, load: (w: { limit?: number; cursor?: string }, signal?: AbortSignal) => Promise<{ data: T[]; page: PageMeta }>, enabled = true) {
  const [st, setSt] = useState<{ items: T[]; loading: boolean; loadingMore: boolean; failure: ApiFailure | null; hasMore: boolean; counts: Record<string, number> }>({ items: [], loading: enabled, loadingMore: false, failure: null, hasMore: false, counts: {} });
  const [tick, setTick] = useState(0);
  const rt = useRef({ cursor: null as string | null, gen: 0, loadingMore: false, load }); rt.current.load = load;

  useEffect(() => {
    if (!enabled) { setSt((p) => (p.loading ? { ...p, loading: false } : p)); return; }
    const gen = ++rt.current.gen, ctrl = new AbortController();
    rt.current.loadingMore = false; rt.current.cursor = null;
    setSt((p) => ({ ...p, loading: true, loadingMore: false, failure: null, counts: {} }));
    (async () => {
      const first = await rt.current.load({ limit: WINDOW }, ctrl.signal);
      if (ctrl.signal.aborted || gen !== rt.current.gen) return;
      const res = first.page.declared ? first : await rt.current.load({}, ctrl.signal);
      if (ctrl.signal.aborted || gen !== rt.current.gen) return;
      rt.current.cursor = res.page.nextCursor;
      setSt({ items: res.data, loading: false, loadingMore: false, failure: null, hasMore: res.page.hasMore, counts: res.page.counts ?? {} });
    })().catch((err) => { if (!ctrl.signal.aborted && gen === rt.current.gen) setSt((p) => ({ ...p, loading: false, failure: err instanceof ApiFailure ? err : null })); });
    return () => ctrl.abort();
  }, [key, enabled, tick]);

  const reload = useCallback(() => setTick((v) => v + 1), []);
  const loadMore = useCallback(() => {
    const cursor = rt.current.cursor;
    if (!cursor || rt.current.loadingMore) return;
    rt.current.loadingMore = true; const gen = rt.current.gen;
    setSt((p) => ({ ...p, loadingMore: true }));
    rt.current.load({ limit: WINDOW, cursor }).then(
      (page) => { if (gen !== rt.current.gen) return; rt.current.cursor = page.page.nextCursor; setSt((p) => { const seen = new Set(p.items.map((x) => JSON.stringify(x))); return { ...p, items: [...p.items, ...page.data.filter((x) => !seen.has(JSON.stringify(x)))], hasMore: page.page.hasMore, failure: null }; }); },
      (err) => { if (gen === rt.current.gen) setSt((p) => ({ ...p, failure: err instanceof ApiFailure ? err : null })); },
    ).finally(() => { rt.current.loadingMore = false; if (gen === rt.current.gen) setSt((p) => ({ ...p, loadingMore: false })); });
  }, []);

  return { ...st, loading: useMinimumVisible(st.loading), loadingMore: useMinimumVisible(st.loadingMore, MIN_ACTION_MS), reload, loadMore };
}
