import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react"
import { BookmarkCheck, BookmarkPlus, Bot, Check, Clock, Copy, CornerUpLeft, MoreHorizontal, Undo2, Zap } from "lucide-react"

import { AgentMark } from "@/components/agents/AgentMark"
import { UserAvatar } from "@/components/avatars/UserAvatar"
import { EntityLink } from "@/components/ui/entity-link"
import { Menu, MenuItem } from "@/components/ui/menu"
import { Message, MessageAvatar, MessageCard, MessageContent, MessageHeader } from "@/components/ui/message"
import { useOptionalToast } from "@/components/ui/toast"
import type { ClientConfig } from "@/lib/api"
import { copyTextToClipboard } from "@/lib/clipboard"
import { cn } from "@/lib/cn"
import { useI18n } from "@/lib/i18n"
import { useFormat } from "@/lib/useFormat"
import { isActiveRun, type Message as MessageModel, type MessageAttachment, type MessageQuote, type Run } from "@/lib/conversation"
import { referencedAttachmentIds } from "@/lib/attachmentRef"
import type { Directory } from "./directory"
import { MessageAttachments, imageAttachmentsOf } from "./AttachmentPreview"
import { DirectModelAvatar } from "./DirectModelAvatar"
import { MessageBlocks } from "./MessageBlocks"
import { MessageBody } from "./MessageBody"
import { MessageQuoteCard } from "./MessageQuoteBar"
import type { MessageDelivery } from "./messageDelivery"
import { RunActivity } from "./RunActivity"

/** A terminal run outcome shown as this Agent's message, with its retry entry. */
export interface MessageFailure {
  runId: string
  /** Localized one-line summary of what happened. */
  summary: string
  /** Extra caution shown under the summary, e.g. an unverified result. */
  hint?: string
  canRetry: boolean
}

export interface MessageItemProps {
  message: MessageModel
  directory: Directory
  currentUserId: string | null
  /** Runs whose visible reply is this message. */
  runs: Run[]
  onDownload: (attachment: MessageAttachment) => void
  /** Image attachments preview in a lightbox; the gallery includes every image in this message. */
  onPreviewAttachment?: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void
  /** Earlier records in the process card: open the details of this run. */
  onOpenRun?: (runId: string) => void
  /** Execution entries follow the run log to show current activity; without this prop only the state is shown. */
  config?: ClientConfig
  /** The run failure this message reports; replaces the body with the failure and its retry entry. */
  failure?: MessageFailure
  onRetryRun?: (runId: string) => void
  retryingRunId?: string | null
  delivery?: MessageDelivery
  onWithdraw?: (message: MessageModel) => void
  withdrawing?: boolean
  onInterruptForMessage?: (runIds: string[]) => void
  interrupting?: boolean
  isTopicOwner?: boolean
  compactLayout?: boolean
  onSubmitInteraction?: (messageId: string, blockId: string, payload: Record<string, unknown>) => Promise<void>
  onQuickReply?: (text: string, replyToMessage: MessageModel) => Promise<void> | void
  /** Quick-excerpt this message into the topic's decision ledger. */
  onRecordDecision?: (message: MessageModel) => void
  /** Number of recorded decisions anchored to this message. */
  decisionCount?: number
  /** Opens the topic's decision ledger when clicking an existing decision badge on this message. */
  onOpenDecisions?: () => void
  /** Briefly highlights this message when jumped to from decision provenance. */
  highlighted?: boolean
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void
  /** Attaches this message as a structured quote reply in the composer draft. */
  onQuoteReply?: (message: MessageModel) => void
  /** Jumps to and briefly highlights the original message referenced by a quote card. */
  onJumpToQuote?: (quote: MessageQuote) => void
}

/**
 * Single conversation turn.
 *
 * Agent replies render as borderless editorial prose on the main canvas; human messages
 * sit in subtle flat tonal containers. Copy and timestamp cues stay quiet until hovered.
 */
