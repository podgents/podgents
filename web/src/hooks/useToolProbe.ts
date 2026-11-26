import { useCallback, useEffect, useRef, useState } from "react";

import { listMachines, probeMachineTools } from "@/lib/catalog";
import type { ClientConfig } from "@/lib/api";

/** Poll interval while waiting for the result: the Daemon sends an extra beat as soon as it is asked. */
const POLL_INTERVAL_MS = 1200;
/** Upper bound for waiting; after this the last reported catalog is kept. */
const PROBE_TIMEOUT_MS = 30000;

const wait = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));

/**
 * Catalog refresh: ask the machine to re-detect tools, then reload once the result is back.
 *
 * The detection runs on the Daemon, so the control plane cannot answer synchronously; it can only
 * wait for the machine to bring the new catalog back, and uses the reported probe time to tell
 * that this specific refresh finished.
 */
export function useToolProbe(config: ClientConfig, machineId: string, probedAt: string | undefined, reload: () => void) {
  const [probing, setProbing] = useState(false);
  const running = useRef(false);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const probe = useCallback(async () => {
    const workspaceId = config.workspaceId ?? "";
    if (running.current || !workspaceId || !machineId) return;
    running.current = true;
    setProbing(true);
    try {
      await probeMachineTools(config, workspaceId, machineId);
      const deadline = Date.now() + PROBE_TIMEOUT_MS;
      while (Date.now() < deadline) {
        await wait(POLL_INTERVAL_MS);
        if (!mounted.current) return;
        const machines = await listMachines(config, workspaceId);
        const updated = machines.find((item) => item.id === machineId);
        if (updated?.tools_probed_at && updated.tools_probed_at !== probedAt) {
          reload();
          return;
        }
      }
    } catch {
      // Probe failed or timed out: keep the last reported catalog instead of showing an empty list.
    } finally {
      running.current = false;
      if (mounted.current) setProbing(false);
    }
  }, [config, machineId, probedAt, reload]);

  return { probing, probe };
}
