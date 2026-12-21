import { useCallback, useEffect, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import type { StageDisplayMode } from "@/lib/desktop";
import { createTopicStageTicket, downloadTopicStageScreenshot, readTopicStageDisplayMode, subscribeTopicStageDisplayMode, writeTopicStageDisplayMode } from "@/lib/topicStage";
import { useDesktopStageBridge } from "./useAsyncResource";
import { useStageSocket, type RemoteStageController } from "./useStageSocket";

const modeFrom = (p?: "embedded" | "floating"): StageDisplayMode | null => (p === "floating" ? "window" : p === "embedded" ? "embedded" : null);

export function useStageDisplayMode() {
  const [webMode, setWebMode] = useState<StageDisplayMode>(readTopicStageDisplayMode);
  const { bridge, status, setStatus } = useDesktopStageBridge((s) => { const m = modeFrom(s.presentation); if (m) setWebMode(m); });
  useEffect(() => subscribeTopicStageDisplayMode(setWebMode), []);
  const setDisplayMode = useCallback(async (next: StageDisplayMode) => {
    setWebMode(next); writeTopicStageDisplayMode(next);
    if (bridge?.setPresentation) try { setStatus(await bridge.setPresentation(next === "window" ? "floating" : "embedded")); } catch { /* Local state updated */ }
  }, [bridge, setStatus]);
  return { displayMode: modeFrom(status?.presentation) ?? webMode, setDisplayMode, desktopBridge: bridge, desktopStatus: status };
}

export interface UseTopicRemoteStageOptions {
  config: ClientConfig; topicId: string | null; agentId: string | null; sessionName: string; takeoverId?: string;
  supported: boolean; unsupportedReason?: string | null; active: boolean; expanded: boolean;
  onControlError?: (reason: string, controllerName?: string) => void; onControlChanged?: () => void;
}
export interface TopicRemoteStageController extends Omit<RemoteStageController, "acquireControl"> { acquireControl: (takeoverId?: string, sessionName?: string, agentId?: string) => void; }

export function useTopicRemoteStage(o: UseTopicRemoteStageOptions): TopicRemoteStageController {
  const ws = o.config.workspaceId ?? "";
  return useStageSocket({
    ...o, canConnect: Boolean(ws && o.config.token && o.topicId && o.agentId && o.sessionName),
    connectKey: `${o.config.baseUrl}|${o.config.token}|${ws}|${o.topicId ?? ""}|${o.agentId ?? ""}|${o.sessionName}`,
    resetFrameKey: `${o.topicId ?? ""}|${o.agentId ?? ""}|${o.sessionName}`, resetPendingKey: o.topicId, batchMessages: true, rejectAcquireWhenUnsupported: true,
    createTicket: (cfg, tid, signal) => createTopicStageTicket(o.config, ws, o.topicId!, { agent_id: o.agentId!, session_name: o.sessionName, ...(tid ? { takeover_id: tid } : {}), ...cfg }, signal),
    downloadScreenshot: async (tid) => (ws && o.topicId && o.agentId ? downloadTopicStageScreenshot(o.config, ws, o.topicId, { agent_id: o.agentId, session_name: o.sessionName, ...(tid ? { takeover_id: tid } : {}), fresh: false }) : ""),
  });
}
