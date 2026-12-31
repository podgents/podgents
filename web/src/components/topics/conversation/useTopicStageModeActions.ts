import { useCallback, type Dispatch, type MutableRefObject, type SetStateAction } from "react";

import type { TopicStageSurface } from "@/components/topics/TopicStagePanel";
import { useToast } from "@/components/ui/toast";
import type { useTopicRemoteStage } from "@/hooks/useTopicStage";
import {
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  type BotTakeover,
} from "@/lib/bot";
import type { Topic } from "@/lib/conversation";
import type {
  DesktopLiveStageBridge,
  DesktopLiveStageSessionSummary,
  DesktopLiveStageStatus,
  StageDisplayMode,
} from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { defaultTopicBrowserSessionName } from "@/lib/topicStage";
import { localizeTopicFailure } from "../topicMutations";

export interface UseTopicStageModeActionsParams {
  topic: Topic | null;
  stageDisplayMode: StageDisplayMode;
  setStageDisplayMode: (mode: StageDisplayMode) => Promise<void>;
  desktopBridge: DesktopLiveStageBridge | null;
  desktopStatus: DesktopLiveStageStatus | null;
  isLocalDesktopHost: boolean;
  useNativeFloatingStage: boolean;
  topicLocalSessions: DesktopLiveStageSessionSummary[];
  resolvedStageSurface: TopicStageSurface;
  compactDetail: boolean;
  compactDetailRef: MutableRefObject<boolean>;
  latestLocalActivityAt: number;
  latestLocalActivityAtRef: MutableRefObject<number>;
  dismissedLocalActivityRef: MutableRefObject<number>;
  explicitStageLockRef: MutableRefObject<{ pendingTopic: boolean; activityAt: number }>;
  remoteStage: ReturnType<typeof useTopicRemoteStage>;
  primaryActiveTakeover: BotTakeover | null;
  setSelectedStageAgentId: Dispatch<SetStateAction<string | null>>;
  setStageSurface: Dispatch<SetStateAction<TopicStageSurface>>;
  setTakeoverTarget: Dispatch<SetStateAction<{ takeoverId: string; sessionName: string } | null>>;
  setStageOpen: Dispatch<SetStateAction<boolean>>;
  setStageExpanded: Dispatch<SetStateAction<boolean>>;
  setStageDrawerOpen: Dispatch<SetStateAction<boolean>>;
  onCloseDetailColumn: () => void;
}

