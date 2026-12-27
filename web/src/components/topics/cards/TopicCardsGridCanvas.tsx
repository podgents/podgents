import { memo, type MutableRefObject, type PointerEvent as ReactPointerEvent, type RefObject } from "react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { TopicCard, type CardResizeEdge } from "@/components/topics/TopicCard";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { StatePanel } from "@/components/ui/state-panel";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import type { MessageAttachment, SubtopicSummary, Topic } from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import {
  CARD_GRID_GAP,
  CARD_ROW_UNIT,
  topicFamilyAccent,
  type GridLayoutResult,
  type TopicCardSize,
  type TopicGridPreferences,
} from "@/lib/topicLayout";
import type { describeWorkItems } from "@/lib/workQueue";
import type { EventEnvelope } from "@contracts/event-envelope";
import { cardEdgeResizeCapabilities, type ActiveInteractionSession } from "./cardsGridTypes";

export interface TopicCardsGridCanvasProps {
  scrollerRef: RefObject<HTMLDivElement | null>;
  ghostRef: MutableRefObject<HTMLDivElement | null>;
  hudRef: MutableRefObject<HTMLDivElement | null>;
  onGridRef: (node: HTMLDivElement | null) => void;
  onScroll: () => void;
  failure: ApiFailure | null;
  loading: boolean;
  topicsCount: number;
  visibleRootCount: number;
  hasActiveFilters: boolean;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  onReload: () => Promise<void>;
  onClearAll: () => void;
  onOpenNew: () => void;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  projectName: (id: string) => string | undefined;
  canManage: (topic: Topic) => boolean;
  highlightedTopicId: string | null;
  arrivedTopicId: string | null;
  activeDrawerTopicId: string | null;
  activeInteraction: ActiveInteractionSession | null;
  gridLayout: GridLayoutResult;
  gridPrefs: TopicGridPreferences;
  canSpanWide: boolean;
  renderedTopics: Topic[];
  visualIndexById: Map<string, number>;
  familyVisible: Set<string>;
  expandedParentSet: Set<string>;
  parentTitleMap: Map<string, string>;
  unfoldOrigins: Record<string, { x: number; y: number; seq: number }>;
  onFamilyHover: (familyId: string | null) => void;
  onDragStart: (event: ReactPointerEvent<HTMLElement>, topicId: string) => void;
  onUnpinPosition: (topicId: string) => void;
  onToggleSubtopics: (topicId: string, subtopics?: readonly SubtopicSummary[]) => void;
  onLocateParent: (parentId: string) => void;
  onResizePreset: (topicId: string, size: TopicCardSize) => void;
  onResizeStart: (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => void;
  onResetSize: (topicId: string) => void;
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

/** Scrollable grid canvas containing empty/loading states, backdrop overlays, and tiled TopicCard items. */
export const TopicCardsGridCanvas = memo(function TopicCardsGridCanvas({
  scrollerRef,
  ghostRef,
  hudRef,
  onGridRef,
  onScroll,
  failure,
  loading,
  topicsCount,
  visibleRootCount,
  hasActiveFilters,
  hasMore,
  loadingMore,
  onLoadMore,
  onReload,
  onClearAll,
  onOpenNew,
  config,
  stream,
  currentUserId,
  agents,
  members,
  machines,
  projectName,
  canManage,
  highlightedTopicId,
  arrivedTopicId,
  activeDrawerTopicId,
  activeInteraction,
  gridLayout,
  gridPrefs,
  canSpanWide,
  renderedTopics,
  visualIndexById,
  familyVisible,
  expandedParentSet,
  parentTitleMap,
  unfoldOrigins,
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
}: TopicCardsGridCanvasProps) {
  const { t } = useI18n();
  const interacting = activeInteraction !== null;
  const draggingId = activeInteraction?.mode === "drag" ? activeInteraction.id : null;
  const resizingId = activeInteraction?.mode === "resize" ? activeInteraction.id : null;
  const backdropRows = interacting ? Math.max(gridLayout.rows + 2, 4) : 0;

  return (
    <div ref={scrollerRef} className="cards-canvas" onScroll={onScroll}>
      {failure ? (
        <div className="mb-4">
          <ErrorNotice failure={failure} onRetry={() => void onReload()} />
        </div>
      ) : null}

      {loading && topicsCount === 0 ? (
        <div className="grid min-h-[50dvh] place-items-center">
          <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
        </div>
      ) : visibleRootCount === 0 ? (
        <div className="grid min-h-[55dvh] place-items-center">
          {hasActiveFilters ? (
            <EmptyState
              title={t("topics.filter.emptyTitle")}
              prop="bubble"
              action={
                <Button size="sm" variant="secondary" onClick={onClearAll}>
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
            ref={onGridRef}
            role="region"
            aria-label={t("topics.cards.grid")}
            className="cards-grid"
            data-interacting={interacting ? "true" : undefined}
            style={{
              height: `${Math.max(
                gridLayout.totalHeight,
                interacting ? backdropRows * CARD_ROW_UNIT + (backdropRows - 1) * CARD_GRID_GAP : 0,
              )}px`,
            }}
          >
            {interacting ? (
              <div
                aria-hidden="true"
                className="tc-grid-backdrop"
                style={{
                  gridTemplateColumns: `repeat(${gridLayout.cols}, ${gridLayout.colWidth}px)`,
                  gridTemplateRows: `repeat(${backdropRows}, ${CARD_ROW_UNIT}px)`,
                  gap: `${CARD_GRID_GAP}px`,
                }}
              >
                {Array.from({ length: gridLayout.cols * backdropRows }, (_, cellIdx) => (
                  <span key={cellIdx} className="tc-grid-cell" />
                ))}
              </div>
            ) : null}

            {interacting ? (
              <div
                ref={ghostRef}
                aria-hidden="true"
                className="tc-snap-ghost"
                data-mode={activeInteraction.mode}
              />
            ) : null}

            {resizingId ? <div ref={hudRef} className="tc-resize-hud" aria-hidden="true" /> : null}

            {renderedTopics.map((topic) => {
              const rect = gridLayout.rects[topic.id];
              if (!rect) return null;
              const index = visualIndexById.get(topic.id) ?? 0;
              const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(
                rect,
                gridLayout.cols,
                canSpanWide,
              );
              const parentId = topic.parent_topic_id ?? undefined;
              const familyRootId = parentId ?? (familyVisible.has(topic.id) ? topic.id : undefined);
              const familyAccent = familyRootId ? topicFamilyAccent(familyRootId) : undefined;
              const unfoldOrigin = unfoldOrigins[topic.id];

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
                  arrived={arrivedTopicId === topic.id}
                  detailOpen={activeDrawerTopicId === topic.id}
                  rect={rect}
                  canSpanWide={canSpanWide}
                  canResizeLeft={canResizeLeft}
                  canResizeRight={canResizeRight}
                  resizing={resizingId === topic.id}
                  dragging={draggingId === topic.id}
                  positionPinned={Boolean(gridPrefs.pinned[topic.id])}
                  hasCustomSize={Boolean(gridPrefs.sizes[topic.id])}
                  subtopicsExpanded={expandedParentSet.has(topic.id)}
                  parentId={parentId}
                  parentTitle={parentId ? parentTitleMap.get(parentId) : undefined}
                  familyRootId={familyRootId}
                  familyAccent={familyAccent}
                  unfoldDx={unfoldOrigin ? unfoldOrigin.x - rect.x : undefined}
                  unfoldDy={unfoldOrigin ? unfoldOrigin.y - rect.y : undefined}
                  unfoldDelay={unfoldOrigin ? Math.min(unfoldOrigin.seq, 5) * 45 : undefined}
                  onFamilyHover={onFamilyHover}
                  onDragStart={onDragStart}
                  onUnpinPosition={onUnpinPosition}
                  onToggleSubtopics={onToggleSubtopics}
                  onLocateParent={onLocateParent}
                  onResizePreset={onResizePreset}
                  onResizeStart={onResizeStart}
                  onResetSize={onResetSize}
                  onSetPinned={onSetPinned}
                  onSetArchived={onSetArchived}
                  onOpenDetail={onOpenDetail}
                  onOpenFocus={onOpenFocus}
                  onOpenSubtopic={onOpenSubtopic}
                  onOpenRun={onOpenRun}
                  onOpenSubtopicDialog={onOpenSubtopicDialog}
                  onPreviewAttachment={onPreviewAttachment}
                  onDownloadAttachment={onDownloadAttachment}
                  onTopicUpdated={onTopicUpdated}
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
  );
});
