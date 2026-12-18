import { listMembers, type ClientConfig } from "@/lib/api";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

export function useMembers(config: ClientConfig, enabled = true) {
  const s = useScopedFetch(catalogKey(config, "members"), isCatalogReady(config) && enabled, (sig) => listMembers(config, config.workspaceId ?? "", sig), { minVisible: true });
  return { members: s.data ?? [], loading: s.loading, failure: s.failure, reload: s.reload };
}
