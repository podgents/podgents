import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, BookmarkCheck, ChevronDown, Maximize2, MessageSquare, Monitor, MoreHorizontal, PanelRight, Pencil, Search, Square, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import { AgentPresence } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopbarBotDock } from "@/components/shell/BotDock";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Composer } from "@/components/topics/Composer";
import { FreeModePlanDock } from "@/components/topics/FreeModePlanDock";
import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { DecisionLedgerDialog } from "@/components/topics/DecisionLedgerDialog";
import { draftDecisionFromMessage, type DecisionDraftFromMessage } from "@/components/topics/decisionDisplay";
import { MessageStream } from "@/components/topics/MessageStream";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { ConclusionDialog, SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
import { TopicStagePanel, type TopicStageAgentOption, type TopicStageSurface } from "@/components/topics/TopicStagePanel";
import { TopicStageWindow } from "@/components/topics/TopicStageWindow";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { badgeVariants } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Drawer } from "@/components/ui/drawer";
import { Menu, MenuItem } from "@/components/ui/menu";
import { SidebarTrigger, useOptionalSidebar } from "@/components/ui/sidebar";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useBelow } from "@/hooks/use-mobile";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import { useTopicTakeovers } from "@/hooks/useBot";
import { useTopicDecisions } from "@/hooks/useTopicDecisions";
import { useTopicResources } from "@/hooks/useTopicResources";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { useStageDisplayMode, useTopicRemoteStage } from "@/hooks/useTopicStage";
import { agentWho } from "@/lib/agentIdentity";
import {
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  completeBotTakeover,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  releaseBotTakeover,
  skipBotTakeover,
  startBotTakeover,
  supportsHostDesktopSurface,
  type BotTakeover,
} from "@/lib/bot";
import { botBrowserSessionName, topicBrowserSessionName } from "@/lib/topicStage";
import type { StageDisplayMode } from "@/lib/desktop";
import { entityHref } from "@/lib/entityRoutes";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Machine, Project, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { enqueueDraftSnippet } from "@/lib/composerDraft";
import {
  cancelRun,
  cancelTopicResponses,
  isActiveRun,
  retryRun,
  startSubtopic,
  updateTopic,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
  type ParticipantKind,
  type Topic,
  type TopicDecision,
  type TopicStatus,
  type TopicUpdate,
  type TopicVisibility,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import type { PresenceState } from "@/lib/presence";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import { useOptionalNotifications } from "@/providers/notifications";
import type { TopicDrawerStageRequest } from "@/providers/topicDrawer";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

/** Agent chips that keep a face in the header; the rest fold into a count. */
const HEADER_AGENT_LIMIT = 4;
/** States that earn a caption: an agent is doing something, blocked, or failed. */
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);

export interface TopicConversationPaneProps {
  config: ClientConfig;
  topicId: string | null;
  stream: {
    events: EventEnvelope[];
    cursor: number;
    status: string;
    attempts: number;
    resetReason: string | null;
    retry: () => void;
  };
  currentUserId: string | null;
  currentUserName?: string | null;
  agents: Agent[];
  members: Member[];
  machines: Machine[];
  groups: WorkGroup[];
  projects: Project[];
  projectName: (id: string) => string | undefined;
  canManageTopic: (topic: Topic) => boolean;
  /** Optional left rail & splitter rendered inside the shared `.chat-layout` grid (split view). */
  rail?: ReactNode;
  railWidth?: number;
  /** Suppress CSS entrance fade when mounted via the View Transition API. */
  skipEntrance?: boolean;
  /** True when creating a new topic in split view. */
  creating?: boolean;
  /** Allow empty state to fall back to NewTopicStage when the workspace has no topics yet. */
  allowEmptyNewStage?: boolean;
  /** True when the pane lives inside a slide-over sheet rather than the split view. */
  embedded?: boolean;
  /** Initial open state for the right-hand TopicDetail column. */
  defaultDetailOpen?: boolean;
  /** Optional imperative request to open the embedded live stage panel on a specific agent or surface. */
  stageRequest?: TopicDrawerStageRequest | null;
  /** Reports when either the embedded stage or detail side column is visible so a drawer host can resize. */
  onSidePanelChange?: (open: boolean) => void;
  /** Optional expand button placed in the header action row when embedded in a global drawer. */
  onExpandFullPage?: (topicId: string) => void;
  /** Parent list loading/failure passed from split view. */
  listLoading?: boolean;
  listFailure?: ApiFailure | null;
  keepUnselected?: boolean;
  railOpen?: boolean;
  onOpenRail?: () => void;
  /** Optional close button placed in the header action row when embedded in a sheet. */
  onClose?: () => void;
  onSelectTopic: (topicId: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onReloadMachines?: () => void;
  onTopicCreated?: (created: Topic) => void;
  onTopicMutated?: () => void;
  onConversationLoaded?: (topic: Topic) => void;
  onNotFound?: (topicId: string) => void;
}

/**
 * Shared topic conversation + detail inspector workspace.
 *
 * Used by both classic split view (with TopicRail) and the tiled card view's slide-over sheet,
 * keeping message stream, header presence/actions, composer, and TopicDetail identical.
 */
export function TopicConversationPane({
  config,
  topicId,
  stream,
  currentUserId,
  currentUserName = null,
  agents,
  members,
  machines,
  groups,
  projects,
  projectName,
  canManageTopic,
  rail,
  railWidth,
  skipEntrance = false,
  creating = false,
  allowEmptyNewStage = false,
  embedded = false,
  defaultDetailOpen = false,
  stageRequest = null,
  onSidePanelChange,
  onExpandFullPage,
  listLoading = false,
  listFailure = null,
  keepUnselected = false,
  railOpen = false,
  onOpenRail,
  onClose,
  onSelectTopic,
  onOpenRun,
  onPreviewAttachment,
  onDownloadAttachment,
  onReloadMachines,
  onTopicCreated,
  onTopicMutated,
  onConversationLoaded,
  onNotFound,
}: TopicConversationPaneProps) {
  const { t } = useI18n();
  const { toast } = useToast();

  const conversation = useConversation(config, topicId, stream);
  const runHistory = useTopicRunHistory(config, topicId, conversation.runs);
  const attachmentDraft = useAttachmentDraft(config);
  const topicDecisions = useTopicDecisions(config, topicId);
  const topicResources = useTopicResources(config, topicId, conversation.messages.at(-1)?.id);

  const topic = conversation.topic;
  const isCreating = !topicId && creating;
  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);

