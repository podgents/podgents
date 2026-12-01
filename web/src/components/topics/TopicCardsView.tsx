import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { ArrowUp, PanelRight, RotateCcw, Search, SquarePen, X } from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { QuickFilters } from "@/components/topics/QuickFilters";
import { TopicCard, type CardResizeEdge } from "@/components/topics/TopicCard";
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
import { TopicDetail } from "@/components/topics/TopicDetail";
import { TopicDetailSkeleton } from "@/components/topics/TopicDetailSkeleton";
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
import { useTopicResources } from "@/hooks/useTopicResources";
import { useTopicRunHistory } from "@/hooks/useTopicRunHistory";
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
  type ParticipantKind,
  type Topic,
  type TopicStatus,
  type TopicUpdate,
  type TopicVisibility,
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
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

interface ActiveResize {
  id: string;
  edge: CardResizeEdge;
  startX: number;
  startY: number;
  originX: number;
  originY: number;
  originWidth: number;
  originHeight: number;
  originSpan: TopicCardSpan;
  canResizeLeft: boolean;
  canResizeRight: boolean;
  liveX: number;
  liveY: number;
  liveWidth: number;
  liveHeight: number;
  snapSize: TopicCardSize;
}

interface PendingCardUpdate {
  id: string;
  title: string;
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
  const { markRead } = useUnread();
  const [query, setQuery] = useState("");
  const [customSizes, setCustomSizes] = useState<Record<string, TopicCardSize>>(() => readCardSizes(sizeScope));
  const [activeResize, setActiveResize] = useState<ActiveResize | null>(null);
  const activeResizeRef = useRef<ActiveResize | null>(null);
  activeResizeRef.current = activeResize;
  const [pendingUpdates, setPendingUpdates] = useState<PendingCardUpdate[]>([]);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [gridNode, setGridNode] = useState<HTMLDivElement | null>(null);
  const [canvasWidth, setCanvasWidth] = useState(1200);

  // Dialog & sidebar states shared across cards.
  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [focusSubtopicId, setFocusSubtopicId] = useState<string | null>(null);
  const [detailTopicId, setDetailTopicId] = useState<string | null>(null);
  const seenSnapshotRef = useRef<Map<string, { watermark: number; lastSeq: number }> | null>(null);
  const lastFilterSigRef = useRef("");
  const lastScrolledHighlightRef = useRef<string | null>(null);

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
  const filterSig = useMemo(() => JSON.stringify({ filters, query }), [filters, query]);

  // Scroll a newly highlighted topic card into view only when the target id changes,
  // never on subsequent masonry reflows caused by live updates or card resizing.
  useEffect(() => {
    if (!highlightedTopicId) {
      lastScrolledHighlightRef.current = null;
      return;
    }
    if (!masonry.rects[highlightedTopicId] || lastScrolledHighlightRef.current === highlightedTopicId) return;
    lastScrolledHighlightRef.current = highlightedTopicId;
    const tile = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${highlightedTopicId}"]`);
    tile?.scrollIntoView?.({ behavior: "smooth", block: "nearest" });
  }, [highlightedTopicId, masonry.rects, gridNode]);

