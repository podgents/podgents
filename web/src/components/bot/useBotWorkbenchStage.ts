import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import {
  deriveWorkbenchStageModel,
  resolveTakeoverSession,
  stageControlErrorMessageKey,
  type StageTarget,
} from "@/components/bot/botWorkbenchStageModel";
import { useBotWorkbenchTakeovers } from "@/components/bot/useBotWorkbenchTakeovers";
import { useToast } from "@/components/ui/toast";
import { useRemoteStage, type LiveResourceState } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import { HOST_DESKTOP_STAGE_SESSION, VIRTUAL_DESKTOP_STAGE_SESSION, type BotTakeover, type BotView } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import type { DesktopLiveStagePresentation } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";

export interface UseBotWorkbenchStageOptions {
  config: ClientConfig;
  workspaceId: string;
  agentId: string;
  agent: Agent | null;
  machine: Machine | undefined;
  bot: BotView | null;
  botEnabled: boolean;
  currentUserId: string | null;
  compactPanel: boolean;
  panelOpen: boolean;
  drawerOpen: boolean;
  panelTab: string;
  initialStageSurface: BotStageSurface;
  takeoversState: LiveResourceState<BotTakeover[]>;
  reloadBot: () => void;
  reloadWakeups: () => void;
  syncConversationDelta: () => void;
  localizeFailure: (error: unknown, fallbackKey?: string) => string;
  onShowEmbeddedDesktopTab: () => void;
}

