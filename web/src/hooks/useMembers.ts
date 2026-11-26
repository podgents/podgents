import { useCallback, useEffect, useState } from "react";

import { listMembers, type ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { Member } from "@/lib/identity";
import { useMinimumVisible } from "./useMinimumVisible";

interface MembersState {
  members: Member[];
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
}

/**
 * Member list (`GET /workspaces/{id}/members`).
 * Loading, failure, and empty are distinct states: a failure is not shown as "no members".
 */
export function useMembers(config: ClientConfig, enabled = true): MembersState {
  const [members, setMembers] = useState<Member[]>([]);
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

    listMembers(config, config.workspaceId, controller.signal)
      .then((items) => {
        if (controller.signal.aborted) return;
        setMembers(items);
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
  return { members, loading: useMinimumVisible(loading), failure, reload };
}