  // Detect new topic activity while the user is scrolled down and show a floating top reminder
  // instead of jumping the viewport back to the top.
  useEffect(() => {
    if (loading && topics.length === 0) return;
    const nextSnapshot = new Map<string, { watermark: number; lastSeq: number }>();
    for (const item of topics) {
      nextSnapshot.set(item.id, {
        watermark: item.watermark,
        lastSeq: item.last_message?.sequence ?? 0,
      });
    }

    if (seenSnapshotRef.current === null) {
      seenSnapshotRef.current = nextSnapshot;
      lastFilterSigRef.current = filterSig;
      return;
    }

    if (lastFilterSigRef.current !== filterSig) {
      lastFilterSigRef.current = filterSig;
      seenSnapshotRef.current = nextSnapshot;
      setPendingUpdates([]);
      return;
    }

    const scroller = scrollerRef.current;
    const scrollTop = scroller?.scrollTop ?? 0;
    const clientHeight = scroller?.clientHeight ?? 0;
    const prevSnapshot = seenSnapshotRef.current;
    seenSnapshotRef.current = nextSnapshot;

    if (scrollTop <= 60) return;

    const fresh: PendingCardUpdate[] = [];
    for (const topic of visibleTopics) {
      const prev = prevSnapshot.get(topic.id);
      const lastSeq = topic.last_message?.sequence ?? 0;
      const grew = prev ? topic.watermark > prev.watermark || lastSeq > prev.lastSeq : true;
      if (!grew) continue;
      if (topic.last_message?.author_id === currentUserId) continue;
      if (detailTopicId === topic.id) continue;
      const rect = masonry.rects[topic.id];
      const outOfView =
        !rect ||
        rect.y + rect.height <= scrollTop + 32 ||
        (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      if (outOfView) {
        fresh.push({ id: topic.id, title: topic.title });
      }
    }

    if (fresh.length > 0) {
      setPendingUpdates((current) => {
        const seen = new Set(fresh.map((item) => item.id));
        return [...fresh, ...current.filter((item) => !seen.has(item.id))];
      });
    }
  }, [topics, visibleTopics, loading, filterSig, currentUserId, detailTopicId, masonry.rects]);

  const handleCanvasScroll = useCallback(() => {
    if (pendingUpdates.length === 0) return;
    const scroller = scrollerRef.current;
    if (!scroller) return;
    const scrollTop = scroller.scrollTop;
    if (scrollTop <= 40) {
      setPendingUpdates([]);
      return;
    }
    const clientHeight = scroller.clientHeight;
    setPendingUpdates((current) => {
      const remaining = current.filter((item) => {
        const rect = masonry.rects[item.id];
        if (!rect) return true;
        return rect.y + rect.height <= scrollTop + 32 || (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      });
      return remaining.length === current.length ? current : remaining;
    });
  }, [pendingUpdates.length, masonry.rects]);

  const openDetailSidebar = useCallback(
    (topicId: string) => {
      const target = topics.find((item) => item.id === topicId);
      if (target) markRead(target.id, target.watermark);
      setDetailTopicId(topicId);
      setPendingUpdates((current) => current.filter((item) => item.id !== topicId));
    },
    [topics, markRead],
  );

  const jumpToLatestUpdate = useCallback(() => {
    const lead = pendingUpdates[0];
    const scroller = scrollerRef.current;
    if (lead && scroller) {
      const rect = masonry.rects[lead.id];
      const targetTop = rect ? Math.max(0, rect.y - 16) : 0;
      scroller.scrollTo?.({ top: targetTop, behavior: "smooth" });
      markRead(lead.id, topics.find((item) => item.id === lead.id)?.watermark ?? 0);
    }
    setPendingUpdates([]);
  }, [pendingUpdates, masonry.rects, markRead, topics]);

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
    (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => {
      if (event.button !== 0) return;
      const rect = masonry.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();
      const stride = masonry.colWidth + CARD_GRID_GAP;
      const colIndex = stride > 0 ? Math.round(rect.x / stride) : 0;
      const canResizeLeft = canSpanWide && (colIndex > 0 || rect.colSpan === 2);
      const canResizeRight = canSpanWide && (colIndex + rect.colSpan < masonry.cols || rect.colSpan === 2);
      document.body.classList.add("tc-resizing");
      setActiveResize({
        id: topicId,
        edge,
        startX: event.clientX,
        startY: event.clientY,
        originX: rect.x,
        originY: rect.y,
        originWidth: rect.width,
        originHeight: rect.height,
        originSpan: rect.colSpan,
        canResizeLeft,
        canResizeRight,
        liveX: rect.x,
        liveY: rect.y,
        liveWidth: rect.width,
        liveHeight: rect.height,
        snapSize: { colSpan: rect.colSpan, height: rect.height },
      });
    },
    [masonry.rects, masonry.colWidth, masonry.cols, canSpanWide],
  );

  useEffect(() => {
    if (!activeResize) return;
    const colWidth = masonry.colWidth;
    const maxWidth = canSpanWide ? colWidth * 2 + CARD_GRID_GAP : colWidth;

    const handleMove = (event: PointerEvent) => {
      const current = activeResizeRef.current;
      if (!current) return;
      const resizesWidth = current.edge !== "bottom";
      const resizesHeight = current.edge !== "left" && current.edge !== "right";
      const fromLeft = current.edge === "left" || current.edge === "bottom-left";
      const dy = resizesHeight ? event.clientY - current.startY : 0;
      const nextHeight = Math.min(CARD_MAX_HEIGHT, Math.max(CARD_MIN_HEIGHT, current.originHeight + dy));

      let nextWidth = current.originWidth;
      let nextX = current.originX;
      let nextSpan: TopicCardSpan = current.originSpan;

      if (resizesWidth) {
        if (fromLeft) {
          const rightAnchor = current.originX + current.originWidth;
          const minLeft = current.canResizeLeft ? Math.max(0, rightAnchor - maxWidth) : current.originX;
          const maxLeftWidth = rightAnchor - minLeft;
          const dx = current.startX - event.clientX;
          nextWidth = Math.min(maxLeftWidth, Math.max(colWidth, current.originWidth + dx));
          nextX = rightAnchor - nextWidth;
          nextSpan =
            current.canResizeLeft && canSpanWide
              ? nextWidth > colWidth * 1.38
                ? 2
                : 1
              : current.originSpan;
        } else {
          const maxRightWidth = current.canResizeRight ? maxWidth : current.originWidth;
          const dx = event.clientX - current.startX;
          nextWidth = Math.min(maxRightWidth, Math.max(colWidth, current.originWidth + dx));
          nextX = current.originX;
          nextSpan =
            current.canResizeRight && canSpanWide
              ? nextWidth > colWidth * 1.38
                ? 2
                : 1
              : current.originSpan;
        }
      }

      const next: ActiveResize = {
        ...current,
        liveX: nextX,
        liveY: current.originY,
        liveWidth: nextWidth,
        liveHeight: nextHeight,
        snapSize: { colSpan: nextSpan, height: Math.round(nextHeight) },
      };
      activeResizeRef.current = next;
      setActiveResize(next);
    };

    const handleUp = () => {
      document.body.classList.remove("tc-resizing");
      const current = activeResizeRef.current;
      activeResizeRef.current = null;
      setActiveResize(null);
      if (current) {
        updateCardSize(current.id, current.snapSize);
      }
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

      <div className="cards-stage-wrap">
        {pendingUpdates.length > 0 ? (
          <div className="tc-new-updates-wrap">
            <div className="tc-new-updates-bar" role="status" aria-live="polite">
              <span className="tc-unread-dot" aria-hidden="true" />
              <span className="tc-new-updates-label">
                {pendingUpdates.length === 1
                  ? t("topics.cards.newUpdateSingle", { title: pendingUpdates[0]!.title })
                  : t("topics.cards.newUpdateMulti", { count: pendingUpdates.length })}
              </span>
              <div className="tc-new-updates-actions">
                <button
                  type="button"
                  className="tc-new-updates-btn is-primary"
                  onClick={jumpToLatestUpdate}
                >
                  <ArrowUp className="h-3 w-3 flex-none" aria-hidden="true" />
                  <span>{t("topics.cards.jumpToUpdate")}</span>
                </button>
                <button
                  type="button"
                  className="tc-new-updates-btn"
                  onClick={() => openDetailSidebar(pendingUpdates[0]!.id)}
                >
                  <PanelRight className="h-3 w-3 flex-none" aria-hidden="true" />
                  <span>{t("topics.cards.openDetail")}</span>
                </button>
                <button
                  type="button"
                  className="tc-new-updates-close"
                  aria-label={t("common.close")}
                  onClick={() => setPendingUpdates([])}
                >
                  <X className="h-3 w-3" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>
        ) : null}

        <div ref={scrollerRef} className="cards-canvas" onScroll={handleCanvasScroll}>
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
                  const stride = masonry.colWidth + CARD_GRID_GAP;
                  const colIndex = stride > 0 ? Math.round(rect.x / stride) : 0;
                  const canResizeLeft = canSpanWide && (colIndex > 0 || rect.colSpan === 2);
                  const canResizeRight = canSpanWide && (colIndex + rect.colSpan < masonry.cols || rect.colSpan === 2);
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
                      projectName={projectName}
                      canManage={canManage(topic)}
                      highlighted={highlightedTopicId === topic.id}
                      detailOpen={detailTopicId === topic.id}
                      rect={rect}
                      canSpanWide={canSpanWide}
                      canResizeLeft={canResizeLeft}
                      canResizeRight={canResizeRight}
                      resizing={activeResize?.id === topic.id}
                      liveResize={
                        activeResize?.id === topic.id
                          ? {
                              x: activeResize.liveX,
                              y: activeResize.liveY,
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
                      onOpenDetail={(item) => openDetailSidebar(item.id)}
                      onOpenFocus={onOpenFocusSplit}
                      onOpenSubtopic={(subId) => setFocusSubtopicId(subId)}
                      onOpenRun={onOpenRun}
                      onOpenSubtopicDialog={setSubtopicTarget}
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
      </div>

      {/* Modals & slide-over sidebars triggered directly from cards */}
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

      <TopicDetailSheet
        topicId={detailTopicId}
        config={config}
        stream={stream}
        currentUserId={currentUserId}
        agents={agents}
        members={members}
        machines={machines}
        projects={projects}
        projectName={projectName}
        canManage={canManage}
        onClose={() => setDetailTopicId(null)}
        onOpenSubtopic={(id) => {
          setDetailTopicId(null);
          setFocusSubtopicId(id);
        }}
        onOpenRun={onOpenRun}
        onPreviewAttachment={onPreviewAttachment}
        onDownloadAttachment={onDownloadAttachment}
        onTopicUpdated={() => void onReload()}
      />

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

/** Slide-over right sidebar reusing the shared TopicDetail inspector without leaving the tiled view. */
function TopicDetailSheet({
  topicId,
  config,
  stream,
  currentUserId,
  agents,
  members,
  projects,
  projectName,
  canManage,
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
  projects: Project[];
  projectName: (id: string) => string | undefined;
  canManage: (topic: Topic) => boolean;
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
  const topic = conversation.topic;
  const topicResources = useTopicResources(config, topicId, conversation.messages.at(-1)?.id);
  const runHistory = useTopicRunHistory(config, topicId, conversation.runs);

  const [participantOpen, setParticipantOpen] = useState(false);
  const [conclusionOpen, setConclusionOpen] = useState(false);
  const [resourcesOpen, setResourcesOpen] = useState(false);

  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const people = useMemo(() => {
    const list: Array<{ kind: ParticipantKind; id: string; name: string; avatar?: string }> = agents.map((agent) => ({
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
  }, [agents, members]);

  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const patchTopic = async (body: TopicUpdate) => {
    if (!topic) return;
    try {
      await updateTopic(config, topic.id, body, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unknown"), tone: "error" });
    }
  };

  const changeVisibility = async (visibility: TopicVisibility) => {
    if (!topic || topic.visibility === visibility) return;
    try {
      const updated = await updateTopic(config, topic.id, { visibility }, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
      toast({ message: t("chat.visibilityChanged", { value: t(`topic.visibility.${updated.visibility}`) }) });
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "error.unknown"), tone: "error" });
    }
  };

  const changeMode = async (mode: "directed" | "free") => {
    if (!topic || topic.mode === mode) return;
    try {
      const updated = await updateTopic(config, topic.id, { mode }, topic.version);
      await conversation.actions.sync("delta");
      onTopicUpdated();
      toast({ message: t("chat.modeSwitched", { mode: t(`topic.mode.${updated.mode}`) }) });
    } catch (error) {
      toast({ message: localizeFailure(error instanceof ApiFailure ? error : null, "chat.modeSwitchFailed"), tone: "error" });
    }
  };

  const resourcesPending = Boolean(topic) && !topicResources.settled;
  const canConclude = useMemo(() => {
    if (!topic || !currentUserId) return undefined;
    return topic.participants.some((participant) => participant.kind === "user" && participant.id === currentUserId);
  }, [topic, currentUserId]);

  return (
    <Sheet open={Boolean(topicId)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent side="right" className="flex w-[min(92vw,340px)] flex-col gap-0 border-l border-line bg-surface-2 p-0">
        <SheetHeader className="sr-only">
          <SheetTitle>{topic?.title ?? t("chat.detail")}</SheetTitle>
          <SheetDescription>{t("topics.rail.description")}</SheetDescription>
        </SheetHeader>

        <div className="flex flex-none items-center gap-2 border-b border-line-soft px-4 py-3 pr-12">
          <h2 className="m-0 min-w-0 flex-1 truncate text-body-lg font-semibold text-ink">
            {topic?.title ?? t("chat.detail")}
          </h2>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {conversation.failure && !topic ? (
            <div className="p-4">
              <ErrorNotice failure={conversation.failure} onRetry={() => void conversation.actions.sync("full")} />
            </div>
          ) : topic && !resourcesPending ? (
            <TopicDetail
              className="is-inline"
              topic={topic}
              directory={directory}
              runs={runHistory.runs}
              runHistory={runHistory}
              onOpenRun={(runId) => onOpenRun(topic.id, runId)}
              projectName={topic.project_id ? projectName(topic.project_id) : undefined}
              resources={topicResources}
              config={config}
              onPreviewAttachment={onPreviewAttachment}
              onDownloadAttachment={onDownloadAttachment}
              onOpenResources={() => setResourcesOpen(true)}
              canConclude={canConclude}
              canManage={canManage(topic)}
              people={people}
              projects={projects}
              onStatusChange={(status) => void patchTopic({ status })}
              onOwnerChange={(owner) => void patchTopic({ owner })}
              onVisibilityChange={(visibility) => void changeVisibility(visibility)}
              onModeChange={(mode) => void changeMode(mode)}
              onProjectChange={(projectId) => void patchTopic({ project_id: projectId })}
              onOpenSubtopic={onOpenSubtopic}
              onInvite={() => setParticipantOpen(true)}
              onConclusion={() => setConclusionOpen(true)}
            />
          ) : (
            <TopicDetailSkeleton className="is-inline" />
          )}
        </div>

        {topic ? (
          <>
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
                onTopicUpdated();
              }}
              onFailure={() => undefined}
            />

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

            <ResourceDialog
              open={resourcesOpen}
              onClose={() => setResourcesOpen(false)}
              state={topicResources}
              config={config}
              onPreview={onPreviewAttachment}
              onDownload={onDownloadAttachment}
            />
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
