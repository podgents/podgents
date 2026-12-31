import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { usePageCrumb } from "@/components/shell/AppShell";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { EMPTY_TOPIC_FILTERS, type TopicFilters } from "@/components/topics/TopicFilterMenu";
import { TopicRail } from "@/components/topics/TopicRail";
import { TopicCardsView } from "@/components/topics/TopicCardsView";
import { TopicConversationPane } from "@/components/topics/TopicConversationPane";
import { RailSplitter, useRailWidth } from "@/components/topics/RailSplitter";
import { readTopicLayout, writeTopicLayout, type TopicLayoutMode } from "@/lib/topicLayout";
import { useTopicList } from "@/hooks/useConversation";
import { useAgents, useDirectModels, useMachines, useModelService, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useApps } from "@/hooks/useDelivery";
import { useMembers } from "@/hooks/useMembers";
import { useI18n } from "@/lib/i18n";
import { forgetLastTopic, readLastTopic, rememberLastTopic } from "@/lib/lastTopic";
import { errorReasonKey } from "@/lib/messages";
import { useSession } from "@/lib/session";
import { useUnread } from "@/providers/unread";
import { navigate, replaceHash } from "@/lib/router";
import { ApiFailure } from "@/lib/errors";
import { downloadFile, updateTopic, type MessageAttachment, type Topic } from "@/lib/conversation";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";

/**
 * Topic page.
 *
 * Hosts either the adaptive tiled card wall (`cards`) or the classic three-column split layout (`split`).
 * Both layouts share `TopicConversationPane` for topic conversations and details.
 */
