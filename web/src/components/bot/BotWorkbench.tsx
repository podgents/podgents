import { useCallback, useEffect, useMemo, useRef } from "react";

import { BotWorkbenchConversation } from "@/components/bot/BotWorkbenchConversation";
import {
  BotWorkbenchAccessFailure,
  BotWorkbenchDisabledState,
  BotWorkbenchFallbackShell,
  BotWorkbenchRestrictedState,
} from "@/components/bot/BotWorkbenchFallback";
import { BotWorkbenchHeader } from "@/components/bot/BotWorkbenchHeader";
import {
  BotWorkbenchInspectorInline,
  BotWorkbenchInspectorSheet,
} from "@/components/bot/BotWorkbenchInspector";
import { BotWorkbenchOverlays } from "@/components/bot/BotWorkbenchOverlays";
import { useBotWorkbenchActions } from "@/components/bot/useBotWorkbenchActions";
import { useBotWorkbenchInspector } from "@/components/bot/useBotWorkbenchInspector";
import { useBotWorkbenchGuards, useBotWorkbenchLayout } from "@/components/bot/useBotWorkbenchLayout";
import { useBotWorkbenchStage } from "@/components/bot/useBotWorkbenchStage";
import { memberName } from "@/components/settings/shared";
import { usePageCrumb } from "@/components/shell/AppShell";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries } from "@/components/topics/messageDelivery";
import { StatePanel } from "@/components/ui/state-panel";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { scopedDraftKey } from "@/lib/composerDraft";
import { useBot, useBotTakeovers, useLiveStage } from "@/hooks/useBot";
import { useAgent, useAgents, useMachines } from "@/hooks/useCatalog";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useConversation } from "@/hooks/useConversation";
import { useMembers } from "@/hooks/useMembers";
import type { Agent, Machine } from "@/lib/catalog";
import { isActiveRun, type MessageAttachment } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { applyWorkStates, describeWorkItems } from "@/lib/workQueue";
import type { BotOpenIntent } from "@/providers/botDock";
import { usePreferences } from "@/providers/preferences";

const EMPTY_MACHINES: Machine[] = [];

export interface BotWorkbenchProps {
  agentId: string;
  /** Full route page or compact slide-over side drawer. */
  mode?: "page" | "drawer";
  /** Optional shared workspace SSE stream so drawer mode reuses the dock stream instead of opening another connection. */
  stream?: ReturnType<typeof useEventStream>;
  /** Enabled workspace Bots offered in the inline switcher when running inside the side drawer. */
  bots?: Agent[];
  /** Optional imperative request to focus a specific inspector tab or stage surface in drawer mode. */
  inspectorRequest?: BotOpenIntent | null;
  onSelectBot?: (agentId: string) => void;
  onClose?: () => void;
  onExpandFullPage?: (agentId: string) => void;
  /** Reports when the side-by-side inspector panel is open so a drawer host can adjust its width. */
  onInspectorChange?: (open: boolean) => void;
}

/**
 * Reusable always-on Bot workbench shared by the full route (`#/agents/{id}/bot`)
 * and the global topbar side drawer.
 *
 * Hosts the Bot's persistent home conversation (`MessageStream` + `Composer`) alongside
 * an on-demand inspector for routines, to-dos, memory, and live desktop takeover controls.
 */
