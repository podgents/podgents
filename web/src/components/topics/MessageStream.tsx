import { Fragment, useEffect, useMemo, useRef, type ReactNode } from "react"
import { BookmarkPlus, ChevronDown, MessageSquare } from "lucide-react"

import { TopicHealthReceipt } from "@/components/apps/ReleaseHealthCard"
import { EmptyState } from "@/components/EmptyState"
import { useDesktopLiveStage } from "@/components/shell/DesktopLiveStageHost"
import { cn } from "@/lib/cn"
import { AutoLoadMore } from "@/components/ui/auto-load-more"
import { EmptyHint } from "@/components/ui/empty"
import { EntityLink } from "@/components/ui/entity-link"
import { Marker, MarkerContent, MarkerIcon } from "@/components/ui/marker"
import { MessageGroup } from "@/components/ui/message"
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
  useMessageScroller,
} from "@/components/ui/message-scroller"
import type { ClientConfig } from "@/lib/api"
import { useI18n } from "@/lib/i18n"
import { failureReasonKey } from "@/lib/messages"
import { useFormat } from "@/lib/useFormat"
import { useReducedMotion } from "@/providers/preferences"
import { isActiveRun, type Message, type MessageAttachment, type Operation, type Run, type Topic } from "@/lib/conversation"
import type { WorkProgress } from "@/lib/workQueue"
import type { Directory } from "./directory"
import { ElevationCard } from "./ElevationCard"
import { ForegroundRequestCard } from "./ForegroundRequestCard"
import { HistoryRail } from "./HistoryRail"
import { MessageItem, type MessageFailure } from "./MessageItem"
import type { MessageDelivery } from "./messageDelivery"
import { PendingReplyItem } from "./PendingReplyItem"
import { pendingReplies, placePendingReplies } from "./pendingReplies"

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
  /** Whether filtering by keyword; an empty result must say so clearly instead of "no messages yet". */
  searching?: boolean
  /** Whether earlier messages exist before this window; only the latest window is loaded, never silently truncated. */
  hasEarlier: boolean
  loadingEarlier: boolean
  onLoadEarlier: () => void
  /** Compact mode for tiled topic cards: tighter spacing, scoped viewport id, and no side history rail. */
  compact?: boolean
  viewportId?: string
  /** Optional custom empty state rendered when no messages exist and no search query is active. */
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
}

/**
 * Conversation stream: messages, system notes and pending elevation requests.
 *
 * Scrolling is handled by `MessageScroller`: it follows new messages when pinned to the
 * bottom, yields while scrolling up, and provides its own jump-to-latest button. Elevation
 * cards appear only while the server state is still `requested` (or just decided).
 */
