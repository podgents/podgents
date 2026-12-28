import { memo } from "react";
import { Play } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { FreeModePlanDock } from "@/components/topics/FreeModePlanDock";
import { MessageStream } from "@/components/topics/MessageStream";
import { useTopicReadingProgress } from "@/components/topics/stream/useTopicReadingProgress";
import type { Directory } from "@/components/topics/directory";
import type { MessageDelivery } from "@/components/topics/messageDelivery";
import type { LoadUnreadRangeResult } from "@/hooks/useConversation";
import type { ClientConfig } from "@/lib/api";
import type { Message, MessageAttachment, MessageQuote, Operation, Run, Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { WorkProgress } from "@/lib/workQueue";

export interface TopicCardFeedProps {
  topic: Topic;
  config: ClientConfig;
  embedded: boolean;
  hydrated: boolean;
  loading: boolean;
  dormantSubtopic: boolean;
  canStartDormant: boolean;
  startingSubtopic: boolean;
  messages: Message[];
  workStates: WorkProgress[];
  runs: Run[];
  operations: Operation[];
  directory: Directory;
  currentUserId: string | null;
  decidingId: string | null;
  decideFailure: string | null;
  retryingRunId: string | null;
  hasEarlier: boolean;
  loadingEarlier: boolean;
  hasLater?: boolean;
  loadingLater?: boolean;
  loadingRange?: boolean;
  deliveries: Map<string, MessageDelivery>;
  withdrawingMessageId: string | null;
  interruptingRuns: boolean;
  onStartSubtopic: () => void;
  onDecide: (operation: Operation, decision: "approved" | "rejected") => void;
  onStopRun: (run: Run) => void;
  onRetryRun: (runId: string) => void;
  onOpenRun: (runId: string) => void;
  onOpenSubtopic: (topicId: string) => void;
  onDownload: (attachment: MessageAttachment) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onLoadEarlier: () => void;
  onLoadLater?: () => void;
  onLoadRangeAfterSequence?: (afterSequence: number) => Promise<LoadUnreadRangeResult>;
  onJumpToLatestRange?: (signal?: AbortSignal) => Promise<boolean | void>;
  onWithdrawMessage: (message: Message) => void;
  onInterruptForMessage: (runIds: string[]) => void;
  onSubmitInteraction: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>;
  onQuickReply: (text: string, replyTo: Message) => Promise<void>;
  onQuoteToDraft: (snippet: { text: string; mentionName?: string }) => void;
  onQuoteReply?: (message: Message) => void;
  onJumpToQuote?: (quote: MessageQuote) => void;
  jumpTarget?: { messageId: string; nonce: number } | null;
  highlightedMessageId?: string | null;
}

/** Dormant subtopic banner, scrollable MessageStream, and free-mode plan dock inside a TopicCard. */
export const TopicCardFeed = memo(function TopicCardFeed({
  topic,
  config,
  embedded,
  hydrated,
  loading,
  dormantSubtopic,
  canStartDormant,
  startingSubtopic,
  messages,
  workStates,
  runs,
  operations,
  directory,
  currentUserId,
  decidingId,
  decideFailure,
  retryingRunId,
  hasEarlier,
  loadingEarlier,
  hasLater = false,
  loadingLater = false,
  loadingRange = false,
  deliveries,
  withdrawingMessageId,
  interruptingRuns,
  onStartSubtopic,
  onDecide,
  onStopRun,
  onRetryRun,
  onOpenRun,
  onOpenSubtopic,
  onDownload,
  onPreviewAttachment,
  onLoadEarlier,
  onLoadLater,
  onLoadRangeAfterSequence,
  onJumpToLatestRange,
  onWithdrawMessage,
  onInterruptForMessage,
  onSubmitInteraction,
  onQuickReply,
  onQuoteToDraft,
  onQuoteReply,
  onJumpToQuote,
  jumpTarget,
  highlightedMessageId,
}: TopicCardFeedProps) {
  const { t } = useI18n();
  const reading = useTopicReadingProgress({
    topic: hydrated ? topic : null,
    messages,
    loading,
    searching: false,
    hasEarlier,
    hasLater,
    passive: true,
    loadRangeAfterSequence: onLoadRangeAfterSequence,
    jumpToLatest: onJumpToLatestRange,
  });

  return (
    <>
      {!embedded && dormantSubtopic ? (
        <div className="tc-dormant-strip" role="status">
          <span className="tc-dormant-dot" aria-hidden="true" />
          <span className="min-w-0 flex-1 truncate text-[11px] font-medium text-ink-3">
            {t("subtopic.notStarted")}
          </span>
          {canStartDormant ? (
            <button
              type="button"
              className="tc-dormant-start-btn"
              disabled={startingSubtopic}
              onClick={onStartSubtopic}
            >
              {startingSubtopic ? (
                <MosaicSpinner size={10} />
              ) : (
                <Play className="h-2.5 w-2.5 fill-current" aria-hidden="true" />
              )}
              <span>{t("subtopic.start")}</span>
            </button>
          ) : null}
        </div>
      ) : null}

      <div className="tc-feed">
        {!hydrated || (loading && messages.length === 0) ? (
          <div className="tc-feed-skeleton">
            <div className="tc-skel-line w-3/4" />
            <div className="tc-skel-line w-1/2" />
            <div className="tc-skel-line w-5/6" />
          </div>
        ) : (
          <MessageStream
            compact
            topic={topic}
            config={config}
            messages={messages}
            workStates={workStates}
            runs={runs}
            operations={operations}
            directory={directory}
            currentUserId={currentUserId}
            decidingId={decidingId}
            decideFailure={decideFailure}
            onDecide={onDecide}
            onStopRun={onStopRun}
            onRetryRun={onRetryRun}
            retryingRunId={retryingRunId}
            onOpenRun={onOpenRun}
            onOpenSubtopic={onOpenSubtopic}
            onDownload={onDownload}
            onPreviewAttachment={onPreviewAttachment}
            hasEarlier={hasEarlier}
            loadingEarlier={loadingEarlier}
            onLoadEarlier={onLoadEarlier}
            hasLater={hasLater}
            loadingLater={loadingLater}
            onLoadLater={onLoadLater}
            onJumpToLatest={reading.handleJumpToLatest}
            currentReadWatermark={reading.currentReadWatermark}
            unreadDividerMessageId={reading.unreadDividerMessageId}
            unreadJumpTarget={reading.unreadJumpTarget}
            unreadTargetIsLatest={reading.unreadTargetIsLatest}
            jumpingToUnread={reading.jumpingToUnread || loadingRange}
            onJumpToUnread={() => void reading.handleJumpToUnread()}
            unreadScrollRequest={reading.unreadScrollRequest}
            scrollToEndNonce={reading.scrollToEndNonce}
            onVisibleReadProgress={reading.handleVisibleReadProgress}
            deliveries={deliveries}
            onWithdrawMessage={onWithdrawMessage}
            withdrawingMessageId={withdrawingMessageId}
            onInterruptForMessage={onInterruptForMessage}
            interruptingRuns={interruptingRuns}
            onSubmitInteraction={onSubmitInteraction}
            onQuickReply={onQuickReply}
            onQuoteToDraft={onQuoteToDraft}
            onQuoteReply={onQuoteReply}
            onJumpToQuote={onJumpToQuote}
            jumpTarget={jumpTarget}
            highlightedMessageId={highlightedMessageId}
          />
        )}
      </div>

      {topic.mode === "free" ? (
        <FreeModePlanDock compact runs={runs} directory={directory} config={config} onOpenRun={onOpenRun} />
      ) : null}
    </>
  );
});
