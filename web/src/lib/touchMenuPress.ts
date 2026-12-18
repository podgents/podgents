import { useCallback, useEffect, useRef, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from "react";

const MOVE_CANCEL_PX = 8, RECENT_TOUCH_MS = 600, RECENT_MOUSE_MS = 400;
interface TouchGesture { pointerId: number; startX: number; startY: number; moved: boolean; scrolled: boolean }
export interface TouchMenuPressOptions { onInteractStart?: () => void; onInteractEnd?: () => void; onKeepOpen?: () => void }

export function useTouchSafeMenuPress(options?: TouchMenuPressOptions) {
  const st = useRef({ gesture: null as TouchGesture | null, pointerId: null as number | null, touchAt: 0, mouseAt: 0, suppressUntil: 0, cleanup: null as (() => void) | null });
  const cbRef = useRef(options);
  cbRef.current = options;

  const finishInteraction = useCallback(() => {
    st.current.cleanup?.(); st.current.cleanup = null;
    if (st.current.pointerId !== null) { st.current.pointerId = null; cbRef.current?.onInteractEnd?.(); }
  }, []);
  useEffect(() => finishInteraction, [finishInteraction]);

  const finishGesture = useCallback((pointerId: number, cancelled: boolean) => {
    const g = st.current.gesture;
    if (g && pointerId === g.pointerId) { if (cancelled || g.moved || g.scrolled) st.current.suppressUntil = Date.now() + RECENT_MOUSE_MS; st.current.gesture = null; }
    if (st.current.pointerId === pointerId) finishInteraction();
  }, [finishInteraction]);

  const containerProps = {
    onPointerDownCapture: (e: ReactPointerEvent<HTMLElement>) => {
      st.current.cleanup?.(); st.current.cleanup = null; st.current.pointerId = e.pointerId; cbRef.current?.onInteractStart?.();
      const onEnd = (end: PointerEvent) => { if (st.current.pointerId === null || end.pointerId === st.current.pointerId) finishGesture(end.pointerId, end.type === "pointercancel"); };
      window.addEventListener("pointerup", onEnd, true); window.addEventListener("pointercancel", onEnd, true);
      st.current.cleanup = () => { window.removeEventListener("pointerup", onEnd, true); window.removeEventListener("pointercancel", onEnd, true); };
      st.current.suppressUntil = 0;
      if (e.pointerType === "mouse") { st.current.touchAt = 0; st.current.gesture = null; return; }
      st.current.touchAt = Date.now();
      st.current.gesture = { pointerId: e.pointerId, startX: e.clientX, startY: e.clientY, moved: false, scrolled: false };
    },
    onPointerMoveCapture: (e: ReactPointerEvent<HTMLElement>) => {
      const g = st.current.gesture;
      if (g && e.pointerId === g.pointerId && Math.hypot(e.clientX - g.startX, e.clientY - g.startY) > MOVE_CANCEL_PX) { g.moved = true; st.current.suppressUntil = Date.now() + RECENT_MOUSE_MS; }
    },
    onPointerCancelCapture: (e: ReactPointerEvent<HTMLElement>) => finishGesture(e.pointerId, true),
    onPointerUpCapture: (e: ReactPointerEvent<HTMLElement>) => finishGesture(e.pointerId, false),
    onScrollCapture: () => { if (st.current.gesture) { st.current.gesture.scrolled = true; st.current.suppressUntil = Date.now() + RECENT_MOUSE_MS; } cbRef.current?.onKeepOpen?.(); },
  };
  const itemProps = useCallback((action: () => void) => ({
    onMouseDown: (e: ReactMouseEvent<HTMLElement>) => { e.preventDefault(); if (Date.now() - st.current.touchAt < RECENT_TOUCH_MS) return; st.current.mouseAt = Date.now(); action(); },
    onClick: () => { const now = Date.now(); if (now - st.current.mouseAt < RECENT_MOUSE_MS) return; if (now < st.current.suppressUntil) { st.current.suppressUntil = 0; return; } action(); },
  }), []);
  return { containerProps, itemProps };
}
