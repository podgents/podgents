import { useCallback, useEffect, useState } from "react";

import { listInvitations, type ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { Invitation } from "@/lib/identity";
import { useMinimumVisible } from "./useMinimumVisible";

interface InvitationsState {
  invitations: Invitation[];
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
}

/** Pending invitations (`GET /workspaces/{id}/invitations`, requires `workspace.member.invite`). */
export function useInvitations(config: ClientConfig, enabled: boolean): InvitationsState {
  const [invitations, setInvitations] = useState<Invitation[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [token, setToken] = useState(0);

  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) {
      setLoading(false);
      setInvitations([]);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    listInvitations(config, config.workspaceId, controller.signal)
      .then((items) => {
        if (controller.signal.aborted) return;
        setInvitations(items);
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
  return { invitations, loading: useMinimumVisible(loading), failure, reload };
}
