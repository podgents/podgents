import { useEffect } from "react";

import { localRuntimeBridge } from "@/lib/desktop";
import { createLocalRuntimeToken, getLocalRuntimeStatus } from "@/lib/infra";
import { useSession } from "@/lib/session";

/**
 * Keeps the Pi runtime bundled with the desktop app aligned with the workspace's control-plane state.
 *
 * The web build has no bridge, so this is a no-op in a browser. Enrollment respects server-side
 * revocation and user-initiated disconnects: if an admin revoked the desktop device or the member
 * disconnected this workspace in Desktop Settings, auto-sync cleans up any stale local registration
 * and waits for an explicit restore / reconnect instead of silently re-enrolling.
 */
export function DesktopRuntimeSync() {
  const session = useSession();
  const bridge = localRuntimeBridge();
  const workspaceId = session.config.workspaceId ?? "";
  const userId = session.user?.id ?? "";
  const authenticated = session.status === "authenticated";
  const allowed = session.can("infra.runtime.local");
  const config = session.config;

  useEffect(() => {
    if (!bridge || !authenticated || !workspaceId || !userId || !allowed) return;
    if (pendingEnrollment) return;
    const serverUrl = (config.baseUrl || window.location.origin).replace(/\/+$/, "");
    pendingEnrollment = (async () => {
      const status = await bridge.status();
      if (status.state === "unavailable") return;

      const localMachineId = status.machineIds?.[workspaceId];
      const target = { machineId: localMachineId, deviceId: status.deviceId };
      const remote = await getLocalRuntimeStatus(config, workspaceId, target).catch(() => null);
      const locallyEnrolled =
        status.serverUrl === serverUrl &&
        Boolean(status.workspaces?.includes(workspaceId)) &&
        status.owners?.[workspaceId] === userId;

      if (remote?.state === "admin_revoked" || remote?.state === "disconnected") {
        // Purge stale local registration immediately rather than waiting for the next heartbeat.
        if (status.workspaces?.includes(workspaceId)) {
          await bridge.disable?.(workspaceId).catch(() => undefined);
        }
        return;
      }

      if (locallyEnrolled) {
        if (!remote || (remote.state === "active" && (!localMachineId || localMachineId === remote.machine_id))) {
          return;
        }
      }

      const issued = await createLocalRuntimeToken(config, workspaceId, target);
      await bridge.enable({ serverUrl, token: issued.token, workspaceId, userId });
    })()
      // A failed enrollment stays invisible here: Desktop Settings and each Agent report the blocker.
      .catch(() => {})
      .finally(() => {
        pendingEnrollment = null;
      });
  }, [bridge, authenticated, workspaceId, userId, allowed, config]);

  return null;
}

let pendingEnrollment: Promise<void> | null = null;
