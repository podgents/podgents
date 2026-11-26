import { useCallback, useEffect, useMemo, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  listOpsAssignments,
  subscribeOpsChanges,
  type OpsAssignment,
  type OpsObjectKind,
} from "@/lib/ops";

/**
 * Loads all responsible-agent assignments in the active workspace and indexes them
 * by `${object_kind}:${object_id}` so list cards render guardian chips in one request.
 */
export function useWorkspaceOpsAssignments(config: ClientConfig, enabled = true) {
  const ws = config.workspaceId ?? "";
  const [items, setItems] = useState<OpsAssignment[]>([]);

  const reload = useCallback(
    async (signal?: AbortSignal) => {
      if (!enabled || !ws || !config.token) return;
      try {
        const list = await listOpsAssignments(config, ws, undefined, signal);
        if (!signal?.aborted) setItems(list);
      } catch {
        // Non-blocking enrichment for cards.
      }
    },
    [config.baseUrl, config.token, ws, enabled],
  );

  useEffect(() => {
    const controller = new AbortController();
    void reload(controller.signal);
    return () => controller.abort();
  }, [reload]);

  useEffect(() => {
    if (!enabled) return;
    return subscribeOpsChanges(() => {
      void reload();
    });
  }, [enabled, reload]);

  const byObject = useMemo(() => {
    const map = new Map<string, OpsAssignment>();
    for (const item of items) {
      map.set(`${item.object_kind}:${item.object_id}`, item);
    }
    return map;
  }, [items]);

  const forObject = useCallback(
    (kind: OpsObjectKind, id: string): OpsAssignment | undefined => byObject.get(`${kind}:${id}`),
    [byObject],
  );

  return { items, byObject, forObject, reload };
}
