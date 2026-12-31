import { useCallback, useEffect, useMemo, useRef, useState } from "react"
import { ArrowUp, AtSign, CornerDownRight, Maximize2, Minimize2, Paperclip, Square, SquareSlash, Text, Zap } from "lucide-react"

import { Button } from "@/components/ui/button"
import { applyRichTextAction } from "@/lib/richText"
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { InputGroup, InputGroupAddon } from "@/components/ui/input-group"
import { useI18n } from "@/lib/i18n"
import { useIsMobile } from "@/hooks/use-mobile"
import { cn } from "@/lib/cn"
import { useTouchSafeMenuPress } from "@/lib/touchMenuPress"

import type { ClientConfig } from "@/lib/api"
import type { Agent } from "@/lib/catalog"
import { getMessage, type MessageAttachment, type MessageDeliveryMode, type TopicResource } from "@/lib/conversation"
import { ApiFailure } from "@/lib/errors"
import {
  draftAttachmentsOf,
  hasLocalDraftAttachment,
  mergeDraftSnippet,
  readDraft,
  readDraftQuote,
  reconcileComposerAttachments,
  resolveUploadedAttachmentRefs,
  scopedDraftKey,
  stripAttachmentRef,
  subscribeDraftFocus,
  subscribeDraftQuote,
  subscribeDraftSnippet,
  writeDraft,
  writeDraftQuote,
  type DraftQuote,
  type DraftScope,
} from "@/lib/composerDraft"
import { isImeComposing } from "@/lib/ime"
import { useOptionalSession } from "@/lib/session"
import type { PresenceState } from "@/lib/presence"
import type { DraftAttachment } from "@/hooks/useAttachmentDraft"
import { useSlashMenuData } from "@/hooks/useSlashMenuData"
import { attachmentMarkdownRef, extractSlashQuery, replaceSlashToken, type SlashItem, type SlashTab } from "@/lib/slashMenu"
import { UserAvatar } from "@/components/avatars/UserAvatar"
import { AgentAvatar } from "@/components/gent/AgentPresence"
import { MosaicSpinner } from "@/components/gent/MosaicSpinner"
import { ComposerEditor, type ComposerEditorHandle } from "./ComposerEditor"
import { ComposerToolbar } from "./ComposerToolbar"
import { ComposerQuotePreview, draftQuoteFromMessage } from "./MessageQuoteBar"
import { FailedAttachmentStrip } from "./FailedAttachmentStrip"
import type { MarkdownTextChange } from "@/components/ui/markdown-editor"
import {
  extractComposerMentions,
  hasComposerMention,
  mapBoundMentions,
  shiftBoundMentions,
  type BoundMention,
} from "./mentionParser"
import { SlashMenuContent, buildVisibleSlashLayout, handleSlashKeyDown } from "./SlashMenu"
import type { DirectoryEntry, Directory } from "./directory"

export interface ComposerAttachment {
  id: string
  name: string
  size?: number
  contentType?: string
}

export interface ComposerProps {
  directory: Directory
  presence: Map<string, { state: PresenceState }>
  sending: boolean
  failure: string | null
  /** Runs in flight or queued for this topic; with empty input the primary action becomes stop. */
  activeRuns?: number
  onStop?: () => void
  /** Attachments not yet sent: uploading placeholders, ready and failed all listed in the composer card. */
  attachments: readonly DraftAttachment[]
  onUpload: (files: FileList | File[]) => Promise<void>
  onRetryAttachment?: (id: string) => void | Promise<void>
  onRemoveAttachment: (id: string) => void
  /** Open an attachment in the composer (preview only, does not send). */
  onPreviewAttachment?: (attachment: MessageAttachment) => void
  /** Local draft key: restores the body after switching away, refreshing or a failed send. */
  draftId?: string
  /** Scope isolating local drafts by user and workspace. */
  draftScope?: DraftScope
  /** Restore the attachments referenced by the draft into the composer (server files; only id and name needed). */
  onRestoreAttachments?: (items: DraftAttachment[]) => void
  /** Add an already-uploaded server file (e.g. a topic resource chosen from `/`) into the composer draft. */
  onAttachExisting?: (item: DraftAttachment) => void
  /** Workspace client config for lazily loading slash menu skills, MCP servers, files, and repositories. */
  config?: ClientConfig
  /** Current topic id for lazily loading shared topic files in the slash menu. */
  topicId?: string
  /** Preloaded topic resources; when provided, the slash menu reuses them without refetching. */
  topicResources?: readonly TopicResource[]
  /** Returns true when sent; false leaves the body and attachments in place. */
  onSend: (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode, replyToMessageId?: string) => void | Promise<boolean>
  /** Reports whether sending with the given mentions targets an active non-appendable run that can be interrupted. */
  canInterrupt?: (mentions: string[]) => boolean
  /** Restores withdrawn text into the composer when it is currently empty. */
  restoreDraftRequest?: { text: string; seq: number; draftKey?: string } | null
  onOpenSubtopic: () => void
  /** Compact mode for tiled topic cards: tighter shell padding and smaller minimum editor height. */
  compact?: boolean
  autoFocus?: boolean
  /** Insert `@` and open the mention popover immediately on mount. */
  autoMention?: boolean
  /** Pre-insert `@name ` and focus when targeting a specific participant directly from a card. */
  mentionRequest?: { name: string; seq: number } | null
  /** Invoked after a message sends and the editor clears. */
  onSubmitted?: () => void
  /** Custom placeholder override (used by Bot home topics where direct messages wake without `@`). */
  placeholder?: string
  /** Omit the keyboard-shortcut suffix from the placeholder in narrow docked panes. */
  hideShortcutHint?: boolean
}

