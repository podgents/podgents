import { listRoles, type ClientConfig } from "@/lib/api";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

export function useRoles(config: ClientConfig, enabled = true) {
  const s = useScopedFetch(catalogKey(config, "roles"), isCatalogReady(config) && enabled, (sig) => listRoles(config, config.workspaceId ?? "", sig), { minVisible: true });
  return { roles: s.data ?? [], loading: s.loading, failure: s.failure, reload: s.reload };
}
