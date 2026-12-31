import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { TopicDetail, type TopicDetailProps } from "@/components/topics/TopicDetail";
import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
import { TopicStagePanel } from "@/components/topics/TopicStagePanel";
import { useOptionalSidebar } from "@/components/ui/sidebar";
import { useToast } from "@/components/ui/toast";
import { useBelow } from "@/hooks/use-mobile";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import { useTopicDecisions } from "@/hooks/useTopicDecisions";
import { useTopicMessageSearch } from "@/hooks/useTopicMessageSearch";
import { useTopicResources } from "@/hooks/useTopicResources";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { cn } from "@/lib/cn";
import { enqueueDraftQuote, enqueueDraftSnippet, scopedDraftKey } from "@/lib/composerDraft";
import type { Message, Operation, Run, TopicStatus, TopicVisibility } from "@/lib/conversation";
import { draftQuoteFromMessage } from "./MessageQuoteBar";
import { useI18n } from "@/lib/i18n";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import { TopicConversationBody } from "./conversation/TopicConversationBody";
import { TopicConversationHeader } from "./conversation/TopicConversationHeader";
import { TopicConversationOverlays } from "./conversation/TopicConversationOverlays";
import { TopicTakeoverCardItem } from "./conversation/TopicTakeoverCards";
import type { TopicConversationPaneProps } from "./conversation/types";
import { useTopicDecisionController } from "./conversation/useTopicDecisionController";
import { useTopicPaneActions } from "./conversation/useTopicPaneActions";
import { useTopicPaneLayoutEffects } from "./conversation/useTopicPaneLayoutEffects";
import { useTopicPaneViewModel } from "./conversation/useTopicPaneViewModel";
import { useTopicStageController } from "./conversation/useTopicStageController";
import { useTopicTakeoverActions } from "./conversation/useTopicTakeoverActions";
import { useTopicReadingProgress } from "./stream/useTopicReadingProgress";

export type { TopicConversationPaneProps };

type DetailBaseProps = Omit<
  TopicDetailProps,
  | "className"
  | "onCreateDecision"
  | "onEditDecision"
  | "onOpenDecisions"
  | "onOpenResources"
  | "onOpenSubtopic"
  | "onInvite"
  | "onConclusion"
  | "onQuoteToDraft"
>;

/**
 * Shared topic conversation + detail inspector workspace.
 *
 * Used by both classic split view (with TopicRail) and the tiled card view's slide-over sheet,
 * keeping message stream, header presence/actions, composer, and TopicDetail identical.
 */
