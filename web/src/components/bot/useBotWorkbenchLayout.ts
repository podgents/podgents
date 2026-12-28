import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { ConfigSection } from "@/components/agents/AgentConfigSheet";
import { botConfigDraftChanges, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import type { BotPanelTab } from "@/components/bot/BotPanel";
import { useBelow } from "@/hooks/use-mobile";
import type { MessageAttachment } from "@/lib/conversation";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import type { BotOpenIntent } from "@/providers/botDock";
import { useOptionalNotifications } from "@/providers/notifications";

export interface UseBotWorkbenchLayoutOptions {
  agentId: string;
  isDrawer: boolean;
  inspectorRequest: BotOpenIntent | null;
  onInspectorChange?: (open: boolean) => void;
}

/** Manages responsive inspector visibility, overlay open states, and draft/unread synchronization. */
export function useBotWorkbenchLayout({
  agentId,
  isDrawer,
  inspectorRequest,
  onInspectorChange,
}: UseBotWorkbenchLayoutOptions) {
  const compactPanel = useBelow(isDrawer ? 980 : 1100);
  const compactPanelRef = useRef(compactPanel);
  compactPanelRef.current = compactPanel;

  const matchesRequest = Boolean(
    inspectorRequest && (!inspectorRequest.agentId || inspectorRequest.agentId === agentId),
  );
  const [panelOpen, setPanelOpen] = useState(
    () => !isDrawer || Boolean(matchesRequest && inspectorRequest?.openInspector && !compactPanel),
  );
  const [drawerOpen, setDrawerOpen] = useState(
    () => Boolean(isDrawer && matchesRequest && inspectorRequest?.openInspector && compactPanel),
  );
  const [panelTab, setPanelTab] = useState<BotPanelTab>(() =>
    matchesRequest && inspectorRequest?.panelTab ? inspectorRequest.panelTab : "routines",
  );
  const [configOpen, setConfigOpen] = useState(false);
  const [configSection, setConfigSection] = useState<ConfigSection>("basic");
  const [agentDraftChanges, setAgentDraftChanges] = useState(0);
  const [botConfigDraft, setBotConfigDraft] = useState<BotConfigDraftSession | null>(null);
  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [openRun, setOpenRun] = useState<{ runId: string; topicId: string } | null>(null);
  const [previewAttachment, setPreviewAttachment] = useState<MessageAttachment | null>(null);
  const [previewGallery, setPreviewGallery] = useState<MessageAttachment[] | undefined>(undefined);

  const panelVisible = !compactPanel && panelOpen;
  useEffect(() => {
    onInspectorChange?.(panelVisible);
  }, [onInspectorChange, panelVisible]);

  const botConfigDirty = botConfigDraftChanges(botConfigDraft, agentId) > 0;
  const hasConfigDrafts = botConfigDirty || agentDraftChanges > 0;

  const showEmbeddedDesktopTab = useCallback(() => {
    setPanelTab("desktop");
    if (compactPanelRef.current) setDrawerOpen(true);
    else setPanelOpen(true);
  }, []);

  const openPreview = useCallback((attachment: MessageAttachment, gallery?: MessageAttachment[]) => {
    setPreviewAttachment(attachment);
    setPreviewGallery(gallery);
  }, []);
  const closePreview = useCallback(() => {
    setPreviewAttachment(null);
    setPreviewGallery(undefined);
  }, []);
  const handleOpenConfig = useCallback(() => {
    setConfigSection(botConfigDirty && agentDraftChanges === 0 ? "bot" : "basic");
    setConfigOpen(true);
  }, [agentDraftChanges, botConfigDirty]);
  const handleToggleInspector = useCallback(() => {
    if (compactPanelRef.current) setDrawerOpen((value) => !value);
    else setPanelOpen((value) => !value);
  }, []);
  const handleCloseCompactDrawer = useCallback(() => setDrawerOpen(false), []);
  const handleOpenSubtopicDialog = useCallback(() => setSubtopicOpen(true), []);
  const handleCloseSubtopicDialog = useCallback(() => setSubtopicOpen(false), []);
  const handleCloseRun = useCallback(() => setOpenRun(null), []);
  const handleOpenRunWithTopic = useCallback((runId: string, topicId: string) => setOpenRun({ runId, topicId }), []);

  const resetOverlays = useCallback(() => {
    setOpenRun(null);
    setPreviewAttachment(null);
    setPreviewGallery(undefined);
  }, []);

  const applyInspectorRequest = useCallback(
    (focusStageSurface: (surface: BotStageSurface) => void) => {
      if (!inspectorRequest) return;
      if (inspectorRequest.agentId && inspectorRequest.agentId !== agentId) return;
      if (inspectorRequest.panelTab) setPanelTab(inspectorRequest.panelTab);
      if (inspectorRequest.stageSurface) focusStageSurface(inspectorRequest.stageSurface);
      if (inspectorRequest.openInspector) {
        if (compactPanelRef.current) setDrawerOpen(true);
        else setPanelOpen(true);
      }
    },
    [agentId, inspectorRequest],
  );

  const initialStageSurface =
    matchesRequest && inspectorRequest?.stageSurface ? inspectorRequest.stageSurface : ("browser" as BotStageSurface);
  const inspectorMounted = !isDrawer || (compactPanel ? drawerOpen : panelOpen);

  return useMemo(
    () => ({
      compactPanel, panelOpen, panelVisible, drawerOpen, setDrawerOpen, panelTab, setPanelTab,
      configOpen, setConfigOpen, configSection, setConfigSection, agentDraftChanges, setAgentDraftChanges,
      botConfigDraft, setBotConfigDraft, hasConfigDrafts, subtopicOpen, openRun, setOpenRun,
      previewAttachment, previewGallery, initialStageSurface, inspectorMounted,
      showEmbeddedDesktopTab, openPreview, closePreview, handleOpenConfig, handleToggleInspector,
      handleCloseCompactDrawer, handleOpenSubtopicDialog, handleCloseSubtopicDialog,
      handleCloseRun, handleOpenRunWithTopic, resetOverlays, applyInspectorRequest,
    }),
    [
      compactPanel, panelOpen, panelVisible, drawerOpen, panelTab, configOpen, configSection,
      agentDraftChanges, botConfigDraft, hasConfigDrafts, subtopicOpen, openRun, previewAttachment,
      previewGallery, initialStageSurface, inspectorMounted, showEmbeddedDesktopTab, openPreview,
      closePreview, handleOpenConfig, handleToggleInspector, handleCloseCompactDrawer,
      handleOpenSubtopicDialog, handleCloseSubtopicDialog, handleCloseRun, handleOpenRunWithTopic,
      resetOverlays, applyInspectorRequest,
    ],
  );
}

/** Keeps home-topic run notifications and browser unload draft guards synchronized. */
export function useBotWorkbenchGuards(
  openTopicId: string | null,
  hasUnsavedDrafts: boolean,
) {
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  const clearedTopicRef = useRef<string | null>(null);

  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    const clearIfVisible = () => {
      if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
      if (clearedTopicRef.current === openTopicId) return;
      clearedTopicRef.current = openTopicId;
      void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
    };
    clearIfVisible();
    document.addEventListener("visibilitychange", clearIfVisible);
    return () => document.removeEventListener("visibilitychange", clearIfVisible);
  }, [openTopicId, markNotificationsForTopic]);

  useEffect(() => {
    if (!hasUnsavedDrafts) return;
    const guard = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", guard);
    return () => window.removeEventListener("beforeunload", guard);
  }, [hasUnsavedDrafts]);
}
