import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { Activity, RotateCcw, Search, SquarePen, X } from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { QuickFilters } from "@/components/topics/QuickFilters";
import { TopicCard } from "@/components/topics/TopicCard";
import {
  TopicFilterMenu,
  countTopicFilters,
  topicProjectOptions,
  type TopicFilters,
} from "@/components/topics/TopicFilterMenu";
import { TopicLayoutSwitch } from "@/components/topics/TopicLayoutSwitch";
import { SubtopicDialog, ConclusionDialog } from "@/components/topics/SubtopicDialog";
import { ParticipantDialog } from "@/components/topics/ParticipantDialog";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { MessageStream } from "@/components/topics/MessageStream";
import { Composer } from "@/components/topics/Composer";
import { SubtopicStartBanner } from "@/components/topics/SubtopicStartBanner";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { buildDirectory } from "@/components/topics/directory";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { badgeVariants } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useConversation } from "@/hooks/useConversation";
import type { useTopicResources } from "@/hooks/useTopicResources";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Project, WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import {
  cancelRun,
  isActiveRun,
  retryRun,
  startSubtopic,
  updateTopic,
  type MessageAttachment,
  type Topic,
  type TopicStatus,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { canStartSubtopic, isDormantSubtopic } from "@/lib/subtopic";
import {
  CARD_GRID_GAP,
  CARD_MAX_HEIGHT,
  CARD_MIN_COL_WIDTH,
  CARD_MIN_HEIGHT,
  clampCardSize,
  defaultCardSize,
  filterAndSortCardTopics,
  packTopicMasonry,
  readCardSizes,
  writeCardSizes,
  type TopicCardSize,
  type TopicCardSpan,
  type TopicLayoutMode,
} from "@/lib/topicLayout";
import { applyWorkStates, describeWorkItems } from "@/lib/workQueue";
import type { EventEnvelope } from "@contracts/event-envelope";

interface ActiveResize {
  id: string;
  mode: "both" | "height" | "width";
  startX: number;
  startY: number;
  originWidth: number;
  originHeight: number;
  originSpan: TopicCardSpan;
  liveWidth: number;
  liveHeight: number;
  snapSize: TopicCardSize;
}

export interface TopicCardsViewProps {
  topics: Topic[];
  loading: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  onReload: () => Promise<void>;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null; retry: () => void };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  groups: WorkGroup[];
  projects: Project[];
  projectName: (id: string) => string | undefined;
  canManage: (topic: Topic) => boolean;
  filters: TopicFilters;
  onFiltersChange: (next: TopicFilters) => void;
  onLayoutChange: (next: TopicLayoutMode) => void;
  highlightedTopicId: string | null;
  creating: boolean;
  onOpenNew: () => void;
  onCloseNew: () => void;
  onCreatedTopic: (topic: Topic) => void;
  onOpenFocusSplit: (topicId: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  sizeScope: string;
}

/**
 * Tiled adaptive masonry wall for the Topic Page.
 * Every topic renders as a self-contained, resizable card that reflows smoothly like a waterfall.
 */
export function TopicCardsView({
  topics,
  loading,
  failure,
  hasMore,
  loadingMore,
  onLoadMore,
  onReload,
  config,
  stream,
  currentUserId,
  agents,
  members,
  machines,
  groups,
  projects,
  projectName,
  canManage,
  filters,
  onFiltersChange,
  onLayoutChange,
  highlightedTopicId,
  creating,
  onOpenNew,
  onCloseNew,
  onCreatedTopic,
  onOpenFocusSplit,
  onOpenRun,
  onSetPinned,
  onSetArchived,
  onPreviewAttachment,
  onDownloadAttachment,
  sizeScope,
}: TopicCardsViewProps) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const [customSizes, setCustomSizes] = useState<Record<string, TopicCardSize>>(() => readCardSizes(sizeScope));
  const [activeResize, setActiveResize] = useState<ActiveResize | null>(null);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [gridNode, setGridNode] = useState<HTMLDivElement | null>(null);
  const [canvasWidth, setCanvasWidth] = useState(1200);

  // Dialog states shared across cards.
  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [participantTarget, setParticipantTarget] = useState<Topic | null>(null);
  const [conclusionTarget, setConclusionTarget] = useState<Topic | null>(null);
  const [resourceState, setResourceState] = useState<ReturnType<typeof useTopicResources> | null>(null);
  const [focusSubtopicId, setFocusSubtopicId] = useState<string | null>(null);

  useEffect(() => {
    setCustomSizes(readCardSizes(sizeScope));
  }, [sizeScope]);

  useEffect(() => {
    if (!gridNode || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const next = Math.floor(gridNode.clientWidth);
      if (next > 0) setCanvasWidth(next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(gridNode);
    return () => observer.disconnect();
  }, [gridNode]);

  const visibleTopics = useMemo(
    () => filterAndSortCardTopics(topics, filters, query, currentUserId, projectName),
    [topics, filters, query, currentUserId, projectName],
  );

  const projectOptions = useMemo(() => topicProjectOptions(topics, projectName), [topics, projectName]);
  const activeFilterCount = countTopicFilters(filters);
  const runningTopicCount = useMemo(
    () => topics.filter((item) => !item.archived_at && (item.running_agents?.length ?? 0) > 0).length,
    [topics],
  );

  const masonryItems = useMemo(
    () =>
      visibleTopics.map((topic) => {
        const base = customSizes[topic.id] ?? defaultCardSize(topic);
        const override = activeResize && activeResize.id === topic.id ? activeResize.snapSize : base;
        return {
          id: topic.id,
          colSpan: override.colSpan,
          height: override.height,
        };
      }),
    [visibleTopics, customSizes, activeResize],
  );

  const masonry = useMemo(
    () => packTopicMasonry(masonryItems, canvasWidth, CARD_GRID_GAP, CARD_MIN_COL_WIDTH),
    [masonryItems, canvasWidth],
  );
  const canSpanWide = masonry.cols >= 2;

  // Scroll a highlighted topic card into view if navigated via `#/topics/:id`.
  useEffect(() => {
    if (!highlightedTopicId || !masonry.rects[highlightedTopicId]) return;
    const tile = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${highlightedTopicId}"]`);
    tile?.scrollIntoView?.({ behavior: "smooth", block: "nearest" });
  }, [highlightedTopicId, masonry.rects, gridNode]);

  const updateCardSize = useCallback(
    (topicId: string, next: TopicCardSize) => {
      const clamped = clampCardSize(next);
      setCustomSizes((current) => {
        const updated = { ...current, [topicId]: clamped };
        writeCardSizes(sizeScope, updated);
        return updated;
      });
    },
    [sizeScope],
  );

  const resetCardSize = useCallback(
    (topicId: string) => {
      setCustomSizes((current) => {
        if (!(topicId in current)) return current;
        const { [topicId]: _removed, ...rest } = current;
        writeCardSizes(sizeScope, rest);
        return rest;
      });
    },
    [sizeScope],
  );

  const resetAllSizes = useCallback(() => {
    setCustomSizes({});
    writeCardSizes(sizeScope, {});
  }, [sizeScope]);

  const startResize = useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string, mode: "both" | "height" | "width") => {
      if (event.button !== 0) return;
      const rect = masonry.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();
      document.body.classList.add("tc-resizing");
      setActiveResize({
        id: topicId,
        mode,
        startX: event.clientX,
        startY: event.clientY,
        originWidth: rect.width,
        originHeight: rect.height,
        originSpan: rect.colSpan,
        liveWidth: rect.width,
        liveHeight: rect.height,
        snapSize: { colSpan: rect.colSpan, height: rect.height },
      });
    },
    [masonry.rects],
  );

  useEffect(() => {
    if (!activeResize) return;
    const colWidth = masonry.colWidth;
    const maxWidth = canSpanWide ? colWidth * 2 + CARD_GRID_GAP : colWidth;

    const handleMove = (event: PointerEvent) => {
      setActiveResize((current) => {
        if (!current) return null;
        const dx = current.mode === "height" ? 0 : event.clientX - current.startX;
        const dy = current.mode === "width" ? 0 : event.clientY - current.startY;
        const nextHeight = Math.min(CARD_MAX_HEIGHT, Math.max(CARD_MIN_HEIGHT, current.originHeight + dy));
        const nextWidth = Math.min(maxWidth, Math.max(colWidth, current.originWidth + dx));
        const nextSpan: TopicCardSpan =
          canSpanWide && current.mode !== "height"
            ? nextWidth > colWidth * 1.38
              ? 2
              : 1
            : current.originSpan;

        return {
          ...current,
          liveWidth: nextWidth,
          liveHeight: nextHeight,
          snapSize: { colSpan: nextSpan, height: Math.round(nextHeight) },
        };
      });
    };

    const handleUp = () => {
      document.body.classList.remove("tc-resizing");
      setActiveResize((current) => {
        if (current) {
          updateCardSize(current.id, current.snapSize);
        }
        return null;
      });
    };

    window.addEventListener("pointermove", handleMove);
    window.addEventListener("pointerup", handleUp);
    window.addEventListener("pointercancel", handleUp);
    return () => {
      document.body.classList.remove("tc-resizing");
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
      window.removeEventListener("pointercancel", handleUp);
    };
  }, [Boolean(activeResize), masonry.colWidth, canSpanWide, updateCardSize]);

  const clearAll = () => {
    onFiltersChange({
      mine: false,
      statuses: [],
      visibility: "any",
      pendingOnly: false,
      runningOnly: false,
      projectIds: [],
      archivedOnly: false,
    });
    setQuery("");
  };

  const hasCustomSizes = Object.keys(customSizes).length > 0;
  const ghostRect = activeResize ? masonry.rects[activeResize.id] : undefined;

  return (
    <div className="cards-page" data-stream-status={stream.status}>
      <header className="cards-head">
        <div className="cards-head-left">
          <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
          <h1 className="cards-title">{t("nav.topics")}</h1>
          <TopicLayoutSwitch value="cards" onChange={onLayoutChange} />
          {runningTopicCount > 0 || filters.runningOnly ? (
            <button
              type="button"
              className="plaza-live-pill"
              aria-pressed={filters.runningOnly}
              onClick={() => onFiltersChange({ ...filters, runningOnly: !filters.runningOnly })}
            >
              <span className="plaza-live-dot" aria-hidden="true" />
              <span>{t("topics.plaza.runningBadge", { count: runningTopicCount })}</span>
            </button>
          ) : null}
          <span className="ml-auto desk:hidden">
            <NotificationBell />
          </span>
        </div>

        <div className="cards-head-controls">
          <div className="cards-search">
            <Search className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
            <input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("topics.search")}
              aria-label={t("topics.search")}
            />
            {query ? (
              <button
                type="button"
                className="text-ink-4 transition-colors hover:text-ink"
                aria-label={t("common.clear")}
                onClick={() => setQuery("")}
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            ) : null}
          </div>

          <div className="cards-quick-filters hidden md:flex">
            <QuickFilters
              value={filters}
              onChange={onFiltersChange}
              hasQuery={Boolean(query.trim())}
              onClear={clearAll}
            />
          </div>

          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("topics.filter.running")}
            title={t("topics.filter.running")}
            aria-pressed={filters.runningOnly}
            onClick={() => onFiltersChange({ ...filters, runningOnly: !filters.runningOnly })}
            className={cn(filters.runningOnly && "bg-surface-3 text-run hover:bg-surface-3 hover:text-run")}
          >
            <Activity className="ic" aria-hidden="true" />
          </Button>

          <TopicFilterMenu value={filters} onChange={onFiltersChange} projects={projectOptions} />

          {hasCustomSizes ? (
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("topics.cards.resetSizes")}
              title={t("topics.cards.resetSizes")}
              onClick={resetAllSizes}
              className="text-ink-3 hover:text-ink"
            >
              <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          ) : null}

          <Button
            size="sm"
            variant="primary"
            onClick={onOpenNew}
            className="h-8 gap-1.5 rounded-[9px] px-3 text-mini font-medium shadow-none desk:hidden"
          >
            <SquarePen className="size-3.5 flex-none" aria-hidden="true" />
            <span>{t("topics.new")}</span>
          </Button>
        </div>
      </header>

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

      <div ref={scrollerRef} className="cards-canvas">
        {failure ? (
          <div className="mb-4">
            <ErrorNotice failure={failure} onRetry={() => void onReload()} />
          </div>
        ) : null}

        {loading && topics.length === 0 ? (
          <div className="grid min-h-[50vh] place-items-center">
            <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
          </div>
        ) : visibleTopics.length === 0 ? (
          <div className="grid min-h-[55vh] place-items-center">
            {activeFilterCount > 0 || query.trim() || filters.runningOnly ? (
              <EmptyState
                title={t("topics.filter.emptyTitle")}
                prop="bubble"
                action={
                  <Button size="sm" variant="secondary" onClick={clearAll}>
                    {t("topics.filter.clear")}
                  </Button>
                }
              />
            ) : (
              <EmptyState
                title={t("topics.empty.title")}
                prop="bubble"
                action={
                  <Button size="sm" variant="primary" onClick={onOpenNew}>
                    {t("topics.cards.emptyAction")}
                  </Button>
                }
              />
            )}
          </div>
        ) : (
          <>
            <div
              ref={setGridNode}
              role="region"
              aria-label={t("topics.cards.grid")}
              className="cards-masonry"
              style={{ height: `${masonry.totalHeight}px` }}
            >
              {ghostRect ? (
                <div
                  className="tc-resize-ghost"
                  aria-hidden="true"
                  style={{
                    width: `${ghostRect.width}px`,
                    height: `${ghostRect.height}px`,
                    transform: `translate3d(${ghostRect.x}px, ${ghostRect.y}px, 0)`,
                  }}
                />
              ) : null}

              {visibleTopics.map((topic, index) => {
                const rect = masonry.rects[topic.id];
                if (!rect) return null;
                return (
                  <TopicCard
                    key={topic.id}
                    topic={topic}
                    index={index}
                    config={config}
                    stream={stream}
                    currentUserId={currentUserId}
                    agents={agents}
                    members={members}
                    machines={machines}
                    projects={projects}
                    projectName={projectName}
                    canManage={canManage(topic)}
                    highlighted={highlightedTopicId === topic.id}
                    rect={rect}
                    canSpanWide={canSpanWide}
                    resizing={activeResize?.id === topic.id}
                    liveResize={
                      activeResize?.id === topic.id
                        ? {
                            width: activeResize.liveWidth,
                            height: activeResize.liveHeight,
                            colSpan: activeResize.snapSize.colSpan,
                          }
                        : null
                    }
                    onResizePreset={updateCardSize}
                    onResizeStart={startResize}
                    onResetSize={resetCardSize}
                    onSetPinned={onSetPinned}
                    onSetArchived={onSetArchived}
                    onOpenFocus={onOpenFocusSplit}
                    onOpenSubtopic={(subId) => setFocusSubtopicId(subId)}
                    onOpenRun={onOpenRun}
                    onOpenSubtopicDialog={setSubtopicTarget}
                    onOpenParticipantDialog={setParticipantTarget}
                    onOpenResourceDialog={(_t, state) => setResourceState(state)}
                    onOpenConclusionDialog={setConclusionTarget}
                    onPreviewAttachment={onPreviewAttachment}
                    onDownloadAttachment={onDownloadAttachment}
                    onTopicUpdated={() => void onReload()}
                  />
                );
              })}
            </div>

            {hasMore ? (
              <div className="mt-6 flex justify-center pb-4">
                <AutoLoadMore hasMore loading={loadingMore} onLoadMore={onLoadMore} root={scrollerRef} />
              </div>
            ) : null}
          </>
        )}
      </div>

      {/* Modals & focus drawer triggered directly from cards */}
      <NewTopicDialog
        open={creating}
        config={config}
        currentUserId={currentUserId}
        agents={agents}
        members={members}
        groups={groups}
        projects={projects}
        onClose={onCloseNew}
        onCreated={(created) => {
          onCloseNew();
          onCreatedTopic(created);
        }}
      />

      {subtopicTarget ? (
        <SubtopicDialog
          open
          config={config}
          topic={subtopicTarget}
          agents={agents}
          members={members}
          onClose={() => setSubtopicTarget(null)}
          onCreated={(subtopic) => {
            setSubtopicTarget(null);
            void onReload();
            setFocusSubtopicId(subtopic.id);
          }}
        />
      ) : null}

      {participantTarget ? (
        <ParticipantDialog
          open
          config={config}
          topic={participantTarget}
          agents={agents}
          members={members}
          currentUserId={currentUserId}
          onClose={() => setParticipantTarget(null)}
          onUpdated={() => void onReload()}
          onFailure={() => undefined}
        />
      ) : null}

      {conclusionTarget ? (
        <ConclusionDialog
          open
          config={config}
          subtopicId={conclusionTarget.id}
          onClose={() => setConclusionTarget(null)}
          onPosted={() => {
            setConclusionTarget(null);
            void onReload();
          }}
        />
      ) : null}

      {resourceState ? (
        <ResourceDialog
          open
          onClose={() => setResourceState(null)}
          state={resourceState}
          config={config}
          onPreview={onPreviewAttachment}
          onDownload={onDownloadAttachment}
        />
      ) : null}

      <SubtopicFocusSheet
        topicId={focusSubtopicId}
        config={config}
        stream={stream}
        currentUserId={currentUserId}
        agents={agents}
        members={members}
        machines={machines}
        onClose={() => setFocusSubtopicId(null)}
        onOpenSubtopic={(id) => setFocusSubtopicId(id)}
        onOpenRun={onOpenRun}
        onPreviewAttachment={onPreviewAttachment}
        onDownloadAttachment={onDownloadAttachment}
        onTopicUpdated={() => void onReload()}
      />
    </div>
  );
}

