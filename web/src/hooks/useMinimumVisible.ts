import { useEffect, useRef, useState } from "react";

export const MIN_LOADING_MS = 320;
export const MIN_ACTION_MS = 400;

/** Keeps a loading flag visible for at least `minMs` once shown to prevent flicker. */
export function useMinimumVisible(active: boolean, minMs = MIN_LOADING_MS): boolean {
  const [visible, setVisible] = useState(active);
  const rt = useRef({ shownAt: active ? Date.now() : null as number | null, timer: null as ReturnType<typeof setTimeout> | null });
  useEffect(() => {
    const clear = () => { if (rt.current.timer !== null) { clearTimeout(rt.current.timer); rt.current.timer = null; } };
    if (active) { clear(); rt.current.shownAt ??= Date.now(); setVisible(true); return clear; }
    const rem = rt.current.shownAt === null ? 0 : minMs - (Date.now() - rt.current.shownAt);
    if (rem <= 0) { rt.current.shownAt = null; setVisible(false); return clear; }
    rt.current.timer = setTimeout(() => { rt.current.timer = null; rt.current.shownAt = null; setVisible(false); }, rem);
    return clear;
  }, [active, minMs]);
  return active || visible;
}

export function useMinimumHeld<T>(value: T, idle: T, minMs = MIN_ACTION_MS): T {
  const active = value !== idle, visible = useMinimumVisible(active, minMs), last = useRef<T>(value);
  useEffect(() => { if (active) last.current = value; }, [active, value]);
  return !visible ? idle : active ? value : last.current;
}