  const workStates = useMemo<WorkProgress[]>(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(() => applyWorkStates(conversation.presence, workStates), [conversation.presence, workStates]);

  const waitingSignature = useMemo(
    () =>
      workStates
        .filter((state) => state.phase === "waiting")
        .map((state) => `${state.item.id}:${state.reasonKey}`)
        .join("|"),
    [workStates],
  );
  useEffect(() => {
    if (!waitingSignature) return;
    onReloadMachines?.();
  }, [waitingSignature, onReloadMachines]);

  const { markRead: markTopicRead } = useUnread();
  const openTopicId = topic?.id ?? null;
  const parentTopicId = topic?.parent_topic_id ?? null;
  const openWatermark = topic?.watermark ?? 0;
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  const clearedTopicRef = useRef<string | null>(null);
  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    markTopicRead(openTopicId, openWatermark);
    if (clearedTopicRef.current === openTopicId) return;
    clearedTopicRef.current = openTopicId;
    void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
  }, [openTopicId, openWatermark, markTopicRead, markNotificationsForTopic]);

  useEffect(() => {
    if (!topic || topic.id !== topicId || topic.workspace_id !== config.workspaceId) return;
    onConversationLoaded?.(topic);
  }, [topic, topicId, config.workspaceId, onConversationLoaded]);

  const conversationFailureCode = conversation.failure?.code;
  useEffect(() => {
    if (conversationFailureCode !== "not_found" || !topicId) return;
    onNotFound?.(topicId);
  }, [conversationFailureCode, topicId, onNotFound]);

  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [startingSubtopic, setStartingSubtopic] = useState(false);
  const [participantOpen, setParticipantOpen] = useState(false);
  const [conclusionOpen, setConclusionOpen] = useState(false);
  const sidebar = useOptionalSidebar();
  const touchExpandedSidebar = Boolean(sidebar?.fixedExpanded);
  // Wide hoverless tablets keep the 232px sidebar expanded; collapse the split rail into a sheet below 960px
  // so the conversation pane retains readable width instead of being squeezed to ~250-300px.
  const narrowTouchTablet = useBelow(960);
  const compactRail = !embedded && touchExpandedSidebar && narrowTouchTablet;
  // Embedded sheets omit the left topic rail, so side-by-side detail fits down to 860px.
  const compactDetail = useBelow(embedded ? 860 : touchExpandedSidebar ? 1240 : 1100);
  const compactDetailRef = useRef(compactDetail);
  compactDetailRef.current = compactDetail;
  // A narrow embedded pane cannot show the detail column, so an initial detail request opens the drawer instead.
  const drawerStartsOpen = (compact: boolean) => embedded && defaultDetailOpen && compact;
  const [detailOpen, setDetailOpen] = useState(defaultDetailOpen);
  const [stageOpen, setStageOpen] = useState(() => Boolean(stageRequest && !compactDetail));
  const [stageExpanded, setStageExpanded] = useState(false);
  const [stageDrawerOpen, setStageDrawerOpen] = useState(false);
  const [selectedStageAgentId, setSelectedStageAgentId] = useState<string | null>(
    () => stageRequest?.agentId ?? null,
  );
  const [stageSurface, setStageSurface] = useState<TopicStageSurface>(() => stageRequest?.surface ?? "browser");
  const [takeoverTarget, setTakeoverTarget] = useState<{ takeoverId: string; sessionName: string } | null>(null);
  const [takeoverBusyId, setTakeoverBusyId] = useState<string | null>(null);
  const dismissedLocalActivityRef = useRef(0);
  const explicitStageLockRef = useRef<{ pendingTopic: boolean; activityAt: number }>({
    pendingTopic: Boolean(stageRequest),
    activityAt: 0,
  });
  const topicLoadedRef = useRef(Boolean(topic));
  topicLoadedRef.current = Boolean(topic);
  const latestLocalActivityAtRef = useRef(0);
  const [resourcesOpen, setResourcesOpen] = useState(false);
  const [decisionsOpen, setDecisionsOpen] = useState(false);
  const [decisionEditor, setDecisionEditor] = useState<{
    open: boolean;
    decision: TopicDecision | null;
    draft: DecisionDraftFromMessage | null;
  }>({ open: false, decision: null, draft: null });
  const [jumpTarget, setJumpTarget] = useState<{ messageId: string; nonce: number } | null>(null);
  const [highlightedMessageId, setHighlightedMessageId] = useState<string | null>(null);
  const highlightTimerRef = useRef<number | null>(null);
  const pendingCrossTopicJumpRef = useRef<{ topicId: string; messageId?: string; sequence?: number } | null>(null);
  const decisionWithdrawCursorRef = useRef(0);
  const decisionScopeRef = useRef(topicDecisions.scope);
  decisionScopeRef.current = topicDecisions.scope;
  const [drawerOpen, setDrawerOpen] = useState(() => drawerStartsOpen(compactDetail));
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const composerRef = useRef<HTMLDivElement | null>(null);
  const [composerHeight, setComposerHeight] = useState(0);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");

  const { displayMode: stageDisplayMode, setDisplayMode: setStageDisplayMode, desktopBridge, desktopStatus } =
    useStageDisplayMode();

  useEffect(() => {
    setDetailOpen(defaultDetailOpen);
    setDrawerOpen(embedded && defaultDetailOpen && compactDetailRef.current);
    setStageOpen(false);
    setStageExpanded(false);
    setStageDrawerOpen(false);
    setSelectedStageAgentId(null);
    setStageSurface("browser");
    setTakeoverTarget(null);
    setTakeoverBusyId(null);
    dismissedLocalActivityRef.current = 0;
    explicitStageLockRef.current = { pendingTopic: false, activityAt: 0 };
    setSearching(false);
    setQuery("");
    setDecisionsOpen(false);
    setDecisionEditor({ open: false, decision: null, draft: null });
    setJumpTarget(null);
    setHighlightedMessageId(null);
    decisionWithdrawCursorRef.current = stream.cursor;
  }, [embedded, defaultDetailOpen, topicId]);

  // Apply explicit live-stage focus requests (e.g. from the topbar status icon) after topic resets settle.
  useEffect(() => {
    if (!stageRequest) return;
    explicitStageLockRef.current = {
      pendingTopic: !topicLoadedRef.current,
      activityAt: latestLocalActivityAtRef.current,
    };
    if (stageRequest.agentId) setSelectedStageAgentId(stageRequest.agentId);
    if (stageRequest.surface) setStageSurface(stageRequest.surface);
    if (stageDisplayMode === "embedded") {
      if (compactDetailRef.current) {
        setStageDrawerOpen(true);
      } else {
        setDetailOpen(false);
        setStageOpen(true);
      }
    }
  }, [stageRequest, stageDisplayMode, topicId]);

  useEffect(() => {
    if (stream.cursor <= decisionWithdrawCursorRef.current) return;
    const fresh = stream.events.filter((event) => event.sequence > decisionWithdrawCursorRef.current);
    decisionWithdrawCursorRef.current = stream.cursor;
    if (!topicId) return;
    const subtopicIds = new Set(topic?.subtopics.map((item) => item.id) ?? []);
    const affected = fresh.some(
      (event) =>
        event.type === "message.withdrawn" &&
        event.subject?.topic_id &&
        (event.subject.topic_id === topicId || subtopicIds.has(event.subject.topic_id)),
    );
    if (affected) topicDecisions.reload();
  }, [stream.events, stream.cursor, topicId, topic, topicDecisions.reload]);

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
    };
  }, []);

  const decisionCountsByMessage = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of topicDecisions.items) {
      if (!item.source_message_id || item.source_restricted) continue;
      if (item.source_topic_id && topic && item.source_topic_id !== topic.id) continue;
      counts.set(item.source_message_id, (counts.get(item.source_message_id) ?? 0) + 1);
    }
    return counts;
  }, [topicDecisions.items, topic]);

  const activeDecisionCount = useMemo(
    () => topicDecisions.items.filter((item) => item.status === "active").length,
    [topicDecisions.items],
  );

  const triggerMessageJump = useCallback((messageId: string) => {
    setJumpTarget((prev) => ({ messageId, nonce: (prev?.nonce ?? 0) + 1 }));
    setHighlightedMessageId(messageId);
    if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
    highlightTimerRef.current = window.setTimeout(() => {
      setHighlightedMessageId((current) => (current === messageId ? null : current));
      highlightTimerRef.current = null;
    }, 2400);
  }, []);

  const jumpToLocalMessage = useCallback(
    async (messageId?: string, sequence?: number) => {
      if (searching) {
        setSearching(false);
        setQuery("");
      }
      const existing = conversation.messages.find(
        (item) => (messageId && item.id === messageId) || (sequence && item.sequence === sequence),
      );
      if (existing) {
        triggerMessageJump(existing.id);
        return;
      }
      if (sequence && sequence > 0) {
        const found = await conversation.actions.loadUntilSequence(sequence);
        if (found) {
          if (messageId) {
            triggerMessageJump(messageId);
          } else {
            pendingCrossTopicJumpRef.current = topic ? { topicId: topic.id, sequence } : null;
          }
          return;
        }
      }
      toast({ message: t("decision.sourceMissing") });
    },
    [searching, conversation.messages, conversation.actions, triggerMessageJump, topic, toast, t],
  );

  useEffect(() => {
    const pending = pendingCrossTopicJumpRef.current;
    if (!pending || !topic || pending.topicId !== topic.id || conversation.loading) return;
    const matched = conversation.messages.find(
      (item) =>
        (pending.messageId && item.id === pending.messageId) ||
        (pending.sequence && item.sequence === pending.sequence),
    );
    if (matched) {
      pendingCrossTopicJumpRef.current = null;
      triggerMessageJump(matched.id);
      return;
    }
    if (pending.sequence && conversation.hasEarlier && !conversation.loadingEarlier) {
      void conversation.actions.loadUntilSequence(pending.sequence).then((found) => {
        if (!found) {
          pendingCrossTopicJumpRef.current = null;
          toast({ message: t("decision.sourceMissing") });
        }
      });
    } else if (!conversation.hasEarlier) {
      pendingCrossTopicJumpRef.current = null;
      toast({ message: t("decision.sourceMissing") });
    }
  }, [
    topic,
    conversation.loading,
    conversation.messages,
    conversation.hasEarlier,
    conversation.loadingEarlier,
    conversation.actions,
    triggerMessageJump,
    toast,
    t,
  ]);

  const handleJumpToDecisionSource = useCallback(
    (decision: TopicDecision) => {
      if (decision.source_restricted) return;
      setDrawerOpen(false);
      setDecisionsOpen(false);
      if (decision.source_topic_id && topic && decision.source_topic_id !== topic.id) {
        pendingCrossTopicJumpRef.current = {
          topicId: decision.source_topic_id,
          messageId: decision.source_message_id,
          sequence: decision.source_sequence,
        };
        onSelectTopic(decision.source_topic_id);
        return;
      }
      void jumpToLocalMessage(decision.source_message_id, decision.source_sequence);
    },
    [topic, onSelectTopic, jumpToLocalMessage],
  );

  const openCreateDecision = useCallback(() => {
    setDecisionsOpen(false);
    setDecisionEditor({ open: true, decision: null, draft: null });
  }, []);

  const openRecordDecisionFromMessage = useCallback(
    (message: Message) => {
      setDecisionEditor({
        open: true,
        decision: null,
        draft: draftDecisionFromMessage(message, currentUserId),
      });
    },
    [currentUserId],
  );

  const openEditDecision = useCallback((decision: TopicDecision) => {
    setDecisionsOpen(false);
    setDecisionEditor({ open: true, decision, draft: null });
  }, []);

  const canConclude = useMemo(() => {
    if (!topic || !currentUserId) return undefined;
    return topic.participants.some((participant) => participant.kind === "user" && participant.id === currentUserId);
  }, [topic, currentUserId]);
  const canManage = topic ? canManageTopic(topic) : false;
  const canStart = canStartSubtopic(topic, currentUserId);
  const dormantSubtopic = isDormantSubtopic(topic);

  const people = useMemo(() => {
    const list: Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }> = agents.map((agent) => ({
      kind: "agent" as const,
      id: agent.id,
      name: agent.name,
      avatar: agent.avatar,
    }));
    for (const member of members) {
      list.push({
        kind: "user",
        id: member.user_id,
        name: member.display_name || member.email || member.user_id.slice(0, 8),
        avatar: member.avatar,
      });
    }
    return list;
  }, [agents, members]);

  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const filteredMessages = useMemo(() => {
    const term = query.trim().toLowerCase();
    if (!searching || !term) return conversation.messages;
    return conversation.messages.filter((message) => (message.body ?? "").toLowerCase().includes(term));
  }, [conversation.messages, searching, query]);

  const send = async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode) => {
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
      onTopicMutated?.();
      return true;
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      setSendError(localizeFailure(failure, "chat.sendFailed"));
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
      topicDecisions.reload();
      if (message.body?.trim()) {
        setRestoreDraftRequest((prev) => ({ text: message.body ?? "", seq: (prev?.seq ?? 0) + 1 }));
      }
      onTopicMutated?.();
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
        conversation.messages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [conversation.messages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );

  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, conversation.runs, agents, machines, mentions).length > 0,
    [topic, conversation.runs, agents, machines],
  );

  const [cancellingAll, setCancellingAll] = useState(false);
  const cancelAll = async () => {
    if (!topic || cancellingAll) return;
    setCancellingAll(true);
    try {
      await cancelTopicResponses(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.cancelAllFailed") });
    } finally {
      setCancellingAll(false);
    }
  };

  const activeRuns = useMemo(() => conversation.runs.filter((run) => isActiveRun(run.state)), [conversation.runs]);
  const [stopPending, setStopPending] = useState(false);
  const stopRuns = async (runIds: string[]) => {
    const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
    if (targets.length === 0 || stopPending) return;
    setStopPending(true);
    try {
      const results = await Promise.allSettled(targets.map((id) => cancelRun(config, id)));
      await conversation.actions.sync("delta");
      onTopicMutated?.();
      const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
      if (rejected) {
        toast({
          message: localizeFailure(rejected.reason instanceof ApiFailure ? rejected.reason : null, "chat.stopFailed"),
        });
      }
    } finally {
      setStopPending(false);
    }
  };

  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const retryRuns = async (runId: string) => {
    if (retryingRunId) return;
    setRetryingRunId(runId);
    try {
      await retryRun(config, runId);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      toast({
        message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.runNote.retryFailed"),
      });
    } finally {
      setRetryingRunId(null);
    }
  };

  const changeMode = async (mode: "directed" | "free") => {
    if (!topic || topic.mode === mode) return;
    try {
      const updated = await updateTopic(config, topic.id, { mode }, topic.version);
      conversation.actions.sync("delta");
      onTopicMutated?.();
      toast({ message: t("chat.modeSwitched", { mode: t(`topic.mode.${updated.mode}`) }) });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "chat.modeSwitchFailed") });
    }
  };

  const startDiscussion = async () => {
    if (!topic || startingSubtopic) return;
    setStartingSubtopic(true);
    try {
      await startSubtopic(config, topic.id);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
      toast({ message: t("subtopic.startedToast") });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "subtopic.startFailed") });
    } finally {
      setStartingSubtopic(false);
    }
  };

  const [statusUpdating, setStatusUpdating] = useState(false);
  const statusUpdatingRef = useRef(false);
  const changeStatus = async (status: TopicStatus) => {
    if (!topic || statusUpdatingRef.current) return;
    statusUpdatingRef.current = true;
    setStatusUpdating(true);
    try {
      await updateTopic(config, topic.id, { status }, topic.version);
      await conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    } finally {
      statusUpdatingRef.current = false;
      setStatusUpdating(false);
    }
  };

  const patchTopic = async (body: TopicUpdate) => {
    if (!topic) return;
    try {
      await updateTopic(config, topic.id, body, topic.version);
      conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  const changeVisibility = async (visibility: TopicVisibility) => {
    if (!topic) return;
    try {
      await updateTopic(config, topic.id, { visibility }, topic.version);
      conversation.actions.sync("delta");
      onTopicMutated?.();
      toast({ message: t("chat.visibilityChanged", { value: t(`topic.visibility.${visibility}`) }) });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  const titleCancelled = useRef(false);
  const startRename = () => {
    if (!topic) return;
    titleCancelled.current = false;
    setTitleDraft(topic.title);
    setRenaming(true);
  };
  const cancelRename = () => {
    titleCancelled.current = true;
    setRenaming(false);
  };
  const commitTitle = async () => {
    if (!topic) return;
    if (titleCancelled.current) return;
    titleCancelled.current = true;
    const next = titleDraft.trim();
    setRenaming(false);
    if (!next || next === topic.title) return;
    try {
      await updateTopic(config, topic.id, { title: next }, topic.version);
      conversation.actions.sync("delta");
      onTopicMutated?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "topic.renameFailed") });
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
      onTopicMutated?.();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      setDecideError({ id: operationId, message: localizeFailure(failure, "elev.decisionFailed") });
      void conversation.actions.refreshOperations();
    } finally {
      setDecidingId(null);
    }
  };

  const waitingDetail = (agentId: string) => {
    const pending = conversation.operations.some(
      (operation) => operation.agent_id === agentId && operation.state === "requested",
    );
    if (pending) return t("chat.presence.waitingApproval");
    const queuedWork = workStates.find((state) => state.item.agent_id === agentId && state.phase === "waiting");
    if (queuedWork) return t(queuedWork.reasonKey);
    const run = conversation.runs.find(
      (item) => item.agent_id === agentId && (item.state === "waiting" || item.state === "queued"),
    );
    if (!run) return undefined;
    if (run.state === "queued") return t("run.state.queued");
    return (run.waiting_reason ? t(`run.waiting.${run.waiting_reason}`) : "") || t("run.state.waiting");
  };

  const latestRunByAgent = useMemo(() => {
    const map = new Map<string, string>();
    for (const run of runHistory.runs) {
      if (!map.has(run.agent_id)) map.set(run.agent_id, run.id);
    }
    return map;
  }, [runHistory.runs]);

  useLayoutEffect(() => {
    const node = composerRef.current;
    if (!node) return;
    const measure = () => setComposerHeight(Math.ceil(node.getBoundingClientRect().height));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [topic?.id]);

  const agentParticipants = topic ? topic.participants.filter((item) => item.kind === "agent") : [];
  const userParticipants = topic ? topic.participants.filter((item) => item.kind === "user") : [];
  const headerAgents = agentParticipants.slice(0, HEADER_AGENT_LIMIT);
  const foldedAgents = agentParticipants.slice(HEADER_AGENT_LIMIT);
  const liveAgentId = headerAgents.find((participant) =>
    LIVE_PRESENCE.has(presence.get(participant.id)?.state ?? "idle"),
  )?.id;

  const machineById = useMemo(() => {
    const map = new Map<string, Machine>();
    for (const m of machines) map.set(m.id, m);
    return map;
  }, [machines]);

  const agentById = useMemo(() => {
    const map = new Map<string, Agent>();
    for (const a of agents) map.set(a.id, a);
    return map;
  }, [agents]);

  const workspacePoolEnabled = useMemo(
    () => machines.some((item) => Boolean(item.virtual_desktop_pool?.enabled)),
    [machines],
  );

  const topicLocalSessions = useMemo(() => {
    if (!topic) return [];
    const all = desktopStatus?.sessions ?? [];
    return all.filter((item) => {
      if (item.topicId === topic.id) return true;
      if (item.kind === "browser" && item.sessionName) {
        return agentParticipants.some((p) => {
          if (topicBrowserSessionName(topic.id, p.id) === item.sessionName) return true;
          const isBot = Boolean(p.is_bot || agentById.get(p.id)?.bot?.enabled);
          return isBot && botBrowserSessionName(p.id) === item.sessionName;
        });
      }
      return false;
    });
  }, [desktopStatus?.sessions, topic, agentParticipants, agentById]);

  const resolveAgentMachine = useCallback(
    (agentObj: Agent | undefined) => {
      if (!agentObj) return undefined;
      const runForAgent =
        conversation.runs.find((r) => r.agent_id === agentObj.id && isActiveRun(r.state) && r.machine_id) ??
        conversation.runs.find((r) => r.agent_id === agentObj.id && r.machine_id);
      if (runForAgent?.machine_id) {
        const m = machineById.get(runForAgent.machine_id);
        if (m) return m;
      }
      if (agentObj.machine_id) {
        const m = machineById.get(agentObj.machine_id);
        if (m) return m;
      }
      for (const slot of agentObj.runtime_pool?.slots ?? []) {
        if (slot.enabled && slot.machine_id && slot.runtime_kind !== "official") {
          const m = machineById.get(slot.machine_id);
          if (m) return m;
        }
      }
      return undefined;
    },
    [conversation.runs, machineById],
  );

  const stageAgents = useMemo<TopicStageAgentOption[]>(() => {
    if (!topic) return [];
    const list: TopicStageAgentOption[] = [];
    for (const participant of agentParticipants) {
      const agentObj = agentById.get(participant.id);
      const entry = directory.get("agent", participant.id);
      const machine = resolveAgentMachine(agentObj);
      const isBot = Boolean(participant.is_bot || agentObj?.bot?.enabled);
      const canRemoteVDesktop = isBot && workspacePoolEnabled;
      const hasOnlyOfficialSlots =
        Boolean(agentObj?.runtime_pool?.slots?.length) &&
        !agentObj!.runtime_pool!.slots.some((slot) => slot.enabled && slot.runtime_kind !== "official");
      const isOfficial = agentObj?.runtime_kind === "official" || (hasOnlyOfficialSlots && !machine);
      const isOtherUsersDesktop = Boolean(
        machine?.kind === "desktop" && machine.owner_user_id && machine.owner_user_id !== currentUserId,
      );
      if ((isOfficial && !canRemoteVDesktop) || (!canRemoteVDesktop && isOtherUsersDesktop)) continue;
      if (!agentObj && !topicLocalSessions.some((s) => s.agentId === participant.id)) continue;
      const hasLocalActive = topicLocalSessions.some((s) => s.active && (!s.agentId || s.agentId === participant.id));
      const hasRunActive = conversation.runs.some((r) => r.agent_id === participant.id && isActiveRun(r.state));
      const poolOnly = (isOfficial || isOtherUsersDesktop) && canRemoteVDesktop;
      list.push({
        id: participant.id,
        name: entry.name,
        avatar: entry.avatar,
        active: hasLocalActive || hasRunActive,
        virtualDesktopEnabled: Boolean(machine?.virtual_desktop?.enabled || canRemoteVDesktop),
        officialBotPoolOnly: poolOnly,
        machineName: machine?.name,
        machineState: poolOnly ? "online" : (machine?.daemon_state ?? agentObj?.runtime?.machine_state ?? "unknown"),
      });
    }
    return list;
  }, [topic, agentParticipants, agentById, directory, resolveAgentMachine, workspacePoolEnabled, currentUserId, topicLocalSessions, conversation.runs]);

  const hasBotParticipant = useMemo(
    () => agentParticipants.some((p) => Boolean(p.is_bot || agentById.get(p.id)?.bot?.enabled)),
    [agentParticipants, agentById],
  );
  const topicTakeoversState = useTopicTakeovers(config, topic?.id ?? "", {
    enabled: Boolean(topic?.id && hasBotParticipant),
    stream,
  });
  const topicTakeovers = topicTakeoversState.data ?? [];
  const takeoverById = useMemo(() => {
    const map = new Map<string, BotTakeover>();
    for (const item of topicTakeovers) map.set(item.id, item);
    return map;
  }, [topicTakeovers]);
  const activeTakeovers = useMemo(
    () => topicTakeovers.filter((item) => item.status === "pending" || item.status === "in_control"),
    [topicTakeovers],
  );

  const effectiveStageAgent = useMemo(() => {
    if (selectedStageAgentId) {
      const explicit = stageAgents.find((item) => item.id === selectedStageAgentId);
      if (explicit) return explicit;
    }
    const activeTakeoverAgentId =
      activeTakeovers.find((item) => item.status === "in_control")?.agent_id ?? activeTakeovers[0]?.agent_id;
    if (activeTakeoverAgentId) {
      const found = stageAgents.find((item) => item.id === activeTakeoverAgentId);
      if (found) return found;
    }
    const localSessionAgentId = topicLocalSessions.find((s) => s.active && s.agentId)?.agentId;
    if (localSessionAgentId) {
      const found = stageAgents.find((item) => item.id === localSessionAgentId);
      if (found) return found;
    }
    const activeRunAgentId = activeRuns[0]?.agent_id;
    if (activeRunAgentId) {
      const found = stageAgents.find((item) => item.id === activeRunAgentId);
      if (found) return found;
    }
    return stageAgents[0] ?? null;
  }, [selectedStageAgentId, stageAgents, activeTakeovers, topicLocalSessions, activeRuns]);

  const selectedAgentRecord = effectiveStageAgent ? agentById.get(effectiveStageAgent.id) : undefined;
  const selectedAgentMachine = resolveAgentMachine(selectedAgentRecord);
  const isLocalDesktopHost = Boolean(
    desktopBridge &&
      selectedAgentMachine?.kind === "desktop" &&
      (!selectedAgentMachine.owner_user_id || selectedAgentMachine.owner_user_id === currentUserId),
  );

  const localDesktopSession = useMemo(() => {
    const matched = topicLocalSessions.find(
      (item) => item.kind === "desktop" && (!effectiveStageAgent || !item.agentId || item.agentId === effectiveStageAgent.id),
    );
    return matched ?? null;
  }, [topicLocalSessions, effectiveStageAgent]);

  const isOtherUsersDesktop = Boolean(
    selectedAgentMachine?.kind === "desktop" &&
      selectedAgentMachine.owner_user_id &&
      selectedAgentMachine.owner_user_id !== currentUserId,
  );
  const availableSurfaces = useMemo<TopicStageSurface[]>(() => {
    if (effectiveStageAgent?.officialBotPoolOnly || isOtherUsersDesktop) return ["virtual"];
    const list: TopicStageSurface[] = ["browser"];
    if (effectiveStageAgent?.virtualDesktopEnabled || topicLocalSessions.some((s) => s.kind === "virtual")) {
      list.push("virtual");
    }
    if (
      supportsHostDesktopSurface(selectedAgentMachine, {
        isOfficial: effectiveStageAgent?.officialBotPoolOnly,
        isOtherUsersDesktop,
        hasLocalDesktopSession: Boolean(localDesktopSession),
      })
    ) {
      list.push("desktop");
    }
    return list;
  }, [
    effectiveStageAgent?.officialBotPoolOnly,
    effectiveStageAgent?.virtualDesktopEnabled,
    isOtherUsersDesktop,
    topicLocalSessions,
    selectedAgentMachine,
    localDesktopSession,
  ]);

  const resolvedStageSurface: TopicStageSurface = availableSurfaces.includes(stageSurface)
    ? stageSurface
    : availableSurfaces[0] ?? "browser";

  const hasActiveLocalTopicSession = topicLocalSessions.some((s) => s.active);
  const latestLocalActivityAt = topicLocalSessions.reduce((max, item) => Math.max(max, item.updatedAt ?? 0), 0);
  latestLocalActivityAtRef.current = latestLocalActivityAt;
  const useNativeFloatingStage = Boolean(isLocalDesktopHost && desktopBridge && stageDisplayMode === "window");

  const prevStageModeRef = useRef<StageDisplayMode>(stageDisplayMode);
  useEffect(() => {
    if (prevStageModeRef.current === "window" && stageDisplayMode === "embedded") {
      dismissedLocalActivityRef.current = 0;
    }
    prevStageModeRef.current = stageDisplayMode;
  }, [stageDisplayMode]);

  // Keep React's topic stage closed when Electron's native floating window owns the stage.
  useEffect(() => {
    if (!useNativeFloatingStage) return;
    setStageOpen(false);
    setStageDrawerOpen(false);
    setStageExpanded(false);
  }, [useNativeFloatingStage]);

  // Follow fresh local browser/desktop/vdesktop activity when the embedded topic stage panel is already open,
  // preserving explicit session picks until genuinely newer activity arrives.
  useEffect(() => {
    if (!topic || stageDisplayMode !== "embedded") return;
    if (!hasActiveLocalTopicSession) return;
    if (explicitStageLockRef.current.pendingTopic) {
      explicitStageLockRef.current = {
        pendingTopic: false,
        activityAt: latestLocalActivityAt,
      };
      return;
    }
    if (
      latestLocalActivityAt <= dismissedLocalActivityRef.current ||
      latestLocalActivityAt <= explicitStageLockRef.current.activityAt
    ) {
      return;
    }
    const newest = topicLocalSessions.find((s) => s.active);
    if (!newest) return;
    if (newest.agentId) setSelectedStageAgentId(newest.agentId);
    if (newest.kind === "virtual") setStageSurface("virtual");
    else if (newest.kind === "desktop") setStageSurface("desktop");
    else if (newest.kind === "browser") setStageSurface("browser");
  }, [topic, stageDisplayMode, hasActiveLocalTopicSession, latestLocalActivityAt, topicLocalSessions]);

  const handleSelectStageAgent = useCallback((agentId: string) => {
    explicitStageLockRef.current = { pendingTopic: false, activityAt: latestLocalActivityAtRef.current };
    setSelectedStageAgentId(agentId);
  }, []);

  const handleSelectStageSurface = useCallback((surface: TopicStageSurface) => {
    explicitStageLockRef.current = { pendingTopic: false, activityAt: latestLocalActivityAtRef.current };
    setStageSurface(surface);
  }, []);

  const primaryActiveTakeover = useMemo(() => {
    if (takeoverTarget?.takeoverId) {
      const targeted = takeoverById.get(takeoverTarget.takeoverId);
      if (
        targeted &&
        (targeted.status === "pending" || targeted.status === "in_control") &&
        (!effectiveStageAgent || targeted.agent_id === effectiveStageAgent.id)
      ) {
        return targeted;
      }
    }
    const forAgent = effectiveStageAgent
      ? activeTakeovers.filter((item) => item.agent_id === effectiveStageAgent.id)
      : activeTakeovers;
    return forAgent.find((item) => item.status === "in_control") ?? forAgent[0] ?? null;
  }, [activeTakeovers, effectiveStageAgent, takeoverById, takeoverTarget?.takeoverId]);

  const effectiveStageSessionName = useMemo(() => {
    if (!topic || !effectiveStageAgent) return "";
    if (resolvedStageSurface === "virtual") return VIRTUAL_DESKTOP_STAGE_SESSION;
    if (resolvedStageSurface === "desktop") return HOST_DESKTOP_STAGE_SESSION;
    if (
      takeoverTarget?.sessionName &&
      !isVirtualDesktopStageSession(takeoverTarget.sessionName) &&
      !isHostDesktopStageSession(takeoverTarget.sessionName) &&
      primaryActiveTakeover?.id === takeoverTarget.takeoverId
    ) {
      return takeoverTarget.sessionName;
    }
    const isBot = Boolean(selectedAgentRecord?.bot?.enabled || directory.get("agent", effectiveStageAgent.id).isBot);
    if (isBot) {
      return botBrowserSessionName(effectiveStageAgent.id);
    }
    return topicBrowserSessionName(topic.id, effectiveStageAgent.id);
  }, [
    topic,
    effectiveStageAgent,
    resolvedStageSurface,
    takeoverTarget?.sessionName,
    takeoverTarget?.takeoverId,
    primaryActiveTakeover?.id,
    selectedAgentRecord?.bot?.enabled,
    directory,
  ]);

  const showEmbeddedStageColumn =
    !isCreating &&
    Boolean(topic) &&
    stageAgents.length > 0 &&
    stageDisplayMode === "embedded" &&
    stageOpen &&
    !compactDetail;

  const showFloatingStageWindow =
    !isCreating &&
    Boolean(topic) &&
    stageAgents.length > 0 &&
    stageDisplayMode === "window" &&
    stageOpen &&
    !useNativeFloatingStage;

  const showExpandedStageDialog =
    !isCreating && Boolean(topic) && stageAgents.length > 0 && stageExpanded && !useNativeFloatingStage;

  const showEmbeddedStageDrawer = stageDrawerOpen && stageDisplayMode === "embedded";

  const stageViewportVisible =
    showEmbeddedStageColumn ||
    showEmbeddedStageDrawer ||
    showFloatingStageWindow ||
    showExpandedStageDialog;

  const remoteStageSupported = Boolean(
    topic && effectiveStageAgent && effectiveStageAgent.machineState !== "offline",
  );
  const remoteStageUnsupportedReason =
    effectiveStageAgent?.machineState === "offline" ? "machine_offline" : !effectiveStageAgent ? "machine_missing" : null;

  const remoteStage = useTopicRemoteStage({
    config,
    topicId: topic?.id ?? null,
    agentId: effectiveStageAgent?.id ?? null,
    sessionName: effectiveStageSessionName,
    takeoverId: primaryActiveTakeover?.id,
    supported: remoteStageSupported,
    unsupportedReason: remoteStageUnsupportedReason,
    active: stageViewportVisible,
    expanded: showExpandedStageDialog,
    onControlError: (reason, controllerName) => {
      if (reason === "stage_control_occupied" || reason === "takeover_already_controlled") {
        toast({
          message: controllerName
            ? t("bot.takeover.occupiedToast", { name: controllerName })
            : t("bot.takeover.occupiedGeneric"),
          tone: "error",
        });
        return;
      }
      const key =
        errorReasonKey("conflict", reason) ??
        errorReasonKey("precondition_failed", reason) ??
        errorReasonKey("forbidden", reason);
      toast({ message: t(key ?? "error.conflict"), tone: "error" });
    },
    onControlChanged: () => {
      topicTakeoversState.reload();
    },
  });

  const handleStageModeChange = useCallback(
    (nextMode: StageDisplayMode) => {
      const targetLocalId =
        topicLocalSessions.find((s) => s.kind === resolvedStageSurface)?.id ?? topicLocalSessions[0]?.id ?? "";
      const modeUpdate = setStageDisplayMode(nextMode);
      if (nextMode === "window") {
        if (isLocalDesktopHost && desktopBridge) {
          setStageOpen(false);
          setStageDrawerOpen(false);
          setStageExpanded(false);
          void modeUpdate.then(() => desktopBridge.open("mini", targetLocalId || undefined));
          return;
        }
        void modeUpdate;
        setStageDrawerOpen(false);
        setStageOpen(true);
        return;
      }
      void modeUpdate;
      dismissedLocalActivityRef.current = 0;
      setStageExpanded(false);
      if (compactDetailRef.current) {
        setStageDrawerOpen(true);
      } else {
        setDetailOpen(false);
        setStageOpen(true);
      }
    },
    [
      topicLocalSessions,
      resolvedStageSurface,
      setStageDisplayMode,
      isLocalDesktopHost,
      desktopBridge,
    ],
  );

  const handleToggleStageButton = useCallback(() => {
    if (useNativeFloatingStage && desktopBridge) {
      if (desktopStatus?.visible && desktopStatus.mode !== "collapsed") {
        void desktopBridge.hide();
      } else {
        const targetLocalId =
          topicLocalSessions.find((s) => s.kind === resolvedStageSurface)?.id ?? topicLocalSessions[0]?.id ?? "";
        void desktopBridge.open("mini", targetLocalId || undefined);
      }
      return;
    }
    if (stageDisplayMode === "window") {
      setStageOpen((prev) => {
        if (prev) setStageExpanded(false);
        return !prev;
      });
      return;
    }
    if (compactDetail) {
      setStageDrawerOpen((prev) => !prev);
      return;
    }
    setStageOpen((prev) => {
      const next = !prev;
      if (next) setDetailOpen(false);
      else dismissedLocalActivityRef.current = Math.max(dismissedLocalActivityRef.current, latestLocalActivityAt);
      return next;
    });
  }, [
    useNativeFloatingStage,
    stageDisplayMode,
    desktopBridge,
    desktopStatus?.visible,
    desktopStatus?.mode,
    topicLocalSessions,
    resolvedStageSurface,
    compactDetail,
    latestLocalActivityAt,
  ]);

  const handleCloseStage = useCallback(() => {
    dismissedLocalActivityRef.current = Math.max(dismissedLocalActivityRef.current, latestLocalActivityAt);
    setStageOpen(false);
    setStageDrawerOpen(false);
    setStageExpanded(false);
  }, [latestLocalActivityAt]);

  const handleSaveStageScreenshot = useCallback(async () => {
    try {
      await remoteStage.saveScreenshot(primaryActiveTakeover?.id);
      toast({ message: t("bot.desktop.screenshotSaved") });
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unavailable"), tone: "error" });
    }
  }, [remoteStage, primaryActiveTakeover?.id, toast, t, localizeFailure]);

  const workspaceId = config.workspaceId ?? "";

  const replaceTopicTakeover = useCallback(
    (updated: BotTakeover) => {
      topicTakeoversState.setData((prev) => {
        if (!prev) return [updated];
        const exists = prev.some((item) => item.id === updated.id);
        return exists ? prev.map((item) => (item.id === updated.id ? updated : item)) : [updated, ...prev];
      });
    },
    [topicTakeoversState],
  );

  const canOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => stageAgents.some((item) => item.id === takeover.agent_id),
    [stageAgents],
  );

  const openTakeoverInTopicStage = useCallback(
    (takeover: BotTakeover) => {
      const requested = takeover.session_name?.trim() || botBrowserSessionName(takeover.agent_id);
      const targetSurface: TopicStageSurface = isVirtualDesktopStageSession(requested)
        ? "virtual"
        : isHostDesktopStageSession(requested)
          ? "desktop"
          : "browser";
      setSelectedStageAgentId(takeover.agent_id);
      setStageSurface(targetSurface);
      setTakeoverTarget({ takeoverId: takeover.id, sessionName: requested });
      setDetailOpen(false);
      if (useNativeFloatingStage && desktopBridge && targetSurface !== "virtual") {
        void desktopBridge.open("expanded");
      } else {
        setStageExpanded(true);
      }
      return targetSurface === "virtual"
        ? VIRTUAL_DESKTOP_STAGE_SESSION
        : targetSurface === "desktop"
          ? HOST_DESKTOP_STAGE_SESSION
          : requested;
    },
    [useNativeFloatingStage, desktopBridge],
  );

  const handleOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => {
      openTakeoverInTopicStage(takeover);
    },
    [openTakeoverInTopicStage],
  );

  const handleTakeTakeoverScreen = useCallback(
    async (takeover: BotTakeover) => {
      if (!workspaceId) return;
      const requested = takeover.session_name?.trim() || botBrowserSessionName(takeover.agent_id);
      const useLocalNative = useNativeFloatingStage && Boolean(desktopBridge) && !isVirtualDesktopStageSession(requested);
      if (useLocalNative && desktopBridge) {
        setTakeoverBusyId(takeover.id);
        try {
          const updated = await startBotTakeover(config, workspaceId, takeover.agent_id, takeover.id);
          replaceTopicTakeover(updated);
          await desktopBridge.open("expanded");
        } catch (error) {
          toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.conflict"), tone: "error" });
          topicTakeoversState.reload();
        } finally {
          setTakeoverBusyId(null);
        }
        return;
      }
      const nextSession = openTakeoverInTopicStage(takeover);
      const targetStageAgent = stageAgents.find((item) => item.id === takeover.agent_id);
      if (targetStageAgent && targetStageAgent.machineState !== "offline") {
        remoteStage.acquireControl(takeover.id, nextSession, takeover.agent_id);
      }
    },
    [
      workspaceId,
      useNativeFloatingStage,
      desktopBridge,
      config,
      replaceTopicTakeover,
      toast,
      localizeFailure,
      topicTakeoversState,
      openTakeoverInTopicStage,
      stageAgents,
      remoteStage.acquireControl,
    ],
  );

  const handleReleaseTakeover = useCallback(
    async (takeover: BotTakeover) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        if (remoteStage.youAreController) {
          remoteStage.releaseControl();
        }
        const updated = await releaseBotTakeover(config, workspaceId, takeover.agent_id, takeover.id);
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        toast({ message: t("bot.takeover.releasedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      workspaceId,
      remoteStage.youAreController,
      remoteStage.releaseControl,
      config,
      replaceTopicTakeover,
      toast,
      t,
      localizeFailure,
      topicTakeoversState,
    ],
  );

  const handleCompleteTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await completeBotTakeover(
          config,
          workspaceId,
          takeover.agent_id,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        void conversation.actions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("bot.takeover.completedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      workspaceId,
      config,
      replaceTopicTakeover,
      conversation.actions,
      onTopicMutated,
      toast,
      t,
      localizeFailure,
      topicTakeoversState,
    ],
  );

  const handleSkipTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await skipBotTakeover(
          config,
          workspaceId,
          takeover.agent_id,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        void conversation.actions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("bot.takeover.skippedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      workspaceId,
      config,
      replaceTopicTakeover,
      conversation.actions,
      onTopicMutated,
      toast,
      t,
      localizeFailure,
      topicTakeoversState,
    ],
  );

  const anchoredTakeoverIds = useMemo(() => {
    const ids = new Set<string>();
    for (const message of conversation.messages) {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] === "bot_takeover" && typeof meta["takeover_id"] === "string") {
        ids.add(meta["takeover_id"]);
      }
    }
    return ids;
  }, [conversation.messages]);

  const unanchoredActiveTakeovers = useMemo(
    () => activeTakeovers.filter((item) => !anchoredTakeoverIds.has(item.id)),
    [activeTakeovers, anchoredTakeoverIds],
  );

  const renderTakeoverSystemNote = useCallback(
    (message: { id: string; created_at: string; meta?: Record<string, unknown> }) => {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] !== "bot_takeover") return null;
      const takeoverId = typeof meta["takeover_id"] === "string" ? meta["takeover_id"] : "";
      if (!takeoverId) return null;
      const item = takeoverById.get(takeoverId);
      if (!item) return null;
      return (
        <div className="mx-4 my-2 desk:mx-6">
          <BotTakeoverCard
            takeover={item}
            currentUserId={currentUserId}
            canManage={canManage}
            canOpenScreen={canOpenTakeoverScreen(item)}
            defaultSessionName={botBrowserSessionName(item.agent_id)}
            busy={takeoverBusyId === item.id}
            onTakeScreen={(tk) => void handleTakeTakeoverScreen(tk)}
            onOpenScreen={handleOpenTakeoverScreen}
            onRelease={(tk) => void handleReleaseTakeover(tk)}
            onComplete={(tk, note) => void handleCompleteTakeover(tk, note)}
            onSkip={(tk, note) => void handleSkipTakeover(tk, note)}
          />
        </div>
      );
    },
    [
      takeoverById,
      currentUserId,
      canManage,
      canOpenTakeoverScreen,
      takeoverBusyId,
      handleTakeTakeoverScreen,
      handleOpenTakeoverScreen,
      handleReleaseTakeover,
      handleCompleteTakeover,
      handleSkipTakeover,
    ],
  );

  const stageButtonPressed = useNativeFloatingStage
    ? Boolean(desktopStatus?.visible && desktopStatus.mode !== "collapsed")
    : stageViewportVisible;
  const stageHasPendingTakeover = activeTakeovers.length > 0 && !remoteStage.youAreController;
  const stageHasLiveDot =
    hasActiveLocalTopicSession || remoteStage.youAreController || remoteStage.streamState === "live" || stageHasPendingTakeover;

  const failure = conversation.failure ?? listFailure;
  const quoteToDraft = useCallback(
    (snippet: { text: string; mentionName?: string }, closeDrawer = false) => {
      if (!topic) return;
      enqueueDraftSnippet(topic.id, snippet);
      toast({ message: t("run.changes.quotedToast") });
      if (closeDrawer) setDrawerOpen(false);
    },
    [topic, toast, t],
  );
  const handleReviewed = useCallback(() => {
    toast({ message: t("run.changes.reviewedToast") });
  }, [toast, t]);
  const detailVisible = detailOpen && !compactDetail && !showEmbeddedStageColumn;
  const resourcesPending = Boolean(topic) && !topicResources.settled;
  const detailPending = detailVisible && Boolean(topicId) && !conversation.failure && (!topic || resourcesPending);
  const showDetailColumn = !isCreating && detailVisible && Boolean(topicId) && (Boolean(topic) || detailPending);

  useEffect(() => {
    onSidePanelChange?.(showEmbeddedStageColumn || showDetailColumn);
  }, [onSidePanelChange, showEmbeddedStageColumn, showDetailColumn]);
  const showNewStage =
    isCreating || (allowEmptyNewStage && !topicId && !keepUnselected && !failure && !conversation.loading && !listLoading);

  return (
    <>
      <div
        className={cn(
          "chat-layout",
          embedded && "no-rail",
          compactRail && "is-compact-rail",
          showEmbeddedStageColumn ? "has-stage" : !showDetailColumn && "no-detail",
        )}
        data-stream-status={stream.status}
        data-layout-vt={skipEntrance ? "true" : undefined}
        style={railWidth !== undefined ? ({ "--rail-w": `${railWidth}px` } as React.CSSProperties) : undefined}
      >
        {rail}

        <section className="chat" aria-label={showNewStage ? t("topics.new") : (topic?.title ?? t("nav.topics"))}>
          {showNewStage ? (
            <div
              data-compact-rail={compactRail ? "true" : undefined}
              className={cn("chat-head chat-head-minimal", !compactRail && "desk:hidden")}
            >
              <div className="chat-title">
                <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
                {onOpenRail ? (
                  <span className={cn(!compactRail && "desk:hidden")}>
                    <button
                      type="button"
                      className="icon-btn"
                      aria-label={t("nav.topics")}
                      aria-expanded={railOpen}
                      onClick={onOpenRail}
                    >
                      <MessageSquare className="ic" aria-hidden="true" />
                    </button>
                  </span>
                ) : null}
                <div className="right desk:hidden">
                  <TopbarBotDock compact />
                  <NotificationBell />
                </div>
              </div>
            </div>
          ) : (
            <div className="chat-head">
              <div className="chat-title">
                {!embedded ? <SidebarTrigger className="chat-nav-btn desk:hidden" aria-label={t("nav.workspace")} /> : null}
                {parentTopicId ? (
                  <button
                    type="button"
                    className="icon-btn chat-nav-btn"
                    aria-label={t("chat.back")}
                    title={t("chat.back")}
                    onClick={() => onSelectTopic(parentTopicId)}
                  >
                    <ArrowLeft className="ic" aria-hidden="true" />
                  </button>
                ) : null}
                {onOpenRail ? (
                  <span className={cn("chat-nav-btn", !compactRail && "desk:hidden", parentTopicId && !compactRail && "hidden")}>
                    <button
                      type="button"
                      className="icon-btn"
                      aria-label={t("nav.topics")}
                      aria-expanded={railOpen}
                      onClick={onOpenRail}
                    >
                      <MessageSquare className="ic" aria-hidden="true" />
                    </button>
                  </span>
                ) : null}
                {renaming && topic ? (
                  <input
                    className="chat-title-input"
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
                        event.stopPropagation();
                        cancelRename();
                      }
                    }}
                    onBlur={() => void commitTitle()}
                  />
                ) : (
                  <div className="chat-title-name">
                    <h1>{topic?.title ?? t("nav.topics")}</h1>
                    {topic && canManage ? (
                      <button
                        type="button"
                        className="chat-title-edit"
                        aria-label={t("topic.rename")}
                        title={t("topic.rename")}
                        onClick={startRename}
                      >
                        <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                      </button>
                    ) : null}
                  </div>
                )}
                {topic || !embedded ? <span aria-hidden="true" className="chat-row-break" /> : null}
                {topic ? (
                  canManage ? (
                    <TopicStatusMenu
                      status={topic.status}
                      onSelect={(status) => void changeStatus(status)}
                      trigger={({ open }) => (
                        <button
                          type="button"
                          aria-label={`${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                          aria-expanded={open}
                          disabled={statusUpdating}
                          className={cn(
                            badgeVariants({ variant: "outline" }),
                            "chat-status group/status inline-flex h-7 cursor-pointer gap-1 rounded-full border-transparent bg-transparent px-1.5 text-mini font-medium text-ink-2 transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring hover:border-line hover:bg-surface-2 hover:text-ink disabled:pointer-events-none disabled:opacity-60 desk:gap-1.5 desk:px-2.5",
                            open && "border-line bg-surface-2 text-ink",
                          )}
                        >
                          <TopicStatusIcon status={topic.status} />
                          <span className="hidden desk:inline">{t(`topic.status.${topic.status}`)}</span>
                          <ChevronDown
                            className="hidden h-3 w-3 flex-none text-ink-4 transition-transform duration-150 group-data-[state=open]/status:rotate-180 desk:inline"
                            aria-hidden="true"
                          />
                        </button>
                      )}
                    />
                  ) : (
                    <span
                      className={cn(
                        badgeVariants({ variant: "outline" }),
                        "chat-status inline-flex h-7 gap-1 rounded-full border-transparent bg-transparent px-1.5 text-mini font-medium text-ink-2 desk:gap-1.5 desk:px-2.5",
                      )}
                    >
                      <TopicStatusIcon status={topic.status} />
                      <span className="hidden desk:inline">{t(`topic.status.${topic.status}`)}</span>
                    </span>
                  )
                ) : null}
                {topic ? (
                  <div className="presence">
                    {userParticipants.slice(0, 2).map((participant) => (
                      <UserAvatar
                        key={participant.id}
                        name={directory.get("user", participant.id).name}
                        avatar={directory.get("user", participant.id).avatar}
                        size={26}
                        className="pres-user"
                      />
                    ))}
                    {userParticipants.length > 0 && agentParticipants.length > 0 ? <span className="pres-sep" /> : null}
                    {headerAgents.map((participant) => {
                      const entry = presence.get(participant.id);
                      const agentEntry = directory.get("agent", participant.id);
                      const openRun =
                        topic.mode === "free" && latestRunByAgent.has(participant.id)
                          ? () => onOpenRun(topic.id, latestRunByAgent.get(participant.id)!)
                          : undefined;
                      return (
                        <AgentPresence
                          key={participant.id}
                          who={agentWho(participant.id)}
                          avatar={agentEntry.avatar}
                          name={agentEntry.name}
                          state={entry?.state ?? "idle"}
                          detail={entry?.state === "waiting" ? waitingDetail(participant.id) : undefined}
                          className={participant.id === liveAgentId ? undefined : "is-tight"}
                          onActivate={openRun}
                          href={openRun ? undefined : (entityHref("agent", participant.id) ?? undefined)}
                          activateLabel={t("chat.run.open")}
                        />
                      );
                    })}
                    {foldedAgents.length > 0 ? (
                      <span
                        className="pres-more"
                        title={foldedAgents.map((participant) => directory.get("agent", participant.id).name).join("、")}
                      >
                        <span aria-hidden="true">+{foldedAgents.length}</span>
                        <span className="sr-only">{t("chat.presence.folded", { count: foldedAgents.length })}</span>
                      </span>
                    ) : null}
                  </div>
                ) : null}
                {topic &&
                topic.mode === "free" &&
                topic.participants.some((item) => item.kind === "user" && item.id === currentUserId) &&
                (topic.pending_work > 0 || conversation.runs.some((run) => ["queued", "leased", "running", "waiting"].includes(run.state))) ? (
                  <button
                    type="button"
                    className="pres-stop"
                    disabled={cancellingAll}
                    title={t("chat.cancelAll")}
                    aria-label={t("chat.cancelAll")}
                    aria-busy={cancellingAll || undefined}
                    onClick={() => void cancelAll()}
                  >
                    {cancellingAll ? (
                      <MosaicSpinner size={12} />
                    ) : (
                      <Square className="size-2.5 fill-current" strokeWidth={0} aria-hidden="true" />
                    )}
                  </button>
                ) : null}
                {!embedded || (topic && stageAgents.length > 0) ? (
                  <div
                    data-has-stage={topic && stageAgents.length > 0 ? "true" : undefined}
                    className={cn(
                      "chat-secondary-actions flex items-center",
                      !(topic && stageAgents.length > 0) && "desk:hidden",
                    )}
                  >
                    {!embedded ? (
                      <span className="inline-flex items-center gap-0.5 desk:hidden">
                        <TopbarBotDock compact />
                        <NotificationBell />
                      </span>
                    ) : null}
                    {topic && stageAgents.length > 0 ? (
                      <button
                        type="button"
                        className={cn("icon-btn relative", stageButtonPressed && "is-on")}
                        title={t("chat.stage.title")}
                        aria-label={t("chat.stage.title")}
                        aria-pressed={stageButtonPressed}
                        onClick={handleToggleStageButton}
                      >
                        <Monitor className="ic" aria-hidden="true" />
                        {stageHasLiveDot ? (
                          <span
                            className={cn(
                              "absolute right-1.5 top-1.5 size-1.5 rounded-full",
                              stageHasPendingTakeover ? "bg-warn" : "bg-brand-500",
                            )}
                            aria-hidden="true"
                          />
                        ) : null}
                      </button>
                    ) : null}
                  </div>
                ) : null}
                <div className="right">
                  {topic ? (
                    <button
                      type="button"
                      data-slot="header-decisions-button"
                      className={cn("icon-btn relative", decisionsOpen && "is-on")}
                      title={t("detail.decisions")}
                      aria-label={t("detail.decisions")}
                      aria-pressed={decisionsOpen}
                      onClick={() => setDecisionsOpen(true)}
                    >
                      <BookmarkCheck className="ic" aria-hidden="true" />
                      {activeDecisionCount > 0 ? (
                        <span
                          className="absolute right-1 top-1 min-w-[14px] rounded-full bg-brand-500 px-1 text-center text-[9px] font-semibold leading-[14px] tabular-nums text-white"
                          aria-hidden="true"
                        >
                          {activeDecisionCount > 9 ? "9+" : activeDecisionCount}
                        </span>
                      ) : null}
                    </button>
                  ) : null}
                  {topic ? (
                    <button
                      type="button"
                      className={cn("icon-btn chat-search-desktop", searching && "is-on")}
                      title={t("chat.search")}
                      aria-label={t("chat.search")}
                      aria-pressed={searching}
                      onClick={() => {
                        setSearching((value) => !value);
                        setQuery("");
                      }}
                    >
                      <Search className="ic" aria-hidden="true" />
                    </button>
                  ) : null}
                  <button
                    type="button"
                    className={cn("icon-btn", (compactDetail ? drawerOpen : detailVisible) && "is-on")}
                    title={t("chat.detail")}
                    aria-label={t("chat.detail")}
                    aria-pressed={compactDetail ? drawerOpen : detailVisible}
                    onClick={() => {
                      if (compactDetail) {
                        setDrawerOpen(true);
                      } else {
                        setDetailOpen((value) => {
                          const next = !value;
                          if (next) setStageOpen(false);
                          return next;
                        });
                      }
                    }}
                  >
                    <PanelRight className="ic" aria-hidden="true" />
                  </button>
                  {topic || (onOpenRail && parentTopicId) ? (
                    <span className="inline-flex desk:hidden">
                      <Menu
                        align="end"
                        panelClassName="min-w-[180px]"
                        trigger={({ open }) => (
                          <button
                            type="button"
                            className={cn("icon-btn", (open || searching) && "is-on")}
                            title={t("common.more")}
                            aria-label={t("common.more")}
                            aria-expanded={open}
                          >
                            <MoreHorizontal className="ic" aria-hidden="true" />
                          </button>
                        )}
                      >
                        {({ close }) => (
                          <>
                            {topic ? (
                              <MenuItem
                                icon={<Search className="ic" aria-hidden="true" />}
                                active={searching}
                                onSelect={() => {
                                  close();
                                  setSearching((value) => !value);
                                  setQuery("");
                                }}
                              >
                                {t("chat.search")}
                              </MenuItem>
                            ) : null}
                            {topic && canManage ? (
                              <MenuItem
                                icon={<Pencil className="ic" aria-hidden="true" />}
                                onSelect={() => {
                                  close();
                                  startRename();
                                }}
                              >
                                {t("topic.rename")}
                              </MenuItem>
                            ) : null}
                            {onOpenRail && parentTopicId ? (
                              <MenuItem
                                icon={<MessageSquare className="ic" aria-hidden="true" />}
                                onSelect={() => {
                                  close();
                                  onOpenRail();
                                }}
                              >
                                {t("nav.topics")}
                              </MenuItem>
                            ) : null}
                          </>
                        )}
                      </Menu>
                    </span>
                  ) : null}
                  {embedded && onExpandFullPage && topic ? (
                    <button
                      type="button"
                      className="icon-btn hidden desk:inline-flex"
                      title={t("topics.drawer.expandPage")}
                      aria-label={t("topics.drawer.expandPage")}
                      onClick={() => onExpandFullPage(topic.id)}
                    >
                      <Maximize2 className="ic" aria-hidden="true" />
                    </button>
                  ) : null}
                  {onClose ? (
                    <button
                      type="button"
                      className="icon-btn"
                      title={t("common.close")}
                      aria-label={t("common.close")}
                      onClick={onClose}
                    >
                      <X className="ic" aria-hidden="true" />
                    </button>
                  ) : null}
                </div>
              </div>

              {searching ? (
                <div className="search-box animate-rise" style={{ minWidth: 0 }}>
                  <Search className="ic" aria-hidden="true" />
                  <input
                    autoFocus
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Escape") {
                        event.preventDefault();
                        event.stopPropagation();
                        setSearching(false);
                        setQuery("");
                      }
                    }}
                    placeholder={t("chat.search")}
                    aria-label={t("chat.search")}
                    title={t("chat.searchScope", { count: conversation.messages.length })}
                  />
                  {query ? (
                    <span className="small muted mono">
                      {filteredMessages.length}/{conversation.messages.length}
                    </span>
                  ) : null}
                  <button
                    type="button"
                    className="text-ink-4 transition-colors hover:text-ink"
                    aria-label={t("common.close")}
                    onClick={() => {
                      setSearching(false);
                      setQuery("");
                    }}
                  >
                    <X className="h-3.5 w-3.5" aria-hidden="true" />
                  </button>
                </div>
              ) : null}
            </div>
          )}

          {!embedded && stream.status === "reconnecting" ? (
            <div className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-5 py-1.5 text-tiny text-warn" role="status">
              <span className="sdot warn" aria-hidden="true" />
              {t("chat.stream.reconnecting")}
            </div>
          ) : !embedded && stream.status === "error" ? (
            <div className="flex items-center gap-2 border-b border-err-line bg-err-bg px-5 py-1.5 text-tiny text-err" role="status">
              <span className="sdot err" aria-hidden="true" />
              {t("chat.stream.offline")}
              <button type="button" className="ml-auto font-semibold underline" onClick={stream.retry}>
                {t("common.refresh")}
              </button>
            </div>
          ) : null}

          {failure && topic ? (
            <div className="px-5 pt-3">
              <ErrorNotice failure={failure} onRetry={() => void conversation.actions.sync("full")} />
            </div>
          ) : null}

          {topic && dormantSubtopic ? (
            <SubtopicStartBanner
              canStart={canStart}
              starting={startingSubtopic}
              onStart={() => void startDiscussion()}
            />
          ) : null}

          {showNewStage ? (
            <NewTopicStage
              config={config}
              currentUserId={currentUserId}
              currentUserName={currentUserName}
              agents={agents}
              members={members}
              groups={groups}
              projects={projects}
              onCreated={(created) => onTopicCreated?.(created)}
            />
          ) : topic ? (
            <div className="chat-stage" style={{ "--composer-h": `${composerHeight}px` } as React.CSSProperties}>
              <MessageStream
                key={topic.id}
                viewportId={embedded ? `sheet-stream-${topic.id}` : undefined}
                topic={topic}
                config={config}
                messages={filteredMessages}
                workStates={workStates}
                runs={conversation.runs}
                operations={conversation.operations}
                directory={directory}
                currentUserId={currentUserId}
                decidingId={decidingId}
                decideFailure={decideError?.message ?? null}
                onDecide={(operation, decision) => void decide(operation.id, decision)}
                onStopRun={(run) => void stopRuns([run.id])}
                onRetryRun={(id) => void retryRuns(id)}
                retryingRunId={retryingRunId}
                onOpenRun={(id) => onOpenRun(topic.id, id)}
                onOpenSubtopic={onSelectTopic}
                onDownload={onDownloadAttachment}
                onPreviewAttachment={onPreviewAttachment}
                searching={searching && query.trim().length > 0}
                hasEarlier={conversation.hasEarlier}
                loadingEarlier={conversation.loadingEarlier}
                onLoadEarlier={() => void conversation.actions.loadEarlier()}
                deliveries={deliveries}
                onWithdrawMessage={(message) => void withdrawUserMessage(message)}
                withdrawingMessageId={withdrawingMessageId}
                onInterruptForMessage={(runIds) => void stopRuns(runIds)}
                interruptingRuns={stopPending}
                renderSystemNote={hasBotParticipant ? renderTakeoverSystemNote : undefined}
                afterMessages={
                  unanchoredActiveTakeovers.length > 0 ? (
                    <div className="mx-4 mt-2 flex flex-col gap-2 desk:mx-6" aria-live="polite">
                      {unanchoredActiveTakeovers.map((tk) => (
                        <BotTakeoverCard
                          key={tk.id}
                          takeover={tk}
                          currentUserId={currentUserId}
                          canManage={canManage}
                          canOpenScreen={canOpenTakeoverScreen(tk)}
                          defaultSessionName={botBrowserSessionName(tk.agent_id)}
                          busy={takeoverBusyId === tk.id}
                          onTakeScreen={(item) => void handleTakeTakeoverScreen(item)}
                          onOpenScreen={handleOpenTakeoverScreen}
                          onRelease={(item) => void handleReleaseTakeover(item)}
                          onComplete={(item, note) => void handleCompleteTakeover(item, note)}
                          onSkip={(item, note) => void handleSkipTakeover(item, note)}
                        />
                      ))}
                    </div>
                  ) : null
                }
                onSubmitInteraction={async (messageId, blockId, payload) => {
                  await conversation.actions.submitInteraction(messageId, blockId, payload);
                  onTopicMutated?.();
                }}
                onQuickReply={async (text, replyTo) => {
                  const mentions =
                    replyTo.author_kind === "agent" &&
                    topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
                      ? [replyTo.author_id]
                      : undefined;
                  await conversation.actions.send(text, { mentions });
                  onTopicMutated?.();
                }}
                onRecordDecision={openRecordDecisionFromMessage}
                decisionCountsByMessage={decisionCountsByMessage}
                onOpenDecisions={() => setDecisionsOpen(true)}
                jumpTarget={jumpTarget}
                highlightedMessageId={highlightedMessageId}
                onQuoteToDraft={(snippet) => quoteToDraft(snippet)}
              />
              <div className="chat-composer" ref={composerRef}>
                {topic.mode === "free" ? (
                  <FreeModePlanDock
                    runs={runHistory.runs}
                    directory={directory}
                    config={config}
                    onOpenRun={(id) => onOpenRun(topic.id, id)}
                  />
                ) : null}
                <Composer
                  directory={directory}
                  presence={presence}
                  sending={sending}
                  failure={sendError}
                  activeRuns={activeRuns.length}
                  onStop={() => void stopRuns(activeRuns.map((run) => run.id))}
                  attachments={attachmentDraft.items}
                  onUpload={attachmentDraft.upload}
                  onRemoveAttachment={attachmentDraft.remove}
                  onPreviewAttachment={onPreviewAttachment}
                  draftId={topic.id}
                  onRestoreAttachments={attachmentDraft.restore}
                  onAttachExisting={attachmentDraft.attach}
                  config={config}
                  topicId={topic.id}
                  topicResources={topicResources.items}
                  onSend={send}
                  canInterrupt={canInterruptComposer}
                  restoreDraftRequest={restoreDraftRequest}
                  onOpenSubtopic={() => setSubtopicOpen(true)}
                />
              </div>
            </div>
          ) : failure ? (
            <div className="grid flex-1 place-items-center px-6">
              <StatePanel
                kind="error"
                title={t("state.error.title")}
                body={t(failure.messageKey)}
                action={
                  <Button size="sm" onClick={() => void conversation.actions.sync("full")}>
                    {t("common.refresh")}
                  </Button>
                }
              />
            </div>
          ) : conversation.loading ? (
            <div className="grid flex-1 place-items-center px-6">
              <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
            </div>
          ) : (
            <div className="grid flex-1 place-items-center px-6">
              <StatePanel kind="empty" title={t("chat.selectTopic")} />
            </div>
          )}
        </section>

        {showEmbeddedStageColumn && topic ? (
          <TopicStagePanel
            agents={stageAgents}
            selectedAgentId={effectiveStageAgent?.id ?? null}
            onSelectAgent={handleSelectStageAgent}
            displayMode={stageDisplayMode}
            onDisplayModeChange={handleStageModeChange}
            surface={resolvedStageSurface}
            surfaces={availableSurfaces}
            onSurfaceChange={handleSelectStageSurface}
            remoteStage={remoteStage}
            onExpand={() => setStageExpanded(true)}
            onSaveScreenshot={() => void handleSaveStageScreenshot()}
            onClose={handleCloseStage}
          />
        ) : !showNewStage && topic && !resourcesPending ? (
          <TopicDetail
            className={cn(!detailOpen && "is-collapsed")}
            topic={topic}
            directory={directory}
            runs={runHistory.runs}
            runHistory={runHistory}
            onOpenRun={(id) => onOpenRun(topic.id, id)}
            projectName={topic.project_id ? projectName(topic.project_id) : undefined}
            statusBusy={statusUpdating}
            decisions={topicDecisions}
            onCreateDecision={openCreateDecision}
            onEditDecision={openEditDecision}
            onOpenDecisions={() => setDecisionsOpen(true)}
            onJumpToDecisionSource={handleJumpToDecisionSource}
            resources={topicResources}
            config={config}
            onPreviewAttachment={onPreviewAttachment}
            onDownloadAttachment={onDownloadAttachment}
            onOpenResources={() => setResourcesOpen(true)}
            canConclude={canConclude}
            canManage={canManage}
            people={people}
            projects={projects}
            onStatusChange={(status) => void changeStatus(status)}
            onOwnerChange={(owner) => void patchTopic({ owner })}
            onVisibilityChange={(visibility) => void changeVisibility(visibility)}
            onModeChange={(mode) => void changeMode(mode)}
            onProjectChange={(projectId) => void patchTopic({ project_id: projectId })}
            onOpenSubtopic={onSelectTopic}
            onInvite={() => setParticipantOpen(true)}
            onConclusion={() => setConclusionOpen(true)}
            onQuoteToDraft={(snippet) => quoteToDraft(snippet)}
            onReviewed={handleReviewed}
          />
        ) : detailPending ? (
          <TopicDetailSkeleton />
        ) : null}
      </div>

      {topic && (showFloatingStageWindow || showExpandedStageDialog) ? (
        <TopicStageWindow
          presentation={showExpandedStageDialog ? "expanded" : "floating"}
          topicTitle={topic.title}
          agent={effectiveStageAgent}
          agents={stageAgents}
          onSelectAgent={handleSelectStageAgent}
          surface={resolvedStageSurface}
          surfaces={availableSurfaces}
          onSurfaceChange={handleSelectStageSurface}
          remoteStage={remoteStage}
          onDockEmbedded={() => handleStageModeChange("embedded")}
          onToggleExpanded={(next) => {
            setStageExpanded(next);
            if (!next && stageDisplayMode === "embedded") {
              if (compactDetailRef.current) setStageDrawerOpen(true);
              else setStageOpen(true);
            }
          }}
          onSaveScreenshot={() => void handleSaveStageScreenshot()}
          onClose={handleCloseStage}
        />
      ) : null}

      <Drawer open={showEmbeddedStageDrawer} onClose={handleCloseStage} title={t("chat.stage.title")}>
        {topic && stageAgents.length > 0 ? (
          <TopicStagePanel
            className="border-l-0"
            agents={stageAgents}
            selectedAgentId={effectiveStageAgent?.id ?? null}
            onSelectAgent={handleSelectStageAgent}
            displayMode={stageDisplayMode}
            onDisplayModeChange={handleStageModeChange}
            surface={resolvedStageSurface}
            surfaces={availableSurfaces}
            onSurfaceChange={handleSelectStageSurface}
            remoteStage={remoteStage}
            onExpand={() => {
              setStageDrawerOpen(false);
              setStageExpanded(true);
            }}
            onSaveScreenshot={() => void handleSaveStageScreenshot()}
            onClose={handleCloseStage}
          />
        ) : null}
      </Drawer>

      {topic ? (
        <SubtopicDialog
          open={subtopicOpen}
          config={config}
          topic={topic}
          agents={agents}
          members={members}
          onClose={() => setSubtopicOpen(false)}
          onCreated={(subtopic) => {
            setSubtopicOpen(false);
            toast({ message: t("chat.subtopicCreated") });
            void conversation.actions.sync("delta");
            onTopicMutated?.();
            onSelectTopic(subtopic.id);
          }}
        />
      ) : null}

      {topic ? (
        <ParticipantDialog
          open={participantOpen}
          config={config}
          topic={topic}
          agents={agents}
          members={members}
          currentUserId={currentUserId}
          onClose={() => setParticipantOpen(false)}
          onUpdated={() => {
            void conversation.actions.sync("delta");
            onTopicMutated?.();
          }}
          onFailure={() => undefined}
        />
      ) : null}

      {topic ? (
        <ConclusionDialog
          open={conclusionOpen}
          config={config}
          subtopicId={topic.id}
          onClose={() => setConclusionOpen(false)}
          onPosted={() => {
            setConclusionOpen(false);
            toast({ message: t("subtopic.conclusionPosted") });
            void conversation.actions.sync("delta");
            onTopicMutated?.();
          }}
        />
      ) : null}

      <ResourceDialog
        open={resourcesOpen}
        onClose={() => setResourcesOpen(false)}
        state={topicResources}
        config={config}
        onPreview={onPreviewAttachment}
        onDownload={onDownloadAttachment}
      />

      {topic ? (
        <DecisionLedgerDialog
          open={decisionsOpen}
          onClose={() => setDecisionsOpen(false)}
          state={topicDecisions}
          directory={directory}
          onCreate={openCreateDecision}
          onEdit={openEditDecision}
          onJumpToSource={handleJumpToDecisionSource}
        />
      ) : null}

      {topic ? (
        <DecisionEditorDialog
          open={decisionEditor.open}
          config={config}
          topicId={topic.id}
          topicTitle={topic.title}
          currentUserId={currentUserId}
          people={people}
          decision={decisionEditor.decision}
          draft={decisionEditor.draft}
          onClose={() => setDecisionEditor({ open: false, decision: null, draft: null })}
          onSaved={(saved, created, requestScope) => {
            if (requestScope !== decisionScopeRef.current) return;
            topicDecisions.upsert(saved, requestScope);
            setDecisionEditor({ open: false, decision: null, draft: null });
            toast({ message: t(created ? "decision.createdToast" : "decision.updatedToast") });
          }}
          onDeleted={(deletedId, requestScope) => {
            if (requestScope !== decisionScopeRef.current) return;
            topicDecisions.remove(deletedId, requestScope);
            setDecisionEditor({ open: false, decision: null, draft: null });
            toast({ message: t("decision.deletedToast") });
          }}
        />
      ) : null}

      <Drawer open={drawerOpen} onClose={() => setDrawerOpen(false)} title={t("chat.detail")}>
        {!showNewStage && topic && !resourcesPending ? (
          <TopicDetail
            className="is-inline"
            topic={topic}
            directory={directory}
            runs={runHistory.runs}
            runHistory={runHistory}
            onOpenRun={(id) => onOpenRun(topic.id, id)}
            projectName={topic.project_id ? projectName(topic.project_id) : undefined}
            statusBusy={statusUpdating}
            decisions={topicDecisions}
            onCreateDecision={() => {
              setDrawerOpen(false);
              openCreateDecision();
            }}
            onEditDecision={(decision) => {
              setDrawerOpen(false);
              openEditDecision(decision);
            }}
            onOpenDecisions={() => {
              setDrawerOpen(false);
              setDecisionsOpen(true);
            }}
            onJumpToDecisionSource={handleJumpToDecisionSource}
            resources={topicResources}
            config={config}
            onPreviewAttachment={onPreviewAttachment}
            onDownloadAttachment={onDownloadAttachment}
            onOpenResources={() => {
              setDrawerOpen(false);
              setResourcesOpen(true);
            }}
            canConclude={canConclude}
            canManage={canManage}
            people={people}
            projects={projects}
            onStatusChange={(status) => void changeStatus(status)}
            onOwnerChange={(owner) => void patchTopic({ owner })}
            onVisibilityChange={(visibility) => void changeVisibility(visibility)}
            onModeChange={(mode) => void changeMode(mode)}
            onProjectChange={(projectId) => void patchTopic({ project_id: projectId })}
            onOpenSubtopic={(id) => {
              setDrawerOpen(false);
              onSelectTopic(id);
            }}
            onInvite={() => {
              setDrawerOpen(false);
              setParticipantOpen(true);
            }}
            onConclusion={() => {
              setDrawerOpen(false);
              setConclusionOpen(true);
            }}
            onQuoteToDraft={(snippet) => quoteToDraft(snippet, true)}
            onReviewed={handleReviewed}
          />
        ) : topic ? (
          <TopicDetailSkeleton className="is-inline" />
        ) : null}
      </Drawer>
    </>
  );
}