/** Provides user-facing callbacks for switching stage agents, surfaces, display modes, and takeovers. */
export function useTopicStageModeActions({
  topic,
  stageDisplayMode,
  setStageDisplayMode,
  desktopBridge,
  desktopStatus,
  isLocalDesktopHost,
  useNativeFloatingStage,
  topicLocalSessions,
  resolvedStageSurface,
  compactDetail,
  compactDetailRef,
  latestLocalActivityAt,
  latestLocalActivityAtRef,
  dismissedLocalActivityRef,
  explicitStageLockRef,
  remoteStage,
  primaryActiveTakeover,
  setSelectedStageAgentId,
  setStageSurface,
  setTakeoverTarget,
  setStageOpen,
  setStageExpanded,
  setStageDrawerOpen,
  onCloseDetailColumn,
}: UseTopicStageModeActionsParams) {
  const { t } = useI18n();
  const { toast } = useToast();

  const handleSelectStageAgent = useCallback(
    (agentId: string) => {
      explicitStageLockRef.current = { pendingTopic: false, activityAt: latestLocalActivityAtRef.current };
      setSelectedStageAgentId(agentId);
    },
    [explicitStageLockRef, latestLocalActivityAtRef, setSelectedStageAgentId],
  );

  const handleSelectStageSurface = useCallback(
    (surface: TopicStageSurface) => {
      explicitStageLockRef.current = { pendingTopic: false, activityAt: latestLocalActivityAtRef.current };
      setStageSurface(surface);
    },
    [explicitStageLockRef, latestLocalActivityAtRef, setStageSurface],
  );

  const handleStageModeChange = useCallback(
    (nextMode: StageDisplayMode) => {
      const targetLocalId =
        topicLocalSessions.find((s) => s.kind === resolvedStageSurface)?.id ?? topicLocalSessions[0]?.id ?? "";
      const modeUpdate = setStageDisplayMode(nextMode);
      if (nextMode === "window") {
        if (isLocalDesktopHost && desktopBridge) {
          setStageOpen(false);
          setStageDrawerOpen(false);
          setStageExpanded(false);
          void modeUpdate.then(() => desktopBridge.open("mini", targetLocalId || undefined));
          return;
        }
        void modeUpdate;
        setStageDrawerOpen(false);
        setStageOpen(true);
        return;
      }
      void modeUpdate;
      dismissedLocalActivityRef.current = 0;
      setStageExpanded(false);
      if (compactDetailRef.current) {
        setStageDrawerOpen(true);
      } else {
        onCloseDetailColumn();
        setStageOpen(true);
      }
    },
    [
      topicLocalSessions,
      resolvedStageSurface,
      setStageDisplayMode,
      isLocalDesktopHost,
      desktopBridge,
      dismissedLocalActivityRef,
      compactDetailRef,
      onCloseDetailColumn,
      setStageOpen,
      setStageDrawerOpen,
      setStageExpanded,
    ],
  );

  const handleToggleStageButton = useCallback(() => {
    if (useNativeFloatingStage && desktopBridge) {
      if (desktopStatus?.visible && desktopStatus.mode !== "collapsed") {
        void desktopBridge.hide();
      } else {
        const targetLocalId =
          topicLocalSessions.find((s) => s.kind === resolvedStageSurface)?.id ?? topicLocalSessions[0]?.id ?? "";
        void desktopBridge.open("mini", targetLocalId || undefined);
      }
      return;
    }
    if (stageDisplayMode === "window") {
      setStageOpen((prev) => {
        if (prev) setStageExpanded(false);
        return !prev;
      });
      return;
    }
    if (compactDetail) {
      setStageDrawerOpen((prev) => !prev);
      return;
    }
    setStageOpen((prev) => {
      const next = !prev;
      if (next) onCloseDetailColumn();
      else dismissedLocalActivityRef.current = Math.max(dismissedLocalActivityRef.current, latestLocalActivityAt);
      return next;
    });
  }, [
    useNativeFloatingStage,
    stageDisplayMode,
    desktopBridge,
    desktopStatus?.visible,
    desktopStatus?.mode,
    topicLocalSessions,
    resolvedStageSurface,
    compactDetail,
    latestLocalActivityAt,
    dismissedLocalActivityRef,
    onCloseDetailColumn,
    setStageOpen,
    setStageExpanded,
    setStageDrawerOpen,
  ]);

  const handleCloseStage = useCallback(() => {
    dismissedLocalActivityRef.current = Math.max(dismissedLocalActivityRef.current, latestLocalActivityAt);
    setStageOpen(false);
    setStageDrawerOpen(false);
    setStageExpanded(false);
  }, [dismissedLocalActivityRef, latestLocalActivityAt, setStageOpen, setStageDrawerOpen, setStageExpanded]);

  const handleSaveStageScreenshot = useCallback(async () => {
    try {
      await remoteStage.saveScreenshot(primaryActiveTakeover?.id);
      toast({ message: t("bot.desktop.screenshotSaved") });
    } catch (error) {
      toast({ message: localizeTopicFailure(error, t, "error.unavailable"), tone: "error" });
    }
  }, [remoteStage, primaryActiveTakeover?.id, toast, t]);

  const openTakeoverInTopicStage = useCallback(
    (takeover: BotTakeover) => {
      const requested = takeover.session_name?.trim() || defaultTopicBrowserSessionName(topic, takeover.agent_id, true);
      const targetSurface: TopicStageSurface = isVirtualDesktopStageSession(requested)
        ? "virtual"
        : isHostDesktopStageSession(requested)
          ? "desktop"
          : "browser";
      setSelectedStageAgentId(takeover.agent_id);
      setStageSurface(targetSurface);
      setTakeoverTarget({ takeoverId: takeover.id, sessionName: requested });
      onCloseDetailColumn();
      if (useNativeFloatingStage && desktopBridge && targetSurface !== "virtual") {
        void desktopBridge.open("expanded");
      } else {
        setStageExpanded(true);
      }
      return targetSurface === "virtual"
        ? VIRTUAL_DESKTOP_STAGE_SESSION
        : targetSurface === "desktop"
          ? HOST_DESKTOP_STAGE_SESSION
          : requested;
    },
    [
      topic,
      useNativeFloatingStage,
      desktopBridge,
      onCloseDetailColumn,
      setSelectedStageAgentId,
      setStageSurface,
      setTakeoverTarget,
      setStageExpanded,
    ],
  );

  return {
    handleSelectStageAgent,
    handleSelectStageSurface,
    handleStageModeChange,
    handleToggleStageButton,
    handleCloseStage,
    handleSaveStageScreenshot,
    openTakeoverInTopicStage,
  };
}
