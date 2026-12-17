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
  Anchor,
  Archive,
  ArchiveRestore,
  ArrowUp,
  AtSign,
  ChevronDown,
  CornerDownRight,
  GitBranch,
  GripVertical,
  Lock,
  Maximize2,
  MoreHorizontal,
  PanelRight,
  Paperclip,
  Pencil,
  Pin,
  PinOff,
  Play,
  RotateCcw,
  Square,
  Upload,
} from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Composer } from "@/components/topics/Composer";
import { FreeModePlanDock } from "@/components/topics/FreeModePlanDock";
import { MessageStream } from "@/components/topics/MessageStream";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { EntityLink } from "@/components/ui/entity-link";
import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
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
import { enqueueDraftSnippet, readDraft } from "@/lib/composerDraft";
import {
  cancelRun,
  cancelTopicResponses,
  isActiveRun,
  postMessage,
  retryRun,
  startSubtopic,
  updateTopic,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
  type SubtopicSummary,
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
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import {
  CARD_COL_SPANS,
  CARD_ROW_SPANS,
  isTerminalTopicStatus,
  type GridRect,
  type TopicCardColSpan,
  type TopicCardRowSpan,
  type TopicCardSize,
} from "@/lib/topicLayout";
import { useFormat } from "@/lib/useFormat";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

const CARD_AGENT_LIMIT = 4;
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);
const INTERACTIVE_DRAG_IGNORE = "button, a, input, textarea, select, [role='button'], [role='menuitem'], [data-no-drag]";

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
  /** Render inside an existing Console WidgetShell without outer grid slot positioning or resize handles. */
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
  rect?: GridRect;
  canSpanWide?: boolean;
  canResizeLeft?: boolean;
  canResizeRight?: boolean;
  resizing?: boolean;
  dragging?: boolean;
  positionPinned?: boolean;
  hasCustomSize?: boolean;
  subtopicsExpanded?: boolean;
  parentId?: string;
  parentTitle?: string;
  familyRootId?: string;
  familyAccent?: string;
  unfoldDx?: number;
  unfoldDy?: number;
  unfoldDelay?: number;
  onFamilyHover?: (familyId: string | null) => void;
  onDragStart?: (event: ReactPointerEvent<HTMLElement>, topicId: string) => void;
  onUnpinPosition?: (topicId: string) => void;
  onToggleSubtopics?: (topicId: string, subtopics?: readonly SubtopicSummary[]) => void;
  onLocateParent?: (parentId: string) => void;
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
 * Self-contained interactive Topic Card rendered in the discrete tiled grid.
 * Hydrates live messages, presence, runs, and escalations on visibility and supports
 * inline replies, status changes, drag-to-pin, discrete grid resizing, and subtopic decks.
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
  dragging = false,
  positionPinned = false,
  hasCustomSize = false,
  subtopicsExpanded = false,
  parentId,
  parentTitle,
  familyRootId,
  familyAccent,
  unfoldDx,
  unfoldDy,
  unfoldDelay,
  onFamilyHover,
  onDragStart,
  onUnpinPosition,
  onToggleSubtopics,
  onLocateParent,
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
  const [startingSubtopic, setStartingSubtopic] = useState(false);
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
    const set = new Set([...(topic.running_agents ?? []), ...(listTopic.running_agents ?? [])]);
    for (const [id, entry] of presence.entries()) {
      if (entry.state === "thinking" || entry.state === "working") set.add(id);
    }
    return set;
  }, [topic.running_agents, listTopic.running_agents, presence]);

  const isRunning = runningSet.size > 0 || activeRuns.length > 0;
  const isTerminal = isTerminalTopicStatus(topic.status);
  const isCompactRow = !embedded && rect?.rowSpan === 1;
  const isSubtopicCard = Boolean(topic.parent_topic_id);
  const dormantSubtopic = isDormantSubtopic(topic);
  const canStartDormant = canStartSubtopic(topic, currentUserId);
  const unread = isUnread(topic.id, topic.watermark);
  const pinned = Boolean(topic.pinned_at);
  const archived = Boolean(topic.archived_at);
  const agentParticipants = topic.participants.filter((item) => item.kind === "agent");
  const userParticipants = topic.participants.filter((item) => item.kind === "user");
  const visibleAgents = agentParticipants.slice(0, CARD_AGENT_LIMIT);
  const foldedAgentCount = Math.max(0, agentParticipants.length - visibleAgents.length);
  const liveAgentId = visibleAgents.find((p) => LIVE_PRESENCE.has(presence.get(p.id)?.state ?? "idle"))?.id;
  const projectLabel = topic.project_id ? projectName(topic.project_id) : undefined;
  const progress = topic.subtopic_progress ?? listTopic.subtopic_progress;
  const subtopics = topic.subtopics.length > 0 ? topic.subtopics : listTopic.subtopics;
  const totalSubtopics = progress?.total ?? subtopics.length;
  const doneSubtopics = progress?.done ?? subtopics.filter((sub) => sub.status === "done").length;
  const anySubtopicRunning = subtopics.some((sub) => (sub.running_agents?.length ?? 0) > 0);
  const showDeck = !embedded && !isSubtopicCard && totalSubtopics > 0;
  const pendingApprovalCount = useMemo(
    () => conversation.operations.filter((op) => op.state === "requested").length,
    [conversation.operations],
  );
  const currentSize: TopicCardSize | null = rect ? { colSpan: rect.colSpan, rowSpan: rect.rowSpan } : null;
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

  const runStartSubtopic = async () => {
    if (startingSubtopic) return;
    setStartingSubtopic(true);
    try {
      await startSubtopic(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({
        message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unknown"),
        tone: "error",
      });
    } finally {
      setStartingSubtopic(false);
    }
  };

  const handleHeaderPointerDown = (event: ReactPointerEvent<HTMLElement>) => {
    if (embedded || !onDragStart || renaming) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest(INTERACTIVE_DRAG_IGNORE)) return;
    onDragStart(event, topic.id);
  };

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

  const hasCancelAll =
    topic.mode === "free" &&
    topic.participants.some((item) => item.kind === "user" && item.id === currentUserId) &&
    (topic.pending_work > 0 || activeRuns.length > 0);

  const CardTag = embedded ? "div" : "article";

  const cardBody = (
      <CardTag
        aria-label={embedded ? undefined : topic.title}
        data-running={isRunning ? "true" : undefined}
        data-terminal={isTerminal ? "true" : undefined}
        data-row-span={rect?.rowSpan}
        data-pinned={pinned ? "true" : undefined}
        data-position-pinned={positionPinned ? "true" : undefined}
        data-subtopic={isSubtopicCard ? "true" : undefined}
        data-family-root={familyRootId}
        data-family-linked={familyAccent ? "true" : undefined}
        data-deck-expanded={subtopicsExpanded ? "true" : undefined}
        data-highlighted={highlighted ? "true" : undefined}
        data-drag-over={fileDragOver ? "true" : undefined}
        data-detail-open={detailOpen ? "true" : undefined}
        data-pending-approval={pendingApprovalCount > 0 ? "true" : undefined}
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
        onPointerDown={acknowledge}
        onDragEnter={handleCardDragEnter}
        onDragOver={handleCardDragOver}
        onDragLeave={handleCardDragLeave}
        onDrop={handleCardDrop}
        className={cn(
          "tc-card group/card",
          embedded && "tc-card-embedded",
          compact && "is-compact",
          isCompactRow && "is-compact-row",
        )}
      >
        {isRunning && !embedded ? (
          <span className="tc-running-border" aria-hidden="true">
            <span className="tc-running-spinner" />
          </span>
        ) : null}

        {/* Unified card header: drag grip, parent lineage/status trigger, title, actions, and quiet metadata */}
        <header
          className={cn("tc-head", !embedded && onDragStart && "is-draggable")}
          onPointerDown={handleHeaderPointerDown}
        >
          <div
            className={cn(
              "tc-head-top",
              (reserveWidgetChrome === true || reserveWidgetChrome === "full") && "pr-14",
              reserveWidgetChrome === "compact" && "pr-8",
            )}
          >
            <div className="tc-head-main">
              {!embedded && onDragStart ? (
                <span
                  className="tc-drag-grip"
                  title={t("topics.cards.dragCard")}
                  aria-hidden="true"
                >
                  <GripVertical className="h-3.5 w-3.5" />
                </span>
              ) : null}

              {!embedded && parentId && onLocateParent ? (
                <button
                  type="button"
                  className="tc-parent-dot"
                  title={parentTitle ? t("topics.cards.locateParent", { title: parentTitle }) : undefined}
                  aria-label={parentTitle ? t("topics.cards.locateParent", { title: parentTitle }) : t("detail.subtopics")}
                  onClick={() => onLocateParent(parentId)}
                >
                  <CornerDownRight className="h-3 w-3" aria-hidden="true" />
                </button>
              ) : null}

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
              {!embedded && positionPinned && onUnpinPosition ? (
                <button
                  type="button"
                  className="tc-icon-btn is-anchored"
                  title={t("topics.cards.pinnedPosition")}
                  aria-label={t("topics.cards.pinnedPosition")}
                  aria-pressed={true}
                  onClick={() => onUnpinPosition(topic.id)}
                >
                  <Anchor className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              ) : null}

              {!embedded && canManage && !isSubtopicCard ? (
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
                    {!embedded && onResizePreset && onResetSize && currentSize ? (
                      <>
                        <CardSizeMatrix
                          current={currentSize}
                          canSpanWide={canSpanWide}
                          label={t("topics.cards.size")}
                          formatSize={(cols, rows) => t("topics.cards.sizeGrid", { cols, rows })}
                          onSelect={(size) => {
                            onResizePreset(topic.id, size);
                            close();
                          }}
                        />
                        {hasCustomSize ? (
                          <MenuItem
                            icon={<RotateCcw className="h-3.5 w-3.5" />}
                            onSelect={() => {
                              close();
                              onResetSize(topic.id);
                            }}
                          >
                            {t("topics.cards.resetSizes")}
                          </MenuItem>
                        ) : null}
                        {positionPinned && onUnpinPosition ? (
                          <MenuItem
                            icon={<Anchor className="h-3.5 w-3.5" />}
                            onSelect={() => {
                              close();
                              onUnpinPosition(topic.id);
                            }}
                          >
                            {t("topics.cards.unpinPosition")}
                          </MenuItem>
                        ) : null}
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

              {embedded && progress && progress.total > 0 ? (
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
                      {subtopics.map((sub) => (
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

        {/* Compact inline start bar for dormant subtopic cards */}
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
                onClick={() => void runStartSubtopic()}
              >
                {startingSubtopic ? <MosaicSpinner size={10} /> : <Play className="h-2.5 w-2.5 fill-current" aria-hidden="true" />}
                <span>{t("subtopic.start")}</span>
              </button>
            ) : null}
          </div>
        ) : null}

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
              onSubmitInteraction={async (messageId, blockId, payload) => {
                await conversation.actions.submitInteraction(messageId, blockId, payload);
                onTopicUpdated();
              }}
              onQuickReply={async (text, replyTo) => {
                const mentions =
                  replyTo.author_kind === "agent" &&
                  topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
                    ? [replyTo.author_id]
                    : undefined;
                await conversation.actions.send(text, { mentions });
                onTopicUpdated();
              }}
              onQuoteToDraft={(snippet) => {
                enqueueDraftSnippet(topic.id, snippet);
                setComposerActive(true);
                toast({ message: t("run.changes.quotedToast") });
              }}
            />
          )}
        </div>

        {topic.mode === "free" ? (
          <FreeModePlanDock
            compact
            runs={conversation.runs}
            directory={directory}
            config={config}
            onOpenRun={(runId) => onOpenRun(topic.id, runId)}
          />
        ) : null}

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
                onAttachExisting={attachmentDraft.attach}
                config={config}
                topicId={topic.id}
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

        {/* Integrated parent-subtopic deck rail: quick peek popover + elastic grid unfold toggle */}
        {showDeck ? (
          <div
            className="tc-sub-deck"
            data-expanded={subtopicsExpanded ? "true" : undefined}
            data-sub-running={anySubtopicRunning ? "true" : undefined}
          >
            <Popover>
              <PopoverTrigger asChild>
                <button
                  type="button"
                  className="tc-sub-peek-btn"
                  title={t("detail.subtopicsProgress", { done: doneSubtopics, total: totalSubtopics })}
                  aria-label={t("detail.subtopicsProgress", { done: doneSubtopics, total: totalSubtopics })}
                >
                  <GitBranch className="h-3 w-3 flex-none" aria-hidden="true" />
                  <span className="tc-sub-dots" aria-hidden="true">
                    {subtopics.slice(0, 6).map((sub) => (
                      <i
                        key={sub.id}
                        className={cn(
                          "tc-sub-dot",
                          `is-${sub.status}`,
                          (sub.running_agents?.length ?? 0) > 0 && "is-running",
                        )}
                      />
                    ))}
                  </span>
                  <span className="mono text-[10.5px] font-medium">
                    {doneSubtopics}/{totalSubtopics}
                  </span>
                </button>
              </PopoverTrigger>
              <PopoverContent align="start" side="top" className="w-[260px] p-2">
                <div className="mb-1.5 flex items-center justify-between px-1.5 text-tiny text-ink-3">
                  <span>{t("detail.subtopics")}</span>
                  <span className="mono">{doneSubtopics}/{totalSubtopics}</span>
                </div>
                <div className="flex flex-col gap-0.5">
                  {subtopics.map((sub) => {
                    const subRunning = (sub.running_agents?.length ?? 0) > 0;
                    const subDormant = !sub.started_at && sub.status !== "done" && sub.status !== "cancelled";
                    return (
                      <button
                        key={sub.id}
                        type="button"
                        onClick={() => onOpenSubtopic(sub.id)}
                        className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-mini text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                      >
                        <TopicStatusIcon status={sub.status} />
                        <span className="min-w-0 flex-1 truncate">{sub.title}</span>
                        {subRunning ? <span className="tc-sub-live-dot" aria-hidden="true" /> : null}
                        {!subRunning && subDormant ? (
                          <span className="flex-none text-[10px] text-ink-4">{t("subtopic.notStarted")}</span>
                        ) : null}
                      </button>
                    );
                  })}
                </div>
              </PopoverContent>
            </Popover>

            {onToggleSubtopics && subtopics.length > 0 ? (
              <button
                type="button"
                className="tc-sub-toggle-btn"
                aria-expanded={subtopicsExpanded}
                aria-label={t(subtopicsExpanded ? "topics.cards.collapseSubtopics" : "topics.cards.expandSubtopics")}
                title={t(subtopicsExpanded ? "topics.cards.collapseSubtopics" : "topics.cards.expandSubtopics")}
                onClick={() => onToggleSubtopics(topic.id, subtopics)}
              >
                <ChevronDown className={cn("h-3.5 w-3.5 transition-transform duration-200", subtopicsExpanded && "rotate-180")} aria-hidden="true" />
              </button>
            ) : null}
          </div>
        ) : null}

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

        {/* Precision corner & edge grid resize handles (tiled grid mode only) */}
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
                    const nextRow = Math.min(3, currentSize.rowSpan + 1) as TopicCardRowSpan;
                    onResizePreset(topic.id, { colSpan: currentSize.colSpan, rowSpan: nextRow });
                  } else if (event.key === "ArrowUp") {
                    event.preventDefault();
                    const nextRow = Math.max(1, currentSize.rowSpan - 1) as TopicCardRowSpan;
                    onResizePreset(topic.id, { colSpan: currentSize.colSpan, rowSpan: nextRow });
                  } else if (event.key === "ArrowLeft" && canSpanWide) {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: 2, rowSpan: currentSize.rowSpan });
                  } else if (event.key === "ArrowRight") {
                    event.preventDefault();
                    onResizePreset(topic.id, { colSpan: 1, rowSpan: currentSize.rowSpan });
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
                  const nextRow = Math.min(3, currentSize.rowSpan + 1) as TopicCardRowSpan;
                  onResizePreset(topic.id, { colSpan: currentSize.colSpan, rowSpan: nextRow });
                } else if (event.key === "ArrowUp") {
                  event.preventDefault();
                  const nextRow = Math.max(1, currentSize.rowSpan - 1) as TopicCardRowSpan;
                  onResizePreset(topic.id, { colSpan: currentSize.colSpan, rowSpan: nextRow });
                } else if (event.key === "ArrowRight" && canSpanWide) {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: 2, rowSpan: currentSize.rowSpan });
                } else if (event.key === "ArrowLeft") {
                  event.preventDefault();
                  onResizePreset(topic.id, { colSpan: 1, rowSpan: currentSize.rowSpan });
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
      {showDeck && !subtopicsExpanded ? (
        <div
          className="tc-deck-stack"
          data-count={totalSubtopics >= 2 ? "multi" : "single"}
          data-sub-running={anySubtopicRunning ? "true" : undefined}
          aria-hidden="true"
        >
          <span className="tc-deck-layer is-back-1" />
          {totalSubtopics >= 2 ? <span className="tc-deck-layer is-back-2" /> : null}
        </div>
      ) : null}
      {cardBody}
    </div>
  );
});

