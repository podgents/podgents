import { useCallback, useEffect, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listMachines, probeMachineTools } from "@/lib/catalog";

const wait = (ms: number) => new Promise<void>((r) => setTimeout(r, ms));
export function useToolProbe(config: ClientConfig, machineId: string, probedAt: string | undefined, reload: () => void) {
  const [probing, setProbing] = useState(false), rt = useRef({ running: false, mounted: true });
  useEffect(() => { rt.current.mounted = true; return () => { rt.current.mounted = false; }; }, []);
  const probe = useCallback(async () => {
    const ws = config.workspaceId ?? ""; if (rt.current.running || !ws || !machineId) return;
    rt.current.running = true; setProbing(true);
    try {
      await probeMachineTools(config, ws, machineId);
      for (const end = Date.now() + 30_000; Date.now() < end;) {
        await wait(1200); if (!rt.current.mounted) return;
        const m = (await listMachines(config, ws)).find((x) => x.id === machineId);
        if (m?.tools_probed_at && m.tools_probed_at !== probedAt) { reload(); return; }
      }
    } catch { /* Keep previous */ } finally { rt.current.running = false; if (rt.current.mounted) setProbing(false); }
  }, [config, machineId, probedAt, reload]);
  return { probing, probe };
}
