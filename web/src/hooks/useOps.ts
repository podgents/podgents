import { useCallback, useEffect, useMemo } from "react";

import type { ClientConfig } from "@/lib/api";
import { listOpsAssignments, subscribeOpsChanges, type OpsAssignment, type OpsObjectKind } from "@/lib/ops";
import { catalogKey, isCatalogReady, useScopedFetch } from "./useAsyncResource";

/** Loads workspace responsible-agent assignments indexed by `kind:id`. */
export function useWorkspaceOpsAssignments(config: ClientConfig, enabled = true) {
  const ready = isCatalogReady(config) && enabled;
  const s = useScopedFetch<OpsAssignment[]>(
    catalogKey(config, "ops:assignments"),
    ready,
    (sig) => listOpsAssignments(config, config.workspaceId ?? "", undefined, sig).catch(() => []),
  );
  useEffect(() => (enabled ? subscribeOpsChanges(s.reload) : undefined), [enabled, s.reload]);
  const items = s.data ?? [];
  const byObject = useMemo(() => new Map(items.map((x) => [`${x.object_kind}:${x.object_id}`, x])), [items]);
  const forObject = useCallback((kind: OpsObjectKind, id: string) => byObject.get(`${kind}:${id}`), [byObject]);
  return { items, byObject, forObject, reload: s.reload };
}
