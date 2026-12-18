import { useCallback, useRef } from "react";
import type { ClientConfig } from "@/lib/api";
import { listTopicDecisions, type TopicDecision } from "@/lib/conversation";
import { isCatalogReady, useScopedFetch } from "./useAsyncResource";

export interface TopicDecisionsState { items: TopicDecision[]; loading: boolean; failed: boolean; settled: boolean; reload: () => void; upsert: (d: TopicDecision, expectedScope?: string) => void; remove: (id: string, expectedScope?: string) => void; scope: string; }
const sortDec = (xs: TopicDecision[]) => [...xs].sort((a, b) => new Date(b.decided_at).getTime() - new Date(a.decided_at).getTime() || new Date(b.created_at).getTime() - new Date(a.created_at).getTime() || b.id.localeCompare(a.id));

export function useTopicDecisions(config: ClientConfig, topicId: string | null): TopicDecisionsState {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`, scopeRef = useRef(scope); scopeRef.current = scope;
  const s = useScopedFetch<TopicDecision[]>(scope, isCatalogReady(config) && Boolean(topicId), async (sig) => sortDec(await listTopicDecisions(config, topicId!, {}, sig)), { minVisible: true, resetOnDisable: true });
  const upsert = useCallback((d: TopicDecision, exp?: string) => {
    const a = scopeRef.current;
    if ((!exp || exp === a) && `${config.baseUrl}|${d.workspace_id}|${config.token}|${d.topic_id}` === a) s.setData((c) => sortDec([...(c ?? []).filter((x) => x.id !== d.id), d]));
  }, [config.baseUrl, config.token, s.setData]);
  const remove = useCallback((id: string, exp?: string) => { if (!exp || exp === scopeRef.current) s.setData((c) => (c ? c.filter((x) => x.id !== id) : c)); }, [s.setData]);
  return { items: s.data ?? [], loading: s.loading, failed: s.failed, settled: s.settled, reload: s.reload, upsert, remove, scope };
}
