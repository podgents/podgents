import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listTopicRuns, type Run } from "@/lib/conversation";

const PAGE = 30;
export interface TopicRunHistory { runs: Run[]; hasMore: boolean; loading: boolean; failed: boolean; loadMore: () => Promise<void>; }
const tsPad = (r: Run) => r.created_at.replace(/(?:\.(\d+))?Z$/, (_, f: string | undefined) => `.${(f ?? "").padEnd(9, "0")}Z`);
const mergeRuns = (a: Run[], b: Run[]) => [...new Map([...a, ...b].map((r) => [r.id, r])).values()].sort((x, y) => tsPad(y).localeCompare(tsPad(x)) || y.id.localeCompare(x.id));

export function useTopicRunHistory(config: ClientConfig, topicId: string | null, recentRuns: Run[]): TopicRunHistory {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const [st, setSt] = useState<{ scope: string; runs: Run[]; cursor?: string; hasMore: boolean; pending: string | null; failed: string | null }>({ scope, runs: [], hasMore: false, pending: null, failed: null });
  const rt = useRef({ scope, req: null as AbortController | null }); rt.current.scope = scope;
  useEffect(() => { rt.current.req?.abort(); rt.current.req = null; setSt({ scope, runs: [], hasMore: false, pending: null, failed: null }); return () => { rt.current.req?.abort(); rt.current.req = null; }; }, [scope]);

  const recent = useMemo(() => recentRuns.filter((r) => r.topic_id === topicId), [recentRuns, topicId]);
  useEffect(() => {
    if (!recent.length) return;
    setSt((cur) => {
      const cached = cur.scope === scope ? cur.runs : [];
      const gap = cached.length > 0 && recent.length >= PAGE && !recent.some((r) => cached.some((i) => i.id === r.id));
      return { ...cur, scope, runs: mergeRuns(cached, recent), ...(gap ? { cursor: undefined, hasMore: true } : {}) };
    });
  }, [scope, recent]);

  const runs = useMemo(() => mergeRuns(st.scope === scope ? st.runs : [], recent), [st, scope, recent]);
  const cursor = st.scope === scope ? st.cursor : undefined, hasMore = cursor ? st.hasMore : recent.length >= PAGE;
  const loadMore = useCallback(async () => {
    const before = cursor ?? recent.at(-1)?.id;
    if (!topicId || !config.workspaceId || !config.token || rt.current.req || !hasMore || !before) return;
    const ctrl = new AbortController(); rt.current.req = ctrl; setSt((p) => ({ ...p, pending: scope, failed: null }));
    try {
      const page = await listTopicRuns(config, topicId, PAGE, ctrl.signal, before);
      if (!ctrl.signal.aborted && rt.current.scope === scope) setSt((p) => ({ ...p, scope, runs: mergeRuns(p.scope === scope ? p.runs : [], page), cursor: page.at(-1)?.id ?? before, hasMore: page.length >= PAGE }));
    } catch { if (!ctrl.signal.aborted && rt.current.scope === scope) setSt((p) => ({ ...p, failed: scope })); }
    finally { if (rt.current.req === ctrl) rt.current.req = null; if (rt.current.scope === scope) setSt((p) => ({ ...p, pending: null })); }
  }, [config, topicId, scope, cursor, recent, hasMore]);

  return { runs, hasMore, loading: st.pending === scope, failed: st.failed === scope, loadMore };
}