export function BotWorkbench({
  agentId,
  mode = "page",
  stream: sharedStream,
  bots,
  inspectorRequest = null,
  onSelectBot,
  onClose,
  onExpandFullPage,
  onInspectorChange,
}: BotWorkbenchProps) {
  const isDrawer = mode === "drawer";
  const { t } = useI18n();
  const session = useSession();
  const { timeZone: profileZone } = usePreferences();
  const workspaceId = session.config.workspaceId ?? "";

  const metaState = useMeta(session.config);
  const ownStream = useEventStream(
    session.config,
    !sharedStream && Boolean(session.config.workspaceId && session.config.token),
    { stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta) },
  );
  const stream = sharedStream ?? ownStream;

  const agentState = useAgent(session.config, agentId);
  const agentsState = useAgents(session.config);
  const machinesState = useMachines(session.config);
  const { members } = useMembers(session.config);
  const liveStage = useLiveStage();

  const agent =
    agentState.data?.id === agentId
      ? agentState.data
      : agentState.failure
        ? null
        : (bots?.find((item) => item.id === agentId) ?? null);
  const canUseBot = agent ? agent.can_use : true;
  const botState = useBot(session.config, agentId, { enabled: !agentState.failure && canUseBot, stream });
  const bot = botState.data?.agent_id === agentId ? botState.data : null;
  const botEnabled = Boolean(agent?.can_use && bot?.enabled && bot.home_topic_id);
  const homeTopicId = botEnabled ? (bot?.home_topic_id ?? null) : null;

  const creatorDisplayName = useMemo(() => {
    if (!agent?.created_by) return null;
    const member = members.find((item) => item.user_id === agent.created_by);
    return member ? memberName(member) : null;
  }, [agent?.created_by, members]);

  usePageCrumb(!isDrawer && agent ? [agent.name] : null);

  const currentUserId = session.user?.id ?? null;
  const draftScope = useMemo(() => ({ userId: currentUserId, workspaceId }), [currentUserId, workspaceId]);
  const draftKey = homeTopicId ? scopedDraftKey(homeTopicId, draftScope) : "__none__";
  const layout = useBotWorkbenchLayout({ agentId, isDrawer, inspectorRequest, onInspectorChange });
  const takeoversState = useBotTakeovers(session.config, agentId, { enabled: botEnabled, stream });
  const conversation = useConversation(session.config, homeTopicId, stream);
  const attachmentDraft = useAttachmentDraft(session.config, draftKey);

  const canManage = Boolean(agent && (agent.created_by === currentUserId || session.can("workspace.agent.manage_any")));
  const canManageAutomation = session.can("collab.automation.manage");
  const agents = useMemo(() => agentsState.data ?? (agent ? [agent] : []), [agentsState.data, agent]);
  const machines = machinesState.data ?? EMPTY_MACHINES;
  const machine = useMemo(() => machines.find((item) => item.id === agent?.machine_id), [machines, agent?.machine_id]);

  const topic = conversation.topic;
  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(
    () => applyWorkStates(conversation.presence, workStates),
    [conversation.presence, workStates],
  );
  const activeRuns = useMemo(() => conversation.runs.filter((run) => isActiveRun(run.state)), [conversation.runs]);
  const deliveries = useMemo(
    () =>
      deriveMessageDeliveries(
        conversation.messages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [conversation.messages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );

  const syncConversationDelta = useCallback(() => void conversation.actions.sync("delta"), [conversation.actions]);
  const reloadWakeupsRef = useRef<() => void>(() => undefined);
  const reloadWakeups = useCallback(() => reloadWakeupsRef.current(), []);

  const actions = useBotWorkbenchActions({
    config: session.config,
    draftKey,
    draftScope,
    workspaceId,
    agentId,
    isDrawer,
    canManage,
    profileZone,
    bot,
    topic,
    runs: conversation.runs,
    activeRuns,
    operations: conversation.operations,
    agents,
    machines,
    conversationActions: conversation.actions,
    resetAttachments: attachmentDraft.reset,
    setBotData: botState.setData,
    reloadBot: botState.reload,
    reloadAgent: agentState.reload,
    reloadWakeups,
    onClose,
  });

  const stage = useBotWorkbenchStage({
    config: session.config,
    workspaceId,
    agentId,
    agent,
    machine,
    bot,
    botEnabled,
    currentUserId,
    compactPanel: layout.compactPanel,
    panelOpen: layout.panelOpen,
    drawerOpen: layout.drawerOpen,
    panelTab: layout.panelTab,
    initialStageSurface: layout.initialStageSurface,
    takeoversState,
    reloadBot: botState.reload,
    reloadWakeups,
    syncConversationDelta,
    localizeFailure: actions.localizeFailure,
    onShowEmbeddedDesktopTab: layout.showEmbeddedDesktopTab,
  });

  const handleBotMutated = useCallback(() => {
    botState.reload();
    actions.invalidateAgentCaches();
  }, [actions.invalidateAgentCaches, botState.reload]);
  const handlePanelOpenRun = useCallback(
    (runId: string, topicId?: string) => {
      const targetTopicId = topicId || homeTopicId;
      if (targetTopicId) layout.setOpenRun({ runId, topicId: targetTopicId });
    },
    [homeTopicId, layout.setOpenRun],
  );

  const inspector = useBotWorkbenchInspector({
    config: session.config,
    agentId,
    agent,
    machine,
    bot,
    enabled: botEnabled && layout.inspectorMounted,
    stream,
    panelTab: layout.panelTab,
    onTabChange: layout.setPanelTab,
    canManageAutomation,
    canManageBot: canManage,
    currentUserId,
    liveStage,
    stage,
    onBotMutated: handleBotMutated,
    onOpenRun: handlePanelOpenRun,
  });
  reloadWakeupsRef.current = inspector.reloadWakeups;

  // Reset transient overlays when switching Bots inside the drawer.
  useEffect(() => {
    stage.resetStageState();
    layout.resetOverlays();
    actions.resetActionErrors();
  }, [agentId, stage.resetStageState, layout.resetOverlays, actions.resetActionErrors]);

  // Apply explicit drawer focus requests (e.g. live-stage pill clicks) after agent switches settle.
  useEffect(() => {
    layout.applyInspectorRequest(stage.focusStageSurface);
  }, [layout.applyInspectorRequest, stage.focusStageSurface]);

  useBotWorkbenchGuards(topic?.id ?? null, inspector.memoryDirty || layout.hasConfigDrafts);

  const handleNavigateAgents = useCallback(() => actions.navigateOut("agents"), [actions.navigateOut]);
  const handleOpenAgentDetail = useCallback(
    () => actions.navigateOut(`agents/${agent?.id ?? agentId}`),
    [actions.navigateOut, agent?.id, agentId],
  );
  const handleTogglePauseClick = useCallback(() => void actions.handleTogglePause(), [actions.handleTogglePause]);
  const handleWakeClick = useCallback(() => void actions.handleWake(), [actions.handleWake]);
  const handleEnableClick = useCallback(() => void actions.handleEnable(), [actions.handleEnable]);
  const handleDownloadAttachment = useCallback(
    (attachment: MessageAttachment) => void actions.download(attachment),
    [actions.download],
  );

  const fallbackTitle = agent?.name ?? t("bot.badge");
  const loadingFallback = (
    <BotWorkbenchFallbackShell isDrawer={isDrawer} title={fallbackTitle} onClose={onClose}>
      <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[360px]" />
    </BotWorkbenchFallbackShell>
  );
  if (agentState.loading && !agent) return loadingFallback;
  if (agentState.failure && !agent) {
    return (
      <BotWorkbenchAccessFailure
        isDrawer={isDrawer} title={fallbackTitle} failure={agentState.failure}
        onRetry={agentState.reload} onNavigateAgents={handleNavigateAgents} onClose={onClose}
      />
    );
  }
  if (agent && !agent.can_use) {
    return (
      <BotWorkbenchRestrictedState
        agent={agent} isDrawer={isDrawer} canManage={canManage} creatorDisplayName={creatorDisplayName}
        members={members} machines={machines} configOpen={layout.configOpen} configSection={layout.configSection}
        botConfigDraft={layout.botConfigDraft} onConfigOpenChange={layout.setConfigOpen}
        onConfigSectionChange={layout.setConfigSection} onBotConfigDraftChange={layout.setBotConfigDraft}
        onAgentDraftChangesChange={layout.setAgentDraftChanges} onReloadAgent={agentState.reload}
        onInvalidateCaches={actions.invalidateAgentCaches} onNavigateOut={actions.navigateOut} onClose={onClose}
      />
    );
  }
  if (botState.loading && !bot) return loadingFallback;
  if (botState.failure && !bot) {
    return (
      <BotWorkbenchAccessFailure
        isDrawer={isDrawer} title={fallbackTitle} failure={botState.failure}
        onRetry={botState.reload} onNavigateAgents={handleNavigateAgents} onClose={onClose}
      />
    );
  }
  if (!agent || !bot || !inspector.panelProps) return loadingFallback;
  if (!bot.enabled) {
    return (
      <BotWorkbenchDisabledState
        agent={agent} isDrawer={isDrawer} canManage={canManage} enabling={actions.enabling}
        onEnable={handleEnableClick} onOpenAgentDetail={handleOpenAgentDetail} onClose={onClose}
      />
    );
  }

  return (
    <>
      <div className="relative flex h-full min-h-0 w-full overflow-hidden bg-surface">
        <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-surface" aria-label={agent.name}>
          <BotWorkbenchHeader
            agent={agent}
            bot={bot}
            isDrawer={isDrawer}
            compactPanel={layout.compactPanel}
            canManage={canManage}
            bots={bots}
            onSelectBot={onSelectBot}
            pauseBusy={actions.pauseBusy}
            waking={actions.waking}
            desktopActive={stage.desktopActive}
            pendingTakeoverCount={stage.pendingTakeoverCount}
            youAreController={stage.remoteStage.youAreController}
            hasConfigDrafts={layout.hasConfigDrafts}
            inspectorPressed={layout.compactPanel ? layout.drawerOpen : layout.panelVisible}
            onTogglePause={handleTogglePauseClick}
            onWake={handleWakeClick}
            onDesktopButton={stage.handleDesktopButton}
            onOpenConfig={layout.handleOpenConfig}
            onToggleInspector={layout.handleToggleInspector}
            onExpandFullPage={onExpandFullPage}
            onClose={onClose}
          />

          <BotWorkbenchConversation
            config={session.config}
            agent={agent}
            bot={bot}
            isDrawer={isDrawer}
            streamStatus={stream.status}
            onRetryStream={stream.retry}
            topic={topic}
            messages={conversation.messages}
            workStates={workStates}
            runs={conversation.runs}
            activeRuns={activeRuns}
            operations={conversation.operations}
            failure={conversation.failure}
            loading={conversation.loading}
            hasEarlier={conversation.hasEarlier}
            loadingEarlier={conversation.loadingEarlier}
            hasLater={conversation.hasLater}
            loadingLater={conversation.loadingLater}
            loadingRange={conversation.loadingRange}
            conversationActions={conversation.actions}
            directory={directory}
            presence={presence}
            deliveries={deliveries}
            currentUserId={currentUserId}
            canManage={canManage}
            takeovers={stage.conversationTakeovers}
            actions={actions}
            attachmentDraft={attachmentDraft}
            onPreviewAttachment={layout.openPreview}
            onOpenRun={layout.handleOpenRunWithTopic}
            onOpenSubtopicDialog={layout.handleOpenSubtopicDialog}
          />
        </section>

        <BotWorkbenchInspectorInline
          isDrawer={isDrawer}
          compactPanel={layout.compactPanel}
          panelVisible={layout.panelVisible}
          drawerOpen={layout.drawerOpen}
          onCloseDrawer={layout.handleCloseCompactDrawer}
          panelProps={inspector.panelProps}
        />
      </div>

      <BotWorkbenchInspectorSheet
        isDrawer={isDrawer}
        compactPanel={layout.compactPanel}
        drawerOpen={layout.drawerOpen}
        onDrawerOpenChange={layout.setDrawerOpen}
        agentName={agent.name}
        panelProps={inspector.panelProps}
      />

      <BotWorkbenchOverlays
        config={session.config}
        agent={agent}
        bot={bot}
        isDrawer={isDrawer}
        members={members}
        machines={machines}
        agents={agents}
        canManage={canManage}
        currentUserId={currentUserId}
        homeTopicId={homeTopicId}
        topic={topic}
        layout={layout}
        onReloadAgent={agentState.reload}
        onReloadBot={botState.reload}
        onBotDataUpdate={botState.setData}
        onInvalidateCaches={actions.invalidateAgentCaches}
        onSyncConversationDelta={syncConversationDelta}
        onDownloadAttachment={handleDownloadAttachment}
        stage={stage.overlayStage}
        onNavigateOut={actions.navigateOut}
        onClose={onClose}
      />
    </>
  );
}
