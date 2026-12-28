import { Fragment, memo, useEffect, useMemo, useRef, useState, type ReactNode } from "react"

import { EmptyState } from "@/components/EmptyState"
import { useDesktopLiveStage } from "@/components/shell/DesktopLiveStageHost"
import { AutoLoadMore } from "@/components/ui/auto-load-more"
import { EmptyHint } from "@/components/ui/empty"
import { MessageGroup } from "@/components/ui/message"
import {
  MessageScroller,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "@/components/ui/message-scroller"
import type { SearchView } from "@/hooks/useTopicMessageSearch"
import type { ClientConfig } from "@/lib/api"
import { cn } from "@/lib/cn"
import type { Message, MessageAttachment, MessageQuote, Operation, Run, Topic } from "@/lib/conversation"
import { useI18n } from "@/lib/i18n"
import type { WorkProgress } from "@/lib/workQueue"
import type { Directory } from "./directory"
import { ElevationCard } from "./ElevationCard"
import { ForegroundRequestCard } from "./ForegroundRequestCard"
import { HistoryRail } from "./HistoryRail"
import { MessageItem } from "./MessageItem"
import type { MessageDelivery } from "./messageDelivery"
import { PendingReplyItem } from "./PendingReplyItem"
import { pendingReplies, placePendingReplies, type PendingReply } from "./pendingReplies"
import {
  FollowOwnMessage,
  JumpToMessage,
  ReadingProgressTracker,
  ScrollToUnread,
  StartMarker,
  StreamNavigationControls,
  UnreadMarker,
  type UnreadPillPlacement,
} from "./stream/MessageStreamHelpers"
import type { UnreadJumpTarget, UnreadScrollRequest, VisibleReadSnapshot } from "./stream/useTopicReadingProgress"
import {
  buildFailuresByMessage,
  buildLatestRunNote,
  buildRunsByMessage,
  filterPendingOperations,
  matchTopicForeground,
} from "./stream/messageStreamData"
import { SearchPosition } from "./stream/SearchPosition"
import { SystemNote } from "./stream/SystemNote"

const EMPTY_RUNS: Run[] = []
const EMPTY_PENDING: PendingReply[] = []

export interface MessageStreamProps {
  topic: Topic
  messages: Message[]
  workStates: WorkProgress[]
  runs: Run[]
  operations: Operation[]
  directory: Directory
  currentUserId: string | null
  decidingId: string | null
  decideFailure: string | null
  onDecide: (operation: Operation, decision: "approved" | "rejected") => void
  /** Stop a running execution. */
  onStopRun?: (run: Run) => void
  /** Queue a failed or unverified run again. */
  onRetryRun?: (runId: string) => void
  /** Run currently being queued again; its retry entry is disabled until the snapshot lands. */
  retryingRunId?: string | null
  /** Earlier records in the process card: open this run's details. */
  onOpenRun?: (runId: string) => void
  onOpenSubtopic: (topicId: string) => void
  onDownload: (attachment: MessageAttachment) => void
  /** Preview image attachments before deciding whether to download. */
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void
  /** Execution entries follow the run log to show what is happening now. */
  config?: ClientConfig
  search?: SearchView
  /** Whether earlier messages exist before this window; only the latest window is loaded, never silently truncated. */
  hasEarlier: boolean
  loadingEarlier: boolean
  onLoadEarlier: () => void
  /** Whether later messages exist beyond a detached history window. */
  hasLater?: boolean
  loadingLater?: boolean
  onLoadLater?: () => void
  /** Jumps back to the live latest window when detached, or clears any unread gate on jump-to-latest. */
  onJumpToLatest?: () => void
  /** Current read watermark for distinguishing older-history scrolling from the reading frontier. */
  currentReadWatermark?: number
  /** Message ID immediately preceded by the session unread divider. */
  unreadDividerMessageId?: string | null
  /** Target for the floating jump-to-first-unread pill. */
  unreadJumpTarget?: UnreadJumpTarget | null
  /** Whether the unread jump target is already the very last message in the live stream. */
  unreadTargetIsLatest?: boolean
  /** True while fetching a far-away unread sequence range. */
  jumpingToUnread?: boolean
  onJumpToUnread?: () => void
  /** Imperative scroll request targeting the first unread message. */
  unreadScrollRequest?: UnreadScrollRequest | null
  /** Incrementing nonce requesting an immediate scroll to end after rejoining the live tail. */
  scrollToEndNonce?: number
  /** Height in pixels covered by a floating bottom composer overlay. */
  bottomInset?: number
  /** Reports visible message sequences in the foreground viewport for strict read tracking. */
  onVisibleReadProgress?: (snapshot: VisibleReadSnapshot) => void
  /** Compact mode for tiled topic cards: tighter spacing, scoped viewport id, and no side history rail. */
  compact?: boolean
  viewportId?: string
  emptyContent?: ReactNode
  /** Optional custom renderer for specialized system notes (e.g. Bot human-takeover cards). Return null/undefined for default rendering. */
  renderSystemNote?: (message: Message) => ReactNode
  /** Optional extra non-blocking cards rendered after the message stream (before elevation cards). */
  afterMessages?: ReactNode
  /** Per-message delivery status and actions for user messages. */
  deliveries?: Map<string, MessageDelivery>
  onWithdrawMessage?: (message: Message) => void
  withdrawingMessageId?: string | null
  onInterruptForMessage?: (runIds: string[]) => void
  interruptingRuns?: boolean
  onSubmitInteraction?: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>
  onQuickReply?: (text: string, replyToMessage: Message) => Promise<void> | void
  /** Quick-excerpt a message or subtopic conclusion into the decision ledger. */
  onRecordDecision?: (message: Message) => void
  /** Count of decisions anchored to each message ID. */
  decisionCountsByMessage?: Map<string, number>
  /** Open the decision ledger dialog. */
  onOpenDecisions?: () => void
  /** Request to scroll to a specific message ID (e.g. from decision provenance). */
  jumpTarget?: { messageId: string; nonce: number } | null
  /** Message ID currently highlighted after jumping to provenance. */
  highlightedMessageId?: string | null
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void
  onQuoteReply?: (message: Message) => void
  onJumpToQuote?: (quote: MessageQuote) => void
}

/**
 * Conversation stream: messages, system notes and pending elevation requests.
 *
 * Scrolling is handled by `MessageScroller`: it follows new messages when pinned to the
 * bottom, yields while scrolling up, and provides its own jump-to-latest button. Elevation
 * cards appear only while the server state is still `requested` (or just decided).
 */
export const MessageStream = memo(function MessageStream({
  topic,
  messages,
  workStates,
  runs,
  operations,
  directory,
  currentUserId,
  decidingId,
  decideFailure,
  onDecide,
  onStopRun,
  onRetryRun,
  retryingRunId,
  onOpenRun,
  onOpenSubtopic,
  onDownload,
  onPreviewAttachment,
  config,
  search,
  hasEarlier,
  loadingEarlier,
  onLoadEarlier,
  hasLater = false,
  loadingLater = false,
  onLoadLater,
  onJumpToLatest,
  currentReadWatermark,
  unreadDividerMessageId = null,
  unreadJumpTarget = null,
  unreadTargetIsLatest = false,
  jumpingToUnread = false,
  onJumpToUnread,
  unreadScrollRequest = null,
  scrollToEndNonce = 0,
  bottomInset = 0,
  onVisibleReadProgress,
  compact = false,
  viewportId,
  emptyContent,
  renderSystemNote,
  afterMessages,
  deliveries,
  onWithdrawMessage,
  withdrawingMessageId,
  onInterruptForMessage,
  interruptingRuns = false,
  onSubmitInteraction,
  onQuickReply,
  onRecordDecision,
  decisionCountsByMessage,
  onOpenDecisions,
  jumpTarget,
  highlightedMessageId,
  onQuoteToDraft,
  onQuoteReply,
  onJumpToQuote,
}: MessageStreamProps) {
  const { t } = useI18n()
  const searching = Boolean(search)

  // Free mode reads as a conversation: progress and outcomes live in header avatars.
  const conversationOnly = topic.mode === "free"

  const runsByMessage = useMemo(() => buildRunsByMessage(runs, conversationOnly), [conversationOnly, runs])
  const latestRunNote = useMemo(() => buildLatestRunNote(messages), [messages])
  const failuresByMessage = useMemo(
    () => buildFailuresByMessage(messages, runs, directory, latestRunNote, t),
    [messages, runs, directory, latestRunNote, t],
  )

  const pending = useMemo(() => {
    return conversationOnly ? [] : pendingReplies(runs, workStates, new Set(latestRunNote.keys()))
  }, [conversationOnly, runs, workStates, latestRunNote])

  const { before: pendingBefore, after: pendingAfter, tail: pendingTail } = useMemo(
    () => placePendingReplies(pending, messages, { hasEarlier, searching }),
    [pending, messages, hasEarlier, searching],
  )

  const liveStage = useDesktopLiveStage()
  const topicForeground = useMemo(
    () => matchTopicForeground(liveStage?.status?.foreground, topic, runs, directory),
    [liveStage?.status?.foreground, topic, runs, directory],
  )

  const registerInlinePrompt = liveStage?.registerInlineForegroundPrompt
  const inlinePendingForegroundId = topicForeground?.kind === "pending" ? topicForeground.id : null
  useEffect(() => {
    if (!registerInlinePrompt || !inlinePendingForegroundId) return
    return registerInlinePrompt(inlinePendingForegroundId)
  }, [registerInlinePrompt, inlinePendingForegroundId])

  const foregroundAgentAvatar =
    topicForeground?.agentId ? directory.get("agent", topicForeground.agentId).avatar : undefined

  const pendingOperations = useMemo(() => filterPendingOperations(operations, topic.id), [operations, topic.id])

  const isTopicOwner = topic.owner.kind === "user" && topic.owner.id === currentUserId
  const streamLabel = t("chat.streamLabel", { title: topic.title })
  const viewport = useRef<HTMLDivElement>(null)
  const [unreadPillPlacement, setUnreadPillPlacement] = useState<UnreadPillPlacement>(null)
  const resolvedViewportId = viewportId ?? (compact ? `topic-stream-${topic.id}` : "topic-stream")
  const startedAt = topic.parent_topic_id ? topic.started_at : undefined
  const startIndex = useMemo(() => {
    if (!startedAt || searching) return -1
    const startedMs = new Date(startedAt).getTime()
    return messages.findIndex((message) => new Date(message.created_at).getTime() >= startedMs)
  }, [startedAt, searching, messages])

  return (
    <MessageScrollerProvider autoScroll={!searching} defaultScrollPosition="end">
      <MessageScroller className="flex-1" aria-label={streamLabel}>
        {!searching && <FollowOwnMessage messages={messages} currentUserId={currentUserId} />}
        <JumpToMessage target={jumpTarget} viewport={viewport} />
        <ScrollToUnread
          request={unreadScrollRequest}
          scrollToEndNonce={scrollToEndNonce}
          unreadDividerMessageId={unreadDividerMessageId}
          messagesCount={messages.length}
          viewport={viewport}
        />
        <ReadingProgressTracker
          viewport={viewport}
          messages={messages}
          searching={searching}
          bottomInset={bottomInset}
          currentReadWatermark={currentReadWatermark}
          unreadJumpTarget={unreadJumpTarget}
          onVisibleReadProgress={onVisibleReadProgress}
          onPillPlacementChange={setUnreadPillPlacement}
        />
        <MessageScrollerViewport
          ref={viewport}
          id={resolvedViewportId}
          aria-label={streamLabel}
          className={cn("chat-stream bg-surface px-0", compact ? "pb-3 tc-stream" : "pb-6")}
        >
          <MessageScrollerContent
            className={cn(
              "mx-auto w-full gap-0.5",
              compact ? "max-w-none pb-2 pt-2" : "max-w-[780px] pb-4 pt-4",
            )}
          >
            {messages.length === 0 ? (
              <MessageScrollerItem messageId="empty">
                {emptyContent ? (
                  emptyContent
                ) : compact ? (
                  <EmptyHint title={t("chat.empty.title")} className="py-6" />
                ) : (
                  <EmptyState title={t("chat.empty.title")} prop="bubble" />
                )}
              </MessageScrollerItem>
            ) : null}

            <MessageScrollerItem messageId="earlier">
              <AutoLoadMore hasMore={!searching && hasEarlier} loading={loadingEarlier} onLoadMore={onLoadEarlier} className="mx-6 mt-2" />
            </MessageScrollerItem>

            {pendingBefore.map((entry) => (
              <MessageScrollerItem key={entry.key} messageId={`pending:${entry.key}`}>
                <PendingReplyItem
                  pending={entry}
                  directory={directory}
                  config={config}
                  onStopRun={onStopRun}
                  onOpenRun={onOpenRun}
                />
              </MessageScrollerItem>
            ))}

            {/* Group history into one measured box while keeping each item a registered jump target. */}
            <MessageGroup className="shrink-0 gap-0.5">
              {messages.map((message, index) => {
                const anchored = pendingAfter.get(message.id) ?? EMPTY_PENDING
                return (
                  <Fragment key={message.id}>
                    {index === startIndex ? (
                      <MessageScrollerItem messageId="discussion-start">
                        <StartMarker />
                      </MessageScrollerItem>
                    ) : null}
                    {message.id === unreadDividerMessageId ? (
                      <MessageScrollerItem messageId="unread-divider">
                        <UnreadMarker compact={compact} />
                      </MessageScrollerItem>
                    ) : null}
                    <MessageScrollerItem
                      messageId={message.id}
                      data-search-hit={search?.ids.has(message.id) ? (search.currentId === message.id ? "current" : "match") : undefined}
                      className={!searching && index === messages.length - 1 ? "animate-rise" : undefined}
                    >
                      {message.author_kind === "system" ? (
                        renderSystemNote?.(message) ?? (
                          <SystemNote
                            message={message}
                            directory={directory}
                            topic={topic}
                            onOpenSubtopic={onOpenSubtopic}
                            onRecordDecision={onRecordDecision}
                            highlighted={highlightedMessageId === message.id}
                          />
                        )
                      ) : (
                        <MessageItem
                          message={message}
                          directory={directory}
                          currentUserId={currentUserId}
                          runs={runsByMessage.get(message.id) ?? EMPTY_RUNS}
                          onDownload={onDownload}
                          onPreviewAttachment={onPreviewAttachment}
                          onOpenRun={onOpenRun}
                          config={config}
                          failure={failuresByMessage.get(message.id)}
                          onRetryRun={onRetryRun}
                          retryingRunId={retryingRunId}
                          delivery={deliveries?.get(message.id)}
                          onWithdraw={onWithdrawMessage}
                          withdrawing={withdrawingMessageId === message.id}
                          onInterruptForMessage={onInterruptForMessage}
                          interrupting={interruptingRuns}
                          isTopicOwner={isTopicOwner}
                          compactLayout={compact}
                          onSubmitInteraction={onSubmitInteraction}
                          onQuickReply={onQuickReply}
                          onRecordDecision={onRecordDecision}
                          decisionCount={decisionCountsByMessage?.get(message.id) ?? 0}
                          onOpenDecisions={onOpenDecisions}
                          highlighted={highlightedMessageId === message.id}
                          onQuoteToDraft={onQuoteToDraft}
                          onQuoteReply={onQuoteReply}
                          onJumpToQuote={onJumpToQuote}
                        />
                      )}
                    </MessageScrollerItem>
                    {anchored.map((entry) => (
                      <MessageScrollerItem key={entry.key} messageId={`pending:${entry.key}`}>
                        <PendingReplyItem
                          pending={entry}
                          directory={directory}
                          config={config}
                          onStopRun={onStopRun}
                          onOpenRun={onOpenRun}
                        />
                      </MessageScrollerItem>
                    ))}
                  </Fragment>
                )
              })}
            </MessageGroup>

            {startedAt && !searching && startIndex === -1 ? (
              <MessageScrollerItem messageId="discussion-start">
                <StartMarker />
              </MessageScrollerItem>
            ) : null}

            {pendingTail.map((entry) => (
              <MessageScrollerItem key={entry.key} messageId={`pending:${entry.key}`}>
                <PendingReplyItem
                  pending={entry}
                  directory={directory}
                  config={config}
                  onStopRun={onStopRun}
                  onOpenRun={onOpenRun}
                />
              </MessageScrollerItem>
            ))}

            {afterMessages ? (
              <MessageScrollerItem messageId="after-messages">
                {afterMessages}
              </MessageScrollerItem>
            ) : null}

            {topicForeground && liveStage ? (
              <MessageScrollerItem messageId="foreground-request">
                <div className={cn("mt-2", compact ? "mx-3" : "mx-4 desk:mx-6")} aria-live="polite">
                  <ForegroundRequestCard
                    state={topicForeground}
                    agentAvatar={foregroundAgentAvatar}
                    compact={compact}
                    onApprove={liveStage.approveForeground}
                    onDeny={liveStage.denyForeground}
                    onReclaim={liveStage.reclaimForeground}
                  />
                </div>
              </MessageScrollerItem>
            ) : null}

            {pendingOperations.length > 0 ? (
              <MessageScrollerItem messageId="operations">
                <div className="mx-6 mt-2 flex flex-col gap-1" aria-live="polite">
                  {pendingOperations.map((operation) => {
                    const agent = directory.get("agent", operation.agent_id ?? "")
                    return (
                      <ElevationCard
                        key={operation.id}
                        operation={operation}
                        agentName={agent.name}
                        decidedByName={operation.decided_by ? directory.get("user", operation.decided_by).name : undefined}
                        onDecide={(decision) => onDecide(operation, decision)}
                        busy={decidingId === operation.id}
                        failure={decideFailure}
                      />
                    )
                  })}
                </div>
              </MessageScrollerItem>
            ) : null}
            {!searching && hasLater && onLoadLater ? (
              <MessageScrollerItem messageId="later">
                <AutoLoadMore hasMore={hasLater} loading={loadingLater} onLoadMore={onLoadLater} root={viewport} className="mx-6 mb-2" />
              </MessageScrollerItem>
            ) : null}

          </MessageScrollerContent>
        </MessageScrollerViewport>
        <SearchPosition search={search} viewport={viewport} messages={messages} />
        {compact || searching ? null : <HistoryRail messages={messages} directory={directory} viewport={viewport} />}
        {!searching ? (
          <StreamNavigationControls
            compact={compact}
            hasLater={hasLater}
            unreadPillPlacement={unreadPillPlacement}
            unreadTargetIsLatest={unreadTargetIsLatest}
            jumpingToUnread={jumpingToUnread}
            onJumpToUnread={onJumpToUnread}
            onJumpToLatest={onJumpToLatest}
          />
        ) : null}
      </MessageScroller>
    </MessageScrollerProvider>
  )
})
