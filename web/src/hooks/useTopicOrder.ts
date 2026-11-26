import { useCallback, useEffect, useState } from "react";

import { EMPTY_TOPIC_ORDER, type TopicGroupKey, type TopicRailOrder } from "@/lib/topicRail";

/** Manual order lives in this browser, like read watermarks: it is a per-person preference, not workspace data. */
const STORAGE_PREFIX = "podgents.topicOrder";

function read(key: string): TopicRailOrder {
  try {
    const raw = window.localStorage.getItem(key);
    if (!raw) return EMPTY_TOPIC_ORDER;
    const parsed = JSON.parse(raw) as Partial<TopicRailOrder>;
    const list = (value: unknown) => (Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : []);
    return {
      pinned: list(parsed.pinned),
      active: list(parsed.active),
      earlier: list(parsed.earlier),
      savedAt: typeof parsed.savedAt === "number" ? parsed.savedAt : 0,
    };
  } catch {
    return EMPTY_TOPIC_ORDER;
  }
}

/**
 * Reads and writes the manual topic order for one person in one workspace.
 *
 * `savedAt` stamps every write, so rows that are quiet since then follow the order while
 * later replies still lift their topic to the top.
 */
export function useTopicOrder(scope: string) {
  const key = `${STORAGE_PREFIX}:${scope}`;
  const [order, setOrder] = useState<TopicRailOrder>(() => read(key));
  const [scopedKey, setScopedKey] = useState(key);
  if (scopedKey !== key) {
    setScopedKey(key);
    setOrder(read(key));
  }

  useEffect(() => {
    try {
      window.localStorage.setItem(key, JSON.stringify(order));
    } catch {
      // Storage can be unavailable in private windows; the order then lasts for this session only.
    }
  }, [key, order]);

  const saveGroup = useCallback((group: TopicGroupKey, ids: string[]) => {
    setOrder((current) => ({ ...current, [group]: ids, savedAt: Date.now() }));
  }, []);

  const reset = useCallback(() => setOrder(EMPTY_TOPIC_ORDER), []);

  return { order, saveGroup, reset, reordered: order.savedAt > 0 };
}
