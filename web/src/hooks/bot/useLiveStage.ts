import { useCallback, useEffect, useMemo, useState } from "react";

import {
  desktopLiveStageBridge,
  type DesktopLiveStagePresentation,
  type DesktopLiveStageStatus,
} from "@/lib/desktop";

export interface LiveStageController {
  supported: boolean;
  status: DesktopLiveStageStatus | null;
  busy: boolean;
  open: (mode?: "mini" | "expanded") => Promise<void>;
  hide: () => Promise<void>;
  setEnabled: (enabled: boolean) => Promise<void>;
  setPresentation?: (presentation: DesktopLiveStagePresentation) => Promise<void>;
  setCursorOverlay: (enabled: boolean) => Promise<void>;
  setForegroundApprovalRequired?: (required: boolean) => Promise<void>;
}

/** Connects to the Electron desktop shell's floating Live Stage window when available. */
export function useLiveStage(): LiveStageController {
  const bridge = useMemo(() => desktopLiveStageBridge(), []);
  const [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (!bridge) {
      setStatus(null);
      return;
    }
    let active = true;
    void bridge
      .status()
      .then((next) => {
        if (active && next) setStatus(next);
      })
      .catch(() => {
        /* Older or unavailable shell bridge. */
      });
    const unsubscribe = bridge.onStatus?.((next) => {
      if (active && next) setStatus(next);
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [bridge]);

  const run = useCallback(
    async (task: () => Promise<DesktopLiveStageStatus | null>) => {
      if (!bridge) return;
      setBusy(true);
      try {
        const next = await task();
        if (next) setStatus(next);
      } finally {
        setBusy(false);
      }
    },
    [bridge],
  );

  const open = useCallback(
    (mode: "mini" | "expanded" = "mini") => run(() => bridge!.open(mode)),
    [bridge, run],
  );
  const hide = useCallback(() => run(() => bridge!.hide()), [bridge, run]);
  const setEnabled = useCallback(
    (enabled: boolean) => run(() => bridge!.setEnabled(enabled)),
    [bridge, run],
  );
  const setPresentation = useMemo(() => {
    const fn = bridge?.setPresentation;
    if (typeof fn !== "function") return undefined;
    return (presentation: DesktopLiveStagePresentation) => run(() => fn(presentation));
  }, [bridge, run]);
  const setCursorOverlay = useCallback(
    (enabled: boolean) => run(() => bridge!.setDesktopCursorOverlay(enabled)),
    [bridge, run],
  );
  const setForegroundApprovalRequired = useMemo(() => {
    const fn = bridge?.setForegroundApprovalRequired;
    if (typeof fn !== "function") return undefined;
    return (required: boolean) => run(() => fn(required));
  }, [bridge, run]);

  return useMemo(
    () => ({
      supported: Boolean(bridge),
      status,
      busy,
      open,
      hide,
      setEnabled,
      ...(setPresentation ? { setPresentation } : {}),
      setCursorOverlay,
      ...(setForegroundApprovalRequired ? { setForegroundApprovalRequired } : {}),
    }),
    [bridge, status, busy, open, hide, setEnabled, setPresentation, setCursorOverlay, setForegroundApprovalRequired],
  );
}
