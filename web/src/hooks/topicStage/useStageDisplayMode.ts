import { useCallback, useEffect, useState } from "react";

import {
  desktopLiveStageBridge,
  type DesktopLiveStageStatus,
  type StageDisplayMode,
} from "@/lib/desktop";
import {
  readTopicStageDisplayMode,
  subscribeTopicStageDisplayMode,
  writeTopicStageDisplayMode,
} from "@/lib/topicStage";

function modeFromPresentation(presentation?: "embedded" | "floating"): StageDisplayMode | null {
  if (presentation === "floating") return "window";
  if (presentation === "embedded") return "embedded";
  return null;
}

/**
 * Synchronizes topic stage display mode ("embedded" default vs "window") with both localStorage
 * and Electron's liveStage presentation bridge when running inside the desktop shell.
 */
export function useStageDisplayMode() {
  const bridge = desktopLiveStageBridge();
  const [desktopStatus, setDesktopStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [webMode, setWebMode] = useState<StageDisplayMode>(() => readTopicStageDisplayMode());

  useEffect(() => {
    const unsubWeb = subscribeTopicStageDisplayMode(setWebMode);
    if (!bridge) return unsubWeb;
    let active = true;
    void bridge
      .status()
      .then((status) => {
        if (!active || !status) return;
        setDesktopStatus(status);
        const mapped = modeFromPresentation(status.presentation);
        if (mapped) setWebMode(mapped);
      })
      .catch(() => undefined);
    const unsubDesktop = bridge.onStatus?.((status) => {
      if (!active) return;
      setDesktopStatus(status);
      const mapped = modeFromPresentation(status.presentation);
      if (mapped) setWebMode(mapped);
    });
    return () => {
      active = false;
      unsubWeb();
      unsubDesktop?.();
    };
  }, [bridge]);

  const displayMode: StageDisplayMode = modeFromPresentation(desktopStatus?.presentation) ?? webMode;

  const setDisplayMode = useCallback(
    async (next: StageDisplayMode) => {
      setWebMode(next);
      writeTopicStageDisplayMode(next);
      if (bridge?.setPresentation) {
        try {
          const updated = await bridge.setPresentation(next === "window" ? "floating" : "embedded");
          setDesktopStatus(updated);
        } catch {
          /* Local web state already reflects the user's choice. */
        }
      }
    },
    [bridge],
  );

  return {
    displayMode,
    setDisplayMode,
    desktopBridge: bridge,
    desktopStatus,
  };
}
