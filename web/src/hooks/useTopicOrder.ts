import { useCallback, useEffect, useState } from "react";
import { EMPTY_TOPIC_ORDER, type TopicGroupKey, type TopicRailOrder } from "@/lib/topicRail";
import { lsGet, lsSet } from "./useAsyncResource";

const asStrings = (v: unknown) => (Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : []);
function readOrder(key: string): TopicRailOrder {
  try {
    const raw = lsGet(key);
    if (!raw) return EMPTY_TOPIC_ORDER;
    const p = JSON.parse(raw) as Partial<TopicRailOrder>;
    return { pinned: asStrings(p.pinned), active: asStrings(p.active), earlier: asStrings(p.earlier), savedAt: typeof p.savedAt === "number" ? p.savedAt : 0 };
  } catch { return EMPTY_TOPIC_ORDER; }
}

/** Persists per-user manual topic rail order in localStorage. */
export function useTopicOrder(scope: string) {
  const key = `podgents.topicOrder:${scope}`;
  const [order, setOrder] = useState<TopicRailOrder>(() => readOrder(key));
  const [scopedKey, setScopedKey] = useState(key);
  if (scopedKey !== key) { setScopedKey(key); setOrder(readOrder(key)); }
  useEffect(() => { lsSet(key, JSON.stringify(order)); }, [key, order]);
  const saveGroup = useCallback((group: TopicGroupKey, ids: string[]) => setOrder((c) => ({ ...c, [group]: ids, savedAt: Date.now() })), []);
  const reset = useCallback(() => setOrder(EMPTY_TOPIC_ORDER), []);
  return { order, saveGroup, reset, reordered: order.savedAt > 0 };
}
