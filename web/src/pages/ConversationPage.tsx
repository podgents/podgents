import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { ArrowLeft, ChevronDown, MessageSquare, PanelRight, Pencil, Search, Square, X } from "lucide-react";

import {} from "@/components/shell/AppShell";
import { ErrorNotice } from "@/components/ErrorNotice";
import { usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { Drawer } from "@/components/ui/drawer";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { badgeVariants } from "@/components/ui/badge";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentPresence } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Composer } from "@/components/topics/Composer";
import { MessageStream } from "@/components/topics/MessageStream";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { NewTopicStage } from "@/components/topics/NewTopicStage";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ConclusionDialog, SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import { TopicDetail } from "@/components/topics/TopicDetail";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { EMPTY_TOPIC_FILTERS, type TopicFilters } from "@/components/topics/TopicFilterMenu";
import { TopicRail } from "@/components/topics/TopicRail";
import { TopicCardsView } from "@/components/topics/TopicCardsView";
import { RailSplitter, useRailWidth } from "@/components/topics/RailSplitter";
import { readTopicLayout, writeTopicLayout, type TopicLayoutMode } from "@/lib/topicLayout";
import { buildDirectory } from "@/components/topics/directory";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
import { useTopicResources } from "@/hooks/useTopicResources";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation, useTopicList } from "@/hooks/useConversation";
import { useAgents, useMachines, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useMembers } from "@/hooks/useMembers";
import { useI18n } from "@/lib/i18n";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import { forgetLastTopic, readLastTopic, rememberLastTopic } from "@/lib/lastTopic";
import type { PresenceState } from "@/lib/presence";
import { applyWorkStates, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import { errorReasonKey } from "@/lib/messages";
import { useSession } from "@/lib/session";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import { useOptionalNotifications } from "@/providers/notifications";
import { useUnread } from "@/providers/unread";
import { agentWho } from "@/lib/agentIdentity";
import { navigate, replaceHash } from "@/lib/router";
import { ApiFailure } from "@/lib/errors";
import {
  cancelRun,
  cancelTopicResponses,
  downloadFile,
  isActiveRun,
  retryRun,
  startSubtopic,
  updateTopic,
  type MessageAttachment,
  type ParticipantKind,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
  type TopicVisibility,
} from "@/lib/conversation";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { useBelow } from "@/hooks/use-mobile";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { cn } from "@/lib/cn";

/** Agent chips that keep a face in the header; the rest fold into a count. */
const HEADER_AGENT_LIMIT = 4;
/** States that earn a caption: an agent is doing something, blocked, or failed. */
const LIVE_PRESENCE = new Set<PresenceState>(["thinking", "working", "waiting", "error"]);

/**
 * Topic page.
 *
 * Three columns: topic list, conversation, details. Narrow screens keep the conversation and move the rest into drawers.
 * Presence and delivery progress come from SSE events and topic snapshots; run details open above the conversation.
 */
export function ConversationPage({
  topicId,
  runId = null,
  creating = false,
}: {
  topicId: string | null;
  runId?: string | null;
  creating?: boolean;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  // Half-open watchdog: the timeout comes from `limits.event_stream_heartbeat_seconds`,
  // returning null when absent instead of guessing a default heartbeat.
  const metaState = useMeta(session.config);
  const stream = useEventStream(session.config, Boolean(session.config.workspaceId && session.config.token), {
    stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta),
  });
  // Filter conditions are shared by both rail instances; the running filter also narrows the server list.
  const [topicFilters, setTopicFilters] = useState<TopicFilters>(EMPTY_TOPIC_FILTERS);
  const layoutScope = `${session.config.workspaceId ?? ""}:${session.user?.id ?? ""}`;
  const [layout, setLayout] = useState<TopicLayoutMode>(() => readTopicLayout(layoutScope));
  useEffect(() => {
    setLayout(readTopicLayout(layoutScope));
  }, [layoutScope]);
  const changeLayout = useCallback(
    (next: TopicLayoutMode) => {
      setLayout(next);
      writeTopicLayout(layoutScope, next);
    },
    [layoutScope],
  );
  const activeSplitTopicId = layout === "split" ? topicId : null;
  const topicList = useTopicList(session.config, stream.events, stream.cursor, { running: topicFilters.runningOnly });
  const conversation = useConversation(session.config, activeSplitTopicId, stream);
  const agentsState = useAgents(session.config);
  const machinesState = useMachines(session.config);
  const groupsState = useWorkGroups(session.config);
  const projectsState = useProjects(session.config);
  // Archived projects still name the topics and apps that reference them.
  const archivedProjectsState = useProjects(session.config, true);
  const appsState = useApps(session.config);
  const { members } = useMembers(session.config);
  const runHistory = useTopicRunHistory(session.config, activeSplitTopicId, conversation.runs);
  const attachmentDraft = useAttachmentDraft(session.config);
  const topicResources = useTopicResources(session.config, activeSplitTopicId, conversation.messages.at(-1)?.id);

  const [localCreating, setLocalCreating] = useState(false);
  const topic = conversation.topic;
  const isCreating = !topicId && (creating || localCreating);
  usePageCrumb(isCreating ? [t("topics.new")] : layout === "split" && topic ? [topic.title] : null);
  const directory = useMemo(
    () => buildDirectory(topic, members, agentsState.data ?? []),
    [topic, members, agentsState.data],
  );

  // Real progress: delivery is not execution, so "working" only while a run executes.
  const workStates = useMemo<WorkProgress[]>(
    () => describeWorkItems(conversation.workItems, conversation.runs, agentsState.data ?? [], machinesState.data ?? []),
    [conversation.workItems, conversation.runs, agentsState.data, machinesState.data],
  );
  // Pending work shows "waiting" instead of the previous round's "done".
  const presence = useMemo(() => applyWorkStates(conversation.presence, workStates), [conversation.presence, workStates]);

  // Machine online state follows heartbeats; work changes trigger a refetch instead of polling.
  const waitingSignature = useMemo(
    () => workStates
      .filter((state) => state.phase === "waiting")
      .map((state) => `${state.item.id}:${state.reasonKey}`)
      .join("|"),
    [workStates],
  );
  const reloadMachines = machinesState.reload;
  useEffect(() => {
    if (!waitingSignature) return;
    reloadMachines();
  }, [waitingSignature, reloadMachines]);

  // Register watermarks on load: unseen topics start here and only later growth hints.
  const { observe: observeTopics, markRead: markTopicRead } = useUnread();
  useEffect(() => {
    observeTopics(topicList.topics);
  }, [topicList.topics, observeTopics]);

  // The open topic counts as read up to its watermark and never shows a new-message dot.
  const openTopicId = conversation.topic?.id ?? null;
  const parentTopicId = topic?.parent_topic_id ?? null;
  const openWatermark = conversation.topic?.watermark ?? 0;
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  /** The topic whose run notifications were already cleared on this visit. */
  const clearedTopicRef = useRef<string | null>(null);
  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    markTopicRead(openTopicId, openWatermark);
    if (clearedTopicRef.current === openTopicId) return;
    clearedTopicRef.current = openTopicId;
    // Clear once per visit: repeating it on every watermark change would write the same state again.
    void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
  }, [openTopicId, openWatermark, markTopicRead, markNotificationsForTopic]);

  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [startingSubtopic, setStartingSubtopic] = useState(false);
  const [participantOpen, setParticipantOpen] = useState(false);
  const [conclusionOpen, setConclusionOpen] = useState(false);
  const compactDetail = useBelow(1100);
  const [detailOpen, setDetailOpen] = useState(false);
  /** The dialog that lists every resource of the topic, grouped by kind. */
  const [resourcesOpen, setResourcesOpen] = useState(false);
  /** Narrow-screen topic rail, opened from the topic button in the header. */
  const [railOpen, setRailOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [searching, setSearching] = useState(false);
  const [query, setQuery] = useState("");
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  /** Composer height; the conversation scrolls underneath it, so its content needs the same bottom room. */
  const composerRef = useRef<HTMLDivElement | null>(null);
  const [composerHeight, setComposerHeight] = useState(0);
  const [decideError, setDecideError] = useState<{ id: string; message: string } | null>(null);
  /** Attachment being previewed; images also carry the message's image list for paging. */
  const [previewAttachment, setPreviewAttachment] = useState<MessageAttachment | null>(null);
  const [previewGallery, setPreviewGallery] = useState<MessageAttachment[] | undefined>(undefined);
  const [renaming, setRenaming] = useState(false);
  const [titleDraft, setTitleDraft] = useState("");

  const currentUserId = session.user?.id ?? null;
  const openPreview = useCallback((attachment: MessageAttachment, gallery?: MessageAttachment[]) => {
    setPreviewAttachment(attachment);
    setPreviewGallery(gallery);
  }, []);
  const closePreview = useCallback(() => {
    setPreviewAttachment(null);
    setPreviewGallery(undefined);
  }, []);
  // The rail and the conversation split at a width this person dragged to; both are per-browser choices.
  const rail = useRailWidth();
  // Posting a conclusion requires being a subtopic participant, decided by the server.
  const canConclude = useMemo(() => {
    if (!topic || !currentUserId) return undefined;
    return topic.participants.some((participant) => participant.kind === "user" && participant.id === currentUserId);
  }, [topic, currentUserId]);
  // Editing topic info uses the same gate: participants, plus the owner of an agent created here.
  const canManageTopic = useCallback(
    (item: Topic) => {
      if (!currentUserId) return false;
      if (item.participants.some((participant) => participant.kind === "user" && participant.id === currentUserId)) {
        return true;
      }
      if (item.owner.kind !== "agent") return false;
      return (agentsState.data ?? []).some((agent) => agent.id === item.owner.id && agent.created_by === currentUserId);
    },
    [currentUserId, agentsState.data],
  );
  const canManage = topic ? canManageTopic(topic) : false;
  // Starting is limited to the creator, owner, or a participant; the server verifies both roles and visibility.
  const canStart = canStartSubtopic(topic, currentUserId);
  const dormantSubtopic = isDormantSubtopic(topic);
  // Owner candidates are workspace agents and members; the server adds the new owner as participant.
  const people = useMemo(() => {
    const list: Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }> = (
      agentsState.data ?? []
    ).map((agent) => ({
      kind: "agent" as const,
      id: agent.id,
      name: agent.name,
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
  }, [agentsState.data, members]);
  // Failure text prefers the server reason, then the error code; "not eligible" is never called "rejected".
  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const projectName = useCallback(
    (id: string) =>
      [...(projectsState.data ?? []), ...(archivedProjectsState.data ?? [])].find((project) => project.id === id)?.name,
    [projectsState.data, archivedProjectsState.data],
  );
  // Apps reach a topic through its project; the rail only needs the links and labels.
  const railApps = useMemo(
    () => (appsState.data ?? []).map((app) => ({ id: app.id, name: app.name, projectIds: app.project_ids })),
    [appsState.data],
  );

  // Without a selection the section reopens the topic this person left open, falling back to the first
  // visible topic when nothing is remembered; after archiving it stays unselected.
  const [keepUnselected, setKeepUnselected] = useState(false);
  const lastTopicScope = `${session.config.workspaceId ?? ""}:${currentUserId ?? ""}`;
  /** Topic opened from the remembered value; only that address falls back when it fails to load. */
  const restoredTopicRef = useRef<string | null>(null);
  useEffect(() => {
    if (layout !== "split") return;
    if (topicId) {
      if (localCreating) setLocalCreating(false);
      if (keepUnselected) setKeepUnselected(false);
      return;
    }
    if (creating || localCreating || keepUnselected || topicList.topics.length === 0) return;
    const remembered = readLastTopic(lastTopicScope);
    // A fully loaded list settles whether the remembered topic still exists; a paged list may
    // simply not hold it yet, so the conversation opens it directly.
    const known = remembered !== null && (topicList.hasMore || topicList.topics.some((item) => item.id === remembered));
    if (remembered && !known) forgetLastTopic(lastTopicScope);
    const target = known ? remembered : topicList.topics[0]?.id;
    if (target) {
      restoredTopicRef.current = known ? target : null;
      replaceHash(`topics/${target}`);
    }
  }, [layout, topicId, creating, localCreating, keepUnselected, topicList.topics, topicList.hasMore, lastTopicScope]);

  // Only a topic that actually loaded is remembered, and only in the workspace it belongs to:
  // a workspace switch keeps the previous topic in state for one render.
  useEffect(() => {
    if (!topic || topic.id !== topicId || topic.workspace_id !== session.config.workspaceId) return;
    restoredTopicRef.current = null;
    rememberLastTopic(lastTopicScope, topic.id);
  }, [topic, topicId, lastTopicScope, session.config.workspaceId]);

  // A remembered topic that no longer exists or became invisible is dropped, and the section
  // falls back to the first topic instead of parking on an error the user never navigated to.
  const conversationFailureCode = conversation.failure?.code;
  useEffect(() => {
    if (conversationFailureCode !== "not_found" || !topicId) return;
    if (restoredTopicRef.current !== topicId) return;
    restoredTopicRef.current = null;
    forgetLastTopic(lastTopicScope);
    const fallback = topicList.topics.find((item) => item.id !== topicId)?.id;
    replaceHash(fallback ? `topics/${fallback}` : "topics");
  }, [conversationFailureCode, topicId, lastTopicScope, topicList.topics]);

  const filteredMessages = useMemo(() => {
    const term = query.trim().toLowerCase();
    if (!searching || !term) return conversation.messages;
    return conversation.messages.filter((message) => (message.body ?? "").toLowerCase().includes(term));
  }, [conversation.messages, searching, query]);

  const openTopic = (id: string) => {
    setLocalCreating(false);
    navigate(`topics/${id}`);
  };

  const openNewTopic = () => {
    setKeepUnselected(false);
    setLocalCreating(true);
    setSearching(false);
    setQuery("");
    navigate("topics/new");
  };

  const openPlaza = () => {
    setLocalCreating(false);
    navigate("topics/plaza");
  };

  const send = async (text: string, mentions: string[]) => {
    setSending(true);
    setSendError(null);
    try {
      // Attachments travel as `attachment:<id>` references in the body and are not sent twice.
      await conversation.actions.send(text, {
        mentions,
        clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
      });
      attachmentDraft.reset();
      return true;
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      // On failure the body, attachments and draft all stay in place.
      setSendError(localizeFailure(failure, "chat.sendFailed"));
      return false;
    } finally {
      setSending(false);
    }
  };


  const download = async (attachment: MessageAttachment) => {
    try {
      await downloadFile(session.config, attachment.file_id, attachment.name);
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "chat.attachmentDownloadFailed") });
    }
  };

  const [cancellingAll, setCancellingAll] = useState(false);
  const cancelAll = async () => {
    if (!topic || cancellingAll) return;
    setCancellingAll(true);
    try {
      await cancelTopicResponses(session.config, topic.id);
      await conversation.actions.sync("delta");
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.cancelAllFailed") });
    } finally {
      setCancellingAll(false);
    }
  };

  // A run can be stopped at any time instead of waiting for it to finish.
  // Queued runs are settled by the control plane; running ones record a cancel request first.
  const activeRuns = useMemo(
    () => conversation.runs.filter((run) => isActiveRun(run.state)),
    [conversation.runs],
  );
  const [stopPending, setStopPending] = useState(false);
  const stopRuns = async (runIds: string[]) => {
    // A run that already asked to cancel may ask again, so a silent executor still gets settled.
    const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
    if (targets.length === 0 || stopPending) return;
    setStopPending(true);
    try {
      const results = await Promise.allSettled(targets.map((id) => cancelRun(session.config, id)));
      // "Cancelling" comes from the run's cancel_requested_at, not a local guess.
      await conversation.actions.sync("delta");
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
  // Retry is the same entry as stop: the server decides whether the run may be queued again,
  // and the snapshot refresh replaces the failure with the new attempt.
  const retryRuns = async (runId: string) => {
    if (retryingRunId) return;
    setRetryingRunId(runId);
    try {
      await retryRun(session.config, runId);
      await conversation.actions.sync("delta");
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
      const updated = await updateTopic(session.config, topic.id, { mode }, topic.version);
      conversation.actions.sync("delta");
      toast({ message: t("chat.modeSwitched", { mode: t(`topic.mode.${updated.mode}`) }) });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "chat.modeSwitchFailed") });
    }
  };

  // Pin and archive record timestamps server-side; a refetch applies the new order immediately.
  const setTopicPinned = async (item: Topic, pinned: boolean) => {
    try {
      await updateTopic(session.config, item.id, { pinned });
      await topicList.reload();
      if (topic?.id === item.id) void conversation.actions.sync("delta");
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  /**
   * Archiving returns to no selection: the archived topic leaves the right side and nothing else opens.
   * `replaceHash` avoids a new history entry, so a refresh cannot return to it.
   */
  const setTopicArchived = async (item: Topic, archived: boolean) => {
    try {
      await updateTopic(session.config, item.id, { archived });
      if (archived && topicId === item.id) {
        setKeepUnselected(true);
        forgetLastTopic(lastTopicScope);
        replaceHash("topics");
      }
      await topicList.reload();
      if (archived) topicList.remove(item.id);
      if (!archived && topic?.id === item.id) void conversation.actions.sync("delta");
      toast({ message: t(archived ? "topics.archiveHint" : "topics.restoreHint") });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  const startDiscussion = async () => {
    if (!topic || startingSubtopic) return;
    setStartingSubtopic(true);
    try {
      await startSubtopic(session.config, topic.id);
      await conversation.actions.sync("delta");
      toast({ message: t("subtopic.startedToast") });
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "subtopic.startFailed") });
    } finally {
      setStartingSubtopic(false);
    }
  };

  const changeStatus = async (status: TopicStatus) => {
    if (!topic) return;
    try {
      await updateTopic(session.config, topic.id, { status }, topic.version);
      conversation.actions.sync("delta");
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  // Owner, visibility, speaking mode and project are topic fields; after a change the server snapshot wins,
  // so a stale version or missing permission keeps the old value and shows the reason.
  const patchTopic = async (body: TopicUpdate) => {
    if (!topic) return;
    try {
      await updateTopic(session.config, topic.id, body, topic.version);
      conversation.actions.sync("delta");
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: localizeFailure(failure, "error.unknown") });
    }
  };

  // Visibility also changes subtopics, so the scope is stated explicitly.
  const changeVisibility = async (visibility: TopicVisibility) => {
    if (!topic) return;
    try {
      await updateTopic(session.config, topic.id, { visibility }, topic.version);
      conversation.actions.sync("delta");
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
      await updateTopic(session.config, topic.id, { title: next }, topic.version);
      conversation.actions.sync("delta");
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
      // A decision resumes the run, so refetch for the latest work and run state.
      void conversation.actions.sync("delta");
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      // Failures stay on their card: a server refusal such as missing eligibility is stated plainly.
      setDecideError({ id: operationId, message: localizeFailure(failure, "elev.decisionFailed") });
      // Eligibility may just have been revoked: refetch instead of keeping a stale can_decide.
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
    // Before work is claimed there is no run; the reason comes from machine and agent state.
    const queuedWork = workStates.find((state) => state.item.agent_id === agentId && state.phase === "waiting");
    if (queuedWork) return t(queuedWork.reasonKey);
    const run = conversation.runs.find(
      (item) => item.agent_id === agentId && (item.state === "waiting" || item.state === "queued"),
    );
    if (!run) return undefined;
    if (run.state === "queued") return t("run.state.queued");
    return (run.waiting_reason ? t(`run.waiting.${run.waiting_reason}`) : "") || t("run.state.waiting");
  };

  // Each agent's newest run: the avatar opens it directly, so finished runs need no card in the stream.
  const latestRunByAgent = useMemo(() => {
    const map = new Map<string, string>();
    for (const run of runHistory.runs) {
      if (!map.has(run.agent_id)) map.set(run.agent_id, run.id);
    }
    return map;
  }, [runHistory.runs]);

  // Keep the conversation's bottom padding in step with the floating composer.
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
  // The header holds one row: one live agent keeps its caption, the others stay avatars, and the
  // remainder folds into a count. Adding running agents never grows the header downward.
  const headerAgents = agentParticipants.slice(0, HEADER_AGENT_LIMIT);
  const foldedAgents = agentParticipants.slice(HEADER_AGENT_LIMIT);
  const liveAgentId = headerAgents.find((participant) =>
    LIVE_PRESENCE.has(presence.get(participant.id)?.state ?? "idle"),
  )?.id;
  const failure = conversation.failure ?? topicList.failure;
  // With no topic selected the detail column collapses to zero width; while a topic is
  // loading it keeps its place and shows a skeleton instead of disappearing and reopening.
  const detailVisible = detailOpen && !compactDetail;
  // One readiness gate for the whole column: the topic and its resources arrive together,
  // so sections never pop in one by one and push the rest of the panel around.
  const resourcesPending = Boolean(topic) && !topicResources.settled;
  // A failed topic keeps collapsing the column: the conversation already shows the error and a retry.
  // The placeholder only exists while the column is open, so a closed panel never announces "loading".
  const detailPending = detailVisible && Boolean(topicId) && !conversation.failure && (!topic || resourcesPending);
  const showDetailColumn = !isCreating && detailVisible && Boolean(topicId) && (Boolean(topic) || detailPending);
  const showNewStage =
    isCreating ||
    (!topicId && !keepUnselected && !failure && !conversation.loading && !topicList.loading && topicList.topics.length === 0);
  const railProps = {
    topics: topicList.topics,
    selectedId: showNewStage ? null : topicId,
    creating: showNewStage,
    loading: topicList.loading,
    currentUserId,
    projectName,
    apps: railApps,
    filters: topicFilters,
    onFiltersChange: setTopicFilters,
    onSelect: openTopic,
    onNew: openNewTopic,
    onOpenPlaza: openPlaza,
    hasMore: topicList.hasMore,
    loadingMore: topicList.loadingMore,
    onLoadMore: () => void topicList.loadMore(),
    canManage: canManageTopic,
    onSetPinned: setTopicPinned,
    onSetArchived: setTopicArchived,
    orderScope: `${session.config.workspaceId ?? ""}:${currentUserId ?? ""}`,
    layoutMode: layout,
    onLayoutChange: changeLayout,
  };

  if (layout === "cards") {
    return (
      <>
        <TopicCardsView
          topics={topicList.topics}
          loading={topicList.loading}
          failure={topicList.failure}
          hasMore={topicList.hasMore}
          loadingMore={topicList.loadingMore}
          onLoadMore={() => void topicList.loadMore()}
          onReload={topicList.reload}
          config={session.config}
          stream={stream}
          currentUserId={currentUserId}
          agents={agentsState.data ?? []}
          members={members}
          machines={machinesState.data ?? []}
          groups={groupsState.data ?? []}
          projects={projectsState.data ?? []}
          projectName={projectName}
          canManage={canManageTopic}
          filters={topicFilters}
          onFiltersChange={setTopicFilters}
          onLayoutChange={changeLayout}
          highlightedTopicId={topicId}
          creating={isCreating}
          onOpenNew={openNewTopic}
          onCloseNew={() => {
            setLocalCreating(false);
            if (creating) replaceHash("topics");
          }}
          onCreatedTopic={(created) => {
            setLocalCreating(false);
            void topicList.reload();
            toast({ message: t("topic.new.created") });
            replaceHash(`topics/${created.id}`);
          }}
          onOpenFocusSplit={(id) => {
            changeLayout("split");
            openTopic(id);
          }}
          onOpenRun={(tId, rId) => navigate(`topics/${tId}/runs/${rId}`)}
          onSetPinned={setTopicPinned}
          onSetArchived={setTopicArchived}
          onPreviewAttachment={openPreview}
          onDownloadAttachment={(attachment) => void download(attachment)}
          sizeScope={layoutScope}
        />

        <AttachmentPreviewDialog
          attachment={previewAttachment}
          gallery={previewGallery}
          config={session.config}
          onClose={closePreview}
          onDownload={(attachment) => void download(attachment)}
        />

        {topicId && runId ? (
          <RunDetailDialog
            key={runId}
            topicId={topicId}
            runId={runId}
            config={session.config}
            onClose={() => navigate(`topics/${topicId}`)}
          />
        ) : null}

        {agentsState.failure ? (
          <span className="sr-only" role="status">
            {t(agentsState.failure.messageKey)}
          </span>
        ) : null}
      </>
    );
  }

  return (
    <>
      <div
        className={cn("chat-layout", !showDetailColumn && "no-detail")}
        data-stream-status={stream.status}
        style={{ "--rail-w": `${rail.width}px` } as React.CSSProperties}
      >
        <TopicRail {...railProps} />
        <RailSplitter width={rail.width} onResize={rail.resize} />

        <section className="chat" aria-label={showNewStage ? t("topics.new") : (topic?.title ?? t("nav.topics"))}>
          {showNewStage ? (
            <div className="chat-head chat-head-minimal desk:hidden">
              <div className="chat-title">
                <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
                <span className="desk:hidden">
                  <button
                    type="button"
                    className="icon-btn"
                    aria-label={t("nav.topics")}
                    aria-expanded={railOpen}
                    onClick={() => setRailOpen(true)}
                  >
                    <MessageSquare className="ic" aria-hidden="true" />
                  </button>
                </span>
                <div className="right">
                  <NotificationBell />
                </div>
              </div>
            </div>
          ) : (
            <div className="chat-head">
              <div className="chat-title">
                <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
                {parentTopicId ? (
                  <button
                    type="button"
                    className="icon-btn"
                    aria-label={t("chat.back")}
                    title={t("chat.back")}
                    onClick={() => openTopic(parentTopicId)}
                  >
                    <ArrowLeft className="ic" aria-hidden="true" />
                  </button>
                ) : null}
                <span className="desk:hidden">
                  <button
                    type="button"
                    className="icon-btn"
                    aria-label={t("nav.topics")}
                    aria-expanded={railOpen}
                    onClick={() => setRailOpen(true)}
                  >
                    <MessageSquare className="ic" aria-hidden="true" />
                  </button>
                </span>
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
                {topic ? (
                  <TopicStatusMenu
                    status={topic.status}
                    onSelect={(status) => void changeStatus(status)}
                    trigger={({ open }) => (
                      <button
                        type="button"
                        aria-label={`${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                        aria-expanded={open}
                        className={cn(
                          badgeVariants({ variant: "outline" }),
                          "chat-status group/status hidden h-7 cursor-pointer gap-1.5 rounded-full border-transparent bg-transparent px-2.5 text-mini font-medium text-ink-2 transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring hover:border-line hover:bg-surface-2 hover:text-ink desk:inline-flex",
                          open && "border-line bg-surface-2 text-ink",
                        )}
                      >
                        <TopicStatusIcon status={topic.status} />
                        {t(`topic.status.${topic.status}`)}
                        <ChevronDown
                          className="h-3 w-3 flex-none text-ink-4 transition-transform duration-150 group-data-[state=open]/status:rotate-180"
                          aria-hidden="true"
                        />
                      </button>
                    )}
                  />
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
                      return (
                        <AgentPresence
                          key={participant.id}
                          who={agentWho(participant.id)}
                          name={directory.get("agent", participant.id).name}
                          state={entry?.state ?? "idle"}
                          detail={entry?.state === "waiting" ? waitingDetail(participant.id) : undefined}
                          className={participant.id === liveAgentId ? undefined : "is-tight"}
                          onActivate={
                            topic.mode === "free" && latestRunByAgent.has(participant.id)
                              ? () => navigate(`topics/${topic.id}/runs/${latestRunByAgent.get(participant.id)}`)
                              : undefined
                          }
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
                <div className="right">
                  <span className="desk:hidden">
                    <NotificationBell />
                  </span>
                  {topic ? (
                    <span className="hidden desk:inline-grid">
                      <button
                        type="button"
                        className={cn("icon-btn", searching && "is-on")}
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
                    </span>
                  ) : null}
                  <button
                    type="button"
                    className={cn("icon-btn", (compactDetail ? drawerOpen : detailVisible) && "is-on")}
                    title={t("chat.detail")}
                    aria-label={t("chat.detail")}
                    aria-pressed={compactDetail ? drawerOpen : detailVisible}
                    onClick={() => {
                      if (compactDetail) setDrawerOpen(true);
                      else setDetailOpen((value) => !value);
                    }}
                  >
                    <PanelRight className="ic" aria-hidden="true" />
                  </button>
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

          {stream.status === "reconnecting" ? (
            <div className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-5 py-1.5 text-tiny text-warn" role="status">
              <span className="sdot warn" aria-hidden="true" />
              {t("chat.stream.reconnecting")}
            </div>
          ) : stream.status === "error" ? (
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
              config={session.config}
              currentUserId={currentUserId}
              currentUserName={session.user?.display_name ?? null}
              agents={agentsState.data ?? []}
              members={members}
              groups={groupsState.data ?? []}
              projects={projectsState.data ?? []}
              onCreated={(created) => {
                setLocalCreating(false);
                topicList.reload();
                toast({ message: t("topic.new.created") });
                openTopic(created.id);
              }}
            />
          ) : topic ? (
            <div className="chat-stage" style={{ "--composer-h": `${composerHeight}px` } as React.CSSProperties}>
              <MessageStream
                key={topic.id}
                topic={topic}
                config={session.config}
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
                onOpenRun={(id) => navigate(`topics/${topic.id}/runs/${id}`)}
                onOpenSubtopic={openTopic}
                onDownload={(attachment) => void download(attachment)}
                onPreviewAttachment={openPreview}
                searching={searching && query.trim().length > 0}
                hasEarlier={conversation.hasEarlier}
                loadingEarlier={conversation.loadingEarlier}
                onLoadEarlier={() => void conversation.actions.loadEarlier()}
              />
              <div className="chat-composer" ref={composerRef}>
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
                  onPreviewAttachment={openPreview}
                  draftId={topic.id}
                  onRestoreAttachments={attachmentDraft.restore}
                  onSend={send}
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

        {!showNewStage && topic && !resourcesPending ? (
          <TopicDetail
            className={cn(!detailOpen && "is-collapsed")}
            topic={topic}
            directory={directory}
            runs={runHistory.runs}
            runHistory={runHistory}
            onOpenRun={(id) => navigate(`topics/${topic.id}/runs/${id}`)}
            projectName={topic.project_id ? projectName(topic.project_id) : undefined}
            resources={topicResources}
            config={session.config}
            onPreviewAttachment={openPreview}
            onDownloadAttachment={(attachment) => void download(attachment)}
            onOpenResources={() => setResourcesOpen(true)}
            canConclude={canConclude}
            canManage={canManage}
            people={people}
            projects={projectsState.data ?? []}
            onStatusChange={(status) => void changeStatus(status)}
            onOwnerChange={(owner) => void patchTopic({ owner })}
            onVisibilityChange={(visibility) => void changeVisibility(visibility)}
            onModeChange={(mode) => void changeMode(mode)}
            onProjectChange={(projectId) => void patchTopic({ project_id: projectId })}
            onOpenSubtopic={openTopic}
            onInvite={() => setParticipantOpen(true)}
            onConclusion={() => setConclusionOpen(true)}
          />
        ) : detailPending ? (
          <TopicDetailSkeleton />
        ) : null}
      </div>

      {/* Narrow screens: the same rail slides in from the side instead of the one-line header switcher. */}
      <Sheet open={railOpen} onOpenChange={setRailOpen}>
        <SheetContent
          side="left"
          className="topic-drawer w-[min(92vw,340px)] gap-0 border-r border-line bg-surface-2 p-0"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>{t("nav.topics")}</SheetTitle>
            <SheetDescription>{t("topics.rail.description")}</SheetDescription>
          </SheetHeader>
          <div className="flex h-full min-h-0 w-full flex-col overflow-hidden pb-[var(--safe-bottom)]">
            <TopicRail
              {...railProps}
              onLayoutChange={(next) => {
                setRailOpen(false);
                changeLayout(next);
              }}
              onSelect={(id) => {
                setRailOpen(false);
                openTopic(id);
              }}
              onNew={() => {
                setRailOpen(false);
                openNewTopic();
              }}
              onOpenPlaza={() => {
                setRailOpen(false);
                openPlaza();
              }}
            />
          </div>
        </SheetContent>
      </Sheet>

      {topic ? (
        <SubtopicDialog
          open={subtopicOpen}
          config={session.config}
          topic={topic}
          agents={agentsState.data ?? []}
          members={members}
          onClose={() => setSubtopicOpen(false)}
          onCreated={(subtopic) => {
            setSubtopicOpen(false);
            toast({ message: t("chat.subtopicCreated") });
            void conversation.actions.sync("delta");
            openTopic(subtopic.id);
          }}
        />
      ) : null}

      {topic ? (
        <ParticipantDialog
          open={participantOpen}
          config={session.config}
          topic={topic}
          agents={agentsState.data ?? []}
          members={members}
          currentUserId={currentUserId}
          onClose={() => setParticipantOpen(false)}
          onUpdated={() => void conversation.actions.sync("delta")}
          onFailure={() => undefined}
        />
      ) : null}

      {topic ? (
        <ConclusionDialog
          open={conclusionOpen}
          config={session.config}
          subtopicId={topic.id}
          onClose={() => setConclusionOpen(false)}
          onPosted={() => {
            setConclusionOpen(false);
            toast({ message: t("subtopic.conclusionPosted") });
            void conversation.actions.sync("delta");
          }}
        />
      ) : null}

      <ResourceDialog
        open={resourcesOpen}
        onClose={() => setResourcesOpen(false)}
        state={topicResources}
        config={session.config}
        onPreview={openPreview}
        onDownload={(attachment) => void download(attachment)}
      />

      <AttachmentPreviewDialog
        attachment={previewAttachment}
        gallery={previewGallery}
        config={session.config}
        onClose={closePreview}
        onDownload={(attachment) => void download(attachment)}
      />

      <Drawer open={drawerOpen} onClose={() => setDrawerOpen(false)} title={t("chat.detail")}>
        {!showNewStage && topic && !resourcesPending ? (
          <TopicDetail
            className="is-inline"
            topic={topic}
            directory={directory}
            runs={runHistory.runs}
            runHistory={runHistory}
            onOpenRun={(id) => navigate(`topics/${topic.id}/runs/${id}`)}
            projectName={topic.project_id ? projectName(topic.project_id) : undefined}
            resources={topicResources}
            config={session.config}
            onPreviewAttachment={openPreview}
            onDownloadAttachment={(attachment) => void download(attachment)}
            onOpenResources={() => {
              setDrawerOpen(false);
              setResourcesOpen(true);
            }}
            canConclude={canConclude}
            canManage={canManage}
            people={people}
            projects={projectsState.data ?? []}
            onStatusChange={(status) => void changeStatus(status)}
            onOwnerChange={(owner) => void patchTopic({ owner })}
            onVisibilityChange={(visibility) => void changeVisibility(visibility)}
            onModeChange={(mode) => void changeMode(mode)}
            onProjectChange={(projectId) => void patchTopic({ project_id: projectId })}
            onOpenSubtopic={(id) => {
              setDrawerOpen(false);
              openTopic(id);
            }}
            onInvite={() => {
              setDrawerOpen(false);
              setParticipantOpen(true);
            }}
            onConclusion={() => {
              setDrawerOpen(false);
              setConclusionOpen(true);
            }}
          />
        ) : topic ? (
          <TopicDetailSkeleton className="is-inline" />
        ) : null}
      </Drawer>

      {topicId && runId ? <RunDetailDialog key={runId} topicId={topicId} runId={runId} config={session.config} onClose={() => navigate(`topics/${topicId}`)} /> : null}

      {agentsState.failure ? (
        <span className="sr-only" role="status">
          {t(agentsState.failure.messageKey)}
        </span>
      ) : null}
    </>
  );
}
