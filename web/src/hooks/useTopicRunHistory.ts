import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listTopicRuns, type Run } from "@/lib/conversation";

const PAGE_SIZE = 30;

export interface TopicRunHistory {
  runs: Run[];
  hasMore: boolean;
  loading: boolean;
  failed: boolean;
  loadMore: () => Promise<void>;
}

function mergeRuns(current: Run[], incoming: Run[]): Run[] {
  const items = new Map(current.map((run) => [run.id, run]));
  for (const run of incoming) items.set(run.id, run);
  // RFC3339 fractional seconds may omit trailing zeros; pad before comparing to preserve server-side order.
  const timestamp = (run: Run) => run.created_at.replace(/(?:\.(\d+))?Z$/, (_match, fraction: string | undefined) => `.${(fraction ?? "").padEnd(9, "0")}Z`);
  return [...items.values()].sort((a, b) => timestamp(b).localeCompare(timestamp(a)) || b.id.localeCompare(a.id));
}

/** Recent runs update live with the conversation; older records page by stable run ID and are not overwritten by refreshes. */
export function useTopicRunHistory(config: ClientConfig, topicId: string | null, recentRuns: Run[]): TopicRunHistory {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const [history, setHistory] = useState<{ scope: string; runs: Run[]; cursor?: string; hasMore: boolean }>({ scope, runs: [], hasMore: false });
  const [pendingScope, setPendingScope] = useState<string | null>(null);
  const [failureScope, setFailureScope] = useState<string | null>(null);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const requestRef = useRef<AbortController | null>(null);

  useEffect(() => {
    requestRef.current?.abort();
    requestRef.current = null;
    setPendingScope(null);
    setFailureScope(null);
    setHistory({ scope, runs: [], hasMore: false });
    return () => { requestRef.current?.abort(); requestRef.current = null; };
  }, [scope]);

  // Keep late snapshots from the previous topic out of the current history.
  const recent = useMemo(() => recentRuns.filter((run) => run.topic_id === topicId), [recentRuns, topicId]);
  useEffect(() => {
    if (recent.length === 0) return;
    setHistory((current) => {
      const cached = current.scope === scope ? current.runs : [];
      // More than a page was added while disconnected: page older records from the new window without skipping the gap.
      const gap = cached.length > 0 && recent.length >= PAGE_SIZE && !recent.some((run) => cached.some((item) => item.id === run.id));
      return { ...current, scope, runs: mergeRuns(cached, recent), ...(gap ? { cursor: undefined, hasMore: true } : {}) };
    });
  }, [scope, recent]);
  const runs = useMemo(() => mergeRuns(history.scope === scope ? history.runs : [], recent), [history, scope, recent]);
  const cursor = history.scope === scope ? history.cursor : undefined;
  const hasMore = cursor ? history.hasMore : recent.length >= PAGE_SIZE;

  const loadMore = useCallback(async () => {
    if (!topicId || !config.workspaceId || !config.token || requestRef.current || !hasMore) return;
    const before = cursor ?? recent.at(-1)?.id;
    if (!before) return;
    const controller = new AbortController();
    requestRef.current = controller;
    setPendingScope(scope);
    setFailureScope(null);
    try {
      const page = await listTopicRuns(config, topicId, PAGE_SIZE, controller.signal, before);
      if (controller.signal.aborted || scopeRef.current !== scope) return;
      setHistory((current) => ({
        scope,
        runs: mergeRuns(current.scope === scope ? current.runs : [], page),
        cursor: page.at(-1)?.id ?? before,
        hasMore: page.length >= PAGE_SIZE,
      }));
    } catch {
      if (!controller.signal.aborted && scopeRef.current === scope) setFailureScope(scope);
    } finally {
      if (requestRef.current === controller) requestRef.current = null;
      if (scopeRef.current === scope) setPendingScope(null);
    }
  }, [config, topicId, scope, cursor, recent, hasMore]);

  return { runs, hasMore, loading: pendingScope === scope, failed: failureScope === scope, loadMore };
}
