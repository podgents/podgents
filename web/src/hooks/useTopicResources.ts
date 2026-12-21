import type { ClientConfig } from "@/lib/api";
import { listTopicResources, type TopicResource } from "@/lib/conversation";
import { isCatalogReady, useScopedFetch } from "./useAsyncResource";

export interface TopicResourcesState { items: TopicResource[]; loading: boolean; failed: boolean; settled: boolean; reload: () => void; }

/** Loads aggregated files and links produced inside a topic. */
export function useTopicResources(config: ClientConfig, topicId: string | null, refreshKey?: string): TopicResourcesState {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const s = useScopedFetch<TopicResource[]>(scope, isCatalogReady(config) && Boolean(topicId), (sig) => listTopicResources(config, topicId!, sig), { minVisible: true, resetOnDisable: true, refreshKey });
  return { items: s.data ?? [], loading: s.loading, failed: s.failed, settled: s.settled, reload: s.reload };
}
