import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { lsGet, lsSet, useEventRefresh } from "@/hooks/useAsyncResource";
import { useEventStream } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { listTopics, type Topic } from "@/lib/conversation";

export interface UnreadValue {
  unread: ReadonlySet<string>;
  count: number;
  getReadWatermark: (id: string) => number | undefined;
  isUnread: (id: string, wm?: number) => boolean;
  markRead: (id: string, wm: number) => void;
  observe: (topics: readonly Topic[]) => void;
}
interface Store { scope: string; seen: Record<string, number>; watermarks: Record<string, number>; }
const IDLE: UnreadValue = {
  unread: new Set(),
  count: 0,
  getReadWatermark: () => undefined,
  isUnread: () => false,
  markRead: () => undefined,
  observe: () => undefined,
};
const Ctx = createContext<UnreadValue>(IDLE);

function readSeen(scope: string): Record<string, number> {
  try {
    const raw = lsGet(`podgents.topicRead.${scope}`);
    if (!raw) return {};
    const out: Record<string, number> = {};
    for (const [k, v] of Object.entries((JSON.parse(raw) as { seen?: Record<string, unknown> }).seen ?? {})) {
      if (typeof v === "number" && Number.isFinite(v) && v >= 0) out[k] = v;
    }
    return out;
  } catch { return {}; }
}

/** Tracks per-topic unread hints by comparing server watermarks with local read watermarks. */
export function UnreadProvider({ config, scope, stallTimeoutMs, enabled, children }: { config: ClientConfig; scope: string; stallTimeoutMs: number | null; enabled: boolean; children: ReactNode }) {
  const [store, setStore] = useState<Store>(() => ({ scope, seen: readSeen(scope), watermarks: {} }));
  const stream = useEventStream(config, enabled && Boolean(config.workspaceId && config.token), { stallTimeoutMs });
  const activeSeen = useMemo(() => (store.scope === scope ? store.seen : readSeen(scope)), [store.scope, store.seen, scope]);
  const activeSeenRef = useRef(activeSeen);
  activeSeenRef.current = activeSeen;

  useEffect(() => {
    setStore((cur) => (cur.scope === scope ? cur : { scope, seen: readSeen(scope), watermarks: {} }));
  }, [scope]);

  useEffect(() => {
    if (store.scope !== scope) return;
    lsSet(`podgents.topicRead.${scope}`, JSON.stringify({ seen: store.seen }));
  }, [scope, store.scope, store.seen]);

  const observe = useCallback((topics: readonly Topic[]) => {
    if (!topics.length) return;
    setStore((cur) => {
      let seen = cur.seen, watermarks = cur.watermarks, changed = false;
      for (const t of topics) {
        const prevWm = watermarks[t.id];
        if (prevWm === undefined || t.watermark > prevWm) {
          if (watermarks === cur.watermarks) watermarks = { ...watermarks };
          watermarks[t.id] = t.watermark;
          changed = true;
        }
        if (seen[t.id] === undefined) {
          if (seen === cur.seen) seen = { ...seen };
          seen[t.id] = t.watermark;
          changed = true;
        }
      }
      return changed ? { ...cur, seen, watermarks } : cur;
    });
  }, []);

  const getReadWatermark = useCallback((id: string) => activeSeenRef.current[id], []);

  const markRead = useCallback((id: string, wm: number) => {
    if (!Number.isFinite(wm) || wm < 0) return;
    setStore((cur) => {
      const s = cur.seen[id];
      if (s !== undefined && wm <= s) return cur;
      const watermarks = cur.watermarks[id] !== undefined && wm > cur.watermarks[id]!
        ? { ...cur.watermarks, [id]: wm }
        : cur.watermarks;
      return { ...cur, seen: { ...cur.seen, [id]: wm }, watermarks };
    });
  }, []);

  const reload = useCallback(async () => {
    if (!enabled || !config.workspaceId || !config.token) return;
    try { observe((await listTopics(config, { limit: 50 })).items); } catch { /* Non-blocking hint */ }
  }, [enabled, config.baseUrl, config.workspaceId, config.token, observe]);

  useEffect(() => { void reload(); }, [reload]);
  useEventRefresh(stream, enabled, (e) => Boolean(e.subject?.topic_id), () => void reload(), { debounceMs: 600, scopeKey: scope });

  const value = useMemo<UnreadValue>(() => {
    const activeWatermarks = store.scope === scope ? store.watermarks : {};
    const unread = new Set<string>();
    for (const [id, wm] of Object.entries(activeWatermarks)) {
      if (activeSeen[id] !== undefined && wm > activeSeen[id]!) unread.add(id);
    }
    return {
      unread,
      count: unread.size,
      getReadWatermark,
      isUnread: (id, wm) => (wm === undefined ? unread.has(id) : activeSeen[id] !== undefined && wm > activeSeen[id]!),
      markRead,
      observe,
    };
  }, [store.scope, store.watermarks, scope, activeSeen, getReadWatermark, markRead, observe]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useUnread = (): UnreadValue => useContext(Ctx);
