import { useCallback, useEffect, useRef, useState, type CSSProperties, type RefObject } from "react";
import { useReducedMotion } from "@/providers/preferences";
import { findScrollParent } from "./useAsyncResource";

export function useScrollProgress(containerRef: RefObject<HTMLElement | null>) {
  const reduced = useReducedMotion(), [progress, setProgress] = useState(0), rt = useRef({ target: 0, cur: 0, raf: null as number | null });
  useEffect(() => {
    const el = containerRef.current; if (!el || typeof window === "undefined") return;
    const scroller: HTMLElement | Window = findScrollParent(el) ?? window;
    const measure = () => {
      const r = el.getBoundingClientRect(), vh = scroller instanceof Window ? window.innerHeight : scroller.clientHeight || window.innerHeight;
      rt.current.target = Math.min(1, Math.max(0, -r.top / Math.max(1, r.height - vh)));
      if (reduced) { rt.current.cur = rt.current.target; setProgress(rt.current.cur); return; }
      if (rt.current.raf !== null) return;
      const tick = () => { const d = rt.current.target - rt.current.cur; if (Math.abs(d) < 0.0008) { rt.current.cur = rt.current.target; setProgress(rt.current.cur); rt.current.raf = null; return; } rt.current.cur += d * 0.14; setProgress(rt.current.cur); rt.current.raf = window.requestAnimationFrame(tick); };
      rt.current.raf = window.requestAnimationFrame(tick);
    };
    measure(); scroller.addEventListener("scroll", measure, { passive: true }); window.addEventListener("resize", measure, { passive: true });
    return () => { scroller.removeEventListener("scroll", measure); window.removeEventListener("resize", measure); if (rt.current.raf !== null) { window.cancelAnimationFrame(rt.current.raf); rt.current.raf = null; } };
  }, [containerRef, reduced]);
  return progress;
}

export function useTiltCard(maxTilt = 4.5) {
  const reduced = useReducedMotion(), [style, setStyle] = useState<CSSProperties>({});
  const onMouseMove = useCallback((e: React.MouseEvent<HTMLElement>) => {
    if (reduced) return; const r = e.currentTarget.getBoundingClientRect(); if (!r.width || !r.height) return;
    const x = (e.clientX - r.left) / r.width, y = (e.clientY - r.top) / r.height;
    setStyle({ transform: `perspective(1400px) rotateX(${((0.5 - y) * maxTilt * 1.5).toFixed(2)}deg) rotateY(${((x - 0.5) * maxTilt * 2).toFixed(2)}deg) translateZ(0)`, "--mx": `${(x * 100).toFixed(1)}%`, "--my": `${(y * 100).toFixed(1)}%` } as CSSProperties);
  }, [maxTilt, reduced]);
  return { style, onMouseMove, onMouseLeave: useCallback(() => setStyle({ transform: "perspective(1400px) rotateX(0deg) rotateY(0deg) translateZ(0)", "--mx": "50%", "--my": "0%" } as CSSProperties), []) };
}

const EMPTY_STYLE: CSSProperties = {};
export function useSpotlight() {
  const reduced = useReducedMotion(), rt = useRef({ raf: null as number | null, pending: null as { el: HTMLElement; x: number; y: number } | null, el: null as HTMLElement | null });
  const stop = () => { if (rt.current.raf !== null) { window.cancelAnimationFrame(rt.current.raf); rt.current.raf = null; } rt.current.pending = null; };
  useEffect(() => { if (reduced) rt.current.el?.style.setProperty("--spot-o", "0"); }, [reduced]);
  useEffect(() => stop, []);
  const onMouseMove = useCallback((e: React.MouseEvent<HTMLElement>) => {
    if (reduced || (typeof document !== "undefined" && (document.body.classList.contains("tc-dragging") || document.body.classList.contains("tc-resizing")))) return;
    rt.current.el = e.currentTarget; rt.current.pending = { el: e.currentTarget, x: e.clientX, y: e.clientY }; if (rt.current.raf !== null) return;
    rt.current.raf = window.requestAnimationFrame(() => { rt.current.raf = null; const p = rt.current.pending; rt.current.pending = null; if (!p) return; const r = p.el.getBoundingClientRect(); if (!r.width || !r.height) return; p.el.style.setProperty("--spot-x", `${(((p.x - r.left) / r.width) * 100).toFixed(1)}%`); p.el.style.setProperty("--spot-y", `${(((p.y - r.top) / r.height) * 100).toFixed(1)}%`); p.el.style.setProperty("--spot-o", "1"); });
  }, [reduced]);
  return { spotlightStyle: EMPTY_STYLE, onMouseMove, onMouseLeave: useCallback(() => { stop(); rt.current.el?.style.setProperty("--spot-o", "0"); }, []) };
}

export function useMagnetic(strength = 0.22) {
  const reduced = useReducedMotion(), [o, setO] = useState({ x: 0, y: 0 });
  const onMouseMove = useCallback((e: React.MouseEvent<HTMLElement>) => { if (reduced) return; const r = e.currentTarget.getBoundingClientRect(); setO({ x: (e.clientX - (r.left + r.width / 2)) * strength, y: (e.clientY - (r.top + r.height / 2)) * strength }); }, [reduced, strength]);
  return { magneticStyle: { transform: `translate3d(${o.x.toFixed(1)}px, ${o.y.toFixed(1)}px, 0)`, transition: o.x === 0 && o.y === 0 ? "transform 420ms cubic-bezier(0.34, 1.56, 0.64, 1)" : "transform 80ms linear" } as CSSProperties, onMouseMove, onMouseLeave: useCallback(() => setO({ x: 0, y: 0 }), []) };
}
