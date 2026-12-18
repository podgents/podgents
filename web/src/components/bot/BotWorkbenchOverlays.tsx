import { memo, useCallback } from "react";

import type { ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentSettingsDrawer } from "@/components/agents/AgentSettingsDrawer";
import type { BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { BotStageDialog } from "@/components/bot/BotStageDialog";
import type { useBotWorkbenchLayout } from "@/components/bot/useBotWorkbenchLayout";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { useToast } from "@/components/ui/toast";
import type { RemoteStageController } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import type { BotTakeover, BotView } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import type { MessageAttachment, Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { navigate, replaceHash } from "@/lib/router";

export interface BotWorkbenchSettingsDrawerProps {
  agent: Agent;
  isDrawer: boolean;
  members: Member[];
  machines: Machine[];
  canManage: boolean;
  open: boolean;
  section: ConfigSection;
  botView?: BotView;
  onReloadBot?: () => void;
  onBotDataUpdate?: (next: BotView) => void;
  onOpenChange: (open: boolean) => void;
  onSectionChange: (section: ConfigSection) => void;
  botConfigDraft: BotConfigDraftSession | null;
  onBotConfigDraftChange: (draft: BotConfigDraftSession | null) => void;
  onAgentDraftChangesChange: (count: number) => void;
  onReloadAgent: () => void;
  onInvalidateCaches: () => void;
  onNavigateOut: (path: string) => void;
  onClose?: () => void;
}

/** Shared Agent/Bot settings drawer with archive/disable navigation handling for both active and restricted states. */
export const BotWorkbenchSettingsDrawer = memo(function BotWorkbenchSettingsDrawer({
  agent,
  isDrawer,
  members,
  machines,
  canManage,
  open,
  section,
  botView,
  onReloadBot,
  onBotDataUpdate,
  onOpenChange,
  onSectionChange,
  botConfigDraft,
  onBotConfigDraftChange,
  onAgentDraftChangesChange,
  onReloadAgent,
  onInvalidateCaches,
  onNavigateOut,
  onClose,
}: BotWorkbenchSettingsDrawerProps) {
  const redirectToAgentDetail = useCallback(() => {
    onOpenChange(false);
    if (isDrawer) {
      onClose?.();
      navigate(`agents/${agent.id}`);
    } else {
      replaceHash(`agents/${agent.id}`);
    }
  }, [agent.id, isDrawer, onClose, onOpenChange]);

  const handleAgentMutated = useCallback(
    (updated?: Agent) => {
      if (updated?.archived_at) {
        redirectToAgentDetail();
        return;
      }
      onReloadAgent();
      onReloadBot?.();
      onInvalidateCaches();
    },
    [onInvalidateCaches, onReloadAgent, onReloadBot, redirectToAgentDetail],
  );

  const handleBotChanged = useCallback(
    (next: BotView) => {
      onBotDataUpdate?.(next);
      onReloadAgent();
      onInvalidateCaches();
      if (!next.enabled) {
        redirectToAgentDetail();
      }
    },
    [onBotDataUpdate, onInvalidateCaches, onReloadAgent, redirectToAgentDetail],
  );

  const handleDuplicated = useCallback(
    (copy: Agent) => onNavigateOut(`agents/${copy.id}`),
    [onNavigateOut],
  );

  return (
    <AgentSettingsDrawer
      agent={agent}
      members={members}
      machines={machines}
      canManage={canManage}
      open={open}
      section={section}
      onOpenChange={onOpenChange}
      onSectionChange={onSectionChange}
      botView={botView}
      onReloadBot={onReloadBot}
      botConfigDraft={botConfigDraft}
      onBotConfigDraftChange={onBotConfigDraftChange}
      showOpenWorkbench={false}
      showLifecycleActions
      onAgentDraftChangesChange={onAgentDraftChangesChange}
      onAgentMutated={handleAgentMutated}
      onBotChanged={handleBotChanged}
      onDuplicated={handleDuplicated}
    />
  );
});

export interface BotWorkbenchStageOverlayProps {
  showStageSurfaces: boolean;
  stageFloatingOpen: boolean;
  stageExpanded: boolean;
  stageFloatingCollapsed: boolean;
  onStageFloatingCollapsedChange: (collapsed: boolean) => void;
  remoteStage: RemoteStageController;
  virtualDesktopEnabled: boolean;
  availableStageSurfaces: BotStageSurface[];
  resolvedStageSurface: BotStageSurface;
  onStageSurfaceChange?: (surface: BotStageSurface) => void;
  primaryActiveTakeover: BotTakeover | null;
  takeoverBusy: boolean;
  onDockFloatingStage: () => void;
  onExpandRemoteStage: () => void;
  onCloseFloatingStage: () => void;
  onStageDialogOpenChange: (open: boolean) => void;
  onSaveScreenshot: () => void;
  onCompleteTakeover: (takeover: BotTakeover, note: string) => void;
  onSkipTakeover: (takeover: BotTakeover, note: string) => void;
}

export interface BotWorkbenchOverlaysProps {
  config: ClientConfig;
  agent: Agent;
  bot: BotView;
  isDrawer: boolean;
  members: Member[];
  machines: Machine[];
  agents: Agent[];
  canManage: boolean;
  currentUserId: string | null;
  homeTopicId: string | null;
  topic: Topic | null;
  layout: ReturnType<typeof useBotWorkbenchLayout>;
  onReloadAgent: () => void;
  onReloadBot: () => void;
  onBotDataUpdate: (next: BotView) => void;
  onInvalidateCaches: () => void;
  onSyncConversationDelta: () => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  stage: BotWorkbenchStageOverlayProps;
  onNavigateOut: (path: string) => void;
  onClose?: () => void;
}

/** Hosts all secondary dialogs and floating stage surfaces for an active Bot workbench. */
export const BotWorkbenchOverlays = memo(function BotWorkbenchOverlays({
  config,
  agent,
  bot,
  isDrawer,
  members,
  machines,
  agents,
  canManage,
  currentUserId,
  homeTopicId,
  topic,
  layout,
  onReloadAgent,
  onReloadBot,
  onBotDataUpdate,
  onInvalidateCaches,
  onSyncConversationDelta,
  onDownloadAttachment,
  stage,
  onNavigateOut,
  onClose,
}: BotWorkbenchOverlaysProps) {
  const { t } = useI18n();
  const { toast } = useToast();

  const handleSubtopicCreated = useCallback(
    (subtopic: Topic) => {
      layout.handleCloseSubtopicDialog();
      toast({ message: t("chat.subtopicCreated") });
      onSyncConversationDelta();
      onNavigateOut(`topics/${subtopic.id}`);
    },
    [layout.handleCloseSubtopicDialog, onNavigateOut, onSyncConversationDelta, t, toast],
  );

  return (
    <>
      <BotWorkbenchSettingsDrawer
        agent={agent}
        isDrawer={isDrawer}
        members={members}
        machines={machines}
        canManage={canManage}
        open={layout.configOpen}
        section={layout.configSection}
        botView={bot}
        onReloadBot={onReloadBot}
        onBotDataUpdate={onBotDataUpdate}
        onOpenChange={layout.setConfigOpen}
        onSectionChange={layout.setConfigSection}
        botConfigDraft={layout.botConfigDraft}
        onBotConfigDraftChange={layout.setBotConfigDraft}
        onAgentDraftChangesChange={layout.setAgentDraftChanges}
        onReloadAgent={onReloadAgent}
        onInvalidateCaches={onInvalidateCaches}
        onNavigateOut={onNavigateOut}
        onClose={onClose}
      />

      {topic ? (
        <SubtopicDialog
          open={layout.subtopicOpen}
          config={config}
          topic={topic}
          agents={agents}
          members={members}
          onClose={layout.handleCloseSubtopicDialog}
          onCreated={handleSubtopicCreated}
        />
      ) : null}

      <AttachmentPreviewDialog
        attachment={layout.previewAttachment}
        gallery={layout.previewGallery}
        config={config}
        onClose={layout.closePreview}
        onDownload={onDownloadAttachment}
      />

      {layout.openRun && layout.openRun.topicId ? (
        <RunDetailDialog
          key={layout.openRun.runId}
          topicId={layout.openRun.topicId}
          runId={layout.openRun.runId}
          config={config}
          participants={layout.openRun.topicId === homeTopicId ? topic?.participants : undefined}
          onClose={layout.handleCloseRun}
        />
      ) : null}

      {stage.showStageSurfaces ? (
        <>
          <BotFloatingStageWindow
            open={stage.stageFloatingOpen && !stage.stageExpanded}
            agentName={agent.name}
            stage={stage.remoteStage}
            virtualDesktopEnabled={stage.virtualDesktopEnabled}
            stageSurfaces={stage.availableStageSurfaces}
            stageSurface={stage.resolvedStageSurface}
            onStageSurfaceChange={stage.onStageSurfaceChange}
            activeTakeover={stage.primaryActiveTakeover}
            collapsed={stage.stageFloatingCollapsed}
            onCollapsedChange={stage.onStageFloatingCollapsedChange}
            onDock={stage.onDockFloatingStage}
            onExpand={stage.onExpandRemoteStage}
            onClose={stage.onCloseFloatingStage}
          />
          <BotStageDialog
            open={stage.stageExpanded}
            onOpenChange={stage.onStageDialogOpenChange}
            agentName={agent.name}
            stage={stage.remoteStage}
            virtualDesktopEnabled={stage.virtualDesktopEnabled}
            stageSurfaces={stage.availableStageSurfaces}
            stageSurface={stage.resolvedStageSurface}
            onStageSurfaceChange={stage.onStageSurfaceChange}
            activeTakeover={stage.primaryActiveTakeover}
            currentUserId={currentUserId}
            canManage={canManage}
            takeoverBusy={stage.takeoverBusy}
            onSaveScreenshot={stage.onSaveScreenshot}
            onCompleteTakeover={stage.onCompleteTakeover}
            onSkipTakeover={stage.onSkipTakeover}
          />
        </>
      ) : null}
    </>
  );
});
