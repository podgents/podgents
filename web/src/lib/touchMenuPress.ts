import { useCallback, useRef, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from "react";

const MOVE_CANCEL_PX = 8;
const RECENT_TOUCH_MS = 600;
const RECENT_MOUSE_MS = 400;

interface ActiveTouchGesture {
  pointerId: number;
  startX: number;
  startY: number;
  moved: boolean;
  scrolled: boolean;
}

export interface TouchMenuPressOptions {
  /** Called when a pointer gesture or scroll starts inside the popover so blur timers can pause. */
  onInteractStart?: () => void;
  /** Called when a pointer gesture finishes or cancels inside the popover. */
  onInteractEnd?: () => void;
}

/**
 * Coordinates pointer, mouse, scroll, and click events for floating composer menus.
 *
 * Desktop mouse presses activate on mousedown with `preventDefault()` so the editor keeps focus,
 * while touch and pen interactions defer activation to click after verifying the gesture did not
 * drag or scroll the menu container.
 */
export function useTouchSafeMenuPress(options?: TouchMenuPressOptions) {
  const gestureRef = useRef<ActiveTouchGesture | null>(null);
  const lastTouchDownAtRef = useRef(0);
  const lastMouseHandledAtRef = useRef(0);
  const suppressClickUntilRef = useRef(0);
  const callbacksRef = useRef(options);
  callbacksRef.current = options;

  const suppressUpcomingClick = useCallback(() => {
    suppressClickUntilRef.current = Date.now() + RECENT_MOUSE_MS;
  }, []);

  const markScrolled = useCallback(() => {
    if (gestureRef.current) {
      gestureRef.current.scrolled = true;
      suppressUpcomingClick();
    }
    callbacksRef.current?.onInteractStart?.();
  }, [suppressUpcomingClick]);

  const containerProps = {
    onPointerDownCapture: (event: ReactPointerEvent<HTMLElement>) => {
      callbacksRef.current?.onInteractStart?.();
      if (event.pointerType === "mouse") {
        lastTouchDownAtRef.current = 0;
        gestureRef.current = null;
        suppressClickUntilRef.current = 0;
        return;
      }
      lastTouchDownAtRef.current = Date.now();
      suppressClickUntilRef.current = 0;
      gestureRef.current = {
        pointerId: event.pointerId,
        startX: event.clientX,
        startY: event.clientY,
        moved: false,
        scrolled: false,
      };
    },
    onPointerMoveCapture: (event: ReactPointerEvent<HTMLElement>) => {
      const gesture = gestureRef.current;
      if (!gesture || event.pointerId !== gesture.pointerId) return;
      if (Math.hypot(event.clientX - gesture.startX, event.clientY - gesture.startY) > MOVE_CANCEL_PX) {
        gesture.moved = true;
        suppressUpcomingClick();
      }
    },
    onPointerCancelCapture: (event: ReactPointerEvent<HTMLElement>) => {
      const gesture = gestureRef.current;
      if (gesture && event.pointerId === gesture.pointerId) {
        gestureRef.current = null;
        suppressUpcomingClick();
      }
      callbacksRef.current?.onInteractEnd?.();
    },
    onPointerUpCapture: (event: ReactPointerEvent<HTMLElement>) => {
      const gesture = gestureRef.current;
      if (gesture && event.pointerId === gesture.pointerId) {
        if (gesture.moved || gesture.scrolled) {
          suppressUpcomingClick();
        }
        gestureRef.current = null;
      }
      callbacksRef.current?.onInteractEnd?.();
    },
    onScrollCapture: markScrolled,
  };

  const itemProps = useCallback((action: () => void) => {
    return {
      onMouseDown: (event: ReactMouseEvent<HTMLElement>) => {
        if (Date.now() - lastTouchDownAtRef.current < RECENT_TOUCH_MS) {
          event.preventDefault();
          return;
        }
        event.preventDefault();
        lastMouseHandledAtRef.current = Date.now();
        action();
      },
      onClick: () => {
        if (Date.now() - lastMouseHandledAtRef.current < RECENT_MOUSE_MS) return;
        if (Date.now() < suppressClickUntilRef.current) {
          suppressClickUntilRef.current = 0;
          return;
        }
        action();
      },
    };
  }, []);

  return { containerProps, itemProps };
}