/** Manages remote desktop/browser stage surfaces, PiP/modal presentation, and takeover integration. */
export function useBotWorkbenchStage({
  config,
  workspaceId,
  agentId,
  agent,
  machine,
  bot,
  botEnabled,
  currentUserId,
  compactPanel,
  panelOpen,
  drawerOpen,
  panelTab,
  initialStageSurface,
  takeoversState,
  reloadBot,
  reloadWakeups,
  syncConversationDelta,
  localizeFailure,
  onShowEmbeddedDesktopTab,
}: UseBotWorkbenchStageOptions) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [stageExpanded, setStageExpanded] = useState(false);
  const [stageFloatingOpen, setStageFloatingOpen] = useState(false);
  const [stageFloatingCollapsed, setStageFloatingCollapsed] = useState(false);
  const [remoteStagePresentation, setRemoteStagePresentation] = useState<DesktopLiveStagePresentation>("embedded");
  const [stageTarget, setStageTarget] = useState<StageTarget | null>(null);
  const [stageSurface, setStageSurface] = useState<BotStageSurface>(initialStageSurface);

  const youAreControllerRef = useRef(false);
  const releaseControlRef = useRef<() => void>(() => undefined);
  const isController = useCallback(() => youAreControllerRef.current, []);
  const releaseRemoteControl = useCallback(() => releaseControlRef.current(), []);

  const takeoverCtl = useBotWorkbenchTakeovers({
    config,
    workspaceId,
    agentId,
    bot,
    takeoversState,
    stageTarget,
    setStageTarget,
    reloadBot,
    reloadWakeups,
    syncConversationDelta,
    localizeFailure,
    isController,
    releaseRemoteControl,
  });

  const model = useMemo(
    () =>
      deriveWorkbenchStageModel({
        agent,
        machine,
        bot,
        botEnabled,
        currentUserId,
        stageSurface,
        activeStageTarget: takeoverCtl.activeStageTarget,
        primaryActiveTakeover: takeoverCtl.primaryActiveTakeover,
      }),
    [
      agent,
      machine,
      bot,
      botEnabled,
      currentUserId,
      stageSurface,
      takeoverCtl.activeStageTarget,
      takeoverCtl.primaryActiveTakeover,
    ],
  );

  const handleStageSurfaceChange = useCallback(
    (surface: BotStageSurface) => {
      setStageSurface(surface);
      setStageTarget(
        surface === "virtual"
          ? { sessionName: model.remotePoolStageSession || VIRTUAL_DESKTOP_STAGE_SESSION }
          : surface === "desktop"
            ? { sessionName: HOST_DESKTOP_STAGE_SESSION }
            : { sessionName: model.defaultBrowserSession },
      );
    },
    [model.defaultBrowserSession, model.remotePoolStageSession],
  );

  const desktopTabShowing = (compactPanel ? drawerOpen : panelOpen) && panelTab === "desktop";
  const floatingViewportVisible = stageFloatingOpen && !stageFloatingCollapsed;
  const remoteStageActive = Boolean(
    botEnabled &&
      model.showStageSurfaces &&
      (stageExpanded ||
        floatingViewportVisible ||
        (desktopTabShowing && !(remoteStagePresentation === "floating" && stageFloatingOpen))),
  );

  // Refresh Bot status when opening the remote virtual desktop view so CLI lease changes appear immediately.
  const prevRemotePoolViewRef = useRef(false);
  useEffect(() => {
    const viewingRemotePool = Boolean(remoteStageActive && model.isRemotePoolMode);
    if (viewingRemotePool && !prevRemotePoolViewRef.current) reloadBot();
    prevRemotePoolViewRef.current = viewingRemotePool;
  }, [remoteStageActive, model.isRemotePoolMode, reloadBot]);

  const handleRemoteStagePresentationChange = useCallback(
    (next: DesktopLiveStagePresentation) => {
      setRemoteStagePresentation(next);
      if (next === "floating") {
        setStageFloatingOpen(true);
        setStageFloatingCollapsed(false);
      } else {
        setStageFloatingOpen(false);
        setStageFloatingCollapsed(false);
        onShowEmbeddedDesktopTab();
      }
    },
    [onShowEmbeddedDesktopTab],
  );

  const handleControlError = useCallback(
    (reason: string, controllerName?: string) => {
      if (reason === "stage_control_occupied" || reason === "takeover_already_controlled") {
        toast({
          message: controllerName
            ? t("bot.takeover.occupiedToast", { name: controllerName })
            : t("bot.takeover.occupiedGeneric"),
          tone: "error",
        });
        return;
      }
      toast({ message: t(stageControlErrorMessageKey(reason)), tone: "error" });
    },
    [t, toast],
  );

  const handleControlChanged = useCallback(() => {
    takeoverCtl.reloadTakeovers();
    reloadBot();
  }, [reloadBot, takeoverCtl.reloadTakeovers]);

  const handleStageError = useCallback(
    (reason: string) => {
      if (reason === "vdesktop_not_leased" || reason === "machine_offline") reloadBot();
    },
    [reloadBot],
  );

  const handleStageReconnect = useCallback(() => {
    if (model.isRemotePoolMode) reloadBot();
  }, [model.isRemotePoolMode, reloadBot]);

  const remoteStage = useRemoteStage({
    config,
    agentId,
    sessionName: model.effectiveStageSession,
    takeoverId: takeoverCtl.primaryActiveTakeover?.id,
    supported: model.remoteStageSupported,
    unsupportedReason: model.remoteStageUnsupportedReason,
    active: remoteStageActive,
    expanded: stageExpanded,
    onControlError: handleControlError,
    onControlChanged: handleControlChanged,
    onStageError: handleStageError,
    onReconnect: handleStageReconnect,
  });
  youAreControllerRef.current = remoteStage.youAreController;
  releaseControlRef.current = remoteStage.releaseControl;

  const handleDesktopButton = useCallback(() => {
    if (remoteStagePresentation === "floating") {
      setStageFloatingOpen((open) => !open);
      return;
    }
    onShowEmbeddedDesktopTab();
  }, [onShowEmbeddedDesktopTab, remoteStagePresentation]);

  const resolveTakeoverSessionName = useCallback(
    (takeover: BotTakeover) =>
      resolveTakeoverSession(takeover, model.defaultBrowserSession, model.isRemotePoolMode, model.remotePoolStageSession),
    [model.defaultBrowserSession, model.isRemotePoolMode, model.remotePoolStageSession],
  );

  const handleOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => {
      setStageTarget({ sessionName: resolveTakeoverSessionName(takeover), takeoverId: takeover.id });
      setStageExpanded(true);
    },
    [resolveTakeoverSessionName],
  );

  const handleTakeTakeoverScreen = useCallback(
    (takeover: BotTakeover) => {
      if (!workspaceId) return;
      const nextSession = resolveTakeoverSessionName(takeover);
      setStageTarget({ sessionName: nextSession, takeoverId: takeover.id });
      setStageExpanded(true);
      if (model.remoteStageSupported) remoteStage.acquireControl(takeover.id, nextSession);
    },
    [model.remoteStageSupported, remoteStage.acquireControl, resolveTakeoverSessionName, workspaceId],
  );

  const handleSaveScreenshotClick = useCallback(() => {
    void remoteStage
      .saveScreenshot(takeoverCtl.primaryActiveTakeover?.id)
      .then(() => toast({ message: t("bot.desktop.screenshotSaved") }))
      .catch((error: unknown) => toast({ message: localizeFailure(error), tone: "error" }));
  }, [localizeFailure, remoteStage.saveScreenshot, t, takeoverCtl.primaryActiveTakeover?.id, toast]);

  const handleExpandRemoteStage = useCallback(() => {
    setStageTarget({
      sessionName: model.effectiveStageSession || model.defaultBrowserSession,
      takeoverId: takeoverCtl.primaryActiveTakeover?.id,
    });
    setStageExpanded(true);
  }, [model.defaultBrowserSession, model.effectiveStageSession, takeoverCtl.primaryActiveTakeover?.id]);

  const handleCloseFloatingStage = useCallback(() => {
    setStageFloatingOpen(false);
    setStageFloatingCollapsed(false);
    setRemoteStagePresentation("embedded");
  }, []);

  const handleStageDialogOpenChange = useCallback((open: boolean) => {
    setStageExpanded(open);
    if (!open) setStageTarget(null);
  }, []);

  const handleDockFloatingStage = useCallback(
    () => handleRemoteStagePresentationChange("embedded"),
    [handleRemoteStagePresentationChange],
  );

  const resetStageState = useCallback(() => {
    setStageExpanded(false);
    setStageFloatingOpen(false);
    setStageFloatingCollapsed(false);
    setRemoteStagePresentation("embedded");
    setStageTarget(null);
    setStageSurface("browser");
  }, []);

  const focusStageSurface = useCallback((surface: BotStageSurface) => {
    setStageTarget(null);
    setStageSurface(surface);
  }, []);

  const stageSurfaceChangeHandler = model.availableStageSurfaces.length > 1 ? handleStageSurfaceChange : undefined;
  const primaryTakeoverBusy = Boolean(
    takeoverCtl.primaryActiveTakeover && takeoverCtl.takeoverBusyId === takeoverCtl.primaryActiveTakeover.id,
  );
  const desktopActive =
    stageExpanded ||
    stageFloatingOpen ||
    ((compactPanel ? drawerOpen : !compactPanel && panelOpen) && panelTab === "desktop");

  const conversationTakeovers = useMemo(
    () => ({
      canOpenScreen: model.canOpenTakeoverScreen,
      defaultBrowserSession: model.defaultBrowserSession,
      byId: takeoverCtl.takeoverById,
      active: takeoverCtl.activeTakeovers,
      busyId: takeoverCtl.takeoverBusyId,
      onTakeScreen: handleTakeTakeoverScreen,
      onOpenScreen: handleOpenTakeoverScreen,
      onRelease: takeoverCtl.handleReleaseTakeover,
      onComplete: takeoverCtl.handleCompleteTakeover,
      onSkip: takeoverCtl.handleSkipTakeover,
    }),
    [
      handleOpenTakeoverScreen,
      handleTakeTakeoverScreen,
      model.canOpenTakeoverScreen,
      model.defaultBrowserSession,
      takeoverCtl.activeTakeovers,
      takeoverCtl.handleCompleteTakeover,
      takeoverCtl.handleReleaseTakeover,
      takeoverCtl.handleSkipTakeover,
      takeoverCtl.takeoverBusyId,
      takeoverCtl.takeoverById,
    ],
  );

  const overlayStage = useMemo(
    () => ({
      showStageSurfaces: model.showStageSurfaces,
      stageFloatingOpen,
      stageExpanded,
      stageFloatingCollapsed,
      onStageFloatingCollapsedChange: setStageFloatingCollapsed,
      remoteStage,
      virtualDesktopEnabled: model.virtualDesktopEnabled,
      availableStageSurfaces: model.availableStageSurfaces,
      resolvedStageSurface: model.resolvedStageSurface,
      onStageSurfaceChange: stageSurfaceChangeHandler,
      primaryActiveTakeover: takeoverCtl.primaryActiveTakeover,
      takeoverBusy: primaryTakeoverBusy,
      onDockFloatingStage: handleDockFloatingStage,
      onExpandRemoteStage: handleExpandRemoteStage,
      onCloseFloatingStage: handleCloseFloatingStage,
      onStageDialogOpenChange: handleStageDialogOpenChange,
      onSaveScreenshot: handleSaveScreenshotClick,
      onCompleteTakeover: takeoverCtl.handleCompleteTakeover,
      onSkipTakeover: takeoverCtl.handleSkipTakeover,
    }),
    [
      handleCloseFloatingStage,
      handleDockFloatingStage,
      handleExpandRemoteStage,
      handleSaveScreenshotClick,
      handleStageDialogOpenChange,
      model.availableStageSurfaces,
      model.resolvedStageSurface,
      model.showStageSurfaces,
      model.virtualDesktopEnabled,
      primaryTakeoverBusy,
      remoteStage,
      stageExpanded,
      stageFloatingCollapsed,
      stageFloatingOpen,
      stageSurfaceChangeHandler,
      takeoverCtl.handleCompleteTakeover,
      takeoverCtl.handleSkipTakeover,
      takeoverCtl.primaryActiveTakeover,
    ],
  );

  return {
    stageExpanded,
    stageFloatingOpen,
    remoteStagePresentation,
    primaryActiveTakeover: takeoverCtl.primaryActiveTakeover,
    pendingTakeoverCount: takeoverCtl.pendingTakeoverCount,
    primaryTakeoverBusy,
    availableStageSurfaces: model.availableStageSurfaces,
    resolvedStageSurface: model.resolvedStageSurface,
    stageSurfaceChangeHandler,
    desktopActive,
    remoteStage,
    conversationTakeovers,
    overlayStage,
    handleRemoteStagePresentationChange,
    handleDesktopButton,
    handleCompleteTakeover: takeoverCtl.handleCompleteTakeover,
    handleSkipTakeover: takeoverCtl.handleSkipTakeover,
    handleSaveScreenshotClick,
    handleExpandRemoteStage,
    resetStageState,
    focusStageSurface,
  };
}
