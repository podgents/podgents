import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { lsGet, lsSet, useEventRefresh } from "@/hooks/useAsyncResource";
import { useEventStream } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { listTopics, type Topic } from "@/lib/conversation";

interface UnreadValue { unread: ReadonlySet<string>; count: number; isUnread: (id: string, wm?: number) => boolean; markRead: (id: string, wm: number) => void; observe: (topics: readonly Topic[]) => void; }
interface Store { seen: Record<string, number>; watermarks: Record<string, number>; }
const IDLE: UnreadValue = { unread: new Set(), count: 0, isUnread: () => false, markRead: () => undefined, observe: () => undefined };
const Ctx = createContext<UnreadValue>(IDLE);

function readSeen(scope: string): Record<string, number> {
  try {
    const raw = lsGet(`podgents.topicRead.${scope}`);
    if (!raw) return {};
    const out: Record<string, number> = {};
    for (const [k, v] of Object.entries((JSON.parse(raw) as { seen?: Record<string, unknown> }).seen ?? {})) if (typeof v === "number" && Number.isFinite(v) && v > 0) out[k] = v;
    return out;
  } catch { return {}; }
}

/** Tracks per-topic unread hints by comparing server watermarks with local read watermarks. */
export function UnreadProvider({ config, scope, currentTopicId, stallTimeoutMs, enabled, children }: { config: ClientConfig; scope: string; currentTopicId: string | null; stallTimeoutMs: number | null; enabled: boolean; children: ReactNode }) {
  const [store, setStore] = useState<Store>(() => ({ seen: readSeen(scope), watermarks: {} }));
  const stream = useEventStream(config, enabled && Boolean(config.workspaceId && config.token), { stallTimeoutMs });
  const scopeRef = useRef(scope);

  useEffect(() => { if (scopeRef.current !== scope) { scopeRef.current = scope; setStore({ seen: readSeen(scope), watermarks: {} }); } }, [scope]);
  useEffect(() => { lsSet(`podgents.topicRead.${scope}`, JSON.stringify({ seen: store.seen })); }, [scope, store.seen]);

  const observe = useCallback((topics: readonly Topic[]) => {
    if (!topics.length) return;
    setStore((cur) => {
      let seen = cur.seen, watermarks = cur.watermarks, changed = false;
      for (const t of topics) {
        if (watermarks[t.id] !== t.watermark) { if (watermarks === cur.watermarks) watermarks = { ...watermarks }; watermarks[t.id] = t.watermark; changed = true; }
        if (seen[t.id] === undefined) { if (seen === cur.seen) seen = { ...seen }; seen[t.id] = t.watermark; changed = true; }
      }
      return changed ? { seen, watermarks } : cur;
    });
  }, []);

  const markRead = useCallback((id: string, wm: number) => {
    setStore((cur) => {
      const s = cur.seen[id];
      return (s !== undefined && wm <= s) || (s === undefined && wm <= 0) ? cur : { ...cur, seen: { ...cur.seen, [id]: wm } };
    });
  }, []);

  const reload = useCallback(async () => {
    if (!enabled || !config.workspaceId || !config.token) return;
    try { observe((await listTopics(config, { limit: 50 })).items); } catch { /* Non-blocking hint */ }
  }, [enabled, config.baseUrl, config.workspaceId, config.token, observe]);

  useEffect(() => { void reload(); }, [reload]);
  useEventRefresh(stream, enabled, (e) => Boolean(e.subject?.topic_id), () => void reload(), { debounceMs: 600, scopeKey: scope });

  const value = useMemo<UnreadValue>(() => {
    const unread = new Set<string>();
    for (const [id, wm] of Object.entries(store.watermarks)) if (id !== currentTopicId && store.seen[id] !== undefined && wm > store.seen[id]!) unread.add(id);
    return { unread, count: unread.size, isUnread: (id, wm) => id !== currentTopicId && (wm === undefined ? unread.has(id) : store.seen[id] !== undefined && wm > store.seen[id]!), markRead, observe };
  }, [store, currentTopicId, markRead, observe]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useUnread = (): UnreadValue => useContext(Ctx);
