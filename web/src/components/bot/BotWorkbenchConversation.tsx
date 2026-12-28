import { memo, useCallback, useMemo, useRef } from "react";
import { Activity, ArrowLeft, BookMarked, Clock3, Repeat2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import type { BotWorkbenchConversationActions, useBotWorkbenchActions } from "@/components/bot/useBotWorkbenchActions";
import { GentFigure } from "@/components/gent/GentFigure";
import { Composer } from "@/components/topics/Composer";
import { draftQuoteFromMessage } from "@/components/topics/MessageQuoteBar";
import { MessageStream } from "@/components/topics/MessageStream";
import { useFloatingComposerHeight } from "@/components/topics/conversation/useTopicPaneLayoutEffects";
import { useMessageJump } from "@/components/topics/useMessageJump";
import { useTopicReadingProgress } from "@/components/topics/stream/useTopicReadingProgress";
import type { Directory } from "@/components/topics/directory";
import type { MessageDelivery } from "@/components/topics/messageDelivery";
import { Button } from "@/components/ui/button";
import { StatePanel } from "@/components/ui/state-panel";
import type { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import type { ClientConfig } from "@/lib/api";
import { agentWho } from "@/lib/agentIdentity";
import type { BotTakeover, BotView } from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { enqueueDraftQuote } from "@/lib/composerDraft";
import type { Message, MessageAttachment, Operation, Run, Topic } from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { PresenceEntry } from "@/lib/presence";
import type { WorkProgress } from "@/lib/workQueue";

const STARTER_CHIPS = [
  { key: "briefing", labelKey: "bot.starter.briefing", promptKey: "bot.starter.briefingPrompt", icon: Repeat2 },
  { key: "todo", labelKey: "bot.starter.todo", promptKey: "bot.starter.todoPrompt", icon: Clock3 },
  { key: "memory", labelKey: "bot.starter.memory", promptKey: "bot.starter.memoryPrompt", icon: BookMarked },
  { key: "check", labelKey: "bot.starter.check", promptKey: "bot.starter.checkPrompt", icon: Activity },
] as const;

export interface BotConversationTakeoverSlice {
  canOpenScreen: boolean;
  defaultBrowserSession: string;
  byId: Map<string, BotTakeover>;
  active: BotTakeover[];
  busyId: string | null;
  onTakeScreen: (takeover: BotTakeover) => void;
  onOpenScreen: (takeover: BotTakeover) => void;
  onRelease: (takeover: BotTakeover) => void;
  onComplete: (takeover: BotTakeover, note: string) => void;
  onSkip: (takeover: BotTakeover, note: string) => void;
}

export interface BotWorkbenchConversationProps {
  config: ClientConfig;
  agent: Agent;
  bot: BotView;
  isDrawer: boolean;
  streamStatus: string;
  onRetryStream: () => void;
  topic: Topic | null;
  messages: Message[];
  workStates: WorkProgress[];
  runs: Run[];
  activeRuns: Run[];
  operations: Operation[];
  failure: ApiFailure | null;
  loading?: boolean;
  hasEarlier: boolean;
  loadingEarlier: boolean;
  hasLater?: boolean;
  loadingLater?: boolean;
  loadingRange?: boolean;
  conversationActions: BotWorkbenchConversationActions;
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  deliveries: Map<string, MessageDelivery>;
  currentUserId: string | null;
  canManage: boolean;
  takeovers: BotConversationTakeoverSlice;
  actions: ReturnType<typeof useBotWorkbenchActions>;
  attachmentDraft: ReturnType<typeof useAttachmentDraft>;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onOpenRun: (runId: string, topicId: string) => void;
  onOpenSubtopicDialog: () => void;
}

/** Home conversation stage for a Bot workbench, including stream status banners, message stream, takeover cards, and composer. */
export const BotWorkbenchConversation = memo(function BotWorkbenchConversation({
  config,
  agent,
  bot,
  isDrawer,
  streamStatus,
  onRetryStream,
  topic,
  messages,
  workStates,
  runs,
  activeRuns,
  operations,
  failure,
  loading = false,
  hasEarlier,
  loadingEarlier,
  hasLater = false,
  loadingLater = false,
  loadingRange = false,
  conversationActions,
  directory,
  presence,
  deliveries,
  currentUserId,
  canManage,
  takeovers,
  actions,
  attachmentDraft,
  onPreviewAttachment,
  onOpenRun,
  onOpenSubtopicDialog,
}: BotWorkbenchConversationProps) {
  const { t } = useI18n();
  const composerRef = useRef<HTMLDivElement | null>(null);
  const composerHeight = useFloatingComposerHeight(composerRef, topic?.id);
  const messageJump = useMessageJump({
    messages,
    loadUntilSequence: conversationActions.loadUntilSequence,
  });

  const anchoredTakeoverIds = useMemo(() => {
    const ids = new Set<string>();
    for (const message of messages) {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] === "bot_takeover" && typeof meta["takeover_id"] === "string") {
        ids.add(meta["takeover_id"]);
      }
    }
    return ids;
  }, [messages]);

  const unanchoredActiveTakeovers = useMemo(
    () => takeovers.active.filter((item) => !anchoredTakeoverIds.has(item.id)),
    [anchoredTakeoverIds, takeovers.active],
  );

  const renderTakeoverSystemNote = useCallback(
    (message: { id: string; created_at: string; meta?: Record<string, unknown> }) => {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] !== "bot_takeover") return null;
      const takeoverId = typeof meta["takeover_id"] === "string" ? meta["takeover_id"] : "";
      if (!takeoverId) return null;
      const item = takeovers.byId.get(takeoverId);
      if (!item) return null;
      return (
        <div className="mx-4 my-2 desk:mx-6">
          <BotTakeoverCard
            takeover={item}
            currentUserId={currentUserId}
            canManage={canManage}
            canOpenScreen={takeovers.canOpenScreen}
            defaultSessionName={takeovers.defaultBrowserSession}
            busy={takeovers.busyId === item.id}
            onTakeScreen={takeovers.onTakeScreen}
            onOpenScreen={takeovers.onOpenScreen}
            onRelease={takeovers.onRelease}
            onComplete={takeovers.onComplete}
            onSkip={takeovers.onSkip}
          />
        </div>
      );
    },
    [canManage, currentUserId, takeovers],
  );

  const handleSyncFull = useCallback(() => void conversationActions.sync("full"), [conversationActions]);
  const handleLoadEarlier = useCallback(() => void conversationActions.loadEarlier(), [conversationActions]);
  const handleLoadLater = useCallback(() => void conversationActions.loadLater?.(), [conversationActions]);
  const reading = useTopicReadingProgress({
    topic,
    messages,
    loading,
    searching: false,
    hasEarlier,
    hasLater,
    loadRangeAfterSequence: conversationActions.loadRangeAfterSequence,
    jumpToLatest: conversationActions.jumpToLatest,
  });
  const handleDecide = useCallback(
    (operation: Operation, decision: "approved" | "rejected") => void actions.decide(operation.id, decision),
    [actions],
  );
  const handleStopSingleRun = useCallback((run: Run) => void actions.stopRuns([run.id]), [actions]);
  const handleStopActiveRuns = useCallback(
    () => void actions.stopRuns(activeRuns.map((run) => run.id)),
    [actions, activeRuns],
  );
  const handleRetryRun = useCallback((id: string) => void actions.retryRunById(id), [actions]);
  const handleOpenTopicRun = useCallback(
    (id: string) => {
      if (topic) onOpenRun(id, topic.id);
    },
    [onOpenRun, topic],
  );
  const handleOpenSubtopicLink = useCallback(
    (subtopicId: string) => actions.navigateOut(`topics/${subtopicId}`),
    [actions],
  );
  const handleDownload = useCallback((attachment: MessageAttachment) => void actions.download(attachment), [actions]);
  const handleWithdraw = useCallback((message: Message) => void actions.withdrawUserMessage(message), [actions]);
  const handleInterruptForMessage = useCallback((runIds: string[]) => void actions.stopRuns(runIds), [actions]);
  const handleSubmitInteraction = useCallback(
    async (messageId: string, blockId: string, payload: Record<string, unknown>) => {
      await conversationActions.submitInteraction(messageId, blockId, payload);
    },
    [conversationActions],
  );
  const handleQuickReply = useCallback(
    async (text: string, replyTo: Message) => {
      if (!topic) return;
      const mentions =
        replyTo.author_kind === "agent" &&
        topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
          ? [replyTo.author_id]
          : undefined;
      await conversationActions.send(text, { mentions });
    },
    [conversationActions, topic],
  );
  const draftScope = useMemo(
    () => ({ userId: currentUserId, workspaceId: config.workspaceId }),
    [currentUserId, config.workspaceId],
  );
  const handleQuoteReply = useCallback(
    (message: Message) => {
      if (!topic) return;
      const authorName = directory.get(message.author_kind, message.author_id).name;
      enqueueDraftQuote(topic.id, draftQuoteFromMessage(message, authorName), draftScope);
    },
    [topic, directory, draftScope],
  );

  const emptyStarter = useMemo(
    () => (
      <div
        className={cn(
          "mx-auto flex max-w-[560px] flex-col items-center gap-5 px-4 text-center",
          isDrawer ? "py-10" : "py-14",
        )}
      >
        {agent.avatar ? (
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={60}
            fallback={<AgentMark agentId={agent.id} name={agent.name} size={60} />}
          />
        ) : (
          <GentFigure
            who={agentWho(agent.id)}
            expression={bot.status.state === "working" ? "working" : "idle"}
            width={68}
          />
        )}
        <div className="flex flex-wrap justify-center gap-2">
          {STARTER_CHIPS.map((chip) => {
            const Icon = chip.icon;
            return (
              <button
                key={chip.key}
                type="button"
                disabled={actions.sending}
                onClick={() => void actions.send(t(chip.promptKey), [])}
                className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2/80 px-3.5 py-2 text-small font-medium text-ink-2 transition-colors duration-150 hover:border-line-2 hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-50"
              >
                <Icon className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                <span>{t(chip.labelKey)}</span>
              </button>
            );
          })}
        </div>
      </div>
    ),
    [actions, agent, bot.status.state, isDrawer, t],
  );

  const afterMessages = useMemo(
    () =>
      unanchoredActiveTakeovers.length > 0 ? (
        <div className="mx-4 mt-2 flex flex-col gap-2 desk:mx-6" aria-live="polite">
          {unanchoredActiveTakeovers.map((tk) => (
            <BotTakeoverCard
              key={tk.id}
              takeover={tk}
              currentUserId={currentUserId}
              canManage={canManage}
              canOpenScreen={takeovers.canOpenScreen}
              defaultSessionName={takeovers.defaultBrowserSession}
              busy={takeovers.busyId === tk.id}
              onTakeScreen={takeovers.onTakeScreen}
              onOpenScreen={takeovers.onOpenScreen}
              onRelease={takeovers.onRelease}
              onComplete={takeovers.onComplete}
              onSkip={takeovers.onSkip}
            />
          ))}
        </div>
      ) : null,
    [canManage, currentUserId, takeovers, unanchoredActiveTakeovers],
  );

  return (
    <>
      {streamStatus === "reconnecting" ? (
        <div
          className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-4 py-1.5 text-tiny text-warn"
          role="status"
        >
          <span className="sdot warn" aria-hidden="true" />
          {t("chat.stream.reconnecting")}
        </div>
      ) : streamStatus === "error" ? (
        <div
          className="flex items-center gap-2 border-b border-err-line bg-err-bg px-4 py-1.5 text-tiny text-err"
          role="status"
        >
          <span className="sdot err" aria-hidden="true" />
          {t("chat.stream.offline")}
          <button type="button" className="ml-auto font-semibold underline" onClick={onRetryStream}>
            {t("common.refresh")}
          </button>
        </div>
      ) : null}

      {failure && topic ? (
        <div className="px-4 pt-3">
          <ErrorNotice failure={failure} onRetry={handleSyncFull} />
        </div>
      ) : null}

      {topic ? (
        <div className="chat-stage" style={{ "--composer-h": `${composerHeight}px` } as React.CSSProperties}>
          <MessageStream
            key={topic.id}
            viewportId={isDrawer ? `bot-drawer-stream-${topic.id}` : `bot-stream-${topic.id}`}
            topic={topic}
            config={config}
            messages={messages}
            workStates={workStates}
            runs={runs}
            operations={operations}
            directory={directory}
            currentUserId={currentUserId}
            decidingId={actions.decidingId}
            decideFailure={actions.decideError}
            onDecide={handleDecide}
            onStopRun={handleStopSingleRun}
            onRetryRun={handleRetryRun}
            retryingRunId={actions.retryingRunId}
            onOpenRun={handleOpenTopicRun}
            onOpenSubtopic={handleOpenSubtopicLink}
            onDownload={handleDownload}
            onPreviewAttachment={onPreviewAttachment}
            hasEarlier={hasEarlier}
            loadingEarlier={loadingEarlier}
            onLoadEarlier={handleLoadEarlier}
            hasLater={hasLater}
            loadingLater={loadingLater}
            onLoadLater={handleLoadLater}
            onJumpToLatest={reading.handleJumpToLatest}
            currentReadWatermark={reading.currentReadWatermark}
            unreadDividerMessageId={reading.unreadDividerMessageId}
            unreadJumpTarget={reading.unreadJumpTarget}
            unreadTargetIsLatest={reading.unreadTargetIsLatest}
            jumpingToUnread={reading.jumpingToUnread || loadingRange}
            onJumpToUnread={() => void reading.handleJumpToUnread()}
            unreadScrollRequest={reading.unreadScrollRequest}
            scrollToEndNonce={reading.scrollToEndNonce}
            bottomInset={composerHeight}
            onVisibleReadProgress={reading.handleVisibleReadProgress}
            deliveries={deliveries}
            onWithdrawMessage={handleWithdraw}
            withdrawingMessageId={actions.withdrawingMessageId}
            onInterruptForMessage={handleInterruptForMessage}
            interruptingRuns={actions.stopPending}
            onSubmitInteraction={handleSubmitInteraction}
            onQuickReply={handleQuickReply}
            onQuoteReply={handleQuoteReply}
            onJumpToQuote={messageJump.jumpToQuote}
            jumpTarget={messageJump.jumpTarget}
            highlightedMessageId={messageJump.highlightedMessageId}
            emptyContent={emptyStarter}
            renderSystemNote={renderTakeoverSystemNote}
            afterMessages={afterMessages}
          />
          <div className="chat-composer" ref={composerRef}>
            <Composer
              directory={directory}
              presence={presence}
              sending={actions.sending}
              failure={actions.sendError}
              activeRuns={activeRuns.length}
              onStop={handleStopActiveRuns}
              attachments={attachmentDraft.items}
              onUpload={attachmentDraft.upload}
              onRetryAttachment={attachmentDraft.retry}
              onRemoveAttachment={attachmentDraft.remove}
              onPreviewAttachment={onPreviewAttachment}
              draftId={topic.id}
              draftScope={draftScope}
              onRestoreAttachments={attachmentDraft.restore}
              onAttachExisting={attachmentDraft.attach}
              config={config}
              topicId={topic.id}
              onSend={actions.send}
              canInterrupt={actions.canInterruptComposer}
              restoreDraftRequest={actions.restoreDraftRequest}
              onOpenSubtopic={onOpenSubtopicDialog}
              placeholder={t("bot.workbench.composerPlaceholder", { name: agent.name })}
            />
          </div>
        </div>
      ) : failure ? (
        <div className="grid flex-1 place-items-center px-6">
          {failure.code === "not_found" || failure.code === "forbidden" ? (
            <StatePanel
              kind="permission"
              title={t("bot.workbench.noAccessTitle")}
              body={t("bot.workbench.noAccessBody")}
              action={
                <Button size="sm" variant="default" onClick={() => actions.navigateOut("agents")}>
                  <ArrowLeft className="ic" aria-hidden="true" />
                  {t("agent.back")}
                </Button>
              }
            />
          ) : (
            <ErrorNotice failure={failure} onRetry={handleSyncFull} />
          )}
        </div>
      ) : (
        <div className="grid flex-1 place-items-center px-6">
          <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[400px]" />
        </div>
      )}
    </>
  );
});
