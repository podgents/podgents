import { useEffect, useRef } from "react";

/**
 * Polls only while the page is visible.
 *
 * - Pauses while the tab is hidden and refreshes immediately once it becomes visible again, with no manual refresh needed;
 * - Clears the timer on unmount or when `enabled=false`, leaving no background requests;
 * - Only reuses a fixed-interval GET; adds no new SSE or polling endpoint.
 */
export function useVisiblePolling(run: () => void, enabled: boolean, intervalMs: number) {
  const runRef = useRef(run);
  runRef.current = run;

  useEffect(() => {
    if (!enabled || intervalMs <= 0) return;
    if (typeof document === "undefined") return;

    const tick = () => {
      if (document.visibilityState === "hidden") return;
      runRef.current();
    };
    const timer = window.setInterval(tick, intervalMs);
    const onVisible = () => {
      if (document.visibilityState === "visible") runRef.current();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [enabled, intervalMs]);
}