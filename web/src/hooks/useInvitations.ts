import { listInvitations, type ClientConfig } from "@/lib/api";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

export function useInvitations(config: ClientConfig, enabled: boolean) {
  const s = useScopedFetch(catalogKey(config, "invitations"), isCatalogReady(config) && enabled, (sig) => listInvitations(config, config.workspaceId ?? "", sig), { minVisible: true, resetOnDisable: true });
  return { invitations: s.data ?? [], loading: s.loading, failure: s.failure, reload: s.reload };
}
