import { useCallback, useEffect, useState } from "react";

import { listRoles, type ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { WorkspaceRole } from "@/lib/identity";
import { useMinimumVisible } from "./useMinimumVisible";

interface RolesState {
  roles: WorkspaceRole[];
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
}

/** Role catalog: built-in presets plus custom permission sets. */
export function useRoles(config: ClientConfig, enabled = true): RolesState {
  const [roles, setRoles] = useState<WorkspaceRole[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [token, setToken] = useState(0);

  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);

    listRoles(config, config.workspaceId, controller.signal)
      .then((items) => {
        if (controller.signal.aborted) return;
        setRoles(items);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "unavailable",
                message_key: "error.unavailable",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
        setLoading(false);
      });

    return () => controller.abort();
  }, [config.workspaceId, config.token, config.baseUrl, enabled, token]);

  const reload = useCallback(() => setToken((value) => value + 1), []);
  return { roles, loading: useMinimumVisible(loading), failure, reload };
}