export const MessageItem = memo(function MessageItem({
  message,
  directory,
  currentUserId,
  runs,
  onDownload,
  onPreviewAttachment,
  onOpenRun,
  config,
  failure,
  onRetryRun,
  retryingRunId,
  delivery,
  onWithdraw,
  withdrawing = false,
  onInterruptForMessage,
  interrupting = false,
  isTopicOwner = false,
  compactLayout = false,
  onSubmitInteraction,
  onQuickReply,
  onRecordDecision,
  decisionCount = 0,
  onOpenDecisions,
  highlighted = false,
  onQuoteToDraft,
  onQuoteReply,
  onJumpToQuote,
}: MessageItemProps) {
  const { t } = useI18n()
  const toastCtx = useOptionalToast()
  const format = useFormat()
  const [copied, setCopied] = useState(false)
  const [menuOpen, setMenuOpen] = useState(false)
  const copyTimer = useRef<number | null>(null)
  const author = directory.get(message.author_kind, message.author_id)
  const mine = message.author_kind === "user" && message.author_id === currentUserId
  const isAgent = author.kind === "agent"
  const time = format.time(message.created_at)
  const mentionNames = useMemo(() => directory.participants.map((entry) => entry.name), [directory])

  useEffect(() => {
    return () => {
      if (copyTimer.current !== null) window.clearTimeout(copyTimer.current)
    }
  }, [])

  const settledRuns = useMemo(() => runs.filter((run) => !isActiveRun(run.state)), [runs])
  const attachments = useMemo(() => message.attachments ?? [], [message.attachments])
  const unreferenced = useMemo(() => {
    const referenced = new Set(referencedAttachmentIds(message.body))
    return attachments.filter((item) => !referenced.has(item.file_id))
  }, [attachments, message.body])
  const messageImages = useMemo(() => imageAttachmentsOf(attachments), [attachments])
  const attachmentContext = useMemo(
    () => ({
      attachments,
      config,
      onPreview: (attachment: MessageAttachment) => onPreviewAttachment?.(attachment, messageImages),
      onDownload,
    }),
    [attachments, config, onPreviewAttachment, messageImages, onDownload],
  )

  const copyableText = !failure && message.body_format !== "attachment_only" ? (message.body ?? "").trim() : ""
  const canQuote = !failure && Boolean(onQuoteReply) && (message.author_kind === "user" || message.author_kind === "agent")
  const canRecordDecision = !failure && Boolean(onRecordDecision)
  const hasActions = canQuote || canRecordDecision || Boolean(copyableText)
  const copyMessage = useCallback(async () => {
    if (!copyableText) return
    const ok = await copyTextToClipboard(copyableText)
    if (!ok) {
      toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" })
      return
    }
    setCopied(true)
    if (copyTimer.current !== null) window.clearTimeout(copyTimer.current)
    copyTimer.current = window.setTimeout(() => setCopied(false), 1600)
  }, [copyableText, toastCtx, t])

  return (
    <Message
      align={mine ? "end" : "start"}
      className={cn(
        mine ? "py-2 ps-6 desk:ps-10" : isAgent ? "py-3.5" : "py-2.5",
        highlighted && "decision-source-highlight",
      )}
      data-message={message.id}
      data-sequence={message.sequence}
      data-highlighted={highlighted ? "true" : undefined}
    >
      {mine ? null : (
        <MessageAvatar>
          {isAgent ? (
            author.isDirectModel ? (
              <DirectModelAvatar tool={author.directModelTool} name={author.name} size={26} />
            ) : (
              <EntityLink kind="agent" id={author.id} name={author.name} variant="avatar">
                <AgentMark agentId={author.id} name={author.name} avatar={author.avatar} size={26} />
              </EntityLink>
            )
          ) : (
            <UserAvatar name={author.name} avatar={author.avatar} size={26} />
          )}
        </MessageAvatar>
      )}
      <MessageContent>
        <MessageHeader
          className={cn(
            mine &&
              "opacity-75 transition-opacity duration-150 group-focus-within/message:opacity-100 group-hover/message:opacity-100 [@media(hover:hover)]:opacity-0",
            menuOpen && "opacity-100 [@media(hover:hover)]:opacity-100",
          )}
        >
          {mine ? null : isAgent ? (
            <>
              {author.isDirectModel ? (
                <b className="truncate text-body font-semibold text-ink">{author.name}</b>
              ) : (
                <EntityLink kind="agent" id={author.id} name={author.name} className="truncate text-body font-semibold text-ink">
                  <b className="truncate font-semibold">{author.name}</b>
                </EntityLink>
              )}
              {author.isBot ? (
                <span className="inline-flex flex-none items-center gap-0.5 rounded-pill bg-sage-100 px-1.5 py-0.5 text-[10px] font-medium leading-none text-brand-500">
                  <Bot className="h-2.5 w-2.5" aria-hidden="true" />
                  {t("bot.badge")}
                </span>
              ) : null}
            </>
          ) : (
            <b className="truncate text-body font-semibold text-ink">{author.name}</b>
          )}
          <time
            className="flex-none text-micro tabular-nums text-ink-4 transition-colors duration-150 group-hover/message:text-ink-3"
            dateTime={message.created_at}
          >
            {time}
          </time>
          {message.meta?.["type"] === "handoff" ? (
            <span className="text-tiny text-ink-3">· {t("run.trigger.group_handoff")}</span>
          ) : null}
          {decisionCount > 0 && onOpenDecisions ? (
            <button
              type="button"
              onClick={onOpenDecisions}
              aria-label={t("decision.linkedCount", { count: decisionCount })}
              title={t("decision.linkedCount", { count: decisionCount })}
              className="inline-flex h-5 flex-none items-center gap-0.5 rounded-pill bg-sage-100/80 px-1.5 text-[10px] font-medium text-brand-600 transition-colors hover:bg-sage-100"
            >
              <BookmarkCheck className="size-3" aria-hidden="true" />
              {decisionCount > 1 ? <span className="tabular-nums">{decisionCount}</span> : null}
            </button>
          ) : null}
          {hasActions ? (
            <>
              <span className="msg-actions-inline">
                {canQuote ? (
                  <button
                    type="button"
                    data-slot="message-quote-reply"
                    onClick={() => onQuoteReply?.(message)}
                    aria-label={t("chat.quote.reply")}
                    title={t("chat.quote.reply")}
                    className={cn(
                      "inline-grid size-7 flex-none place-items-center rounded-md text-ink-4 desk:size-6",
                      "opacity-75 transition-[opacity,color,background-color] duration-150 [@media(hover:hover)]:opacity-0",
                      "hover:bg-surface-3 hover:text-ink focus-visible:opacity-100 group-focus-within/message:opacity-100 group-hover/message:opacity-100",
                    )}
                  >
                    <CornerUpLeft className="size-3.5" aria-hidden="true" />
                  </button>
                ) : null}
                {canRecordDecision ? (
                  <button
                    type="button"
                    data-slot="message-record-decision"
                    onClick={() => onRecordDecision?.(message)}
                    aria-label={t("decision.record")}
                    title={t("decision.record")}
                    className={cn(
                      "inline-grid size-7 flex-none place-items-center rounded-md text-ink-4 desk:size-6",
                      "opacity-75 transition-[opacity,color,background-color] duration-150 [@media(hover:hover)]:opacity-0",
                      "hover:bg-surface-3 hover:text-ink focus-visible:opacity-100 group-focus-within/message:opacity-100 group-hover/message:opacity-100",
                    )}
                  >
                    <BookmarkPlus className="size-3.5" aria-hidden="true" />
                  </button>
                ) : null}
                {copyableText ? (
                  <button
                    type="button"
                    onClick={() => void copyMessage()}
                    aria-label={copied ? t("common.copied") : t("common.copy")}
                    title={copied ? t("common.copied") : t("common.copy")}
                    className={cn(
                      "inline-grid size-7 flex-none place-items-center rounded-md text-ink-4 desk:size-6",
                      "transition-[opacity,color,background-color] duration-150",
                      "hover:bg-surface-3 hover:text-ink focus-visible:opacity-100 group-focus-within/message:opacity-100 group-hover/message:opacity-100",
                      copied ? "text-ok opacity-100" : "opacity-75 [@media(hover:hover)]:opacity-0",
                    )}
                  >
                    {copied ? <Check className="size-3.5" aria-hidden="true" /> : <Copy className="size-3.5" aria-hidden="true" />}
                  </button>
                ) : null}
              </span>
              <span className="msg-actions-menu">
                <Menu
                  align={mine ? "end" : "start"}
                  panelClassName="min-w-[168px]"
                  onOpenChange={setMenuOpen}
                  trigger={({ open }) => (
                    <button
                      type="button"
                      data-slot="message-actions-menu"
                      aria-label={t("chat.messageActions")}
                      title={t("chat.messageActions")}
                      aria-expanded={open}
                      className={cn(
                        "inline-grid size-7 flex-none place-items-center rounded-md text-ink-4",
                        "transition-colors hover:bg-surface-3 hover:text-ink",
                        open && "bg-surface-3 text-ink",
                      )}
                    >
                      <MoreHorizontal className="size-4" aria-hidden="true" />
                    </button>
                  )}
                >
                  {() => (
                    <>
                      {canQuote ? (
                        <MenuItem
                          icon={<CornerUpLeft className="size-3.5" aria-hidden="true" />}
                          onSelect={() => onQuoteReply?.(message)}
                        >
                          {t("chat.quote.reply")}
                        </MenuItem>
                      ) : null}
                      {copyableText ? (
                        <MenuItem
                          icon={
                            copied ? (
                              <Check className="size-3.5 text-ok" aria-hidden="true" />
                            ) : (
                              <Copy className="size-3.5" aria-hidden="true" />
                            )
                          }
                          onSelect={() => void copyMessage()}
                        >
                          {copied ? t("common.copied") : t("common.copy")}
                        </MenuItem>
                      ) : null}
                      {canRecordDecision ? (
                        <MenuItem
                          icon={<BookmarkPlus className="size-3.5" aria-hidden="true" />}
                          onSelect={() => onRecordDecision?.(message)}
                        >
                          {t("decision.record")}
                        </MenuItem>
                      ) : null}
                    </>
                  )}
                </Menu>
              </span>
            </>
          ) : null}
        </MessageHeader>

        <MessageCard
          variant={mine ? "mine" : isAgent ? "agent" : "user"}
          className={cn(!failure && message.blocks && message.blocks.length > 0 && "w-full")}
        >
          {!failure && message.quote ? (
            <MessageQuoteCard
              quote={message.quote}
              authorLabel={
                message.quote.author_kind && message.quote.author_id
                  ? directory.get(message.quote.author_kind, message.quote.author_id).name
                  : undefined
              }
              mine={mine}
              onJump={onJumpToQuote}
            />
          ) : null}
          {failure ? (
            <div className="flex flex-col gap-1 rounded-xl border border-line-soft bg-surface-2 px-3.5 py-2.5">
              <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1 text-small text-ink-2">
                <span>{failure.summary}</span>
                {failure.canRetry && onRetryRun ? (
                  <button
                    type="button"
                    className="text-tiny font-semibold text-brand-soft transition-colors hover:underline disabled:cursor-default disabled:text-ink-4 disabled:no-underline"
                    disabled={retryingRunId === failure.runId}
                    onClick={() => onRetryRun(failure.runId)}
                  >
                    {t("error.retry")}
                  </button>
                ) : null}
              </div>
              {failure.hint ? <p className="m-0 text-tiny text-ink-3">{failure.hint}</p> : null}
            </div>
          ) : message.blocks && message.blocks.length > 0 && message.body_format !== "code" ? (
            <MessageBlocks
              message={message}
              attachments={attachmentContext}
              mentionNames={mentionNames}
              config={config}
              isTopicOwner={isTopicOwner}
              compactLayout={compactLayout}
              hideBody={message.body_format === "attachment_only"}
              authorName={isAgent ? author.name : undefined}
              onSubmitInteraction={onSubmitInteraction}
              onQuickReply={onQuickReply}
              onQuoteToDraft={onQuoteToDraft}
            />
          ) : (
            <>
              {message.body_format !== "attachment_only" ? (
                <MessageBody
                  body={message.body ?? ""}
                  bodyFormat={message.body_format}
                  attachments={attachmentContext}
                  mentionNames={mentionNames}
                />
              ) : null}
              {message.blocks && message.blocks.length > 0 ? (
                <div className="mt-2.5">
                  <MessageBlocks
                    message={message}
                    attachments={attachmentContext}
                    mentionNames={mentionNames}
                    config={config}
                    isTopicOwner={isTopicOwner}
                    compactLayout={compactLayout}
                    hideBody
                    authorName={isAgent ? author.name : undefined}
                    onSubmitInteraction={onSubmitInteraction}
                    onQuickReply={onQuickReply}
                    onQuoteToDraft={onQuoteToDraft}
                  />
                </div>
              ) : null}
            </>
          )}

          {unreferenced.length > 0 ? (
            <MessageAttachments
              attachments={unreferenced}
              gallery={messageImages}
              config={config}
              onPreview={(attachment, gallery) => onPreviewAttachment?.(attachment, gallery)}
              onDownload={onDownload}
            />
          ) : null}

          {settledRuns.map((run) => (
            <RunActivity
              key={run.id}
              run={run}
              directory={directory}
              config={config}
              onOpenRun={onOpenRun ? () => onOpenRun(run.id) : undefined}
              className="mt-2.5 max-w-none"
            />
          ))}
        </MessageCard>
        {delivery ? (
          <div
            data-delivery-status={delivery.status}
            className={cn(
              "mt-1 flex flex-wrap items-center gap-2 text-micro text-ink-3",
              mine ? "justify-end pe-1" : "justify-start ps-1",
            )}
          >
            <span className="inline-flex items-center gap-1">
              {delivery.status === "appended" ? (
                <Check className="size-3 text-ok" aria-hidden="true" />
              ) : (
                <Clock
                  className={cn("size-3", delivery.status === "queued" ? "text-amber" : "text-ink-4")}
                  aria-hidden="true"
                />
              )}
              <span>{t(`chat.delivery.${delivery.status}`)}</span>
            </span>
            {delivery.blockingRunIds.length > 0 && onInterruptForMessage ? (
              <button
                type="button"
                disabled={interrupting}
                onClick={() => onInterruptForMessage(delivery.blockingRunIds)}
                className="inline-flex items-center gap-0.5 font-medium text-brand-soft transition-colors hover:underline disabled:cursor-default disabled:text-ink-4 disabled:no-underline"
              >
                <Zap className="size-3" aria-hidden="true" />
                <span>{t("chat.delivery.interruptNow")}</span>
              </button>
            ) : null}
            {delivery.canWithdraw && onWithdraw ? (
              <button
                type="button"
                disabled={withdrawing}
                onClick={() => onWithdraw(message)}
                className="inline-flex items-center gap-0.5 text-ink-3 transition-colors hover:text-ink disabled:cursor-default disabled:text-ink-4"
              >
                <Undo2 className="size-3" aria-hidden="true" />
                <span>{t("chat.delivery.withdraw")}</span>
              </button>
            ) : null}
          </div>
        ) : null}
      </MessageContent>
    </Message>
  )
})
