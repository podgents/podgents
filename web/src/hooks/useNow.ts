import { useEffect, useState } from "react";

/**
 * Wall clock used only to display real elapsed time.
 *
 * Ticks once per second while `active`; with nothing running it stops, so no timer keeps the page awake.
 */
export function useNow(active: boolean, intervalMs = 1000): number {
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), intervalMs);
    return () => window.clearInterval(timer);
  }, [active, intervalMs]);

  return now;
}
