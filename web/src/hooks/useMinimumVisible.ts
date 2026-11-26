import { useEffect, useRef, useState } from "react";

/**
 * Minimum visible duration for loading states.
 *
 * Fast requests (local, cache hit) can return in tens of milliseconds, so a
 * skeleton/spinner appears and is immediately replaced by content — a visible
 * "jump". This enforces a floor for visible loading states:
 *
 * - once shown, a loading state stays visible for at least `minMs`;
 * - if loading takes longer than `minMs`, no extra delay is added;
 * - applies only to loading placeholders (skeletons, list/button spinners) and
 *   does not change business state or agent animation timing
 *   (see the minimum visible window rules).
 */

/** Skeleton/full-panel loading: minimum time needed to register "loading". */
export const MIN_LOADING_MS = 320;

/** Button/inline spinner: slightly longer than a skeleton so clicks don't flash. */
export const MIN_ACTION_MS = 400;

/**
 * Returns `active`, kept true for at least `minMs` after it falls back to false.
 * Uses `setTimeout` (not `performance`) so it works in test environments.
 */
export function useMinimumVisible(active: boolean, minMs: number = MIN_LOADING_MS): boolean {
  const [visible, setVisible] = useState(active);
  const shownAtRef = useRef<number | null>(active ? Date.now() : null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    const clear = () => {
      if (timerRef.current !== null) {
        clearTimeout(timerRef.current);
        timerRef.current = null;
      }
    };

    if (active) {
      clear();
      if (shownAtRef.current === null) shownAtRef.current = Date.now();
      setVisible(true);
      return clear;
    }

    const shownAt = shownAtRef.current;
    if (shownAt === null) {
      setVisible(false);
      return clear;
    }
    const remaining = minMs - (Date.now() - shownAt);
    if (remaining <= 0) {
      shownAtRef.current = null;
      setVisible(false);
      return clear;
    }
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      shownAtRef.current = null;
      setVisible(false);
    }, remaining);
    return clear;
  }, [active, minMs]);

  return active || visible;
}

/**
 * Minimum-visible variant for polymorphic busy markers (e.g. `"test" | "connect" | null`):
 * when hiding, keeps the last non-idle value so the matching button keeps spinning.
 */
export function useMinimumHeld<T>(value: T, idle: T, minMs: number = MIN_ACTION_MS): T {
  const active = value !== idle;
  const visible = useMinimumVisible(active, minMs);
  const lastRef = useRef<T>(value);

  useEffect(() => {
    if (active) lastRef.current = value;
  }, [active, value]);

  if (!visible) return idle;
  return active ? value : lastRef.current;
}

