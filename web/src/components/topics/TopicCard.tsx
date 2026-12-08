import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type DragEvent as ReactDragEvent,
  type PointerEvent as ReactPointerEvent,
} from "react";
import {
  Archive,
  ArchiveRestore,
  ArrowUp,
  AtSign,
  CornerDownRight,
  GitBranch,
  Lock,
  Maximize2,
  MoreHorizontal,
  PanelRight,
  Paperclip,
  Pencil,
  Pin,
  PinOff,
  RotateCcw,
  Square,
  Upload,
} from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Composer } from "@/components/topics/Composer";
import { MessageStream } from "@/components/topics/MessageStream";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { EntityLink } from "@/components/ui/entity-link";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useToast } from "@/components/ui/toast";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import { useSpotlight } from "@/hooks/useMotion";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { agentWho } from "@/lib/agentIdentity";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { readDraft } from "@/lib/composerDraft";
import {
  cancelRun,
  cancelTopicResponses,
  isActiveRun,
  postMessage,
  retryRun,
  updateTopic,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { PRESENCE_RULES, type PresenceState } from "@/lib/presence";
import { projectColor } from "@/lib/projectColor";
import {
  CARD_PRESETS,
  matchingCardPreset,
  type TopicCardPreset,
  type TopicCardSize,
  type TopicCardSpan,
} from "@/lib/topicLayout";
import { useFormat } from "@/lib/useFormat";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

const CARD_AGENT_LIMIT = 4;
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);
const PRESET_ORDER: readonly TopicCardPreset[] = ["compact", "standard", "tall", "wide", "focus"];

export type CardResizeEdge = "left" | "right" | "bottom" | "bottom-left" | "bottom-right";

