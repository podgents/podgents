import { useCallback, useEffect, useLayoutEffect, useMemo, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listMessageLocations, listMessages, type Message, type MessageLocation } from "@/lib/conversation";
import { isCatalogReady, useEventRefresh, useScopedFetch, type BotStreamSource } from "./useAsyncResource";

const RADIUS = 12;

async function findLocations(config: ClientConfig, topicId: string, query: string, signal: AbortSignal) {
  const hits: MessageLocation[] = [];
  let afterSequence = 0;
  while (!signal.aborted) {
    const page = await listMessageLocations(config, topicId, query, afterSequence, signal);
    for (const { id, sequence } of page.items) hits.push({ id, sequence });
    if (!page.has_more || page.after_sequence <= afterSequence) break;
    afterSequence = page.after_sequence;
  }
  return hits;
}

// Individual interaction updates can insert isolated messages outside the scanned window.
function coversContext(live: Message[], topicId: string | null, hit: MessageLocation, watermark: number) {
  const start = live[0]?.sequence;
  if (!start || start > Math.max(1, hit.sequence - RADIUS) ||
    start + live.length - 1 < Math.min(watermark, hit.sequence + RADIUS)) return false;
  return live[hit.sequence - start]?.id === hit.id && live.every((message, i) =>
    message.topic_id === topicId && !message.withdrawn_at && message.sequence === start + i);
}

export interface SearchView {
  term: string;
  ids: ReadonlySet<string>;
  currentId?: string;
}

export interface SearchNavigation {
  position: number;
  count: number;
  loading: boolean;
  failed: boolean;
  move: (step: number) => void;
  retry: () => void;
}

/** Search pages and context windows never participate in live message synchronization. */
export function useTopicMessageSearch(config: ClientConfig, topicId: string | null, query: string,
  stream: BotStreamSource, live: Message[], watermark = Infinity) {
  const term = query.trim();
  const enabled = Boolean(term && topicId && isCatalogReady(config));
  const [revision, setRevision] = useState(0);
  const invalidate = useCallback(() => setRevision((v) => v + 1), []);
  const key = JSON.stringify([config.baseUrl, config.workspaceId, config.token, topicId, term]);
  const scope = `${key}:${revision}`;
  const [ready, setReady] = useState("");
  const [selected, setSelected] = useState<{ key: string; sequence: number; center: number } | null>(null);

  useEffect(() => {
    setSelected(null);
    if (!enabled) return;
    const timer = window.setTimeout(() => setReady(key), 220);
    return () => { window.clearTimeout(timer); setReady(""); };
  }, [key, enabled]);

  useEventRefresh(stream, enabled, (event) => event.type === "message.withdrawn" &&
    event.subject?.topic_id === topicId && event.workspace_id === config.workspaceId, invalidate, { scopeKey: key });

  const locations = useScopedFetch(scope, enabled && ready === key,
    (signal) => findLocations(config, topicId!, term, signal), { resetOnDisable: true });
  const hits = locations.data;
  const ids = useMemo(() => new Set(hits?.map((hit) => hit.id)), [hits]);
  const index = useMemo(() => {
    if (!hits || selected?.key !== key) return 0;
    const i = hits.findIndex((hit) => hit.sequence >= selected.sequence);
    return i < 0 ? 0 : i;
  }, [hits, selected, key]);
  const current = hits?.[index];
  const sequence = current?.sequence ?? 0;
  const center = selected?.key === key && selected.sequence === sequence ? selected.center : sequence;
  const needWindow = useMemo(() => Boolean(current && !coversContext(live, topicId, current, watermark)),
    [live, topicId, current, watermark]);

  // Keep the previous window on screen while navigating within this search.
  const context = useScopedFetch(scope, needWindow, async (signal) => {
    const page = await listMessages(config, topicId!, {
      afterSequence: Math.max(0, center - RADIUS - 1), toSequence: center + RADIUS, limit: RADIUS * 2 + 1,
    }, signal);
    return { center, items: page.items.filter((item) => item.topic_id === topicId && !item.withdrawn_at) };
  }, { refreshKey: String(center), resetOnDisable: true });
  const windowReady = context.data?.center === center;
  // Both successful submissions and interaction events deliver receipts through the live list.
  // Keep them in the loaded window even if a later live refresh evicts the source message.
  useLayoutEffect(() => {
    if (!needWindow || !windowReady || context.loading || !context.data) return;
    const updates = new Map(live.filter((m) => m.topic_id === topicId && !m.withdrawn_at && m.interactions?.length)
      .map((m) => [m.id, m.interactions!]));
    if (!updates.size) return;
    let changed = false;
    const items = context.data.items.map((item) => {
      const saved = item.interactions ?? [];
      const added = updates.get(item.id)?.filter((receipt) => !saved.some((v) => v.block_id === receipt.block_id));
      if (!added?.length) return item;
      changed = true;
      return { ...item, interactions: [...saved, ...added] };
    });
    if (changed) context.setData({ center, items });
  }, [needWindow, windowReady, context.loading, context.data, context.setData, live, topicId, center]);

  const move = useCallback((step: number) => {
    if (!hits?.length) return;
    const next = hits[(index + step + hits.length) % hits.length]!;
    // Reuse nearby hits while keeping context on both sides of the selection.
    const nearby = windowReady && Math.abs(next.sequence - center) <= RADIUS / 2;
    setSelected({ key, sequence: next.sequence, center: nearby ? center : next.sequence });
  }, [hits, index, key, center, windowReady]);

  // A withdrawal can commit between the index and context reads, even before SSE arrives.
  const missing = needWindow && windowReady && !context.data?.items.some((m) => m.id === current?.id);
  useEffect(() => {
    if (missing) locations.setData((prev) => prev?.filter((hit) => hit.id !== current?.id) ?? null);
  }, [missing, current?.id, locations.setData]);

  const failed = locations.failed || (needWindow && context.failed);
  const loading = enabled && !failed && (!hits || (needWindow && !windowReady));
  const view = useMemo<SearchView | undefined>(() => enabled ? {
    term, ids, currentId: !loading && !failed && !missing ? current?.id : undefined,
  } : undefined, [enabled, term, ids, loading, failed, missing, current?.id]);
  const navigation = useMemo<SearchNavigation>(() => ({
    position: current ? index + 1 : 0, count: hits?.length ?? 0, loading, failed, move, retry: invalidate,
  }), [current, index, hits, loading, failed, move, invalidate]);
  const messages = needWindow && !missing && !failed && context.data ? context.data.items : live;
  return { view, navigation, invalidate, messages };
}