export function TopicConversationPane(props: TopicConversationPaneProps) {
  const {
    config, topicId, stream, currentUserId, currentUserName = null, agents, members, machines,
    directModels = null, directModelsLoading = false, modelService = null,
    groups, projects, projectName, canManageTopic, rail, railWidth, skipEntrance = false,
    creating = false, allowEmptyNewStage = false, embedded = false, defaultDetailOpen = false,
    stageRequest = null, onSidePanelChange, onExpandFullPage, listLoading = false,
    listFailure = null, keepUnselected = false, railOpen = false, onOpenRail, onClose,
    onSelectTopic, onOpenRun, onPreviewAttachment, onDownloadAttachment, onReloadMachines,
    onTopicCreated, onTopicMutated, onConversationLoaded, onNotFound,
  } = props;

  const { t } = useI18n();
  const { toast } = useToast();
  const draftScope = useMemo(
    () => ({ userId: currentUserId, workspaceId: config.workspaceId }),
    [currentUserId, config.workspaceId],
  );
  const draftKey = topicId ? scopedDraftKey(topicId, draftScope) : "__none__";
  const conversation = useConversation(config, topicId, stream);
  const runHistory = useTopicRunHistory(config, topicId, conversation.runs);
  const attachmentDraft = useAttachmentDraft(config, draftKey);
  const topicDecisions = useTopicDecisions(config, topicId);
  const topicResources = useTopicResources(config, topicId, conversation.messages.at(-1)?.id);

  const topic = conversation.topic?.id === topicId ? conversation.topic : null;
  const isCreating = !topicId && creating;
  const parentTopicId = topic?.parent_topic_id ?? null;

  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [participantOpen, setParticipantOpen] = useState(false);
  const [conclusionOpen, setConclusionOpen] = useState(false);
  const [resourcesOpen, setResourcesOpen] = useState(false);
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const search = useTopicMessageSearch(config, topicId, query, stream, conversation.messages, topic?.watermark);

  const sidebar = useOptionalSidebar();
  const touchExpandedSidebar = Boolean(sidebar?.fixedExpanded);
  const narrowTouchTablet = useBelow(960);
  const compactRail = !embedded && touchExpandedSidebar && narrowTouchTablet;
  const compactDetail = useBelow(embedded ? 860 : touchExpandedSidebar ? 1240 : 1100);
  const compactDetailRef = useRef(compactDetail);
  compactDetailRef.current = compactDetail;
  const [detailOpen, setDetailOpen] = useState(defaultDetailOpen);
  const [drawerOpen, setDrawerOpen] = useState(() => embedded && defaultDetailOpen && compactDetail);
  const composerRef = useRef<HTMLDivElement | null>(null);

  const closeSearch = useCallback(() => { setSearching(false); setQuery(""); }, []);
  const toggleSearch = useCallback(() => { setSearching((v) => !v); setQuery(""); }, []);
  const closeDetailColumn = useCallback(() => setDetailOpen(false), []);
  const closeDetailDrawer = useCallback(() => setDrawerOpen(false), []);

  const vm = useTopicPaneViewModel({
    topic,
    messages: conversation.messages,
    workItems: conversation.workItems,
    runs: conversation.runs,
    runHistoryRuns: runHistory.runs,
    rawPresence: conversation.presence,
    agents,
    members,
    machines,
    currentUserId,
  });

  const decisions = useTopicDecisionController({
    topicId, topic, currentUserId, stream, conversation, topicDecisions, searching,
    onClearSearch: closeSearch, onCloseDetailDrawer: closeDetailDrawer, onSelectTopic,
  });

  const stage = useTopicStageController({
    config, topicId, topic, isCreating, stream, currentUserId, agents, machines,
    agentParticipants: vm.agentParticipants, runs: conversation.runs, activeRuns: vm.activeRuns,
    directory: vm.directory, compactDetail, compactDetailRef, stageRequest,
    onCloseDetailColumn: closeDetailColumn,
  });

  const takeovers = useTopicTakeoverActions({
    config, topic, messages: conversation.messages, conversationActions: conversation.actions,
    topicTakeoversState: stage.topicTakeoversState, activeTakeovers: stage.activeTakeovers,
    stageAgents: stage.stageAgents, useNativeFloatingStage: stage.useNativeFloatingStage,
    desktopBridge: stage.desktopBridge, remoteStage: stage.remoteStage,
    setTakeoverTarget: stage.setTakeoverTarget, openTakeoverInTopicStage: stage.openTakeoverInTopicStage,
    onTopicMutated,
  });

  const actions = useTopicPaneActions({
    config, draftKey, draftScope, topic, activeRuns: vm.activeRuns, workStates: vm.workStates, conversation,
    attachmentDraft, topicDecisions, onTopicMutated,
  });

  useEffect(() => {
    setDetailOpen(defaultDetailOpen);
    setDrawerOpen(embedded && defaultDetailOpen && compactDetailRef.current);
    setSearching(false);
    setQuery("");
    takeovers.resetForTopic();
    decisions.resetForTopic(stream.cursor);
  }, [embedded, defaultDetailOpen, topicId, config.baseUrl, config.workspaceId, config.token]);

  const canManage = topic ? canManageTopic(topic) : false;

  const renderTakeoverSystemNote = useCallback(
    (message: { id: string; created_at: string; meta?: Record<string, unknown> }) => {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] !== "bot_takeover") return null;
      const takeoverId = typeof meta["takeover_id"] === "string" ? meta["takeover_id"] : "";
      const item = takeoverId ? stage.takeoverById.get(takeoverId) : undefined;
      if (!item) return null;
      return (
        <div className="mx-4 my-2 desk:mx-6">
          <TopicTakeoverCardItem
            topic={topic} takeover={item} currentUserId={currentUserId} canManage={canManage}
            canOpenScreen={takeovers.canOpenTakeoverScreen(item)} busy={takeovers.takeoverBusyId === item.id}
            onTakeScreen={takeovers.handleTakeTakeoverScreen} onOpenScreen={takeovers.handleOpenTakeoverScreen}
            onRelease={takeovers.handleReleaseTakeover} onComplete={takeovers.handleCompleteTakeover}
            onSkip={takeovers.handleSkipTakeover}
          />
        </div>
      );
    },
    [topic, stage.takeoverById, currentUserId, canManage, takeovers],
  );

  const quoteToDraft = useCallback(
    (snippet: { text: string; mentionName?: string }, closeDrawer = false) => {
      if (!topic) return;
      enqueueDraftSnippet(topic.id, snippet, draftScope);
      toast({ message: t("run.changes.quotedToast") });
      if (closeDrawer) setDrawerOpen(false);
    },
    [topic, draftScope, toast, t],
  );
  const handleQuoteInline = useCallback((s: { text: string; mentionName?: string }) => quoteToDraft(s), [quoteToDraft]);
  const handleQuoteReply = useCallback(
    (message: Message) => {
      if (!topic) return;
      const authorName = vm.directory.get(message.author_kind, message.author_id).name;
      enqueueDraftQuote(topic.id, draftQuoteFromMessage(message, authorName), draftScope);
    },
    [topic, vm.directory, draftScope],
  );
  const handleReviewed = useCallback(() => toast({ message: t("run.changes.reviewedToast") }), [toast, t]);
  const handleDecide = useCallback((op: Operation, d: "approved" | "rejected") => void actions.decide(op.id, d), [actions.decide]);
  const handleStopRun = useCallback((run: Run) => void actions.stopRuns([run.id]), [actions.stopRuns]);
  const handleStopActiveRuns = useCallback(() => void actions.stopRuns(vm.activeRuns.map((r) => r.id)), [actions.stopRuns, vm.activeRuns]);
  const handleRetryRun = useCallback((id: string) => void actions.retryRuns(id), [actions.retryRuns]);
  const handleOpenTopicRun = useCallback((id: string) => { if (topic) onOpenRun(topic.id, id); }, [topic, onOpenRun]);
  const handleLoadEarlier = useCallback(() => void conversation.actions.loadEarlier(), [conversation.actions]);
  const handleLoadLater = useCallback(() => void conversation.actions.loadLater(), [conversation.actions]);
  const handleWithdraw = useCallback(async (msg: Message) => {
    await actions.withdrawUserMessage(msg);
    if (search.view) search.invalidate();
  }, [actions.withdrawUserMessage, search.view, search.invalidate]);
  const handleInterrupt = useCallback((runIds: string[]) => void actions.stopRuns(runIds), [actions.stopRuns]);
  const handleChangeStatus = useCallback((s: TopicStatus) => void actions.changeStatus(s), [actions.changeStatus]);
  const handleChangeVisibility = useCallback((v: TopicVisibility) => void actions.changeVisibility(v), [actions.changeVisibility]);
  const handleChangeMode = useCallback((m: "directed" | "free") => void actions.changeMode(m), [actions.changeMode]);
  const handleCommitTitle = useCallback(() => void actions.commitTitle(), [actions.commitTitle]);
  const handleCancelAll = useCallback(() => void actions.cancelAll(), [actions.cancelAll]);
  const handleStartDiscussion = useCallback(() => void actions.startDiscussion(), [actions.startDiscussion]);
  const handleSyncFull = useCallback(() => void conversation.actions.sync("full"), [conversation.actions]);
  const handleSyncDelta = useCallback(() => void conversation.actions.sync("delta"), [conversation.actions]);
  const handleSaveStageScreenshot = useCallback(() => void stage.handleSaveStageScreenshot(), [stage.handleSaveStageScreenshot]);
  const handleOpenDecisions = useCallback(() => decisions.setDecisionsOpen(true), [decisions.setDecisionsOpen]);
  const handleToggleDetail = useCallback(() => {
    if (compactDetail) setDrawerOpen(true);
    else setDetailOpen((value) => { if (!value) stage.setStageOpen(false); return !value; });
  }, [compactDetail, stage.setStageOpen]);

  const failure = conversation.failure ?? listFailure;
  const detailVisible = detailOpen && !compactDetail && !stage.showEmbeddedStageColumn;
  const resourcesPending = Boolean(topic) && !topicResources.settled;
  const detailPending = detailVisible && Boolean(topicId) && !conversation.failure && (!topic || resourcesPending);
  const showDetailColumn = !isCreating && detailVisible && Boolean(topicId) && (Boolean(topic) || detailPending);
  const showNewStage =
    isCreating || (allowEmptyNewStage && !topicId && !keepUnselected && !failure && !conversation.loading && !listLoading);

  const reading = useTopicReadingProgress({
    topic,
    messages: conversation.messages,
    loading: conversation.loading,
    searching: Boolean(search.view),
    hasEarlier: conversation.hasEarlier,
    hasLater: conversation.hasLater,
    hasExternalJump: Boolean(decisions.jumpTarget),
    loadRangeAfterSequence: conversation.actions.loadRangeAfterSequence,
    jumpToLatest: conversation.actions.jumpToLatest,
  });

  const { composerHeight } = useTopicPaneLayoutEffects({
    workspaceId: config.workspaceId, topicId, topic,
    conversationFailureCode: conversation.failure?.code, workStates: vm.workStates, composerRef,
    sidePanelOpen: stage.showEmbeddedStageColumn || showDetailColumn,
    onReloadMachines, onConversationLoaded, onNotFound, onSidePanelChange,
  });

  const detailBaseProps = useMemo<DetailBaseProps | null>(() => {
    if (!topic) return null;
    return {
      topic, directory: vm.directory, runs: runHistory.runs, runHistory,
      onOpenRun: handleOpenTopicRun, projectName: topic.project_id ? projectName(topic.project_id) : undefined,
      statusBusy: actions.statusUpdating, decisions: topicDecisions,
      onJumpToDecisionSource: decisions.handleJumpToDecisionSource, resources: topicResources, config,
      onPreviewAttachment, onDownloadAttachment, canConclude: vm.canConclude, canManage,
      people: vm.people, projects, onStatusChange: handleChangeStatus,
      onOwnerChange: (owner) => void actions.patchTopic({ owner }),
      onVisibilityChange: handleChangeVisibility, onModeChange: handleChangeMode,
      onProjectChange: (projectId) => void actions.patchTopic({ project_id: projectId }),
      directModels, machines, modelService,
      onDirectModelChange: (direct_model) => actions.patchTopic({ direct_model }),
      onReviewed: handleReviewed,
    };
  }, [
    topic, vm.directory, vm.canConclude, vm.people, runHistory, handleOpenTopicRun, projectName,
    actions.statusUpdating, actions.patchTopic, topicDecisions, decisions.handleJumpToDecisionSource,
    topicResources, config, onPreviewAttachment, onDownloadAttachment, canManage, projects,
    handleChangeStatus, handleChangeVisibility, handleChangeMode, directModels, machines, modelService, handleReviewed,
  ]);

  return (
    <>
      <div
        className={cn(
          "chat-layout",
          embedded && "no-rail",
          compactRail && "is-compact-rail",
          stage.showEmbeddedStageColumn ? "has-stage" : !showDetailColumn && "no-detail",
        )}
        data-stream-status={stream.status}
        data-layout-vt={skipEntrance ? "true" : undefined}
        style={railWidth !== undefined ? ({ "--rail-w": `${railWidth}px` } as React.CSSProperties) : undefined}
      >
        {rail}
        <section className="chat" aria-label={showNewStage ? t("topics.new") : (topic?.title ?? t("nav.topics"))}>
          <TopicConversationHeader
            showNewStage={showNewStage} embedded={embedded} compactRail={compactRail} compactDetail={compactDetail}
            railOpen={railOpen} topic={topic} parentTopicId={parentTopicId} currentUserId={currentUserId}
            canManage={canManage} statusUpdating={actions.statusUpdating} renaming={actions.renaming}
            titleDraft={actions.titleDraft} userParticipants={vm.userParticipants}
            agentParticipants={vm.agentParticipants} directory={vm.directory} presence={vm.presence}
            latestRunByAgent={vm.latestRunByAgent} runs={conversation.runs} cancellingAll={actions.cancellingAll}
            hasStageAgents={stage.stageAgents.length > 0} stageButtonPressed={stage.stageButtonPressed}
            stageHasLiveDot={stage.stageHasLiveDot} stageHasPendingTakeover={stage.stageHasPendingTakeover}
            decisionsOpen={decisions.decisionsOpen} activeDecisionCount={decisions.activeDecisionCount}
            searching={searching} query={query} navigation={search.navigation}
            detailActive={compactDetail ? drawerOpen : detailVisible}
            waitingDetail={actions.waitingDetail} onOpenRail={onOpenRail} onSelectTopic={onSelectTopic}
            onTitleDraftChange={actions.setTitleDraft} onStartRename={actions.startRename}
            onCancelRename={actions.cancelRename} onCommitTitle={handleCommitTitle}
            onChangeStatus={handleChangeStatus} onOpenRun={onOpenRun} onCancelAll={handleCancelAll}
            onToggleStage={stage.handleToggleStageButton} onOpenDecisions={handleOpenDecisions}
            onToggleSearch={toggleSearch} onQueryChange={setQuery} onCloseSearch={closeSearch}
            onToggleDetail={handleToggleDetail} onExpandFullPage={onExpandFullPage} onClose={onClose}
          />
          <TopicConversationBody
            config={config} embedded={embedded} streamStatus={stream.status} onRetryStream={stream.retry}
            failure={failure} topic={topic} loading={conversation.loading} showNewStage={showNewStage}
            dormantSubtopic={isDormantSubtopic(topic)} canStart={canStartSubtopic(topic, currentUserId)}
            startingSubtopic={actions.startingSubtopic} onStartDiscussion={handleStartDiscussion}
            onSyncFull={handleSyncFull} currentUserId={currentUserId} currentUserName={currentUserName}
            canManage={canManage} agents={agents} members={members} machines={machines} directModels={directModels} directModelsLoading={directModelsLoading} modelService={modelService} groups={groups} projects={projects}
            onTopicCreated={onTopicCreated} composerRef={composerRef} composerHeight={composerHeight}
            messages={search.messages} workStates={vm.workStates} runs={conversation.runs}
            runHistoryRuns={runHistory.runs} activeRunsCount={vm.activeRuns.length}
            operations={conversation.operations} directory={vm.directory} presence={vm.presence}
            decidingId={actions.decidingId} decideFailure={actions.decideError?.message ?? null}
            retryingRunId={actions.retryingRunId} search={search.view}
            hasEarlier={conversation.hasEarlier} loadingEarlier={conversation.loadingEarlier}
            hasLater={conversation.hasLater} loadingLater={conversation.loadingLater}
            currentReadWatermark={reading.currentReadWatermark}
            unreadDividerMessageId={reading.unreadDividerMessageId}
            unreadJumpTarget={reading.unreadJumpTarget}
            unreadTargetIsLatest={reading.unreadTargetIsLatest}
            jumpingToUnread={reading.jumpingToUnread || conversation.loadingRange}
            unreadScrollRequest={reading.unreadScrollRequest}
            scrollToEndNonce={reading.scrollToEndNonce}
            deliveries={vm.deliveries} withdrawingMessageId={actions.withdrawingMessageId}
            stopPending={actions.stopPending} sending={actions.sending} sendError={actions.sendError}
            attachments={attachmentDraft.items} topicResources={topicResources.items}
            restoreDraftRequest={actions.restoreDraftRequest}
            renderSystemNote={stage.hasBotParticipant ? renderTakeoverSystemNote : undefined}
            unanchoredActiveTakeovers={takeovers.unanchoredActiveTakeovers}
            canOpenTakeoverScreen={takeovers.canOpenTakeoverScreen} takeoverBusyId={takeovers.takeoverBusyId}
            onTakeTakeoverScreen={takeovers.handleTakeTakeoverScreen}
            onOpenTakeoverScreen={takeovers.handleOpenTakeoverScreen} onReleaseTakeover={takeovers.handleReleaseTakeover}
            onCompleteTakeover={takeovers.handleCompleteTakeover} onSkipTakeover={takeovers.handleSkipTakeover}
            decisionCountsByMessage={decisions.decisionCountsByMessage} jumpTarget={decisions.jumpTarget}
            highlightedMessageId={decisions.highlightedMessageId} onDecide={handleDecide} onStopRun={handleStopRun}
            onStopActiveRuns={handleStopActiveRuns} onRetryRun={handleRetryRun} onOpenRun={handleOpenTopicRun}
            onSelectTopic={onSelectTopic} onDownloadAttachment={onDownloadAttachment}
            onPreviewAttachment={onPreviewAttachment} onLoadEarlier={handleLoadEarlier}
            onLoadLater={handleLoadLater} onJumpToUnread={() => void reading.handleJumpToUnread()}
            onJumpToLatest={reading.handleJumpToLatest}
            onVisibleReadProgress={reading.handleVisibleReadProgress}
            onWithdrawMessage={handleWithdraw} onInterruptForMessage={handleInterrupt}
            onSubmitInteraction={actions.handleSubmitInteraction} onQuickReply={actions.handleQuickReply}
            onRecordDecision={decisions.openRecordDecisionFromMessage} onOpenDecisions={handleOpenDecisions}
            onQuoteToDraft={handleQuoteInline} onQuoteReply={handleQuoteReply}
            onJumpToQuote={decisions.handleJumpToQuote} onUpload={attachmentDraft.upload}
            onRetryAttachment={attachmentDraft.retry}
            onRemoveAttachment={attachmentDraft.remove} onRestoreAttachments={attachmentDraft.restore}
            onAttachExisting={attachmentDraft.attach} onSend={actions.send}
            canInterruptComposer={vm.canInterruptComposer} onOpenSubtopic={() => setSubtopicOpen(true)}
          />
        </section>

        {stage.showEmbeddedStageColumn && topic ? (
          <TopicStagePanel
            agents={stage.stageAgents} selectedAgentId={stage.effectiveStageAgent?.id ?? null}
            onSelectAgent={stage.handleSelectStageAgent} displayMode={stage.stageDisplayMode}
            onDisplayModeChange={stage.handleStageModeChange} surface={stage.resolvedStageSurface}
            surfaces={stage.availableSurfaces} onSurfaceChange={stage.handleSelectStageSurface}
            remoteStage={stage.remoteStage} onExpand={() => stage.setStageExpanded(true)}
            onSaveScreenshot={handleSaveStageScreenshot} onClose={stage.handleCloseStage}
          />
        ) : !showNewStage && topic && !resourcesPending && detailBaseProps ? (
          <TopicDetail
            {...detailBaseProps} className={cn(!detailOpen && "is-collapsed")}
            onCreateDecision={decisions.openCreateDecision} onEditDecision={decisions.openEditDecision}
            onOpenDecisions={handleOpenDecisions} onOpenResources={() => setResourcesOpen(true)}
            onOpenSubtopic={onSelectTopic} onInvite={() => setParticipantOpen(true)}
            onConclusion={() => setConclusionOpen(true)} onQuoteToDraft={handleQuoteInline}
          />
        ) : detailPending ? (
          <TopicDetailSkeleton />
        ) : null}
      </div>

      <TopicConversationOverlays
        config={config} topic={topic} showNewStage={showNewStage} resourcesPending={resourcesPending}
        currentUserId={currentUserId} agents={agents} members={members} people={vm.people} directory={vm.directory}
        topicDecisions={topicDecisions} topicResources={topicResources} detailBaseProps={detailBaseProps}
        stageAgents={stage.stageAgents} effectiveStageAgent={stage.effectiveStageAgent}
        stageDisplayMode={stage.stageDisplayMode} resolvedStageSurface={stage.resolvedStageSurface}
        availableSurfaces={stage.availableSurfaces} remoteStage={stage.remoteStage}
        showFloatingStageWindow={stage.showFloatingStageWindow} showExpandedStageDialog={stage.showExpandedStageDialog}
        showEmbeddedStageDrawer={stage.showEmbeddedStageDrawer} compactDetailRef={compactDetailRef}
        subtopicOpen={subtopicOpen} participantOpen={participantOpen} conclusionOpen={conclusionOpen}
        resourcesOpen={resourcesOpen} decisionsOpen={decisions.decisionsOpen} decisionEditor={decisions.decisionEditor}
        drawerOpen={drawerOpen} onSelectStageAgent={stage.handleSelectStageAgent}
        onSelectStageSurface={stage.handleSelectStageSurface} onStageModeChange={stage.handleStageModeChange}
        onSetStageOpen={stage.setStageOpen} onSetStageExpanded={stage.setStageExpanded}
        onSetStageDrawerOpen={stage.setStageDrawerOpen} onSaveStageScreenshot={handleSaveStageScreenshot}
        onCloseStage={stage.handleCloseStage} onCloseSubtopic={() => setSubtopicOpen(false)}
        onCloseParticipant={() => setParticipantOpen(false)} onCloseConclusion={() => setConclusionOpen(false)}
        onCloseResources={() => setResourcesOpen(false)} onCloseDecisions={() => decisions.setDecisionsOpen(false)}
        onOpenCreateDecision={decisions.openCreateDecision} onOpenEditDecision={decisions.openEditDecision}
        onJumpToDecisionSource={decisions.handleJumpToDecisionSource} onCloseDecisionEditor={decisions.closeDecisionEditor}
        onDecisionSaved={decisions.handleDecisionSaved} onDecisionDeleted={decisions.handleDecisionDeleted}
        onCloseDrawer={closeDetailDrawer} onOpenDecisions={handleOpenDecisions}
        onOpenResources={() => setResourcesOpen(true)} onOpenParticipant={() => setParticipantOpen(true)}
        onOpenConclusion={() => setConclusionOpen(true)} onSelectTopic={onSelectTopic} onSyncDelta={handleSyncDelta}
        onTopicMutated={onTopicMutated} onPreviewAttachment={onPreviewAttachment}
        onDownloadAttachment={onDownloadAttachment} onQuoteToDraft={quoteToDraft}
      />
    </>
  );
}