/**
 * Composer.
 *
 * The whole block is one `InputGroup`: body, attachments, toolbar and send button
 * share a single card, and the focus ring appears only on the outer frame.
 * Mod-Enter sends, Enter adds a newline; typing `@` opens the topic's participant
 * list and inserts a server-known name, resolved to an id on submit.
 * Screenshots or files can be pasted directly into the composer, using the same
 * upload path as the paperclip picker. A failed send keeps the text and attachments.
 * The body is saved to a local draft as you type (`draftId` scopes it per topic),
 * so switching away or refreshing does not lose it; it clears only on a real send.
 * The top-right control expands the card locally: one-line height by default,
 * extra room for long text without leaving the conversation.
 * The composer has no separate background and shares the conversation canvas with
 * messages, so the card floats like a message card; the top gap separates it from
 * the canvas edge and keeps the rounded corners from being clipped at the bottom.
 *
 * While an agent is running with empty input, the send button becomes a stop button
 * in place: one primary action per position, and send returns as soon as there is
 * content (messages still queue), so interrupting needs no clearing.
 */
export function Composer({
  directory,
  presence,
  sending,
  failure,
  activeRuns = 0,
  onStop,
  attachments,
  onUpload,
  onRetryAttachment,
  onRemoveAttachment,
  onPreviewAttachment,
  draftId,
  draftScope,
  onRestoreAttachments,
  onAttachExisting,
  config,
  topicId,
  topicResources,
  onSend,
  canInterrupt,
  restoreDraftRequest = null,
  onOpenSubtopic,
  compact = false,
  autoFocus = false,
  autoMention = false,
  mentionRequest = null,
  onSubmitted,
  placeholder,
  hideShortcutHint = false,
}: ComposerProps) {
  const { t } = useI18n()
  const session = useOptionalSession()
  const isMobile = useIsMobile()
  const effectiveDraftScope = useMemo<DraftScope>(
    () => ({
      userId: draftScope?.userId ?? session?.user?.id,
      workspaceId: draftScope?.workspaceId ?? config?.workspaceId ?? session?.workspace?.id,
    }),
    [draftScope?.userId, draftScope?.workspaceId, session?.user?.id, config?.workspaceId, session?.workspace?.id],
  )
  const draftKey = draftId ? scopedDraftKey(draftId, effectiveDraftScope) : "__inline__"
  const draftKeyRef = useRef(draftKey)
  draftKeyRef.current = draftKey
  const [syncedDraftKey, setSyncedDraftKey] = useState(draftKey)
  const [value, setValue] = useState(() => (draftId ? readDraft(draftId, effectiveDraftScope) : ""))
  const valueRef = useRef(value)
  const [quote, setQuote] = useState<DraftQuote | null>(() => (draftId ? readDraftQuote(draftId, effectiveDraftScope) : null))
  const [quoteVerifyState, setQuoteVerifyState] = useState<"idle" | "verifying" | "error">("idle")
  const [quoteRetrySeq, setQuoteRetrySeq] = useState(0)
  const [tall, setTall] = useState(false)
  const [mentionOpen, setMentionOpen] = useState(false)
  const [mentionQuery, setMentionQuery] = useState("")
  const [activeIndex, setActiveIndex] = useState(0)
  const [boundMentions, setBoundMentions] = useState<BoundMention[]>([])
  const boundMentionsRef = useRef<BoundMention[]>([])
  const [slashOpen, setSlashOpen] = useState(false)
  const [slashQuery, setSlashQuery] = useState("")
  const [slashTab, setSlashTab] = useState<SlashTab>("all")
  const [slashActiveIndex, setSlashActiveIndex] = useState(0)
  const editorRef = useRef<ComposerEditorHandle | null>(null)
  const fileRef = useRef<HTMLInputElement | null>(null)
  const blurTimerRef = useRef<number | null>(null)
  const popoverInteractingRef = useRef(false)
  const quoteRef = useRef<DraftQuote | null>(quote)
  quoteRef.current = quote
  const quoteVersionRef = useRef(0)
  const directoryRef = useRef(directory)
  directoryRef.current = directory

  const applyQuote = useCallback((next: DraftQuote | null, bumpVersion = true) => {
    if (bumpVersion) quoteVersionRef.current += 1
    quoteRef.current = next
    setQuote(next)
    if (!next || next.verified) setQuoteVerifyState("idle")
  }, [])

  const clearBlurTimer = useCallback(() => {
    if (blurTimerRef.current !== null) {
      window.clearTimeout(blurTimerRef.current)
      blurTimerRef.current = null
    }
  }, [])

  const beginPopoverInteraction = useCallback(() => {
    popoverInteractingRef.current = true
    clearBlurTimer()
  }, [clearBlurTimer])

  const endPopoverInteraction = useCallback(() => {
    popoverInteractingRef.current = false
  }, [])

  const mentionPress = useTouchSafeMenuPress({
    onInteractStart: beginPopoverInteraction,
    onInteractEnd: endPopoverInteraction,
    onKeepOpen: clearBlurTimer,
  })

  useEffect(() => clearBlurTimer, [clearBlurTimer])

  const switchingDraft = draftKey !== syncedDraftKey
  const activeValue = switchingDraft ? (draftId ? readDraft(draftId, effectiveDraftScope) : "") : value
  const activeQuote = switchingDraft ? (draftId ? readDraftQuote(draftId, effectiveDraftScope) : null) : quote
  const activeBoundMentions = switchingDraft ? [] : boundMentions
  const baseAttachments = switchingDraft ? draftAttachmentsOf(activeValue) : attachments
  const effectiveAttachments = useMemo(
    () => reconcileComposerAttachments(activeValue, baseAttachments),
    [activeValue, baseAttachments],
  )

  const clearQuote = useCallback(() => {
    applyQuote(null)
    if (draftId) writeDraftQuote(draftId, null, effectiveDraftScope)
  }, [applyQuote, draftId, effectiveDraftScope])

  // Map explicit mention bindings against exact CodeMirror change ranges before React state updates.
  const handleDocChange = useCallback((next: string, changes: readonly MarkdownTextChange[]) => {
    const prev = valueRef.current
    if (prev === next) return
    const mapped = mapBoundMentions(boundMentionsRef.current, changes, next)
    boundMentionsRef.current = mapped
    setBoundMentions(mapped)
    valueRef.current = next
  }, [])

  // Save as you type: fall back to text diff only for programmatic changes outside CodeMirror edits.
  const change = useCallback(
    (next: string) => {
      const prev = valueRef.current
      if (prev !== next) {
        const mapped = shiftBoundMentions(boundMentionsRef.current, prev, next)
        boundMentionsRef.current = mapped
        setBoundMentions(mapped)
        valueRef.current = next
      }
      setValue(next)
      if (draftId) writeDraft(draftId, next, effectiveDraftScope)
    },
    [draftId, effectiveDraftScope],
  )

  // Restore the local body, attachments, and pending quote locator when switching to this draft key or scope.
  useEffect(() => {
    setSyncedDraftKey(draftKey)
    if (!draftId) {
      applyQuote(null)
      return
    }
    const body = readDraft(draftId, effectiveDraftScope)
    valueRef.current = body
    boundMentionsRef.current = []
    setValue(body)
    setBoundMentions([])
    applyQuote(readDraftQuote(draftId, effectiveDraftScope))
    onRestoreAttachments?.(draftAttachmentsOf(body))
  }, [draftKey, applyQuote])

  // Revalidate persisted quote locators against the server before showing any preview text or allowing send.
  const quoteIdToVerify = activeQuote && !activeQuote.verified ? activeQuote.messageId : null
  useEffect(() => {
    if (!draftId || !quoteIdToVerify) {
      setQuoteVerifyState("idle")
      return
    }
    if (!topicId || !config?.token || !config?.workspaceId) {
      setQuoteVerifyState("error")
      return
    }
    const targetDraftKey = draftKey
    const controller = new AbortController()
    setQuoteVerifyState("verifying")
    void getMessage(config, topicId, quoteIdToVerify, controller.signal)
      .then((msg) => {
        if (controller.signal.aborted || draftKeyRef.current !== targetDraftKey || quoteRef.current?.messageId !== quoteIdToVerify) return
        if (msg.withdrawn_at) {
          clearQuote()
          return
        }
        const authorName = directoryRef.current.get(msg.author_kind, msg.author_id).name
        const hydrated = draftQuoteFromMessage(msg, authorName)
        writeDraftQuote(draftId, hydrated, effectiveDraftScope)
        applyQuote(hydrated, false)
      })
      .catch((error) => {
        if (controller.signal.aborted || draftKeyRef.current !== targetDraftKey || quoteRef.current?.messageId !== quoteIdToVerify) return
        if (
          error instanceof ApiFailure &&
          (error.code === "not_found" || error.code === "forbidden" || error.code === "workspace_scope_mismatch")
        ) {
          clearQuote()
          return
        }
        setQuoteVerifyState("error")
      })
    return () => controller.abort()
  }, [draftKey, draftId, effectiveDraftScope, quoteIdToVerify, quoteRetrySeq, topicId, config?.baseUrl, config?.workspaceId, config?.token, applyQuote, clearQuote])

  // Receive source-attributed review citations and structured message quotes without overwriting input.
  useEffect(() => {
    if (!draftId) return
    const unsubSnippet = subscribeDraftSnippet(draftId, (snippet) => {
      const current = editorRef.current?.getMarkdown() ?? readDraft(draftId, effectiveDraftScope)
      const next = mergeDraftSnippet(current, snippet)
      if (next === current) return
      // Map bound mentions across exact prefix/suffix insertions so simultaneous quote + mention prepend keeps bindings intact.
      const trimmed = current.trimEnd()
      const snippetText = snippet.text.trimEnd()
      const mentionPrefix = snippet.mentionName && !hasComposerMention(current, snippet.mentionName) ? `@${snippet.mentionName} ` : ""
      if (trimmed) {
        const ranges: MarkdownTextChange[] = []
        if (mentionPrefix) ranges.push({ fromA: 0, toA: 0, fromB: 0, toB: mentionPrefix.length })
        const suffixFromB = mentionPrefix.length + trimmed.length
        const suffixInsert = `\n\n${snippetText}\n`
        ranges.push({ fromA: trimmed.length, toA: current.length, fromB: suffixFromB, toB: suffixFromB + suffixInsert.length })
        const mapped = mapBoundMentions(boundMentionsRef.current, ranges, next)
        boundMentionsRef.current = mapped
        setBoundMentions(mapped)
        valueRef.current = next
      }
      editorRef.current?.setMarkdown(next, next.length)
      change(next)
      editorRef.current?.focus()
    }, effectiveDraftScope)
    const unsubQuote = subscribeDraftQuote(draftId, (nextQuote) => {
      applyQuote(nextQuote)
      if (nextQuote) editorRef.current?.focus()
    }, effectiveDraftScope)
    const unsubFocus = subscribeDraftFocus(draftId, () => {
      editorRef.current?.focus()
    }, effectiveDraftScope)
    return () => {
      unsubSnippet()
      unsubQuote()
      unsubFocus()
    }
  }, [draftId, effectiveDraftScope, change, applyQuote])

  const autoMentionAppliedRef = useRef(false)
  useEffect(() => {
    if (!autoMention || autoMentionAppliedRef.current) return
    autoMentionAppliedRef.current = true
    editorRef.current?.focus()
    editorRef.current?.insertText("@")
    setMentionQuery("")
    setMentionOpen(true)
  }, [autoMention])

  const lastMentionSeqRef = useRef<number>(0)
  useEffect(() => {
    if (!mentionRequest || mentionRequest.seq === lastMentionSeqRef.current) return
    lastMentionSeqRef.current = mentionRequest.seq
    const token = `@${mentionRequest.name} `
    const current = editorRef.current?.getMarkdown() ?? ""
    if (!hasComposerMention(current, mentionRequest.name, directory.participants)) {
      const next = current.trim().length === 0 ? token : `${current}${current.endsWith(" ") ? "" : " "}${token}`
      editorRef.current?.setMarkdown(next, next.length)
      change(next)
    }
    editorRef.current?.focus()
  }, [mentionRequest, change])

  const lastRestoreTokenRef = useRef<string | null>(null)
  useEffect(() => {
    if (!restoreDraftRequest) return
    if (restoreDraftRequest.draftKey && restoreDraftRequest.draftKey !== draftKey) return
    const token = `${restoreDraftRequest.draftKey ?? draftKey}:${restoreDraftRequest.seq}`
    if (token === lastRestoreTokenRef.current) return
    lastRestoreTokenRef.current = token
    const current = (editorRef.current?.getMarkdown() ?? "").trim()
    if (current.length > 0 || !restoreDraftRequest.text.trim()) return
    editorRef.current?.setMarkdown(restoreDraftRequest.text, restoreDraftRequest.text.length)
    change(restoreDraftRequest.text)
    editorRef.current?.focus()
  }, [restoreDraftRequest, draftKey, change])

  const candidates = useMemo(() => {
    const query = mentionQuery.trim().toLowerCase()
    return directory.participants.filter((entry) => (query ? entry.name.toLowerCase().includes(query) : true))
  }, [directory.participants, mentionQuery])

  const participatingAgents = useMemo(
    () =>
      directory.participants
        .map((entry) => entry.agent)
        .filter((agent): agent is Agent => Boolean(agent)),
    [directory.participants],
  )

  const slashData = useSlashMenuData({
    config,
    enabled: slashOpen,
    agents: participatingAgents,
    topicId,
    topicResources,
    canUpload: true,
    canOpenSubtopic: true,
  })

  const slashLayout = useMemo(
    () => buildVisibleSlashLayout(slashData.items, slashQuery, slashTab),
    [slashData.items, slashQuery, slashTab],
  )

  useEffect(() => {
    setActiveIndex(0)
  }, [mentionQuery, mentionOpen])

  useEffect(() => {
    setSlashActiveIndex(0)
  }, [slashQuery, slashTab, slashOpen])

  useEffect(() => {
    if (!slashOpen) setSlashTab("all")
  }, [slashOpen])


  const mentionsInText = useMemo(
    () => extractComposerMentions(activeValue, directory.participants, activeBoundMentions),
    [directory.participants, activeValue, activeBoundMentions],
  )

  // Attachments without text are allowed: the references in the body are content.
  // Block submission while any tracked or body-embedded attachment is uploading, failed, or expired,
  // or while a restored quote locator is still verifying or failed verification.
  const uploading = effectiveAttachments.some((item) => item.status === "uploading")
  const hasFailedAttachments = effectiveAttachments.some((item) => item.status === "failed")
  const quoteBlockingSend = Boolean(activeQuote && !activeQuote.verified)
  const canSend =
    (activeValue.trim().length > 0 || effectiveAttachments.length > 0) &&
    !uploading &&
    !hasFailedAttachments &&
    !sending &&
    !quoteBlockingSend
  const showInterrupt = canSend && Boolean(canInterrupt?.(mentionsInText))

  const handleRemoveAttachment = useCallback(
    (id: string) => {
      onRemoveAttachment(id)
      const current = editorRef.current?.getMarkdown() ?? valueRef.current
      const cleaned = stripAttachmentRef(current, id)
      if (cleaned !== current) {
        editorRef.current?.setMarkdown(cleaned)
        change(cleaned)
      }
    },
    [onRemoveAttachment, change],
  )

  const submit = async (deliveryMode?: MessageDeliveryMode) => {
    if (!canSend) return
    // The body is already Markdown with references (attachments in place); finalize any just-completed upload IDs.
    const targetDraftKey = draftKeyRef.current
    const rawBody = editorRef.current?.getMarkdown() ?? activeValue
    const body = resolveUploadedAttachmentRefs(rawBody, effectiveAttachments)
    if (hasLocalDraftAttachment(body)) return
    const mentions = extractComposerMentions(body, directory.participants, boundMentionsRef.current)
    const replyToId = quoteRef.current?.verified ? quoteRef.current.messageId : undefined
    const sentQuoteVersion = quoteVersionRef.current
    const result = replyToId
      ? onSend(body, mentions, deliveryMode, replyToId)
      : deliveryMode
        ? onSend(body, mentions, deliveryMode)
        : onSend(body, mentions)
    // Keep everything on a failed send so a retry uses the same content.
    if (result && (await result) === false) return
    if (draftKeyRef.current !== targetDraftKey) return
    // Text typed while awaiting the receipt must not be cleared with it.
    const currentBody = editorRef.current?.getMarkdown() ?? ""
    const textUnchanged = currentBody === rawBody || currentBody === body
    const quoteUnchanged =
      Boolean(replyToId) &&
      quoteRef.current?.messageId === replyToId &&
      quoteVersionRef.current === sentQuoteVersion
    if (quoteUnchanged && textUnchanged) clearQuote()
    if (!textUnchanged) return
    editorRef.current?.clear()
    valueRef.current = ""
    boundMentionsRef.current = []
    setValue("")
    setBoundMentions([])
    setMentionOpen(false)
    setMentionQuery("")
    setSlashOpen(false)
    setSlashQuery("")
    setSlashTab("all")
    setTall(false)
    onSubmitted?.()
  }

  // With a run active and a stop handler, empty input shows only stop: IME composition
  // is not content, and the button must not vanish mid-typing.
  // Stop stays clickable: if the executor stalls, a second click finalizes the abort
  // instead of leaving the UI stuck mid-abort.
  const showStop = Boolean(onStop) && activeRuns > 0 && activeValue.trim().length === 0 && effectiveAttachments.length === 0
  const stopLabel = activeRuns > 1 ? t("chat.stopAll") : t("chat.stop")

  const insertMention = (entry: DirectoryEntry) => {
    const editor = editorRef.current
    const beforeCaret = editor?.textBeforeCaret() ?? ""
    const before = beforeCaret.replace(/@[\p{L}\p{N}_.-]*$/u, "")
    const full = editor?.getMarkdown() ?? valueRef.current
    const tail = full.slice(beforeCaret.length)
    const token = `@${entry.name}`
    const inserted = `${token} `
    const nextText = `${before}${inserted}${tail}`
    const start = before.length
    const shifted = mapBoundMentions(
      boundMentionsRef.current,
      [{ fromA: start, toA: beforeCaret.length, fromB: start, toB: start + inserted.length }],
      nextText,
    )
    const nextBound = [...shifted, { start, length: token.length, id: entry.id, name: entry.name }]
    boundMentionsRef.current = nextBound
    setBoundMentions(nextBound)
    valueRef.current = nextText
    setMentionOpen(false)
    setMentionQuery("")
    editor?.setMarkdown(nextText, start + inserted.length)
    editor?.focus()
  }

  const selectSlashItem = (item: SlashItem) => {
    const editor = editorRef.current
    const before = editor?.textBeforeCaret() ?? ""
    const tail = (editor?.getMarkdown() ?? "").slice(before.length)

    setSlashOpen(false)
    setSlashQuery("")
    setSlashTab("all")

    if (item.action?.kind === "upload") {
      const next = replaceSlashToken(before, tail, "")
      editor?.setMarkdown(next.value, next.caret)
      fileRef.current?.click()
      return
    }

    if (item.action?.kind === "subtopic") {
      const next = replaceSlashToken(before, tail, "")
      editor?.setMarkdown(next.value, next.caret)
      onOpenSubtopic()
      return
    }

    if (item.action?.kind === "attach") {
      const replacement = item.insertText ?? attachmentMarkdownRef(item.action.attachment)
      const next = replaceSlashToken(before, tail, replacement)
      editor?.setMarkdown(next.value, next.caret)
      onAttachExisting?.({ ...item.action.attachment, status: "ready" })
      editor?.focus()
      return
    }

    if (item.insertText !== undefined) {
      const next = replaceSlashToken(before, tail, item.insertText)
      editor?.setMarkdown(next.value, next.caret)
      editor?.focus()
    }
  }

  const openSlashFromToolbar = () => {
    const editor = editorRef.current
    if (!editor) return
    clearBlurTimer()
    const before = editor.textBeforeCaret()
    const active = extractSlashQuery(before)
    if (active === null) {
      const needsSpace = before.length > 0 && /[A-Za-z0-9_./:\\~-]/.test(before[before.length - 1]!)
      editor.insertText(needsSpace ? " /" : "/")
      setSlashQuery("")
    } else {
      editor.focus()
      setSlashQuery(active)
    }
    setMentionOpen(false)
    setMentionQuery("")
    setSlashTab("all")
    setSlashOpen(true)
  }

  const activePopup: "mention" | "slash" | null = mentionOpen ? "mention" : slashOpen ? "slash" : null

  useEffect(() => {
    if (activePopup === null) {
      popoverInteractingRef.current = false
    }
  }, [activePopup])

  return (
    <div
      className={cn(
        "composer-shell bg-surface",
        compact
          ? "px-2.5 pb-2.5 pt-1"
          : "px-4 pb-[calc(1rem+var(--safe-bottom))] pt-1 desk:px-6 desk:pb-5",
      )}
      onBlur={(event) => {
        if (!tall) return
        const next = event.relatedTarget as Element | null
        if (next && (event.currentTarget.contains(next) || next.closest("[data-radix-popper-content-wrapper], [role='listbox']"))) {
          return
        }
        if (value.trim().length === 0 && attachments.length === 0) setTall(false)
      }}
    >
      <Popover
        open={activePopup !== null}
        onOpenChange={(open) => {
          if (!open) {
            setMentionOpen(false)
            setSlashOpen(false)
          }
        }}
      >
        <PopoverAnchor asChild>
          <InputGroup
            className={cn(
              "composer-card mx-auto flex-col items-stretch gap-0 border-line-2 hover:border-ink-4/50 focus-within:border-ink-4/75 focus-within:bg-surface",
              compact
                ? "w-full rounded-[15px] bg-surface-2/75"
                : "max-w-[780px] rounded-[22px] bg-surface-2/60",
            )}
          >
            {compact ? null : (
              <button
                type="button"
                className={cn(
                  "absolute end-2.5 top-2.5 z-10 hidden size-7 place-items-center rounded-full desk:grid",
                  "text-ink-4 opacity-50 transition-[opacity,color,background-color] duration-150",
                  "hover:bg-surface-3 hover:text-ink-2 hover:opacity-100 focus-visible:text-ink-2 focus-visible:opacity-100 focus-visible:outline-none",
                )}
                aria-pressed={tall}
                aria-label={t(tall ? "chat.composer.collapse" : "chat.composer.expand")}
                title={t(tall ? "chat.composer.collapse" : "chat.composer.expand")}
                onClick={() => setTall((current) => !current)}
              >
                {tall ? (
                  <Minimize2 className="h-3.5 w-3.5" aria-hidden="true" />
                ) : (
                  <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                )}
              </button>
            )}

            {activeQuote ? (
              <ComposerQuotePreview
                quote={activeQuote}
                onClear={clearQuote}
                compact={compact}
                verifying={quoteVerifyState === "verifying"}
                verifyFailed={quoteVerifyState === "error"}
                onRetryVerify={() => setQuoteRetrySeq((n) => n + 1)}
              />
            ) : null}

            <ComposerEditor
              key={draftKey}
              ref={editorRef}
              defaultValue={activeValue}
              autoFocus={autoFocus}
              onChange={change}
              onDocChange={handleDocChange}
              onMention={(query) => {
                if (query !== null) clearBlurTimer()
                setMentionQuery(query ?? "")
                setMentionOpen(query !== null)
                if (query !== null) setSlashOpen(false)
              }}
              onSlash={(query) => {
                if (query !== null) clearBlurTimer()
                setSlashQuery(query ?? "")
                setSlashOpen(query !== null)
                if (query !== null) setMentionOpen(false)
              }}
              onSubmit={submit}
              onPasteFiles={(files) => void onUpload(files)}
              attachments={effectiveAttachments}
              onRemoveAttachment={handleRemoveAttachment}
              onOpenAttachment={(id) => {
                const item = effectiveAttachments.find((entry) => entry.id === id)
                if (!item?.previewUrl) return
                onPreviewAttachment?.({
                  file_id: item.id,
                  name: item.name,
                  content_type: item.contentType,
                  size_bytes: item.size,
                  status: "attached",
                })
              }}
              ariaLabel={placeholder ?? t("chat.composerPlaceholder")}
              placeholder={
                placeholder
                  ? isMobile || compact || hideShortcutHint
                    ? placeholder
                    : `${placeholder} · ${t("chat.composerPlaceholderKeys")}`
                  : compact
                    ? t("topics.cards.replyPlaceholder")
                    : isMobile || hideShortcutHint
                      ? t("chat.composerPlaceholder")
                      : `${t("chat.composerPlaceholder")} · ${t("chat.composerPlaceholderKeys")}`
              }
              className={cn(
                "leading-relaxed transition-[min-height] duration-200 ease-ease",
                compact
                  ? "min-h-[38px] pe-3 ps-3.5 pb-1 pt-2 text-[16px] desk:text-[13.5px]"
                  : cn("ps-4 pt-3 pb-2 text-[16px] desk:text-[14.5px]", tall ? "min-h-[180px] pe-3.5 desk:pe-11" : "min-h-[60px] pe-3.5 desk:pe-11"),
              )}
              maxHeight={compact ? "136px" : tall ? "46dvh" : "220px"}
              onKeyDownCapture={(event) => {
                // Ignore IME composition keys so confirming CJK input never triggers mention/slash selection.
                if (isImeComposing(event)) return;
                // While the mention or slash panel is open, arrows and Enter belong to it, not the body.
                if (mentionOpen) {
                  if (event.key === "Escape") {
                    event.preventDefault();
                    event.stopPropagation();
                    setMentionOpen(false);
                    return;
                  }
                  if (candidates.length === 0) return;
                  if (event.key === "ArrowDown") {
                    event.preventDefault();
                    event.stopPropagation();
                    setActiveIndex((index) => (index + 1) % candidates.length);
                  } else if (event.key === "ArrowUp") {
                    event.preventDefault();
                    event.stopPropagation();
                    setActiveIndex((index) => (index - 1 + candidates.length) % candidates.length);
                  } else if (event.key === "Enter" && !event.shiftKey) {
                    event.preventDefault();
                    event.stopPropagation();
                    const entry = candidates[activeIndex];
                    if (entry) insertMention(entry);
                  }
                  return;
                }
                handleSlashKeyDown(event, {
                  open: slashOpen,
                  items: slashLayout.flatItems,
                  activeIndex: slashActiveIndex,
                  setActiveIndex: setSlashActiveIndex,
                  onSelect: selectSlashItem,
                  onClose: () => setSlashOpen(false),
                });
              }}
              onBlur={() => {
                if (popoverInteractingRef.current) return
                clearBlurTimer()
                blurTimerRef.current = window.setTimeout(() => {
                  blurTimerRef.current = null
                  if (popoverInteractingRef.current) return
                  if (document.activeElement?.closest("[data-radix-popper-content-wrapper], [role='listbox']")) return
                  setMentionOpen(false)
                  setSlashOpen(false)
                }, 120)
              }}
            />

            <FailedAttachmentStrip
              attachments={effectiveAttachments}
              onRetry={onRetryAttachment}
              onReselect={(id) => {
                handleRemoveAttachment(id)
                fileRef.current?.click()
              }}
              onRemove={handleRemoveAttachment}
            />

            <InputGroupAddon align="block-end" className="flex-wrap justify-start gap-0.5 px-2.5 pb-2.5 pt-0.5">
              <input
                ref={fileRef}
                type="file"
                multiple
                className="sr-only"
                onChange={(event) => {
                  if (event.target.files && event.target.files.length > 0) void onUpload(event.target.files)
                  event.target.value = ""
                }}
              />
              <Button
                size="icon-sm"
                variant="ghost"
                className="size-8 rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.attach")}
                aria-label={t("chat.attach")}
                onClick={() => fileRef.current?.click()}
              >
                <Paperclip className="ic" aria-hidden="true" />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                className="size-8 rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.mention")}
                aria-label={t("chat.mention")}
                onClick={() => {
                  editorRef.current?.insertText("@")
                  setSlashOpen(false)
                  setMentionQuery("")
                  setMentionOpen(true)
                }}
              >
                <AtSign className="ic" aria-hidden="true" />
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                className="size-8 rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.slash")}
                aria-label={t("chat.slash")}
                onClick={openSlashFromToolbar}
              >
                <SquareSlash className="ic" aria-hidden="true" />
              </Button>
              <Popover>
                <PopoverTrigger asChild>
                  <Button
                    size="icon-sm"
                    variant="ghost"
                    className="size-8 rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                    title={t("richText.format")}
                    aria-label={t("richText.format")}
                  >
                    <Text className="ic" aria-hidden="true" />
                  </Button>
                </PopoverTrigger>
                <PopoverContent side="top" align="start" className="w-auto max-w-[calc(100vw-24px)] p-1" onOpenAutoFocus={(event) => event.preventDefault()}>
                  <ComposerToolbar
                    onAction={(action) => {
                      const editor = editorRef.current
                      if (!editor) return
                      const { start, end } = editor.selection()
                      const edit = applyRichTextAction(editor.getMarkdown(), { start, end }, action)
                      editor.setMarkdown(edit.value, edit.end)
                    }}
                  />
                </PopoverContent>
              </Popover>
              <Button
                size="icon-sm"
                variant="ghost"
                className="size-8 rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.subtopic")}
                aria-label={t("chat.subtopic")}
                onClick={onOpenSubtopic}
              >
                <CornerDownRight className="ic" aria-hidden="true" />
              </Button>
              <div className="ms-auto flex items-center gap-2">
                {compact && canSend && !sending && !showInterrupt ? (
                  <kbd className="hidden border-0 bg-transparent p-0 text-[10.5px] text-ink-4 opacity-75 desk:inline" aria-hidden="true">
                    ⌘↵
                  </kbd>
                ) : null}
                {showInterrupt ? (
                  <Button
                    type="button"
                    size={compact ? "icon" : "sm"}
                    variant="ghost"
                    aria-label={t("chat.sendInterrupt")}
                    title={t("chat.sendInterrupt")}
                    disabled={!canSend}
                    onClick={() => void submit("interrupt")}
                    className={cn(
                      "rounded-full border border-line-2 bg-surface text-ink-2 shadow-none",
                      "transition-[transform,color,background-color] duration-150 ease-ease",
                      "hover:bg-surface-3 hover:text-ink active:scale-95",
                      compact ? "size-8" : "h-8 gap-1 px-2.5 text-tiny font-medium",
                    )}
                  >
                    <Zap className="size-3.5 text-amber" aria-hidden="true" />
                    {compact ? null : <span>{t("chat.sendInterrupt")}</span>}
                  </Button>
                ) : null}
                {showStop ? (
                  <Button
                    size="icon"
                    variant="destructive"
                    aria-label={stopLabel}
                    title={stopLabel}
                    onClick={() => onStop?.()}
                    className={cn(
                      "size-8 rounded-full border-0 bg-terra-solid text-white shadow-none",
                      "transition-[transform,background-color] duration-150 ease-ease",
                      "hover:bg-terra-solid-hover active:scale-95",
                      "disabled:bg-surface-3 disabled:text-ink-4",
                    )}
                  >
                    <Square className="size-3 fill-current stroke-none" aria-hidden="true" />
                  </Button>
                ) : (
                  <Button
                    size="icon"
                    variant="primary"
                    aria-label={showInterrupt ? t("chat.sendQueued") : t("chat.send")}
                    title={showInterrupt ? t("chat.sendQueued") : t("chat.send")}
                    disabled={!canSend}
                    onClick={() => void submit()}
                    className={cn(
                      "size-8 rounded-full border-0 bg-brand-solid text-on-brand shadow-none",
                      "transition-[transform,background-color] duration-150 ease-ease",
                      "hover:bg-brand-solid-hover active:scale-95",
                      "disabled:bg-surface-3 disabled:text-ink-4",
                    )}
                  >
                    {sending ? (
                      <MosaicSpinner size={12} />
                    ) : (
                      <ArrowUp className="size-4 stroke-[2.2]" aria-hidden="true" />
                    )}
                  </Button>
                )}
              </div>
            </InputGroupAddon>
          </InputGroup>
        </PopoverAnchor>
        {activePopup === "mention" ? (
          <PopoverContent
            side="top"
            align="start"
            sideOffset={8}
            className="w-[min(320px,calc(100vw-24px))] p-1.5"
            onOpenAutoFocus={(event) => event.preventDefault()}
            aria-label={t("chat.mention")}
            {...mentionPress.containerProps}
          >
            <div className="px-2 py-1.5 text-tiny text-ink-4">{t("chat.mention")}</div>
            {candidates.length === 0 ? (
              <div className="px-2 py-1.5 text-mini text-ink-3">{t("topics.filter.emptyTitle")}</div>
            ) : null}
            <div role="listbox" aria-label={t("chat.mention")} className="max-h-[min(260px,40dvh)] overflow-y-auto overscroll-contain">
              {candidates.map((entry, index) => (
                <button
                  key={`${entry.kind}:${entry.id}`}
                  type="button"
                  role="option"
                  aria-selected={index === activeIndex}
                  className={cn(
                    "flex min-h-10 w-full items-center gap-2.5 rounded-[9px] px-2 py-1.5 text-left text-body desk:min-h-0",
                    index === activeIndex ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3",
                  )}
                  {...mentionPress.itemProps(() => insertMention(entry))}
                >
                  {entry.kind === "agent" && entry.who ? (
                    <AgentAvatar who={entry.who} avatar={entry.avatar} directModelTool={entry.directModelTool} size={26} name={entry.name} state={presence.get(entry.id)?.state ?? "idle"} />
                  ) : (
                    <UserAvatar name={entry.name} avatar={entry.avatar} size={26} />
                  )}
                  <div className="min-w-0">
                    <b className="block truncate">{entry.name}</b>
                    <small className="block text-tiny text-ink-3">
                      {entry.kind === "agent"
                        ? `Agent · ${t(`agent.presence.${presence.get(entry.id)?.state ?? "idle"}`)}`
                        : entry.role === "owner"
                          ? t("detail.role.owner")
                          : t("detail.role.member")}
                    </small>
                  </div>
                </button>
              ))}
            </div>
          </PopoverContent>
        ) : activePopup === "slash" ? (
          <SlashMenuContent
            layout={slashLayout}
            tab={slashTab}
            onTabChange={setSlashTab}
            activeIndex={slashActiveIndex}
            onActiveIndexChange={setSlashActiveIndex}
            onSelect={selectSlashItem}
            loading={slashData.loading}
            onInteractStart={beginPopoverInteraction}
            onInteractEnd={endPopoverInteraction}
            onKeepOpen={clearBlurTimer}
          />
        ) : null}
      </Popover>

      {failure ? (
        <div className="mt-1.5 flex items-center gap-1.5 text-tiny text-err" role="alert">
          <span>{failure}</span>
          <Button size="sm" variant="ghost" onClick={() => void submit()} className="h-6 px-1.5">
            {t("common.refresh")}
          </Button>
        </div>
      ) : null}
    </div>
  )
}
