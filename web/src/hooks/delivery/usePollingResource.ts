import { useEffect, useRef } from "react";

import type { ResourceState } from "../useCatalog";

/**
 * Polls a shared resource while the tab is visible and the active predicate remains true.
 */
export function usePollingResource<T>(
  state: ResourceState<T>,
  enabled: boolean,
  pollMs: number,
  active: (data: T | null) => boolean,
) {
  const dataRef = useRef<T | null>(state.data);
  dataRef.current = state.data;
  const activeRef = useRef(active);
  activeRef.current = active;
  const reload = state.reload;

  useEffect(() => {
    if (!enabled || pollMs <= 0) return;
    const timer = setInterval(() => {
      if (typeof document !== "undefined" && document.visibilityState === "hidden") return;
      if (activeRef.current(dataRef.current)) reload();
    }, pollMs);
    return () => clearInterval(timer);
  }, [enabled, pollMs, reload]);

  return state;
}