/** Interactive visual 2x3 grid matrix picker for discrete card dimensions. */
function CardSizeMatrix({
  current,
  canSpanWide,
  label,
  formatSize,
  onSelect,
}: {
  current: TopicCardSize;
  canSpanWide: boolean;
  label: string;
  formatSize: (cols: number, rows: number) => string;
  onSelect: (size: TopicCardSize) => void;
}) {
  const [hover, setHover] = useState<TopicCardSize | null>(null);
  const cols: readonly TopicCardColSpan[] = canSpanWide ? CARD_COL_SPANS : [1];
  const display = hover ?? current;

  return (
    <div className="px-2 pb-1.5 pt-0.5">
      <div className="mb-1.5 flex items-center justify-between px-0.5">
        <span className="text-[11px] font-medium text-ink-3">{label}</span>
        <span className="mono text-[11px] font-semibold text-ink-2">
          {formatSize(display.colSpan, display.rowSpan)}
        </span>
      </div>
      <div
        className="tc-size-matrix"
        style={{ gridTemplateColumns: `repeat(${cols.length}, minmax(0, 1fr))` }}
        onMouseLeave={() => setHover(null)}
      >
        {CARD_ROW_SPANS.map((r) =>
          cols.map((c) => {
            const selected = c <= current.colSpan && r <= current.rowSpan;
            const previewed = hover !== null && c <= hover.colSpan && r <= hover.rowSpan;
            const exact = c === current.colSpan && r === current.rowSpan;
            return (
              <button
                key={`${c}x${r}`}
                type="button"
                aria-label={formatSize(c, r)}
                aria-pressed={exact}
                data-selected={selected ? "true" : undefined}
                data-preview={previewed ? "true" : undefined}
                className="tc-size-cell"
                onMouseEnter={() => setHover({ colSpan: c, rowSpan: r })}
                onFocus={() => setHover({ colSpan: c, rowSpan: r })}
                onClick={() => onSelect({ colSpan: c, rowSpan: r })}
              />
            );
          }),
        )}
      </div>
    </div>
  );
}
