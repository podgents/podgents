import { useCallback, useEffect, useRef, useState, type CSSProperties, type RefObject } from "react";

import { useReducedMotion } from "@/providers/preferences";

/**
 * Tracks continuous 0..1 scroll progress of an element inside the nearest scrollable container,
 * smoothed through a 60fps damped spring loop so scroll-linked transforms feel organic and nonlinear.
 */
export function useScrollProgress(containerRef: RefObject<HTMLElement | null>) {
  const reduced = useReducedMotion();
  const [progress, setProgress] = useState(0);
  const targetRef = useRef(0);
  const currentRef = useRef(0);
  const rafRef = useRef<number | null>(null);

  useEffect(() => {
    const el = containerRef.current;
    if (!el || typeof window === "undefined") return;

    const findScroller = (node: HTMLElement | null): HTMLElement | Window => {
      let cur = node?.parentElement ?? null;
      while (cur) {
        const overflowY = window.getComputedStyle(cur).overflowY;
        if (overflowY === "auto" || overflowY === "scroll") return cur;
        cur = cur.parentElement;
      }
      return window;
    };

    const scroller = findScroller(el);

    const measure = () => {
      const rect = el.getBoundingClientRect();
      const viewportH =
        scroller instanceof Window ? window.innerHeight : scroller.clientHeight || window.innerHeight;
      const scrollable = Math.max(1, rect.height - viewportH);
      const raw = Math.min(1, Math.max(0, -rect.top / scrollable));
      targetRef.current = raw;

      if (reduced) {
        currentRef.current = raw;
        setProgress(raw);
        return;
      }

      if (rafRef.current === null) {
        const tick = () => {
          const diff = targetRef.current - currentRef.current;
          if (Math.abs(diff) < 0.0008) {
            currentRef.current = targetRef.current;
            setProgress(currentRef.current);
            rafRef.current = null;
            return;
          }
          // Exponential spring-damped ease toward target scroll position
          currentRef.current += diff * 0.14;
          setProgress(currentRef.current);
          rafRef.current = window.requestAnimationFrame(tick);
        };
        rafRef.current = window.requestAnimationFrame(tick);
      }
    };

    measure();
    scroller.addEventListener("scroll", measure, { passive: true });
    window.addEventListener("resize", measure, { passive: true });

    return () => {
      scroller.removeEventListener("scroll", measure);
      window.removeEventListener("resize", measure);
      if (rafRef.current !== null) {
        window.cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
    };
  }, [containerRef, reduced]);

  return progress;
}

/**
 * Provides GPU-accelerated 3D perspective tilt and specular spotlight coordinates
 * driven by pointer movement over an interactive stage.
 */
export function useTiltCard(maxTilt = 4.5) {
  const reduced = useReducedMotion();
  const [style, setStyle] = useState<CSSProperties>({});

  const onMouseMove = useCallback(
    (event: React.MouseEvent<HTMLElement>) => {
      if (reduced) return;
      const rect = event.currentTarget.getBoundingClientRect();
      if (rect.width === 0 || rect.height === 0) return;
      const x = (event.clientX - rect.left) / rect.width;
      const y = (event.clientY - rect.top) / rect.height;
      const rotateY = (x - 0.5) * maxTilt * 2;
      const rotateX = (0.5 - y) * maxTilt * 1.5;

      setStyle({
        transform: `perspective(1400px) rotateX(${rotateX.toFixed(2)}deg) rotateY(${rotateY.toFixed(2)}deg) translateZ(0)`,
        "--mx": `${(x * 100).toFixed(1)}%`,
        "--my": `${(y * 100).toFixed(1)}%`,
      } as CSSProperties);
    },
    [maxTilt, reduced],
  );

  const onMouseLeave = useCallback(() => {
    setStyle({
      transform: "perspective(1400px) rotateX(0deg) rotateY(0deg) translateZ(0)",
      "--mx": "50%",
      "--my": "0%",
    } as CSSProperties);
  }, []);

  return { style, onMouseMove, onMouseLeave };
}

const EMPTY_SPOTLIGHT_STYLE: CSSProperties = {};

/**
 * Tracks local pointer coordinates on a surface via direct DOM custom properties and rAF
 * coalescing so radial cursor-spotlight borders never trigger React re-renders.
 */
export function useSpotlight() {
  const reduced = useReducedMotion();
  const rafRef = useRef<number | null>(null);
  const pendingRef = useRef<{ el: HTMLElement; clientX: number; clientY: number } | null>(null);
  const activeElRef = useRef<HTMLElement | null>(null);

  useEffect(() => {
    if (reduced && activeElRef.current) {
      activeElRef.current.style.setProperty("--spot-o", "0");
    }
  }, [reduced]);

  useEffect(() => {
    return () => {
      if (rafRef.current !== null) {
        window.cancelAnimationFrame(rafRef.current);
        rafRef.current = null;
      }
      pendingRef.current = null;
    };
  }, []);

  const onMouseMove = useCallback(
    (event: React.MouseEvent<HTMLElement>) => {
      if (reduced) return;
      if (
        typeof document !== "undefined" &&
        (document.body.classList.contains("tc-dragging") ||
          document.body.classList.contains("tc-resizing"))
      ) {
        return;
      }
      const el = event.currentTarget;
      activeElRef.current = el;
      pendingRef.current = { el, clientX: event.clientX, clientY: event.clientY };
      if (rafRef.current !== null) return;
      rafRef.current = window.requestAnimationFrame(() => {
        rafRef.current = null;
        const pending = pendingRef.current;
        pendingRef.current = null;
        if (!pending) return;
        const rect = pending.el.getBoundingClientRect();
        if (rect.width === 0 || rect.height === 0) return;
        const x = ((pending.clientX - rect.left) / rect.width) * 100;
        const y = ((pending.clientY - rect.top) / rect.height) * 100;
        pending.el.style.setProperty("--spot-x", `${x.toFixed(1)}%`);
        pending.el.style.setProperty("--spot-y", `${y.toFixed(1)}%`);
        pending.el.style.setProperty("--spot-o", "1");
      });
    },
    [reduced],
  );

  const onMouseLeave = useCallback(() => {
    if (rafRef.current !== null) {
      window.cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
    }
    pendingRef.current = null;
    if (activeElRef.current) {
      activeElRef.current.style.setProperty("--spot-o", "0");
    }
  }, []);

  return { spotlightStyle: EMPTY_SPOTLIGHT_STYLE, onMouseMove, onMouseLeave };
}

/**
 * Gently pulls an interactive CTA toward the cursor when hovered, creating tactile magnetic weight.
 */
export function useMagnetic(strength = 0.22) {
  const reduced = useReducedMotion();
  const [offset, setOffset] = useState({ x: 0, y: 0 });

  const onMouseMove = useCallback(
    (event: React.MouseEvent<HTMLElement>) => {
      if (reduced) return;
      const rect = event.currentTarget.getBoundingClientRect();
      const dx = event.clientX - (rect.left + rect.width / 2);
      const dy = event.clientY - (rect.top + rect.height / 2);
      setOffset({ x: dx * strength, y: dy * strength });
    },
    [reduced, strength],
  );

  const onMouseLeave = useCallback(() => {
    setOffset({ x: 0, y: 0 });
  }, []);

  const magneticStyle: CSSProperties = {
    transform: `translate3d(${offset.x.toFixed(1)}px, ${offset.y.toFixed(1)}px, 0)`,
    transition: offset.x === 0 && offset.y === 0 ? "transform 420ms cubic-bezier(0.34, 1.56, 0.64, 1)" : "transform 80ms linear",
  };

  return { magneticStyle, onMouseMove, onMouseLeave };
}
