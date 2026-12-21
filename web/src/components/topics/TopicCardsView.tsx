import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { StreamStatusBanner } from "@/components/topics/StreamStatusBanner";
import { SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { countTopicFilters, topicProjectOptions } from "@/components/topics/TopicFilterMenu";
import type { Topic } from "@/lib/conversation";
import {
  CARD_GRID_GAP,
  CARD_ROW_UNIT,
  filterAndSortCardTopics,
  readGridPreferences,
  type GridLayoutResult,
  type TopicGridPreferences,
} from "@/lib/topicLayout";
import { useOptionalTopicDrawer } from "@/providers/topicDrawer";
import { useUnread } from "@/providers/unread";
import type {
  ActiveDragState,
  ActiveInteractionSession,
  ActiveResizeState,
  TopicCardsViewProps,
} from "./cards/cardsGridTypes";
import { PendingUpdatesBanner } from "./cards/PendingUpdatesBanner";
import { TopicCardsGridCanvas } from "./cards/TopicCardsGridCanvas";
import { TopicCardsToolbar } from "./cards/TopicCardsToolbar";
import { useCardDeckSubtopics } from "./cards/useCardDeckSubtopics";
import { useCardGridCanvasEffects } from "./cards/useCardGridCanvasEffects";
import { useCardGridDrag } from "./cards/useCardGridDrag";
import { useCardGridLayout } from "./cards/useCardGridLayout";
import { useCardGridResize } from "./cards/useCardGridResize";
import { usePendingCardUpdates } from "./cards/usePendingCardUpdates";

export type { TopicCardsViewProps };

/**
 * Discrete bento grid canvas for the Topic Page.
 * Cards snap to uniform column and row spans, support drag-to-reposition with automatic local
 * position locking, and unfold parent-subtopic decks directly into adjacent grid cells.
 */
export function TopicCardsView(props: TopicCardsViewProps) {
  const {
    topics, loading, failure, hasMore, loadingMore, onLoadMore, onReload, config, stream,
    currentUserId, agents, members, machines, groups, projects, projectName, canManage,
    filters, onFiltersChange, onLayoutChange, onOpenPlaza, highlightedTopicId, creating,
    onOpenNew, onCloseNew, onCreatedTopic, onOpenRun, onSetPinned, onSetArchived,
    onPreviewAttachment, onDownloadAttachment, sizeScope, skipEntrance = false,
  } = props;
  const { markRead } = useUnread();
  const topicDrawer = useOptionalTopicDrawer();
  const activeDrawerTopicId = topicDrawer?.open ? topicDrawer.topicId : null;

  const [query, setQuery] = useState("");
  const [gridPrefs, setGridPrefs] = useState<TopicGridPreferences>(() => readGridPreferences(sizeScope));
  const [activeInteraction, setActiveInteraction] = useState<ActiveInteractionSession | null>(null);
  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [gridNode, setGridNode] = useState<HTMLDivElement | null>(null);
  const [canvasWidth, setCanvasWidth] = useState(() =>
    typeof window === "undefined" ? 1200 : Math.min(1200, Math.max(280, window.innerWidth - 28)),
  );

  const activeDragRef = useRef<ActiveDragState | null>(null);
  const activeResizeRef = useRef<ActiveResizeState | null>(null);
  const ghostRef = useRef<HTMLDivElement | null>(null);
  const hudRef = useRef<HTMLDivElement | null>(null);
  const lastHudTextRef = useRef("");
  const cancelInteractionRef = useRef<(() => void) | null>(null);
  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const gridNodeRef = useRef<HTMLDivElement | null>(null);
  const sharedGridLayoutRef = useRef<GridLayoutResult>({
    rects: {},
    cols: 1,
    rows: 0,
    colWidth: 320,
    rowUnit: CARD_ROW_UNIT,
    gap: CARD_GRID_GAP,
    totalHeight: 0,
  });
  const sharedGridPrefsRef = useRef<TopicGridPreferences>(gridPrefs);
  sharedGridPrefsRef.current = gridPrefs;

  const handleGridRef = useCallback((node: HTMLDivElement | null) => {
    gridNodeRef.current = node;
    setGridNode(node);
  }, []);

  useEffect(() => () => cancelInteractionRef.current?.(), []);
  useEffect(() => setGridPrefs(readGridPreferences(sizeScope)), [sizeScope]);

  const visibleRootTopics = useMemo(
    () => filterAndSortCardTopics(topics, filters, query, currentUserId, projectName),
    [topics, filters, query, currentUserId, projectName],
  );

  const deck = useCardDeckSubtopics({
    config,
    stream,
    topics,
    visibleRootTopics,
    gridPrefs,
    gridPrefsRef: sharedGridPrefsRef,
    gridLayoutRef: sharedGridLayoutRef,
  });

  const layout = useCardGridLayout({
    sizeScope,
    canvasWidth,
    visibleDeckItems: deck.visibleDeck.items,
    gridPrefs,
    setGridPrefs,
    gridNodeRef,
    ghostRef,
    activeDragRef,
    activeResizeRef,
  });
  sharedGridLayoutRef.current = layout.gridLayout;

  const startCardDrag = useCardGridDrag({
    gridNodeRef,
    scrollerRef,
    gridLayoutRef: layout.gridLayoutRef,
    activeDragRef,
    activeResizeRef,
    cancelInteractionRef,
    setActiveInteraction,
    handleFamilyHover: layout.handleFamilyHover,
    markTileSettling: layout.markTileSettling,
    runLiveReflow: layout.runLiveReflow,
    restoreCommittedSiblings: layout.restoreCommittedSiblings,
    commitGridPrefs: layout.commitGridPrefs,
    syncDisplacedPins: layout.syncDisplacedPins,
  });

  const startResize = useCardGridResize({
    gridNodeRef,
    hudRef,
    lastHudTextRef,
    gridLayoutRef: layout.gridLayoutRef,
    gridPrefsRef: layout.gridPrefsRef,
    activeDragRef,
    activeResizeRef,
    cancelInteractionRef,
    setActiveInteraction,
    handleFamilyHover: layout.handleFamilyHover,
    markTileSettling: layout.markTileSettling,
    runLiveReflow: layout.runLiveReflow,
    restoreCommittedSiblings: layout.restoreCommittedSiblings,
    commitGridPrefs: layout.commitGridPrefs,
    syncDisplacedPins: layout.syncDisplacedPins,
  });

  useCardGridCanvasEffects({
    gridNode,
    searchInputRef,
    ghostRef,
    hudRef,
    lastHudTextRef,
    activeDragRef,
    activeResizeRef,
    activeInteraction,
    highlightedTopicId,
    rects: layout.gridLayout.rects,
    onCanvasWidthChange: setCanvasWidth,
  });

  const filterSig = useMemo(() => JSON.stringify({ filters, query }), [filters, query]);
  const updates = usePendingCardUpdates({
    topics,
    visibleRootTopics,
    loading,
    filterSig,
    currentUserId,
    activeDrawerTopicId,
    rects: layout.gridLayout.rects,
    gridLayoutRef: layout.gridLayoutRef,
    scrollerRef,
    markRead,
  });

  const parentTitleMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const topic of topics) map.set(topic.id, topic.title);
    return map;
  }, [topics]);

  const projectOptions = useMemo(() => topicProjectOptions(topics, projectName), [topics, projectName]);
  const activeFilterCount = countTopicFilters(filters);
  const runningTopicCount = useMemo(
    () =>
      topics.filter(
        (item) =>
          !item.archived_at &&
          ((item.running_agents?.length ?? 0) > 0 ||
            item.subtopics.some((sub) => (sub.running_agents?.length ?? 0) > 0)),
      ).length,
    [topics],
  );

  const openTopicSidebar = useCallback(
    (topicId: string, detailOpen: boolean) => {
      const target = deck.visibleTopics.find((item) => item.id === topicId) ?? topics.find((item) => item.id === topicId);
      if (target) markRead(target.id, target.watermark);
      topicDrawer?.openTopic(topicId, { detailOpen });
      updates.clearPendingUpdate(topicId);
    },
    [deck.visibleTopics, topics, markRead, topicDrawer, updates.clearPendingUpdate],
  );

  const handleLocateOrOpenSubtopic = useCallback(
    (subId: string) => {
      if (layout.gridLayoutRef.current.rects[subId]) {
        updates.spotlightTopic(subId);
        return;
      }
      openTopicSidebar(subId, false);
    },
    [layout.gridLayoutRef, updates.spotlightTopic, openTopicSidebar],
  );

  const clearAll = useCallback(() => {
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
  }, [onFiltersChange]);

  const openDetailCard = useCallback((item: Topic) => openTopicSidebar(item.id, true), [openTopicSidebar]);
  const openDetailById = useCallback((id: string) => openTopicSidebar(id, true), [openTopicSidebar]);
  const openFocusCard = useCallback((id: string) => openTopicSidebar(id, false), [openTopicSidebar]);
  const handleCardTopicUpdated = useCallback(() => {
    void onReload();
    deck.refreshActiveSubtopics();
  }, [onReload, deck.refreshActiveSubtopics]);

  useEffect(
    () => topicDrawer?.subscribeTopicMutated(() => handleCardTopicUpdated()),
    [topicDrawer, handleCardTopicUpdated],
  );

  return (
    <div
      className="cards-page"
      data-stream-status={stream.status}
      data-layout-vt={skipEntrance ? "true" : undefined}
    >
      <TopicCardsToolbar
        filters={filters}
        query={query}
        runningTopicCount={runningTopicCount}
        projectOptions={projectOptions}
        hasCustomLayout={layout.hasCustomLayout}
        searchInputRef={searchInputRef}
        onQueryChange={setQuery}
        onFiltersChange={onFiltersChange}
        onClearAll={clearAll}
        onLayoutChange={onLayoutChange}
        onOpenPlaza={onOpenPlaza}
        onResetLayout={layout.resetLayout}
        onOpenNew={onOpenNew}
      />

      <StreamStatusBanner status={stream.status} onRetry={stream.retry} />

      <div className="cards-stage-wrap">
        <PendingUpdatesBanner
          pendingUpdates={updates.pendingUpdates}
          onJump={updates.jumpToLatestUpdate}
          onOpenDetail={openDetailById}
          onDismiss={updates.dismissPendingUpdates}
        />

        <TopicCardsGridCanvas
          scrollerRef={scrollerRef}
          ghostRef={ghostRef}
          hudRef={hudRef}
          onGridRef={handleGridRef}
          onScroll={updates.handleCanvasScroll}
          failure={failure}
          loading={loading}
          topicsCount={topics.length}
          visibleRootCount={visibleRootTopics.length}
          hasActiveFilters={activeFilterCount > 0 || Boolean(query.trim()) || filters.runningOnly}
          hasMore={hasMore}
          loadingMore={loadingMore}
          onLoadMore={onLoadMore}
          onReload={onReload}
          onClearAll={clearAll}
          onOpenNew={onOpenNew}
          config={config}
          stream={stream}
          currentUserId={currentUserId}
          agents={agents}
          members={members}
          machines={machines}
          projectName={projectName}
          canManage={canManage}
          highlightedTopicId={highlightedTopicId}
          arrivedTopicId={updates.arrivedTopicId}
          activeDrawerTopicId={activeDrawerTopicId}
          activeInteraction={activeInteraction}
          gridLayout={layout.gridLayout}
          gridPrefs={gridPrefs}
          canSpanWide={layout.canSpanWide}
          renderedTopics={deck.renderedTopics}
          visualIndexById={deck.visualIndexById}
          familyVisible={deck.visibleDeck.familyVisible}
          expandedParentSet={deck.expandedParentSet}
          parentTitleMap={parentTitleMap}
          unfoldOrigins={deck.unfoldOrigins}
          onFamilyHover={layout.handleFamilyHover}
          onDragStart={startCardDrag}
          onUnpinPosition={layout.unpinCardPosition}
          onToggleSubtopics={deck.toggleSubtopics}
          onLocateParent={updates.spotlightTopic}
          onResizePreset={layout.updateCardSize}
          onResizeStart={startResize}
          onResetSize={layout.resetCardSize}
          onSetPinned={onSetPinned}
          onSetArchived={onSetArchived}
          onOpenDetail={openDetailCard}
          onOpenFocus={openFocusCard}
          onOpenSubtopic={handleLocateOrOpenSubtopic}
          onOpenRun={onOpenRun}
          onOpenSubtopicDialog={setSubtopicTarget}
          onPreviewAttachment={onPreviewAttachment}
          onDownloadAttachment={onDownloadAttachment}
          onTopicUpdated={handleCardTopicUpdated}
        />
      </div>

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
            const parentId = subtopicTarget.id;
            setSubtopicTarget(null);
            deck.registerCreatedSubtopic(parentId, subtopic);
            void onReload();
            openTopicSidebar(subtopic.id, false);
          }}
        />
      ) : null}
    </div>
  );
}