export function MessageStream({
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
  searching = false,
  hasEarlier,
  loadingEarlier,
  onLoadEarlier,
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
}: MessageStreamProps) {
  const { t } = useI18n()

  /**
   * Free mode reads as a conversation: no run cards, in flight or settled. Progress and
   * outcomes live in the header's agent avatars; the stream carries only what was said.
   */
  const conversationOnly = topic.mode === "free"

  /**
   * Attach runs to messages: only runs that produced a visible reply hang under that reply.
   * Runs without a reply — active, failed, aborted, or decided not to speak — are carried by
   * the agent's own card (`pendingReplies`): results belong to the agent, not to the message
   * that triggered it.
   */
  const runsByMessage = useMemo(() => {
    const map = new Map<string, Run[]>()
    if (conversationOnly) return map
    for (const run of runs) {
      if (isActiveRun(run.state) || !run.result_message_id) continue
      const list = map.get(run.result_message_id) ?? []
      list.push(run)
      map.set(run.result_message_id, list)
    }
    return map
  }, [conversationOnly, runs])

  // One retry entry per run: an older failure message keeps its history but stops offering a
  // second button for the same run.
  const latestRunNote = useMemo(() => {
    const map = new Map<string, string>()
    for (const message of messages) {
      const meta = (message.meta ?? {}) as Record<string, unknown>
      if (meta["type"] !== "run_failed") continue
      const runId = typeof meta["run_id"] === "string" ? meta["run_id"] : ""
      if (runId) map.set(runId, message.id)
    }
    return map
  }, [messages])

  // Agents that still owe a reply are derived from work items and active runs, rendered as one "thinking" message each.
  const pending = useMemo(() => {
    // Free mode leaves the conversation to messages alone; progress lives in the header's agent avatars.
    return conversationOnly ? [] : pendingReplies(runs, workStates, new Set(latestRunNote.keys()))
  }, [conversationOnly, runs, workStates, latestRunNote])
  // Settled runs anchor to their triggering message or sequence watermark; active/queued runs stay at the tail.
  const { before: pendingBefore, after: pendingAfter, tail: pendingTail } = useMemo(
    () => placePendingReplies(pending, messages, { hasEarlier, searching }),
    [pending, messages, hasEarlier, searching],
  )

  const liveStage = useDesktopLiveStage()
  const topicForeground = useMemo(() => {
    const fg = liveStage?.status?.foreground
    if (!fg) return null
    if (fg.topicId) {
      return fg.topicId === topic.id ? fg : null
    }
    if (fg.agentId) {
      const inTopic =
        topic.participants.some((p) => p.kind === "agent" && p.id === fg.agentId) ||
        runs.some((r) => r.agent_id === fg.agentId)
      return inTopic ? fg : null
    }
    if (fg.agentName) {
      const matched = topic.participants.some(
        (p) => p.kind === "agent" && directory.get("agent", p.id).name === fg.agentName,
      )
      return matched ? fg : null
    }
    return null
  }, [liveStage?.status?.foreground, topic.id, topic.participants, runs, directory])

  const registerInlinePrompt = liveStage?.registerInlineForegroundPrompt
  const inlinePendingForegroundId = topicForeground?.kind === "pending" ? topicForeground.id : null
  useEffect(() => {
    if (!registerInlinePrompt || !inlinePendingForegroundId) return
    return registerInlinePrompt(inlinePendingForegroundId)
  }, [registerInlinePrompt, inlinePendingForegroundId])

  const foregroundAgentAvatar =
    topicForeground?.agentId ? directory.get("agent", topicForeground.agentId).avatar : undefined

  const pendingOperations = useMemo(() => {
    const now = Date.now()
    return operations.filter((operation) => {
      if (operation.topic_id && operation.topic_id !== topic.id) return false
      if (operation.state === "requested") return true
      // Keep only decisions the user just made (within 30 seconds) as feedback; expired/voided
      // belongs to the run lifecycle and is visible in run details, not as a pending item here.
      if (operation.state !== "approved" && operation.state !== "rejected") return false
      if (!operation.decided_at) return false
      return now - new Date(operation.decided_at).getTime() < 30 * 1000
    })
  }, [operations, topic.id])

  // A run failure is that Agent's own message: the summary is localized here and the retry entry
  // follows the run and Agent as they are now — a queued or finished run hides it, a re-enabled
  // Agent brings it back, a disabled Agent never offers an action that can only fail.
  const failureOf = (message: Message): MessageFailure | undefined => {
    const meta = (message.meta ?? {}) as Record<string, unknown>
    if (meta["type"] !== "run_failed") return undefined
    const runId = typeof meta["run_id"] === "string" ? meta["run_id"] : ""
    if (!runId) return undefined
    const agentId = typeof meta["agent_id"] === "string" ? meta["agent_id"] : ""
    const agent = agentId ? directory.get("agent", agentId) : null
    const liveRun = runs.find((run) => run.id === runId)
    const unknown = meta["outcome"] === "unknown"
    const detail = typeof meta["failure_detail"] === "string" ? meta["failure_detail"].trim() : ""
    const idleTimeMatch = /最后输出于\s*(.+)$/.exec(detail)
    const reason =
      typeof meta["failure_reason"] === "string" && meta["failure_reason"]
        ? meta["failure_reason"] === "tool_idle_timeout" && detail
          ? idleTimeMatch?.[1]
            ? t("chat.runNote.idleHang", { time: idleTimeMatch[1].trim() })
            : detail
          : t(failureReasonKey(meta["failure_reason"]))
        : ""
    const canRetry =
      latestRunNote.get(runId) === message.id &&
      agent?.agent?.enabled !== false &&
      (liveRun ? liveRun.state === "failed" || liveRun.state === "unknown" : meta["can_retry"] === true)
    return {
      runId,
      summary: [t(unknown ? "chat.runNote.unknown" : "chat.runNote.failed"), reason].filter(Boolean).join(" · "),
      hint: unknown && canRetry ? t("chat.runNote.unknownHint") : undefined,
      canRetry,
    }
  }

  const streamLabel = t("chat.streamLabel", { title: topic.title })
  const viewport = useRef<HTMLDivElement>(null)
  const resolvedViewportId = viewportId ?? (compact ? `topic-stream-${topic.id}` : "topic-stream")
  const startedAt = topic.parent_topic_id ? topic.started_at : undefined
  const startIndex = startedAt && !searching
    ? messages.findIndex((message) => new Date(message.created_at).getTime() >= new Date(startedAt).getTime())
    : -1

  return (
    <MessageScrollerProvider autoScroll defaultScrollPosition="end">
      <MessageScroller className="flex-1" aria-label={streamLabel}>
        <FollowOwnMessage messages={messages} currentUserId={currentUserId} />
        <JumpToMessage target={jumpTarget} viewport={viewport} />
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
                {searching ? (
                  <EmptyHint title={t("chat.searchEmpty")} />
                ) : emptyContent ? (
                  emptyContent
                ) : compact ? (
                  <EmptyHint title={t("chat.empty.title")} className="py-6" />
                ) : (
                  <EmptyState title={t("chat.empty.title")} prop="bubble" />
                )}
              </MessageScrollerItem>
            ) : null}

            <MessageScrollerItem messageId="earlier">
              <AutoLoadMore hasMore={hasEarlier} loading={loadingEarlier} onLoadMore={onLoadEarlier} className="mx-6 mt-2" />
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

            {/* The scroller measures every direct child on each scroll. Group the history
                into one measured box; individual items remain registered jump targets. */}
            <MessageGroup className="shrink-0 gap-0.5">
              {messages.map((message, index) => {
                const anchored = pendingAfter.get(message.id) ?? []
                return (
                  <Fragment key={message.id}>
                    {index === startIndex ? (
                      <MessageScrollerItem messageId="discussion-start">
                        <StartMarker />
                      </MessageScrollerItem>
                    ) : null}
                    <MessageScrollerItem
                      messageId={message.id}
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
                          runs={runsByMessage.get(message.id) ?? []}
                          onDownload={onDownload}
                          onPreviewAttachment={onPreviewAttachment}
                          onOpenRun={onOpenRun}
                          config={config}
                          failure={failureOf(message)}
                          onRetryRun={onRetryRun}
                          retryingRunId={retryingRunId}
                          delivery={deliveries?.get(message.id)}
                          onWithdraw={onWithdrawMessage}
                          withdrawing={withdrawingMessageId === message.id}
                          onInterruptForMessage={onInterruptForMessage}
                          interrupting={interruptingRuns}
                          isTopicOwner={topic.owner.kind === "user" && topic.owner.id === currentUserId}
                          compactLayout={compact}
                          onSubmitInteraction={onSubmitInteraction}
                          onQuickReply={onQuickReply}
                          onRecordDecision={onRecordDecision}
                          decisionCount={decisionCountsByMessage?.get(message.id) ?? 0}
                          onOpenDecisions={onOpenDecisions}
                          highlighted={highlightedMessageId === message.id}
                          onQuoteToDraft={onQuoteToDraft}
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

          </MessageScrollerContent>
        </MessageScrollerViewport>
        {compact ? null : <HistoryRail messages={messages} directory={directory} viewport={viewport} />}
        <MessageScrollerButton
          className={cn(
            "border border-line-2 bg-surface p-0 text-ink-2 hover:bg-surface-2 hover:text-ink",
            compact ? "size-7 shadow-sm" : "size-9 shadow-none",
          )}
        >
          <ChevronDown className={compact ? "size-3.5" : "ic"} aria-hidden="true" />
          <span className="sr-only">{t("chat.jumpToLatest")}</span>
        </MessageScrollerButton>
      </MessageScroller>
    </MessageScrollerProvider>
  )
}

/**
 * New messages sent by the user: keep the conversation pinned to the bottom
 * (`scrollTop = scrollHeight`).
 *
 * History messages are not registered as scroll anchors: MessageScroller only consumes an
 * anchor when it is appended, so anchors in the first window are never registered, and the
 * next update with an unchanged child count (e.g. "thinking" replaced by an agent reply)
 * treats the oldest anchor as new and scrolls to the top — pulling the user back while they
 * read upward. Replies follow only via `autoScroll` when already at the bottom, and stay put
 * while scrolling up.
 */
function FollowOwnMessage({ messages, currentUserId }: { messages: Message[]; currentUserId: string | null }) {
  const { scrollToEnd } = useMessageScroller()
  const lastIdRef = useRef<string | null>(null)

  useEffect(() => {
    const last = messages[messages.length - 1]
    const previous = lastIdRef.current
    lastIdRef.current = last?.id ?? null
    // The first window does not scroll extra because the last message happens to be mine: the default position is already at the bottom.
    if (!last || previous === null || last.id === previous) return
    if (last.author_kind !== "user" || last.author_id !== currentUserId) return
    scrollToEnd({ behavior: "smooth" })
  }, [messages, currentUserId, scrollToEnd])

  return null
}

/** Scrolls the viewport to a requested provenance message once it is rendered in the DOM. */
function JumpToMessage({
  target,
  viewport,
}: {
  target?: { messageId: string; nonce: number } | null
  viewport: React.RefObject<HTMLDivElement | null>
}) {
  const { scrollToMessage } = useMessageScroller()
  const reducedMotion = useReducedMotion()

  useEffect(() => {
    if (!target?.messageId) return
    const behavior = reducedMotion ? "auto" : "smooth"
    const frame = window.requestAnimationFrame(() => {
      scrollToMessage(target.messageId, { align: "center", behavior })
      const root = viewport.current
      if (!root) return
      const escaped = typeof CSS !== "undefined" && typeof CSS.escape === "function"
        ? CSS.escape(target.messageId)
        : target.messageId.replace(/"/g, '\\"')
      const node = root.querySelector<HTMLElement>(`[data-message="${escaped}"]`)
      if (node && typeof node.scrollIntoView === "function") {
        node.scrollIntoView({ block: "center", behavior })
      }
    })
    return () => window.cancelAnimationFrame(frame)
  }, [target?.messageId, target?.nonce, scrollToMessage, reducedMotion, viewport])

  return null
}

/** Thin divider placed where a subtopic discussion was explicitly started. */
function StartMarker() {
  const { t } = useI18n()
  return (
    <div className="mx-6 my-2 flex items-center gap-3 text-tiny text-ink-4 animate-rise">
      <span className="h-px flex-1 bg-line-soft" />
      <span>{t("subtopic.started")}</span>
      <span className="h-px flex-1 bg-line-soft" />
    </div>
  )
}

/** System messages: handoffs, conclusions and other server notices. */
function SystemNote({
  message,
  directory,
  topic,
  onOpenSubtopic,
  onRecordDecision,
  highlighted = false,
}: {
  message: Message
  directory: Directory
  topic: Topic
  onOpenSubtopic: (id: string) => void
  onRecordDecision?: (message: Message) => void
  highlighted?: boolean
}) {
  const { t } = useI18n()
  const format = useFormat()
  const meta = (message.meta ?? {}) as Record<string, unknown>
  const type = typeof meta["type"] === "string" ? meta["type"] : ""
  if (type === "release_health" && typeof meta.app_id === "string" && typeof meta.release_id === "string" && typeof meta.receipt_id === "string") {
    return <TopicHealthReceipt appId={meta.app_id} releaseId={meta.release_id} receiptId={meta.receipt_id} fallback={message.body ?? t("apps.health.title")} />
  }
  const childId = typeof meta["child_topic_id"] === "string" ? meta["child_topic_id"] : ""
  const child = topic.subtopics.find((item) => item.id === childId)
  const fromName = typeof meta["from_agent_id"] === "string" ? directory.get("agent", meta["from_agent_id"]).name : ""
  const toName = typeof meta["to_agent_id"] === "string" ? directory.get("agent", meta["to_agent_id"]).name : ""
  const outcome = typeof meta["outcome"] === "string" ? meta["outcome"] : ""
  const reason = typeof meta["reason"] === "string" ? meta["reason"] : ""
  const noticeKey =
    reason === "done" || reason === "cancelled" || reason === "idle" || reason === "failed" || reason === "unknown"
      ? `chat.subtopic.${reason}${child?.title ? "" : "Generic"}`
      : ""
  const mentionEntries =
    type === "subtopic_event"
      ? (message.mentions ?? []).map((id) => {
          const participant = topic.participants.find((item) => item.id === id)
          return participant ? directory.get(participant.kind, id) : directory.get("user", id)
        })
      : []

  const heading =
    type === "handoff"
      ? outcome
        ? t("chat.handoffNoteOutcome", { from: fromName, to: toName, outcome })
        : t("chat.handoffNote", { from: fromName, to: toName })
      : type === "conclusion"
        ? t("chat.conclusionNote", {
            title: child?.title ?? t("detail.subtopics"),
            status: t(`topic.status.${String(meta["child_status"] ?? "in_progress")}`),
          })
        : noticeKey
          ? t(noticeKey, { title: child?.title ?? "" })
          : ""

  return (
    <div className="mx-4 my-2 desk:mx-6">
    <Marker
      className={cn(
        "items-start gap-2.5 rounded-xl border border-line-soft bg-surface-2/70 px-3.5 py-2 text-mini text-ink-2",
        highlighted && "decision-source-highlight",
      )}
      data-message={message.id}
      data-sequence={message.sequence}
      data-highlighted={highlighted ? "true" : undefined}
    >
      <MarkerIcon className={cn("mt-0.5", reason === "failed" ? "text-err" : reason === "done" ? "text-ok" : "text-brand-500")}>
        <MessageSquare aria-hidden="true" />
      </MarkerIcon>
      <MarkerContent className="min-w-0 flex-1">
        {heading || mentionEntries.length > 0 ? (
          <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
            {heading ? <b>{heading}</b> : null}
            {mentionEntries.map((entry) =>
              entry.kind === "agent" ? (
                <EntityLink key={entry.id} kind="agent" id={entry.id} name={entry.name} variant="plain" className="mention hover:underline">
                  @{entry.name}
                </EntityLink>
              ) : (
                <span key={entry.id} className="mention">@{entry.name}</span>
              ),
            )}
            {type === "subtopic_event" && child ? (
              <button
                type="button"
                className="inline-flex items-center gap-1 text-tiny font-semibold text-brand-500 hover:underline"
                onClick={() => onOpenSubtopic(child.id)}
              >
                {t("chat.subtopicOpen")}
              </button>
            ) : null}
          </div>
        ) : null}
        {type !== "subtopic_event" ? (
          <div className={heading ? "text-tiny text-ink-2" : undefined}>{message.body}</div>
        ) : null}
        {type === "conclusion" && child ? (
          <button
            type="button"
            className="mt-1 inline-flex items-center gap-1 text-tiny font-semibold text-brand-500 hover:underline"
            onClick={() => onOpenSubtopic(child.id)}
          >
            {child.title}
          </button>
        ) : null}
      </MarkerContent>
      <div className="ms-auto flex flex-none items-center gap-1.5 pe-0.5">
        {type === "conclusion" && onRecordDecision ? (
          <button
            type="button"
            data-slot="conclusion-record-decision"
            onClick={() => onRecordDecision(message)}
            aria-label={t("decision.record")}
            title={t("decision.record")}
            className="inline-grid size-6 place-items-center rounded-md border-0 bg-transparent text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink"
          >
            <BookmarkPlus className="size-3.5" aria-hidden="true" />
          </button>
        ) : null}
        <time className="flex-none font-mono text-micro text-ink-4" dateTime={message.created_at}>
          {format.time(message.created_at)}
        </time>
      </div>
    </Marker>
    </div>
  )
}