/** Slide-over drawer for inspecting and replying inside a subtopic without leaving the card wall. */
function SubtopicFocusSheet({
  topicId,
  config,
  stream,
  currentUserId,
  agents,
  members,
  machines,
  onClose,
  onOpenSubtopic,
  onOpenRun,
  onPreviewAttachment,
  onDownloadAttachment,
  onTopicUpdated,
}: {
  topicId: string | null;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  onClose: () => void;
  onOpenSubtopic: (id: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onTopicUpdated: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const conversation = useConversation(config, topicId, stream);
  const attachmentDraft = useAttachmentDraft(config);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [starting, setStarting] = useState(false);
  const [conclusionOpen, setConclusionOpen] = useState(false);
  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);

  const topic = conversation.topic;
  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(() => applyWorkStates(conversation.presence, workStates), [conversation.presence, workStates]);
  const activeRuns = useMemo(() => conversation.runs.filter((r) => isActiveRun(r.state)), [conversation.runs]);
  const dormant = isDormantSubtopic(topic);
  const canStart = canStartSubtopic(topic, currentUserId);

  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  return (
    <Sheet open={Boolean(topicId)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent side="right" className="flex w-[min(94vw,540px)] flex-col gap-0 border-l border-line bg-surface p-0">
        <SheetHeader className="sr-only">
          <SheetTitle>{topic?.title ?? t("detail.subtopics")}</SheetTitle>
          <SheetDescription>{t("topics.rail.description")}</SheetDescription>
        </SheetHeader>
        {topic ? (
          <>
            <div className="flex items-center gap-2 border-b border-line-soft px-4 py-3 pr-12">
              <TopicStatusMenu
                status={topic.status}
                onSelect={(status: TopicStatus) => {
                  void updateTopic(config, topic.id, { status }, topic.version)
                    .then(() => {
                      void conversation.actions.sync("delta");
                      onTopicUpdated();
                    })
                    .catch((error) =>
                      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unknown"), tone: "error" }),
                    );
                }}
                trigger={() => (
                  <button
                    type="button"
                    className={cn(badgeVariants({ variant: "outline" }), "h-7 gap-1.5 rounded-full px-2.5 text-mini")}
                  >
                    <TopicStatusIcon status={topic.status} />
                    <span>{t(`topic.status.${topic.status}`)}</span>
                  </button>
                )}
              />
              <h2 className="m-0 min-w-0 flex-1 truncate text-body-lg font-semibold text-ink">{topic.title}</h2>
              {topic.parent_topic_id ? (
                <Button size="sm" variant="secondary" className="h-7 px-2.5 text-tiny" onClick={() => setConclusionOpen(true)}>
                  {t("subtopic.conclusion")}
                </Button>
              ) : null}
            </div>

            {dormant ? (
              <SubtopicStartBanner
                canStart={canStart}
                starting={starting}
                onStart={() => {
                  setStarting(true);
                  void startSubtopic(config, topic.id)
                    .then(() => {
                      void conversation.actions.sync("delta");
                      onTopicUpdated();
                      toast({ message: t("subtopic.startedToast") });
                    })
                    .catch((error) =>
                      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "subtopic.startFailed"), tone: "error" }),
                    )
                    .finally(() => setStarting(false));
                }}
              />
            ) : null}

            <div className="flex min-h-0 flex-1 flex-col">
              <MessageStream
                compact
                viewportId={`subtopic-sheet-${topic.id}`}
                topic={topic}
                config={config}
                messages={conversation.messages}
                workStates={workStates}
                runs={conversation.runs}
                operations={conversation.operations}
                directory={directory}
                currentUserId={currentUserId}
                decidingId={decidingId}
                decideFailure={null}
                onDecide={(operation, decision) => {
                  setDecidingId(operation.id);
                  void conversation.actions
                    .decide(operation, decision)
                    .then(() => conversation.actions.sync("delta"))
                    .finally(() => setDecidingId(null));
                }}
                onStopRun={(run) => void cancelRun(config, run.id).then(() => conversation.actions.sync("delta"))}
                onRetryRun={(runId) => {
                  setRetryingRunId(runId);
                  void retryRun(config, runId)
                    .then(() => conversation.actions.sync("delta"))
                    .finally(() => setRetryingRunId(null));
                }}
                retryingRunId={retryingRunId}
                onOpenRun={(runId) => onOpenRun(topic.id, runId)}
                onOpenSubtopic={onOpenSubtopic}
                onDownload={onDownloadAttachment}
                onPreviewAttachment={onPreviewAttachment}
                hasEarlier={conversation.hasEarlier}
                loadingEarlier={conversation.loadingEarlier}
                onLoadEarlier={() => void conversation.actions.loadEarlier()}
              />
            </div>

            <div className="border-t border-line-soft">
              <Composer
                compact
                directory={directory}
                presence={presence}
                sending={sending}
                failure={sendError}
                activeRuns={activeRuns.length}
                onStop={() => void Promise.allSettled(activeRuns.map((run) => cancelRun(config, run.id))).then(() => conversation.actions.sync("delta"))}
                attachments={attachmentDraft.items}
                onUpload={attachmentDraft.upload}
                onRemoveAttachment={attachmentDraft.remove}
                onPreviewAttachment={(att) => onPreviewAttachment(att)}
                draftId={topic.id}
                onRestoreAttachments={attachmentDraft.restore}
                onSend={async (text, mentions) => {
                  setSending(true);
                  setSendError(null);
                  try {
                    await conversation.actions.send(text, {
                      mentions,
                      clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
                    });
                    attachmentDraft.reset();
                    onTopicUpdated();
                    return true;
                  } catch (error) {
                    setSendError(localizeFailure(error instanceof ApiFailure ? error : null, "chat.sendFailed"));
                    return false;
                  } finally {
                    setSending(false);
                  }
                }}
                onOpenSubtopic={() => setSubtopicOpen(true)}
              />
            </div>

            <ConclusionDialog
              open={conclusionOpen}
              config={config}
              subtopicId={topic.id}
              onClose={() => setConclusionOpen(false)}
              onPosted={() => {
                setConclusionOpen(false);
                void conversation.actions.sync("delta");
                onTopicUpdated();
              }}
            />

            <SubtopicDialog
              open={subtopicOpen}
              config={config}
              topic={topic}
              agents={agents}
              members={members}
              onClose={() => setSubtopicOpen(false)}
              onCreated={(created) => {
                setSubtopicOpen(false);
                onOpenSubtopic(created.id);
              }}
            />
          </>
        ) : (
          <div className="grid flex-1 place-items-center p-6">
            <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[320px]" />
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}
