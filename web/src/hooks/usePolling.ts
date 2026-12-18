import { useEffect, useRef } from "react";

/** Runs a callback whenever the document returns to visible. */
export function useOnVisible(run: () => void, enabled = true) {
  const ref = useRef(run); ref.current = run;
  useEffect(() => {
    if (!enabled || typeof document === "undefined") return;
    const onVis = () => { if (document.visibilityState === "visible") ref.current(); };
    document.addEventListener("visibilitychange", onVis);
    return () => document.removeEventListener("visibilitychange", onVis);
  }, [enabled]);
}

/** Polls on a fixed interval while visible and refreshes immediately on tab return. */
export function useVisiblePolling(run: () => void, enabled: boolean, intervalMs: number) {
  const ref = useRef(run); ref.current = run;
  const active = enabled && intervalMs > 0;
  useOnVisible(run, active);
  useEffect(() => {
    if (!active || typeof document === "undefined") return;
    const t = window.setInterval(() => { if (document.visibilityState !== "hidden") ref.current(); }, intervalMs);
    return () => window.clearInterval(t);
  }, [active, intervalMs]);
}