export interface TopicCardProps {
  topic: Topic;
  index: number;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  projectName: (id: string) => string | undefined;
  canManage: boolean;
  highlighted?: boolean;
  arrived?: boolean;
  detailOpen?: boolean;
  /** Render inside an existing Console WidgetShell without outer masonry slot positioning or resize handles. */
  embedded?: boolean;
  /** Compact header/feed density for shorter embedded Console widgets (e.g. 2x2, 3x2). */
  compact?: boolean;
  /** Reserve right padding in the header for WidgetShell hover controls in console zones. */
  reserveWidgetChrome?: boolean | "compact" | "full";
  /** Optional fallback messages shown while live conversation hydration is pending. */
  fallbackMessages?: Message[];
  /** Optional accessible label overrides when hosted inside the Console desktop. */
  statusAriaLabel?: string;
  quickReplyAriaLabel?: string;
  sendAriaLabel?: string;
  /** Optional status mutation handler overriding the default versioned patch. */
  onStatusChange?: (status: TopicStatus) => Promise<void>;
  rect?: { x: number; y: number; width: number; height: number; colSpan: TopicCardSpan };
  canSpanWide?: boolean;
  canResizeLeft?: boolean;
  canResizeRight?: boolean;
  resizing?: boolean;
  onResizePreset?: (topicId: string, size: TopicCardSize) => void;
  onResizeStart?: (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => void;
  onResetSize?: (topicId: string) => void;
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onOpenDetail: (topic: Topic) => void;
  onOpenFocus: (topicId: string) => void;
  onOpenSubtopic: (topicId: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onOpenSubtopicDialog: (topic: Topic) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onTopicUpdated: () => void;
}

/**
 * Self-contained interactive Topic Card rendered in the tiled waterfall layout.
 * Hydrates live messages, presence, runs, and escalations on visibility and supports
 * inline replies, status changes, management actions, and drag/preset resizing.
 */
export const TopicCard = memo(function TopicCard({
  topic: listTopic,
  index,
  config,
  stream,
  currentUserId,
  agents,
  members,
  machines,
  projectName,
  canManage,
  highlighted = false,
  arrived = false,
  detailOpen = false,
  embedded = false,
  compact = false,
  reserveWidgetChrome = false,
  fallbackMessages,
  statusAriaLabel,
  quickReplyAriaLabel,
  sendAriaLabel,
  onStatusChange,
  rect,
  canSpanWide = false,
  canResizeLeft = false,
  canResizeRight = false,
  resizing = false,
  onResizePreset,
  onResizeStart,
  onResetSize,
  onSetPinned,
  onSetArchived,
  onOpenDetail,
  onOpenFocus,
  onOpenSubtopic,
  onOpenRun,
  onOpenSubtopicDialog,
  onPreviewAttachment,
  onDownloadAttachment,
  onTopicUpdated,
}: TopicCardProps) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const { isUnread, markRead } = useUnread();
  const { spotlightStyle, onMouseMove, onMouseLeave } = useSpotlight();

  const slotRef = useRef<HTMLDivElement | null>(null);
  const [hydrated, setHydrated] = useState(
    () => index < 12 || typeof IntersectionObserver === "undefined",
  );

  useEffect(() => {
    if (hydrated) return;
    const node = slotRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setHydrated(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setHydrated(true);
          observer.disconnect();
        }
      },
      { rootMargin: "320px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [hydrated]);

  const conversation = useConversation(config, hydrated ? listTopic.id : null, stream);
  const topic = conversation.topic ?? listTopic;
  const runHistory = useTopicRunHistory(config, hydrated ? topic.id : null, conversation.runs);
  const attachmentDraft = useAttachmentDraft(config);

  const [composerActive, setComposerActive] = useState(() => Boolean(readDraft(listTopic.id)));
  const [autoMention, setAutoMention] = useState(false);
  const [mentionRequest, setMentionRequest] = useState<{ name: string; seq: number } | null>(null);
  const mentionSeqRef = useRef(0);
  const [quickDraft, setQuickDraft] = useState("");
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [cancellingAll, setCancellingAll] = useState(false);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");
  const [busyAction, setBusyAction] = useState(false);
  const [fileDragOver, setFileDragOver] = useState(false);
  const [freshPulse, setFreshPulse] = useState(false);
  const dragDepthRef = useRef(0);
  const seenMsgIdRef = useRef<string | null>(null);
  const freshTimerRef = useRef<number | null>(null);
  const titleCancelled = useRef(false);
  const composerWrapRef = useRef<HTMLDivElement | null>(null);
  const quickFileRef = useRef<HTMLInputElement | null>(null);
  const syncedVersionRef = useRef(0);

  useEffect(() => {
    return () => {
      if (freshTimerRef.current !== null) window.clearTimeout(freshTimerRef.current);
    };
  }, []);

  // Emit a brief arrival glow when a new message from another participant lands in a hydrated card.
  useEffect(() => {
    const latest = conversation.messages[conversation.messages.length - 1];
    if (!latest) return;
    if (seenMsgIdRef.current === null) {
      seenMsgIdRef.current = latest.id;
      return;
    }
    if (seenMsgIdRef.current === latest.id) return;
    seenMsgIdRef.current = latest.id;
    if (latest.author_kind === "user" && latest.author_id === currentUserId) return;
    setFreshPulse(true);
    if (freshTimerRef.current !== null) window.clearTimeout(freshTimerRef.current);
    freshTimerRef.current = window.setTimeout(() => setFreshPulse(false), 1500);
  }, [conversation.messages, currentUserId]);

  // Keep the latest message visible when the inline composer expands and reduces feed height.
  const expandComposer = useCallback(
    (opts: { mention?: boolean; targetName?: string | null } = {}) => {
      const viewport = document.getElementById(`topic-stream-${topic.id}`);
      const nearBottom = viewport
        ? viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight <= 56
        : false;
      setAutoMention(Boolean(opts.mention));
      if (opts.targetName) {
        mentionSeqRef.current += 1;
        setMentionRequest({ name: opts.targetName, seq: mentionSeqRef.current });
      } else {
        setMentionRequest(null);
      }
      setComposerActive(true);
      if (nearBottom && viewport) {
        window.requestAnimationFrame(() => {
          viewport.scrollTop = viewport.scrollHeight;
        });
      }
    },
    [topic.id],
  );

  // Keep hydrated card state synced when mutated from the detail sidebar.
  useEffect(() => {
    if (!hydrated) return;
    const loadedVersion = conversation.topic?.version ?? 0;
    if (listTopic.version > loadedVersion && listTopic.version > syncedVersionRef.current) {
      syncedVersionRef.current = listTopic.version;
      void conversation.actions.sync("delta");
    }
  }, [hydrated, listTopic.version, conversation.topic?.version, conversation.actions]);

  // Collapse the expanded inline composer automatically when focus leaves it empty.
  useEffect(() => {
    if (!composerActive) return;
    const maybeCollapse = (target: EventTarget | null) => {
      if (sending) return;
      const wrap = composerWrapRef.current;
      if (!wrap) return;
      if (target instanceof Node) {
        if (wrap.contains(target)) return;
        if (
          target instanceof Element &&
          target.closest("[data-radix-popper-content-wrapper], [role='listbox'], [role='dialog']")
        ) {
          return;
        }
      }
      if (readDraft(topic.id).trim().length > 0 || attachmentDraft.items.length > 0) return;
      setAutoMention(false);
      setMentionRequest(null);
      setComposerActive(false);
    };
    const onPointerDown = (event: PointerEvent) => maybeCollapse(event.target);
    const onFocusIn = (event: FocusEvent) => maybeCollapse(event.target);
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("focusin", onFocusIn, true);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("focusin", onFocusIn, true);
    };
  }, [composerActive, sending, topic.id, attachmentDraft.items.length]);

  // Reset the file drop overlay if a drag is cancelled or ends outside the card.
  useEffect(() => {
    if (!fileDragOver) return;
    const clearDrag = () => {
      dragDepthRef.current = 0;
      setFileDragOver(false);
    };
    window.addEventListener("dragend", clearDrag);
    window.addEventListener("drop", clearDrag);
    window.addEventListener("blur", clearDrag);
    return () => {
      window.removeEventListener("dragend", clearDrag);
      window.removeEventListener("drop", clearDrag);
      window.removeEventListener("blur", clearDrag);
    };
  }, [fileDragOver]);

  const hasDraggedFiles = (event: ReactDragEvent<HTMLElement>) =>
    Array.from(event.dataTransfer?.types ?? []).includes("Files");

  const handleCardDragEnter = (event: ReactDragEvent<HTMLElement>) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    dragDepthRef.current += 1;
    setFileDragOver(true);
  };

  const handleCardDragOver = (event: ReactDragEvent<HTMLElement>) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
  };

  const handleCardDragLeave = (event: ReactDragEvent<HTMLElement>) => {
    if (!fileDragOver) return;
    event.preventDefault();
    dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
    if (dragDepthRef.current === 0) setFileDragOver(false);
  };

  const handleCardDrop = (event: ReactDragEvent<HTMLElement>) => {
    if (!hasDraggedFiles(event)) return;
    event.preventDefault();
    dragDepthRef.current = 0;
    setFileDragOver(false);
    const files = event.dataTransfer?.files;
    if (files && files.length > 0) {
      acknowledge();
      expandComposer();
      void attachmentDraft.upload(files);
    }
  };

  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo<WorkProgress[]>(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(() => applyWorkStates(conversation.presence, workStates), [conversation.presence, workStates]);

  const activeRuns = useMemo(
    () => conversation.runs.filter((run) => isActiveRun(run.state)),
    [conversation.runs],
  );
  const latestRunByAgent = useMemo(() => {
    const map = new Map<string, string>();
    for (const run of runHistory.runs) {
      if (!map.has(run.agent_id)) map.set(run.agent_id, run.id);
    }
    return map;
  }, [runHistory.runs]);

  const runningSet = useMemo(() => {
    const set = new Set(topic.running_agents ?? []);
    for (const [id, entry] of presence.entries()) {
      if (entry.state === "thinking" || entry.state === "working") set.add(id);
    }
    return set;
  }, [topic.running_agents, presence]);

  const isRunning = runningSet.size > 0 || activeRuns.length > 0;
  const unread = isUnread(topic.id, topic.watermark);
  const pinned = Boolean(topic.pinned_at);
  const archived = Boolean(topic.archived_at);
  const agentParticipants = topic.participants.filter((item) => item.kind === "agent");
  const userParticipants = topic.participants.filter((item) => item.kind === "user");
  const visibleAgents = agentParticipants.slice(0, CARD_AGENT_LIMIT);
  const foldedAgentCount = Math.max(0, agentParticipants.length - visibleAgents.length);
  const liveAgentId = visibleAgents.find((p) => LIVE_PRESENCE.has(presence.get(p.id)?.state ?? "idle"))?.id;
  const projectLabel = topic.project_id ? projectName(topic.project_id) : undefined;
  const progress = topic.subtopic_progress;
  const pendingApprovalCount = useMemo(
    () => conversation.operations.filter((op) => op.state === "requested").length,
    [conversation.operations],
  );
  const currentSize: TopicCardSize | null = rect ? { colSpan: rect.colSpan, height: rect.height } : null;
  const activePreset = currentSize ? matchingCardPreset(currentSize) : null;
  const effectiveMessages =
    conversation.messages.length > 0 ? conversation.messages : (fallbackMessages ?? []);

  const acknowledge = () => {
    if (unread) markRead(topic.id, topic.watermark);
  };

  const patchTopic = async (body: TopicUpdate) => {
    try {
      await updateTopic(config, topic.id, body, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unknown"), tone: "error" });
    }
  };

  const changeStatus = async (status: TopicStatus) => {
    if (topic.status === status) return;
    if (onStatusChange) {
      await onStatusChange(status);
      return;
    }
    await patchTopic({ status });
  };

  const startRename = () => {
    if (!canManage) return;
    titleCancelled.current = false;
    setTitleDraft(topic.title);
    setRenaming(true);
  };

  const commitTitle = async () => {
    if (titleCancelled.current) return;
    titleCancelled.current = true;
    const next = titleDraft.trim();
    setRenaming(false);
    if (!next || next === topic.title) return;
    try {
      await updateTopic(config, topic.id, { title: next }, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "topic.renameFailed"), tone: "error" });
    }
  };

  const sendMessage = async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode) => {
    acknowledge();
    setSending(true);
    setSendError(null);
    try {
      await conversation.actions.send(text, {
        mentions,
        clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
        deliveryMode,
      });
      attachmentDraft.reset();
      if (deliveryMode === "interrupt") {
        void conversation.actions.sync("delta");
      }
      onTopicUpdated();
      return true;
    } catch (error) {
      setSendError(localizeFailure(error instanceof ApiFailure ? error : null, "chat.sendFailed"));
      return false;
    } finally {
      setSending(false);
    }
  };

  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftRequest, setRestoreDraftRequest] = useState<{ text: string; seq: number } | null>(null);
  const withdrawUserMessage = async (message: Message) => {
    if (withdrawingMessageId) return;
    setWithdrawingMessageId(message.id);
    try {
      await conversation.actions.withdraw(message.id);
      if (message.body?.trim()) {
        setComposerActive(true);
        setRestoreDraftRequest((prev) => ({ text: message.body ?? "", seq: (prev?.seq ?? 0) + 1 }));
      }
      onTopicUpdated();
    } catch (error) {
      toast({
        message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.delivery.withdrawFailed"),
      });
      void conversation.actions.sync("delta");
    } finally {
      setWithdrawingMessageId(null);
    }
  };

  const deliveries = useMemo(
    () =>
      deriveMessageDeliveries(
        effectiveMessages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [effectiveMessages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );

  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, conversation.runs, agents, machines, mentions).length > 0,
    [topic, conversation.runs, agents, machines],
  );

  const submitQuickReply = async () => {
    const trimmed = quickDraft.trim();
    if (!trimmed || sending) return;
    acknowledge();
    setSending(true);
    setSendError(null);
    try {
      if (hydrated && conversation.topic) {
        await conversation.actions.send(trimmed, {
          clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
        });
      } else {
        await postMessage(config, topic.id, {
          body_format: "markdown",
          body: trimmed,
          client_message_id: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
        });
      }
      setQuickDraft("");
      onTopicUpdated();
    } catch (error) {
      setSendError(localizeFailure(error instanceof ApiFailure ? error : null, "chat.sendFailed"));
    } finally {
      setSending(false);
    }
  };

  const stopRuns = async (runIds: string[]) => {
    const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
    if (targets.length === 0 || stopPending) return;
    setStopPending(true);
    try {
      const results = await Promise.allSettled(targets.map((id) => cancelRun(config, id)));
      await conversation.actions.sync("delta");
      const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
      if (rejected) {
        toast({
          message: localizeFailure(rejected.reason instanceof ApiFailure ? rejected.reason : null, "chat.stopFailed"),
          tone: "error",
        });
      }
    } finally {
      setStopPending(false);
    }
  };

  const cancelAll = async () => {
    if (cancellingAll) return;
    setCancellingAll(true);
    try {
      await cancelTopicResponses(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({
        message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.cancelAllFailed"),
        tone: "error",
      });
    } finally {
      setCancellingAll(false);
    }
  };

  const retryFailedRun = async (runId: string) => {
    if (retryingRunId) return;
    setRetryingRunId(runId);
    try {
      await retryRun(config, runId);
      await conversation.actions.sync("delta");
    } catch (error) {
      toast({
        message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.runNote.retryFailed"),
        tone: "error",
      });
    } finally {
      setRetryingRunId(null);
    }
  };

  const decide = async (operationId: string, decision: "approved" | "rejected") => {
    const operation = conversation.operations.find((item) => item.id === operationId);
    if (!operation) return;
    setDecidingId(operationId);
    setDecideError(null);
    try {
      await conversation.actions.decide(operation, decision);
      void conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      setDecideError({
        id: operationId,
        message: localizeFailure(error instanceof ApiFailure ? error : null, "elev.decisionFailed"),
      });
      void conversation.actions.refreshOperations();
    } finally {
      setDecidingId(null);
    }
  };

  const runPinnedToggle = async () => {
    if (busyAction) return;
    setBusyAction(true);
    try {
      await onSetPinned(topic, !pinned);
    } finally {
      setBusyAction(false);
    }
  };

  const runArchiveToggle = async () => {
    if (busyAction) return;
    setBusyAction(true);
    try {
      await onSetArchived(topic, !archived);
    } finally {
      setBusyAction(false);
    }
  };

  // Keep DOM geometry synced with the masonry rect once a direct-DOM drag resize finishes.
  useLayoutEffect(() => {
    if (embedded || !rect) return;
    const el = slotRef.current;
    if (!el || resizing) return;
    el.style.width = `${rect.width}px`;
    el.style.height = `${rect.height}px`;
    el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
  }, [embedded, resizing, rect?.x, rect?.y, rect?.width, rect?.height]);

  const slotStyle: CSSProperties | undefined = !embedded && rect
    ? {
        width: `${rect.width}px`,
        height: `${rect.height}px`,
        transform: `translate3d(${rect.x}px, ${rect.y}px, 0)`,
        ["--tc-i" as string]: Math.min(index, 12),
      }
    : undefined;

  const hasCancelAll =
    topic.mode === "free" &&
    topic.participants.some((item) => item.kind === "user" && item.id === currentUserId) &&
    (topic.pending_work > 0 || activeRuns.length > 0);

  const CardTag = embedded ? "div" : "article";

  const cardBody = (
      <CardTag
        aria-label={embedded ? undefined : topic.title}
        data-running={isRunning ? "true" : undefined}
        data-pinned={pinned ? "true" : undefined}
        data-highlighted={highlighted ? "true" : undefined}
        data-drag-over={fileDragOver ? "true" : undefined}
        data-detail-open={detailOpen ? "true" : undefined}
        data-pending-approval={pendingApprovalCount > 0 ? "true" : undefined}
        data-embedded={embedded ? "true" : undefined}
        style={spotlightStyle}
        onMouseMove={onMouseMove}
        onMouseLeave={onMouseLeave}
        onPointerDown={acknowledge}
        onDragEnter={handleCardDragEnter}
        onDragOver={handleCardDragOver}
        onDragLeave={handleCardDragLeave}
        onDrop={handleCardDrop}
        className={cn("tc-card group/card", embedded && "tc-card-embedded", compact && "is-compact")}
      >
        {/* Unified card header: compact status trigger, full-width title, actions, and quiet metadata */}
        <header className="tc-head">
          <div
            className={cn(
              "tc-head-top",
              (reserveWidgetChrome === true || reserveWidgetChrome === "full") && "pr-14",
              reserveWidgetChrome === "compact" && "pr-8",
            )}
          >
            <div className="tc-head-main">
              <TopicStatusMenu
                status={topic.status}
                onSelect={(next) => void changeStatus(next)}
                trigger={({ open }) => (
                  <button
                    type="button"
                    disabled={!canManage}
                    title={t(`topic.status.${topic.status}`)}
                    aria-label={statusAriaLabel ?? `${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                    aria-expanded={open}
                    className={cn("tc-status-btn", open && "is-open")}
                  >
                    <TopicStatusIcon status={topic.status} />
                  </button>
                )}
              />

              {renaming ? (
                <input
                  className="tc-title-input"
                  value={titleDraft}
                  autoFocus
                  aria-label={t("topic.rename")}
                  onChange={(event) => setTitleDraft(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter") {
                      event.preventDefault();
                      void commitTitle();
                    }
                    if (event.key === "Escape") {
                      event.preventDefault();
                      titleCancelled.current = true;
                      setRenaming(false);
                    }
                  }}
                  onBlur={() => void commitTitle()}
                />
              ) : (
                <h3 className="tc-title" title={topic.title}>
                  <button
                    type="button"
                    className="tc-title-btn"
                    onClick={() => {
                      acknowledge();
                      onOpenFocus(topic.id);
                    }}
                  >
                    {topic.title}
                  </button>
                </h3>
              )}

              {topic.visibility === "private" ? (
                <Lock className="h-3 w-3 flex-none text-ink-4" aria-label={t("topic.visibility.private")} />
              ) : null}
              {unread ? <span className="tc-unread-dot" aria-label={t("topics.unread")} /> : null}
            </div>

            <div className="tc-head-actions">
              {!embedded && canManage ? (
                <button
                  type="button"
                  className={cn("tc-icon-btn tc-hover-act group/pin", pinned && "is-pinned")}
                  disabled={busyAction}
                  title={t(pinned ? "topics.unpin" : "topics.pin")}
                  aria-label={t(pinned ? "topics.unpin" : "topics.pin")}
                  aria-pressed={pinned}
                  onClick={() => void runPinnedToggle()}
                >
                  {pinned ? (
                    <>
                      <Pin className="h-3.5 w-3.5 group-hover/pin:hidden" aria-hidden="true" />
                      <PinOff className="hidden h-3.5 w-3.5 group-hover/pin:block" aria-hidden="true" />
                    </>
                  ) : (
                    <Pin className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                </button>
              ) : null}

              <button
                type="button"
                className="tc-icon-btn tc-hover-act"
                title={t("topics.cards.focusSplit")}
                aria-label={t("topics.cards.focusSplit")}
                onClick={() => onOpenFocus(topic.id)}
              >
                <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
              </button>

              <button
                type="button"
                className={cn("tc-icon-btn", detailOpen && "is-active")}
                title={t("chat.detail")}
                aria-label={t("chat.detail")}
                aria-expanded={detailOpen}
                onClick={() => {
                  acknowledge();
                  onOpenDetail(topic);
                }}
              >
                <PanelRight className="h-3.5 w-3.5" aria-hidden="true" />
              </button>

              <Menu
                align="end"
                trigger={({ open }) => (
                  <button
                    type="button"
                    className={cn("tc-icon-btn", open && "is-active")}
                    aria-label={t("topics.cards.size")}
                    title={t("topics.cards.size")}
                  >
                    <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                )}
              >
                {({ close }) => (
                  <>
                    {!embedded && onResizePreset && onResetSize ? (
                      <>
                        <MenuLabel>{t("topics.cards.size")}</MenuLabel>
                        <div className="flex flex-wrap gap-1 px-2 pb-1.5 pt-0.5">
                          {PRESET_ORDER.filter((preset) => canSpanWide || CARD_PRESETS[preset].colSpan === 1).map((preset) => {
                            const presetSize = CARD_PRESETS[preset];
                            const active = activePreset === preset;
                            return (
                              <button
                                key={preset}
                                type="button"
                                aria-pressed={active}
                                onClick={() => {
                                  onResizePreset(topic.id, presetSize);
                                  close();
                                }}
                                className={cn(
                                  "inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-[11px] font-medium transition-colors duration-150",
                                  active
                                    ? "border-brand bg-brand-solid text-on-brand"
                                    : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2",
                                )}
                              >
                                <CardSizeGlyph colSpan={presetSize.colSpan} height={presetSize.height} active={active} />
                                <span>{t(`topics.cards.preset.${preset}`)}</span>
                              </button>
                            );
                          })}
                        </div>
                        <MenuItem
                          icon={<RotateCcw className="h-3.5 w-3.5" />}
                          onSelect={() => {
                            close();
                            onResetSize(topic.id);
                          }}
                        >
                          {t("topics.cards.resetSizes")}
                        </MenuItem>
                        <MenuSeparator />
                      </>
                    ) : null}
                    {embedded && canManage ? (
                      <MenuItem
                        icon={pinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
                        onSelect={() => {
                          close();
                          void runPinnedToggle();
                        }}
                      >
                        {t(pinned ? "topics.unpin" : "topics.pin")}
                      </MenuItem>
                    ) : null}
                    {canManage ? (
                      <MenuItem
                        icon={<Pencil className="h-3.5 w-3.5" />}
                        onSelect={() => {
                          close();
                          startRename();
                        }}
                      >
                        {t("topic.rename")}
                      </MenuItem>
                    ) : null}
                    <MenuItem
                      icon={<CornerDownRight className="h-3.5 w-3.5" />}
                      onSelect={() => {
                        close();
                        onOpenSubtopicDialog(topic);
                      }}
                    >
                      {t("subtopic.new")}
                    </MenuItem>
                    {canManage ? (
                      <MenuItem
                        icon={archived ? <ArchiveRestore className="h-3.5 w-3.5" /> : <Archive className="h-3.5 w-3.5" />}
                        onSelect={() => {
                          close();
                          void runArchiveToggle();
                        }}
                      >
                        {t(archived ? "topics.restore" : "topics.archive")}
                      </MenuItem>
                    ) : null}
                  </>
                )}
              </Menu>
            </div>
          </div>

          <div className="tc-head-meta">
            <div className="tc-presence">
              {userParticipants.length > 0 ? (
                <div className="tc-avatar-stack">
                  {userParticipants.slice(0, 2).map((participant) => {
                    const entry = directory.get("user", participant.id);
                    return (
                      <UserAvatar
                        key={participant.id}
                        name={entry.name}
                        avatar={entry.avatar}
                        size={19}
                        className="tc-stack-item"
                      />
                    );
                  })}
                </div>
              ) : null}
              {userParticipants.length > 0 && agentParticipants.length > 0 ? <span className="tc-meta-sep" aria-hidden="true" /> : null}
              {visibleAgents.map((participant) => {
                const entry = presence.get(participant.id);
                const state = entry?.state ?? "idle";
                const agentEntry = directory.get("agent", participant.id);
                const agentName = agentEntry.name;
                const runId = latestRunByAgent.get(participant.id);
                const isLeadLive = participant.id === liveAgentId;
                const rule = PRESENCE_RULES[state];

                if (isLeadLive) {
                  const content = (
                    <>
                      <AgentAvatar who={agentWho(participant.id)} avatar={agentEntry.avatar} size={18} state={state} name={agentName} showRing={false} />
                      <span className="tc-live-agent-name">{agentName}</span>
                      <span className="tc-live-agent-state">{t(rule.labelKey)}</span>
                    </>
                  );
                  return runId ? (
                    <button
                      key={participant.id}
                      type="button"
                      className={cn("tc-live-agent is-link", `is-${state}`)}
                      title={`${agentName} · ${t(rule.labelKey)} · ${t("chat.run.open")}`}
                      aria-label={`${agentName} · ${t("chat.run.open")}`}
                      onClick={() => onOpenRun(topic.id, runId)}
                    >
                      {content}
                    </button>
                  ) : (
                    <EntityLink
                      key={participant.id}
                      kind="agent"
                      id={participant.id}
                      name={agentName}
                      title={`${agentName} · ${t(rule.labelKey)}`}
                      variant="plain"
                      className={cn("tc-live-agent is-link", `is-${state}`)}
                    >
                      {content}
                    </EntityLink>
                  );
                }

                const avatar = (
                  <AgentAvatar
                    who={agentWho(participant.id)}
                    avatar={agentEntry.avatar}
                    size={20}
                    state={state}
                    name={agentName}
                    showRing={false}
                  />
                );
                return runId ? (
                  <button
                    key={participant.id}
                    type="button"
                    className="tc-agent-dot-btn"
                    title={`${agentName} · ${t("chat.run.open")}`}
                    aria-label={`${agentName} · ${t("chat.run.open")}`}
                    onClick={() => onOpenRun(topic.id, runId)}
                  >
                    {avatar}
                  </button>
                ) : (
                  <button
                    key={participant.id}
                    type="button"
                    className="tc-agent-dot-btn"
                    title={t("topics.cards.mentionAgent", { name: agentName })}
                    aria-label={t("topics.cards.mentionAgent", { name: agentName })}
                    onClick={() => {
                      acknowledge();
                      expandComposer({ targetName: agentName });
                    }}
                  >
                    {avatar}
                  </button>
                );
              })}
              {foldedAgentCount > 0 ? <span className="tc-more-count">+{foldedAgentCount}</span> : null}
              {hasCancelAll ? (
                <button
                  type="button"
                  className="tc-stop-inline"
                  disabled={cancellingAll}
                  title={t("chat.cancelAll")}
                  aria-label={t("chat.cancelAll")}
                  onClick={() => void cancelAll()}
                >
                  {cancellingAll ? (
                    <MosaicSpinner size={11} />
                  ) : (
                    <Square className="size-2 fill-current" strokeWidth={0} aria-hidden="true" />
                  )}
                </button>
              ) : null}
            </div>

            <div className="tc-meta-chips">
              {projectLabel && topic.project_id ? (
                <EntityLink
                  kind="project"
                  id={topic.project_id}
                  name={projectLabel}
                  variant="plain"
                  className="tc-meta-project hover:border-brand-400/50 hover:text-ink"
                >
                  <span className="tc-chip-dot" style={{ background: projectColor(topic.project_id) }} aria-hidden="true" />
                  <span className="truncate max-w-[88px]">{projectLabel}</span>
                </EntityLink>
              ) : null}

              {progress && progress.total > 0 ? (
                <Popover>
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      className="tc-meta-sub"
                      title={t("detail.subtopicsProgress", { done: progress.done, total: progress.total })}
                    >
                      <GitBranch className="h-3 w-3 text-ink-4" aria-hidden="true" />
                      <span className="mono">{progress.done}/{progress.total}</span>
                    </button>
                  </PopoverTrigger>
                  <PopoverContent align="end" className="w-[240px] p-2">
                    <div className="mb-1.5 flex items-center justify-between px-1 text-tiny text-ink-3">
                      <span>{t("detail.subtopics")}</span>
                      <span className="mono">{progress.done}/{progress.total}</span>
                    </div>
                    <div className="flex flex-col gap-1">
                      {topic.subtopics.map((sub) => (
                        <button
                          key={sub.id}
                          type="button"
                          onClick={() => onOpenSubtopic(sub.id)}
                          className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-mini text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                        >
                          <TopicStatusIcon status={sub.status} />
                          <span className="min-w-0 flex-1 truncate">{sub.title}</span>
                        </button>
                      ))}
                    </div>
                  </PopoverContent>
                </Popover>
              ) : null}

              <time
                className="tc-time"
                dateTime={topic.updated_at}
                title={format.dateTime(topic.updated_at)}
              >
                {format.relative(topic.updated_at)}
              </time>
            </div>
          </div>
        </header>

        {/* Scrollable live conversation stream inside the card */}
        <div className="tc-feed">
          {!hydrated || (conversation.loading && effectiveMessages.length === 0) ? (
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
              messages={effectiveMessages}
              workStates={workStates}
              runs={conversation.runs}
              operations={conversation.operations}
              directory={directory}
              currentUserId={currentUserId}
              decidingId={decidingId}
              decideFailure={decideError?.message ?? null}
              onDecide={(operation, decision) => void decide(operation.id, decision)}
              onStopRun={(run) => void stopRuns([run.id])}
              onRetryRun={(runId) => void retryFailedRun(runId)}
              retryingRunId={retryingRunId}
              onOpenRun={(runId) => onOpenRun(topic.id, runId)}
              onOpenSubtopic={onOpenSubtopic}
              onDownload={onDownloadAttachment}
              onPreviewAttachment={onPreviewAttachment}
              hasEarlier={conversation.hasEarlier}
              loadingEarlier={conversation.loadingEarlier}
              onLoadEarlier={() => void conversation.actions.loadEarlier()}
              deliveries={deliveries}
              onWithdrawMessage={(message) => void withdrawUserMessage(message)}
              withdrawingMessageId={withdrawingMessageId}
              onInterruptForMessage={(runIds) => void stopRuns(runIds)}
              interruptingRuns={stopPending}
            />
          )}
        </div>

        {/* Direct inline composer (upgrades seamlessly to full rich Composer on interaction) */}
        <div
          ref={composerWrapRef}
          className="tc-composer-wrap"
          data-expanded={composerActive ? "true" : undefined}
          onKeyDown={(event) => {
            if (!composerActive || event.key !== "Escape" || event.defaultPrevented || sending) return;
            if (readDraft(topic.id).trim().length > 0 || attachmentDraft.items.length > 0) return;
            setAutoMention(false);
            setMentionRequest(null);
            setComposerActive(false);
          }}
        >
          <input
            ref={quickFileRef}
            type="file"
            multiple
            className="sr-only"
            onChange={(event) => {
              if (event.target.files && event.target.files.length > 0) {
                acknowledge();
                expandComposer();
                void attachmentDraft.upload(event.target.files);
              }
              event.target.value = "";
            }}
          />
          {composerActive ? (
            <div className="tc-composer-reveal">
              <Composer
                compact
                autoFocus
                autoMention={autoMention}
                mentionRequest={mentionRequest}
                directory={directory}
                presence={presence}
                sending={sending}
                failure={sendError}
                activeRuns={activeRuns.length}
                onStop={() => void stopRuns(activeRuns.map((run) => run.id))}
                attachments={attachmentDraft.items}
                onUpload={attachmentDraft.upload}
                onRemoveAttachment={attachmentDraft.remove}
                onPreviewAttachment={(att) => onPreviewAttachment(att)}
                draftId={topic.id}
                onRestoreAttachments={attachmentDraft.restore}
                onSend={sendMessage}
                canInterrupt={canInterruptComposer}
                restoreDraftRequest={restoreDraftRequest}
                onSubmitted={() => {
                  setAutoMention(false);
                  setMentionRequest(null);
                  setQuickDraft("");
                  setComposerActive(false);
                }}
                onOpenSubtopic={() => onOpenSubtopicDialog(topic)}
              />
            </div>
          ) : (
            <div className="tc-quick-bar">
              <div className="tc-quick-pill">
                <button
                  type="button"
                  className="tc-quick-icon"
                  title={t("chat.attach")}
                  aria-label={t("chat.attach")}
                  onClick={() => quickFileRef.current?.click()}
                >
                  <Paperclip className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="tc-quick-icon"
                  title={t("chat.mention")}
                  aria-label={t("chat.mention")}
                  onClick={() => {
                    acknowledge();
                    expandComposer({ mention: true });
                  }}
                >
                  <AtSign className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
                <input
                  type="text"
                  className="tc-quick-input"
                  value={quickDraft}
                  placeholder={t("topics.cards.replyPlaceholder")}
                  aria-label={quickReplyAriaLabel ?? t("chat.composerPlaceholder")}
                  onFocus={() => {
                    acknowledge();
                    expandComposer();
                  }}
                  onChange={(event) => setQuickDraft(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" && !event.shiftKey) {
                      event.preventDefault();
                      void submitQuickReply();
                    }
                  }}
                />
                {activeRuns.length > 0 && !quickDraft.trim() ? (
                  <button
                    type="button"
                    className="tc-quick-send is-stop"
                    title={t("chat.stop")}
                    aria-label={t("chat.stop")}
                    onClick={() => void stopRuns(activeRuns.map((run) => run.id))}
                  >
                    <Square className="h-2.5 w-2.5 fill-current" strokeWidth={0} aria-hidden="true" />
                  </button>
                ) : (
                  <button
                    type="button"
                    className="tc-quick-send"
                    disabled={!quickDraft.trim() || sending}
                    title={sendAriaLabel ?? t("chat.send")}
                    aria-label={sendAriaLabel ?? t("chat.send")}
                    onClick={() => void submitQuickReply()}
                  >
                    {sending ? (
                      <MosaicSpinner size={11} />
                    ) : (
                      <ArrowUp className="h-3.5 w-3.5 stroke-[2.2]" aria-hidden="true" />
                    )}
                  </button>
                )}
              </div>
              {sendError ? (
                <p className="m-0 mt-1 px-1 text-[11px] text-err" role="alert">
                  {sendError}
                </p>
              ) : null}
            </div>
          )}
        </div>

        {/* Dedicated pulse ring layer so arrival/fresh glows never restart card entrance animation */}
        {arrived || freshPulse ? (
          <span
            className="tc-pulse-ring"
            data-kind={arrived ? "arrived" : "fresh"}
            aria-hidden="true"
          />
        ) : null}

        {/* Frosted file-drop overlay when dragging attachments onto this card */}
        {fileDragOver ? (
          <div className="tc-drop-overlay" aria-live="polite">
            <div className="tc-drop-pill">
              <Upload className="h-4 w-4 text-brand-500" aria-hidden="true" />
              <span>{t("topics.cards.dropFiles")}</span>
            </div>
          </div>
        ) : null}

        {/* Precision corner & edge resize handles (masonry mode only) */}
        {!embedded && onResizeStart && onResetSize && currentSize ? (
          <>
            {canResizeLeft ? (
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label={t("topics.cards.resizeHandleLeft")}
                className="tc-resize-left"
                onPointerDown={(event) => onResizeStart(event, topic.id, "left")}
                onDoubleClick={() => onResetSize(topic.id)}
              />
            ) : null}

            {canResizeRight ? (
              <div
                role="separator"
                aria-orientation="vertical"
                aria-label={t("topics.cards.resizeHandle")}
                className="tc-resize-right"
                onPointerDown={(event) => onResizeStart(event, topic.id, "right")}
                onDoubleClick={() => onResetSize(topic.id)}
              />
            ) : null}

            <div
              role="separator"
              aria-orientation="horizontal"
              aria-label={t("topics.cards.resizeHandle")}
              className="tc-resize-bottom"
              onPointerDown={(event) => onResizeStart(event, topic.id, "bottom")}
              onDoubleClick={() => onResetSize(topic.id)}
            />

            {canResizeLeft ? (
              <button
                type="button"
                data-card-resize-left={topic.id}
                aria-label={t("topics.cards.resizeHandleLeft")}
                title={t("topics.cards.resizeHandleLeft")}
                className="tc-resize-corner is-left"
                onPointerDown={(event) => onResizeStart(event, topic.id, "bottom-left")}
                onDoubleClick={() => onResetSize(topic.id)}
                onKeyDown={(event) => {
                  if (!onResizePreset) return;
                  if (event.key === "ArrowDown") {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: currentSize.colSpan, height: currentSize.height + 40 });
                  } else if (event.key === "ArrowUp") {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: currentSize.colSpan, height: currentSize.height - 40 });
                  } else if (event.key === "ArrowLeft" && canSpanWide) {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: 2, height: currentSize.height });
                  } else if (event.key === "ArrowRight") {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: 1, height: currentSize.height });
                  }
                }}
              >
                <svg viewBox="0 0 12 12" className="h-3 w-3" aria-hidden="true">
                  <path d="M1.5 3.5L8.5 10.5M1.5 7.5L4.5 10.5" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
                </svg>
              </button>
            ) : null}

            <button
              type="button"
              data-card-resize={topic.id}
              data-height-only={!canResizeRight ? "true" : undefined}
              aria-label={t("topics.cards.resizeHandle")}
              title={t("topics.cards.resizeHandle")}
              className="tc-resize-corner"
              onPointerDown={(event) => onResizeStart(event, topic.id, "bottom-right")}
              onDoubleClick={() => onResetSize(topic.id)}
              onKeyDown={(event) => {
                if (!onResizePreset) return;
                if (event.key === "ArrowDown") {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: currentSize.colSpan, height: currentSize.height + 40 });
                } else if (event.key === "ArrowUp") {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: currentSize.colSpan, height: currentSize.height - 40 });
                } else if (event.key === "ArrowRight" && canSpanWide) {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: 2, height: currentSize.height });
                } else if (event.key === "ArrowLeft") {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: 1, height: currentSize.height });
                }
              }}
            >
              <svg viewBox="0 0 12 12" className="h-3 w-3" aria-hidden="true">
                <path d="M10.5 3.5L3.5 10.5M10.5 7.5L7.5 10.5" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
              </svg>
            </button>
          </>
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
      data-topic-tile={topic.id}
      data-col-span={rect?.colSpan}
      data-resizing={resizing ? "true" : undefined}
      className="tc-slot"
      style={slotStyle}
    >
      {cardBody}
    </div>
  );
});

/** Tiny proportional grid glyph for card size preset buttons. */
function CardSizeGlyph({ colSpan, height, active }: { colSpan: TopicCardSpan; height: number; active: boolean }) {
  const w = colSpan === 2 ? 16 : 9;
  const h = height >= 520 ? 14 : height >= 400 ? 10 : 7;
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-block rounded-[2px] border",
        active ? "border-on-brand/70 bg-on-brand/25" : "border-ink-4/70 bg-surface-3",
      )}
      style={{ width: w, height: h }}
    />
  );
}