export function ConversationPage({
  topicId,
  runId = null,
  creating = false,
  forcedLayout,
}: {
  topicId: string | null;
  runId?: string | null;
  creating?: boolean;
  forcedLayout?: TopicLayoutMode;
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
  const [preferredLayout, setPreferredLayout] = useState<TopicLayoutMode>(() => readTopicLayout(layoutScope));
  const layout: TopicLayoutMode = forcedLayout ?? preferredLayout;
  // Tracks whether the current layout mounted via the View Transition API so CSS entrance fades do not double-run.
  const [layoutTransitioned, setLayoutTransitioned] = useState(false);
  useEffect(() => {
    setPreferredLayout(readTopicLayout(layoutScope));
    setLayoutTransitioned(false);
  }, [layoutScope]);
  const changeLayout = useCallback(
    (next: TopicLayoutMode) => {
      if (next === layout) return;
      const commit = (usedViewTransition: boolean) => {
        setLayoutTransitioned(usedViewTransition);
        setPreferredLayout(next);
        writeTopicLayout(layoutScope, next);
        if (forcedLayout && forcedLayout !== next) {
          replaceHash(topicId ? `topics/${topicId}` : "topics");
        }
      };
      const reduced =
        typeof document !== "undefined" &&
        document.documentElement.getAttribute("data-motion") === "reduced";
      const startTransition =
        typeof document !== "undefined"
          ? (document as Document & { startViewTransition?: (cb: () => void) => unknown }).startViewTransition
          : undefined;
      if (!reduced && typeof startTransition === "function") {
        startTransition.call(document, () => {
          flushSync(() => commit(true));
        });
      } else {
        commit(false);
      }
    },
    [layout, layoutScope, forcedLayout, topicId],
  );

  const activeSplitTopicId = layout === "split" ? topicId : null;
  const topicList = useTopicList(session.config, stream.events, stream.cursor, { running: topicFilters.runningOnly });
  const agentsState = useAgents(session.config);
  const machinesState = useMachines(session.config);
  const directModelsState = useDirectModels(session.config);
  const canReadModelService = session.can("agent.manage.own") || session.can("agent.manage.all");
  const modelServiceState = useModelService(session.config, canReadModelService);
  const groupsState = useWorkGroups(session.config);
  const projectsState = useProjects(session.config);
  // Archived projects still name the topics and apps that reference them.
  const archivedProjectsState = useProjects(session.config, true);
  const appsState = useApps(session.config);
  const { members } = useMembers(session.config);

  const [localCreating, setLocalCreating] = useState(false);
  const [loadedSplitTopic, setLoadedSplitTopic] = useState<Topic | null>(null);
  const isCreating = !topicId && (creating || localCreating);
  const activeSplitCrumb =
    layout === "split"
      ? loadedSplitTopic?.id === topicId
        ? loadedSplitTopic.title
        : topicList.topics.find((item) => item.id === topicId)?.title
      : undefined;
  usePageCrumb(isCreating ? [t("topics.new")] : activeSplitCrumb ? [activeSplitCrumb] : null);

  // Register watermarks on load: unseen topics start here and only later growth hints.
  const { observe: observeTopics } = useUnread();
  useEffect(() => {
    observeTopics(topicList.topics);
  }, [topicList.topics, observeTopics]);

  const [railOpen, setRailOpen] = useState(false);
  const [previewAttachment, setPreviewAttachment] = useState<MessageAttachment | null>(null);
  const [previewGallery, setPreviewGallery] = useState<MessageAttachment[] | undefined>(undefined);

  const currentUserId = session.user?.id ?? null;
  const openPreview = useCallback((attachment: MessageAttachment, gallery?: MessageAttachment[]) => {
    setPreviewAttachment(attachment);
    setPreviewGallery(gallery);
  }, []);
  const closePreview = useCallback(() => {
    setPreviewAttachment(null);
    setPreviewGallery(undefined);
  }, []);

  const rail = useRailWidth();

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

  const agentAvatarMap = useMemo(
    () => new Map((agentsState.data ?? []).map((agent) => [agent.id, agent.avatar])),
    [agentsState.data],
  );
  const agentAvatar = useCallback((id: string) => agentAvatarMap.get(id), [agentAvatarMap]);

  const railApps = useMemo(
    () => (appsState.data ?? []).map((app) => ({ id: app.id, name: app.name, projectIds: app.project_ids })),
    [appsState.data],
  );

  const [keepUnselected, setKeepUnselected] = useState(false);
  const lastTopicScope = `${session.config.workspaceId ?? ""}:${currentUserId ?? ""}`;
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
    const known = remembered !== null && (topicList.hasMore || topicList.topics.some((item) => item.id === remembered));
    if (remembered && !known) forgetLastTopic(lastTopicScope);
    const target = known ? remembered : topicList.topics[0]?.id;
    if (target) {
      restoredTopicRef.current = known ? target : null;
      replaceHash(`topics/${target}`);
    }
  }, [layout, topicId, creating, localCreating, keepUnselected, topicList.topics, topicList.hasMore, lastTopicScope]);

  const handleConversationLoaded = useCallback(
    (loaded: Topic) => {
      setLoadedSplitTopic(loaded);
      restoredTopicRef.current = null;
      rememberLastTopic(lastTopicScope, loaded.id);
    },
    [lastTopicScope],
  );

  const handleTopicNotFound = useCallback(
    (missingId: string) => {
      if (restoredTopicRef.current !== missingId) return;
      restoredTopicRef.current = null;
      forgetLastTopic(lastTopicScope);
      const fallback = topicList.topics.find((item) => item.id !== missingId)?.id;
      replaceHash(fallback ? `topics/${fallback}` : "topics");
    },
    [lastTopicScope, topicList.topics],
  );

  const openTopic = useCallback(
    (id: string) => {
      setLocalCreating(false);
      navigate(forcedLayout === "split" ? `topics/${id}?view=split` : `topics/${id}`);
    },
    [forcedLayout],
  );

  const openNewTopic = useCallback(() => {
    setKeepUnselected(false);
    setLocalCreating(true);
    navigate("topics/new");
  }, []);

  const openPlaza = useCallback(() => {
    setLocalCreating(false);
    navigate("topics/plaza");
  }, []);

  const download = useCallback(
    async (attachment: MessageAttachment) => {
      try {
        await downloadFile(session.config, attachment.file_id, attachment.name);
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "chat.attachmentDownloadFailed") });
      }
    },
    [session.config, toast, localizeFailure],
  );

  const setTopicPinned = useCallback(
    async (item: Topic, pinned: boolean) => {
      try {
        await updateTopic(session.config, item.id, { pinned });
        await topicList.reload();
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "error.unknown") });
      }
    },
    [session.config, topicList, toast, localizeFailure],
  );

  const setTopicArchived = useCallback(
    async (item: Topic, archived: boolean) => {
      try {
        await updateTopic(session.config, item.id, { archived });
        if (archived && topicId === item.id) {
          setKeepUnselected(true);
          forgetLastTopic(lastTopicScope);
          replaceHash("topics");
        }
        await topicList.reload();
        if (archived) topicList.remove(item.id);
        toast({ message: t(archived ? "topics.archiveHint" : "topics.restoreHint") });
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "error.unknown") });
      }
    },
    [session.config, topicId, lastTopicScope, topicList, toast, t, localizeFailure],
  );

  const showNewStage =
    isCreating ||
    (!topicId && !keepUnselected && !topicList.failure && !topicList.loading && topicList.topics.length === 0);

  const railProps = {
    topics: topicList.topics,
    selectedId: showNewStage ? null : topicId,
    creating: showNewStage,
    loading: topicList.loading,
    currentUserId,
    projectName,
    agentAvatar,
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

  const runDialogParticipants =
    (loadedSplitTopic?.id === topicId ? loadedSplitTopic : topicList.topics.find((item) => item.id === topicId))
      ?.participants;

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
          directModels={directModelsState.data ?? null}
          directModelsLoading={directModelsState.loading}
          modelService={modelServiceState.data ?? null}
          groups={groupsState.data ?? []}
          projects={projectsState.data ?? []}
          projectName={projectName}
          canManage={canManageTopic}
          filters={topicFilters}
          onFiltersChange={setTopicFilters}
          onLayoutChange={changeLayout}
          onOpenPlaza={openPlaza}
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
          onOpenRun={(tId, rId) => navigate(`topics/${tId}/runs/${rId}`)}
          onSetPinned={setTopicPinned}
          onSetArchived={setTopicArchived}
          onPreviewAttachment={openPreview}
          onDownloadAttachment={(attachment) => void download(attachment)}
          sizeScope={layoutScope}
          skipEntrance={layoutTransitioned}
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
            participants={runDialogParticipants}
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
      <TopicConversationPane
        config={session.config}
        topicId={activeSplitTopicId}
        stream={stream}
        currentUserId={currentUserId}
        currentUserName={session.user?.display_name ?? null}
        agents={agentsState.data ?? []}
        members={members}
        machines={machinesState.data ?? []}
        directModels={directModelsState.data ?? null}
        directModelsLoading={directModelsState.loading}
        modelService={modelServiceState.data ?? null}
        groups={groupsState.data ?? []}
        projects={projectsState.data ?? []}
        projectName={projectName}
        canManageTopic={canManageTopic}
        rail={
          <>
            <TopicRail {...railProps} />
            <RailSplitter width={rail.width} onResize={rail.resize} />
          </>
        }
        railWidth={rail.width}
        skipEntrance={layoutTransitioned}
        creating={isCreating}
        allowEmptyNewStage={!topicList.loading && topicList.topics.length === 0}
        listLoading={topicList.loading}
        listFailure={topicList.failure}
        keepUnselected={keepUnselected}
        railOpen={railOpen}
        onOpenRail={() => setRailOpen(true)}
        onSelectTopic={openTopic}
        onOpenRun={(tId, rId) =>
          navigate(forcedLayout === "split" ? `topics/${tId}/runs/${rId}?view=split` : `topics/${tId}/runs/${rId}`)
        }
        onPreviewAttachment={openPreview}
        onDownloadAttachment={(attachment) => void download(attachment)}
        onReloadMachines={machinesState.reload}
        onTopicCreated={(created) => {
          setLocalCreating(false);
          topicList.reload();
          toast({ message: t("topic.new.created") });
          openTopic(created.id);
        }}
        onConversationLoaded={handleConversationLoaded}
        onNotFound={handleTopicNotFound}
      />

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
          participants={runDialogParticipants}
          onClose={() => navigate(forcedLayout === "split" ? `topics/${topicId}?view=split` : `topics/${topicId}`)}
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
