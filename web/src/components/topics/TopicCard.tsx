import {
  memo,
  useCallback,
  useLayoutEffect,
  useRef,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { Upload } from "lucide-react";

import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { scopedDraftKey } from "@/lib/composerDraft";
import { useSpotlight } from "@/hooks/useMotion";
import { cn } from "@/lib/cn";
import type { Message, Operation, Run, TopicStatus } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { TopicCardComposer } from "./card/TopicCardComposer";
import { TopicCardFeed } from "./card/TopicCardFeed";
import { TopicCardHeader } from "./card/TopicCardHeader";
import { TopicCardResizeHandles } from "./card/TopicCardResizeHandles";
import { TopicCardSubtopicDeck } from "./card/TopicCardSubtopicDeck";
import type { CardResizeEdge, TopicCardProps } from "./card/types";
import { useTopicCardActions } from "./card/useTopicCardActions";
import { useTopicCardComposerState } from "./card/useTopicCardComposerState";
import { useTopicCardViewModel } from "./card/useTopicCardViewModel";
import { useMessageJump } from "./useMessageJump";

export type { CardResizeEdge, TopicCardProps };

const INTERACTIVE_DRAG_IGNORE = "button, a, input, textarea, select, [role='button'], [role='menuitem'], [data-no-drag]";

/**
 * Self-contained interactive Topic Card rendered in the discrete tiled grid.
 * Hydrates live messages, presence, runs, and escalations on visibility and supports
 * inline replies, status changes, drag-to-pin, discrete grid resizing, and subtopic decks.
 */
export const TopicCard = memo(function TopicCard(props: TopicCardProps) {
  const {
    topic: listTopic, index, config, stream, currentUserId, agents, members, machines, projectName, canManage,
    highlighted = false, arrived = false, detailOpen = false, embedded = false, compact = false,
    reserveWidgetChrome = false, fallbackMessages, statusAriaLabel, quickReplyAriaLabel, sendAriaLabel,
    onStatusChange, rect, canSpanWide = false, canResizeLeft = false, canResizeRight = false,
    resizing = false, dragging = false, positionPinned = false, hasCustomSize = false,
    subtopicsExpanded = false, parentId, parentTitle, familyRootId, familyAccent,
    unfoldDx, unfoldDy, unfoldDelay, onFamilyHover, onDragStart, onUnpinPosition, onToggleSubtopics,
    onLocateParent, onResizePreset, onResizeStart, onResetSize, onSetPinned, onSetArchived,
    onOpenDetail, onOpenFocus, onOpenSubtopic, onOpenRun, onOpenSubtopicDialog,
    onPreviewAttachment, onDownloadAttachment, onTopicUpdated,
  } = props;
  const { t } = useI18n();
  const { spotlightStyle, onMouseMove, onMouseLeave } = useSpotlight();
  const slotRef = useRef<HTMLDivElement | null>(null);
  const draftScope = { userId: currentUserId, workspaceId: config.workspaceId };
  const attachmentDraft = useAttachmentDraft(config, scopedDraftKey(listTopic.id, draftScope));

  const vm = useTopicCardViewModel({
    listTopic,
    index,
    config,
    stream,
    currentUserId,
    agents,
    members,
    machines,
    projectName,
    embedded,
    rect,
    fallbackMessages,
    slotRef,
  });

  const sendingRef = useRef(false);
  const composerState = useTopicCardComposerState({
    topicId: vm.topic.id,
    listTopicId: listTopic.id,
    draftScope,
    sendingRef,
    attachmentCount: attachmentDraft.items.length,
    onUploadFiles: attachmentDraft.upload,
  });

  const actions = useTopicCardActions({
    config,
    draftScope,
    topic: vm.topic,
    hydrated: vm.hydrated,
    canManage,
    pinned: vm.pinned,
    archived: vm.archived,
    activeRuns: vm.activeRuns,
    quickDraft: composerState.quickDraft,
    setQuickDraft: composerState.setQuickDraft,
    setComposerActive: composerState.setComposerActive,
    conversation: vm.conversation,
    attachmentDraft,
    onStatusChange,
    onSetPinned,
    onSetArchived,
    onTopicUpdated,
  });
  sendingRef.current = actions.sending;

  const messageJump = useMessageJump({
    messages: vm.effectiveMessages,
    loadUntilSequence: vm.conversation.actions.loadUntilSequence,
  });

  const handleQuoteReply = useCallback(
    (message: Message) => {
      const authorName = vm.directory.get(message.author_kind, message.author_id).name;
      actions.handleQuoteReply(message, authorName);
    },
    [vm.directory, actions.handleQuoteReply],
  );

  const handleHeaderPointerDown = useCallback(
    (event: ReactPointerEvent<HTMLElement>) => {
      if (embedded || !onDragStart || actions.renaming) return;
      const target = event.target as HTMLElement | null;
      if (target?.closest(INTERACTIVE_DRAG_IGNORE)) return;
      onDragStart(event, vm.topic.id);
    },
    [embedded, onDragStart, actions.renaming, vm.topic.id],
  );

  const handleDecideOperation = useCallback((op: Operation, d: "approved" | "rejected") => void actions.decide(op.id, d), [actions.decide]);
  const handleStopSingleRun = useCallback((run: Run) => void actions.stopRuns([run.id]), [actions.stopRuns]);
  const handleStopActiveRuns = useCallback(() => void actions.stopRuns(vm.activeRuns.map((r) => r.id)), [actions.stopRuns, vm.activeRuns]);
  const handleRetryRun = useCallback((runId: string) => void actions.retryFailedRun(runId), [actions.retryFailedRun]);
  const handleOpenTopicRun = useCallback((runId: string) => onOpenRun(vm.topic.id, runId), [onOpenRun, vm.topic.id]);
  const handleLoadEarlier = useCallback(() => void vm.conversation.actions.loadEarlier(), [vm.conversation.actions]);
  const handleLoadLater = useCallback(() => void vm.conversation.actions.loadLater(), [vm.conversation.actions]);
  const handleWithdrawMessage = useCallback((msg: Message) => void actions.withdrawUserMessage(msg), [actions.withdrawUserMessage]);
  const handleInterruptForMessage = useCallback((runIds: string[]) => void actions.stopRuns(runIds), [actions.stopRuns]);
  const handleChangeStatus = useCallback((status: TopicStatus) => void actions.changeStatus(status), [actions.changeStatus]);
  const handleCommitTitle = useCallback(() => void actions.commitTitle(), [actions.commitTitle]);
  const handleTogglePinned = useCallback(() => void actions.runPinnedToggle(), [actions.runPinnedToggle]);
  const handleToggleArchive = useCallback(() => void actions.runArchiveToggle(), [actions.runArchiveToggle]);
  const handleCancelAll = useCallback(() => void actions.cancelAll(), [actions.cancelAll]);
  const handleStartSubtopic = useCallback(() => void actions.runStartSubtopic(), [actions.runStartSubtopic]);

  // Own slot geometry exclusively in DOM so React style diffs never clobber live drag or resize transforms.
  useLayoutEffect(() => {
    if (embedded || !rect) return;
    const el = slotRef.current;
    if (!el || resizing || dragging) return;
    el.style.width = `${rect.width}px`;
    el.style.height = `${rect.height}px`;
    el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
  }, [embedded, resizing, dragging, rect?.x, rect?.y, rect?.width, rect?.height]);

  const unfolding = unfoldDx !== undefined && unfoldDy !== undefined;
  const slotStyle: CSSProperties | undefined = !embedded && rect
    ? {
        ["--tc-i" as string]: Math.min(index, 12),
        ...(familyAccent ? { ["--tc-family-accent" as string]: familyAccent } : undefined),
        ...(unfolding
          ? {
              ["--tc-unfold-dx" as string]: `${unfoldDx}px`,
              ["--tc-unfold-dy" as string]: `${unfoldDy}px`,
              ["--tc-unfold-delay" as string]: `${unfoldDelay ?? 0}ms`,
            }
          : undefined),
      }
    : undefined;

  const CardTag = embedded ? "div" : "article";
  const cardBody = (
    <CardTag
      aria-label={embedded ? undefined : vm.topic.title}
      data-running={vm.isRunning ? "true" : undefined}
      data-terminal={vm.isTerminal ? "true" : undefined}
      data-row-span={rect?.rowSpan}
      data-pinned={vm.pinned ? "true" : undefined}
      data-position-pinned={positionPinned ? "true" : undefined}
      data-subtopic={vm.isSubtopicCard ? "true" : undefined}
      data-family-root={familyRootId}
      data-family-linked={familyAccent ? "true" : undefined}
      data-deck-expanded={subtopicsExpanded ? "true" : undefined}
      data-highlighted={highlighted ? "true" : undefined}
      data-drag-over={composerState.fileDragOver ? "true" : undefined}
      data-detail-open={detailOpen ? "true" : undefined}
      data-pending-approval={vm.pendingApprovalCount > 0 ? "true" : undefined}
      data-embedded={embedded ? "true" : undefined}
      style={spotlightStyle}
      onMouseEnter={() => {
        if (familyRootId) onFamilyHover?.(familyRootId);
      }}
      onMouseMove={onMouseMove}
      onMouseLeave={() => {
        onMouseLeave();
        if (familyRootId) onFamilyHover?.(null);
      }}
      onDragEnter={composerState.handleCardDragEnter}
      onDragOver={composerState.handleCardDragOver}
      onDragLeave={composerState.handleCardDragLeave}
      onDrop={composerState.handleCardDrop}
      className={cn(
        "tc-card group/card",
        embedded && "tc-card-embedded",
        compact && "is-compact",
        vm.isCompactRow && "is-compact-row",
      )}
    >
      {vm.isRunning && !embedded ? (
        <span className="tc-running-border" aria-hidden="true">
          <span className="tc-running-spinner" />
        </span>
      ) : null}

      <TopicCardHeader
        topic={vm.topic}
        embedded={embedded}
        canManage={canManage}
        isSubtopicCard={vm.isSubtopicCard}
        pinned={vm.pinned}
        archived={vm.archived}
        unread={vm.unread}
        detailOpen={detailOpen}
        positionPinned={positionPinned}
        hasCustomSize={hasCustomSize}
        canSpanWide={canSpanWide}
        currentSize={vm.currentSize}
        reserveWidgetChrome={reserveWidgetChrome}
        statusAriaLabel={statusAriaLabel}
        parentId={parentId}
        parentTitle={parentTitle}
        draggable={!embedded && Boolean(onDragStart)}
        renaming={actions.renaming}
        titleDraft={actions.titleDraft}
        busyAction={actions.busyAction}
        directory={vm.directory}
        presence={vm.presence}
        userParticipants={vm.userParticipants}
        agentParticipants={vm.agentParticipants}
        visibleAgents={vm.visibleAgents}
        foldedAgentCount={vm.foldedAgentCount}
        liveAgentId={vm.liveAgentId}
        latestRunByAgent={vm.latestRunByAgent}
        hasCancelAll={vm.hasCancelAll}
        cancellingAll={actions.cancellingAll}
        projectLabel={vm.projectLabel}
        progress={vm.progress}
        subtopics={vm.subtopics}
        onPointerDown={handleHeaderPointerDown}
        onTitleDraftChange={actions.setTitleDraft}
        onStartRename={actions.startRename}
        onCancelRename={actions.cancelRename}
        onCommitTitle={handleCommitTitle}
        onChangeStatus={handleChangeStatus}
        onLocateParent={onLocateParent}
        onUnpinPosition={onUnpinPosition}
        onResizePreset={onResizePreset}
        onResetSize={onResetSize}
        onTogglePinned={handleTogglePinned}
        onToggleArchive={handleToggleArchive}
        onOpenFocus={onOpenFocus}
        onOpenDetail={onOpenDetail}
        onOpenSubtopicDialog={onOpenSubtopicDialog}
        onCancelAll={handleCancelAll}
        onOpenRun={onOpenRun}
        onOpenSubtopic={onOpenSubtopic}
        onMentionAgent={composerState.handleMentionAgent}
      />

      <TopicCardFeed
        topic={vm.topic} config={config} embedded={embedded} hydrated={vm.hydrated} loading={vm.conversation.loading}
        dormantSubtopic={vm.dormantSubtopic} canStartDormant={vm.canStartDormant} startingSubtopic={actions.startingSubtopic}
        messages={vm.effectiveMessages} workStates={vm.workStates} runs={vm.conversation.runs}
        operations={vm.conversation.operations} directory={vm.directory} currentUserId={currentUserId}
        decidingId={actions.decidingId} decideFailure={actions.decideError?.message ?? null}
        retryingRunId={actions.retryingRunId} hasEarlier={vm.conversation.hasEarlier}
        loadingEarlier={vm.conversation.loadingEarlier} hasLater={vm.conversation.hasLater}
        loadingLater={vm.conversation.loadingLater} loadingRange={vm.conversation.loadingRange}
        deliveries={vm.deliveries}
        withdrawingMessageId={actions.withdrawingMessageId} interruptingRuns={actions.stopPending}
        onStartSubtopic={handleStartSubtopic} onDecide={handleDecideOperation} onStopRun={handleStopSingleRun}
        onRetryRun={handleRetryRun} onOpenRun={handleOpenTopicRun} onOpenSubtopic={onOpenSubtopic}
        onDownload={onDownloadAttachment} onPreviewAttachment={onPreviewAttachment} onLoadEarlier={handleLoadEarlier}
        onLoadLater={handleLoadLater} onLoadRangeAfterSequence={vm.conversation.actions.loadRangeAfterSequence}
        onJumpToLatestRange={vm.conversation.actions.jumpToLatest}
        onWithdrawMessage={handleWithdrawMessage} onInterruptForMessage={handleInterruptForMessage}
        onSubmitInteraction={actions.handleSubmitInteraction} onQuickReply={actions.handleQuickReply}
        onQuoteToDraft={actions.handleQuoteToDraft} onQuoteReply={handleQuoteReply}
        onJumpToQuote={messageJump.jumpToQuote} jumpTarget={messageJump.jumpTarget}
        highlightedMessageId={messageJump.highlightedMessageId}
      />

      <TopicCardComposer
        topic={vm.topic} config={config} draftScope={draftScope} directory={vm.directory} presence={vm.presence}
        composerWrapRef={composerState.composerWrapRef} quickFileRef={composerState.quickFileRef}
        composerActive={composerState.composerActive} autoMention={composerState.autoMention}
        mentionRequest={composerState.mentionRequest} quickDraft={composerState.quickDraft}
        sending={actions.sending} sendError={actions.sendError} activeRunCount={vm.activeRuns.length}
        attachments={attachmentDraft.items} restoreDraftRequest={actions.restoreDraftRequest}
        quickReplyAriaLabel={quickReplyAriaLabel} sendAriaLabel={sendAriaLabel}
        onQuickDraftChange={composerState.setQuickDraft}
        onExpandComposer={composerState.expandComposer} onCollapseComposer={composerState.collapseComposer}
        onUpload={attachmentDraft.upload} onRetryAttachment={attachmentDraft.retry} onRemoveAttachment={attachmentDraft.remove}
        onRestoreAttachments={attachmentDraft.restore} onAttachExisting={attachmentDraft.attach}
        onPreviewAttachment={onPreviewAttachment} onSend={actions.sendMessage}
        onSubmitQuickReply={actions.submitQuickReply} onStopActiveRuns={handleStopActiveRuns}
        canInterrupt={vm.canInterruptComposer} onSubmitted={composerState.handleSubmitted}
        onOpenSubtopicDialog={onOpenSubtopicDialog}
      />

      {vm.showDeck ? (
        <TopicCardSubtopicDeck
          topicId={vm.topic.id}
          subtopics={vm.subtopics}
          doneSubtopics={vm.doneSubtopics}
          totalSubtopics={vm.totalSubtopics}
          subtopicsExpanded={subtopicsExpanded}
          anySubtopicRunning={vm.anySubtopicRunning}
          onOpenSubtopic={onOpenSubtopic}
          onToggleSubtopics={onToggleSubtopics}
        />
      ) : null}

      {arrived || vm.freshPulse ? (
        <span className="tc-pulse-ring" data-kind={arrived ? "arrived" : "fresh"} aria-hidden="true" />
      ) : null}

      {composerState.fileDragOver ? (
        <div className="tc-drop-overlay" aria-live="polite">
          <div className="tc-drop-pill">
            <Upload className="h-4 w-4 text-brand-500" aria-hidden="true" />
            <span>{t("topics.cards.dropFiles")}</span>
          </div>
        </div>
      ) : null}

      {!embedded && onResizeStart && onResetSize && vm.currentSize ? (
        <TopicCardResizeHandles
          topicId={vm.topic.id}
          currentSize={vm.currentSize}
          canSpanWide={canSpanWide}
          canResizeLeft={canResizeLeft}
          canResizeRight={canResizeRight}
          onResizeStart={onResizeStart}
          onResetSize={onResetSize}
          onResizePreset={onResizePreset}
        />
      ) : null}
    </CardTag>
  );

  if (embedded) {
    return (
      <div ref={slotRef} className="h-full w-full min-h-0 min-w-0">
        {cardBody}
      </div>
    );
  }

  return (
    <div
      ref={slotRef}
      data-topic-tile={vm.topic.id}
      data-col={rect?.col}
      data-row={rect?.row}
      data-col-span={rect?.colSpan}
      data-row-span={rect?.rowSpan}
      data-resizing={resizing ? "true" : undefined}
      data-dragging={dragging ? "true" : undefined}
      data-position-pinned={positionPinned ? "true" : undefined}
      data-unfolding={unfolding ? "true" : undefined}
      className="tc-slot"
      style={slotStyle}
    >
      {vm.showDeck && !subtopicsExpanded ? (
        <div
          className="tc-deck-stack"
          data-count={vm.totalSubtopics >= 2 ? "multi" : "single"}
          data-sub-running={vm.anySubtopicRunning ? "true" : undefined}
          aria-hidden="true"
        >
          <span className="tc-deck-layer is-back-1" />
          {vm.totalSubtopics >= 2 ? <span className="tc-deck-layer is-back-2" /> : null}
        </div>
      ) : null}
      {cardBody}
    </div>
  );
});
