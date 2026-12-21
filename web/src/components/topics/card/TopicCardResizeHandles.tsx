import { memo, type PointerEvent as ReactPointerEvent } from "react";

import { useI18n } from "@/lib/i18n";
import type { TopicCardRowSpan, TopicCardSize } from "@/lib/topicLayout";
import type { CardResizeEdge } from "../TopicCard";

export interface TopicCardResizeHandlesProps {
  topicId: string;
  currentSize: TopicCardSize;
  canSpanWide: boolean;
  canResizeLeft: boolean;
  canResizeRight: boolean;
  onResizeStart: (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => void;
  onResetSize: (topicId: string) => void;
  onResizePreset?: (topicId: string, size: TopicCardSize) => void;
}

/** Precision corner and edge grid resize handles for tiled topic cards. */
export const TopicCardResizeHandles = memo(function TopicCardResizeHandles({
  topicId,
  currentSize,
  canSpanWide,
  canResizeLeft,
  canResizeRight,
  onResizeStart,
  onResetSize,
  onResizePreset,
}: TopicCardResizeHandlesProps) {
  const { t } = useI18n();

  return (
    <>
      {canResizeLeft ? (
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={t("topics.cards.resizeHandleLeft")}
          className="tc-resize-left"
          onPointerDown={(event) => onResizeStart(event, topicId, "left")}
          onDoubleClick={() => onResetSize(topicId)}
        />
      ) : null}

      {canResizeRight ? (
        <div
          role="separator"
          aria-orientation="vertical"
          aria-label={t("topics.cards.resizeHandle")}
          className="tc-resize-right"
          onPointerDown={(event) => onResizeStart(event, topicId, "right")}
          onDoubleClick={() => onResetSize(topicId)}
        />
      ) : null}

      <div
        role="separator"
        aria-orientation="horizontal"
        aria-label={t("topics.cards.resizeHandle")}
        className="tc-resize-bottom"
        onPointerDown={(event) => onResizeStart(event, topicId, "bottom")}
        onDoubleClick={() => onResetSize(topicId)}
      />

      {canResizeLeft ? (
        <button
          type="button"
          data-card-resize-left={topicId}
          aria-label={t("topics.cards.resizeHandleLeft")}
          title={t("topics.cards.resizeHandleLeft")}
          className="tc-resize-corner is-left"
          onPointerDown={(event) => onResizeStart(event, topicId, "bottom-left")}
          onDoubleClick={() => onResetSize(topicId)}
          onKeyDown={(event) => {
            if (!onResizePreset) return;
            if (event.key === "ArrowDown") {
              event.preventDefault();
              const nextRow = Math.min(3, currentSize.rowSpan + 1) as TopicCardRowSpan;
              onResizePreset(topicId, { colSpan: currentSize.colSpan, rowSpan: nextRow });
            } else if (event.key === "ArrowUp") {
              event.preventDefault();
              const nextRow = Math.max(1, currentSize.rowSpan - 1) as TopicCardRowSpan;
              onResizePreset(topicId, { colSpan: currentSize.colSpan, rowSpan: nextRow });
            } else if (event.key === "ArrowLeft" && canSpanWide) {
              event.preventDefault();
              onResizePreset(topicId, { colSpan: 2, rowSpan: currentSize.rowSpan });
            } else if (event.key === "ArrowRight") {
              event.preventDefault();
              onResizePreset(topicId, { colSpan: 1, rowSpan: currentSize.rowSpan });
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
        data-card-resize={topicId}
        data-height-only={!canResizeRight ? "true" : undefined}
        aria-label={t("topics.cards.resizeHandle")}
        title={t("topics.cards.resizeHandle")}
        className="tc-resize-corner"
        onPointerDown={(event) => onResizeStart(event, topicId, "bottom-right")}
        onDoubleClick={() => onResetSize(topicId)}
        onKeyDown={(event) => {
          if (!onResizePreset) return;
          if (event.key === "ArrowDown") {
            event.preventDefault();
            const nextRow = Math.min(3, currentSize.rowSpan + 1) as TopicCardRowSpan;
            onResizePreset(topicId, { colSpan: currentSize.colSpan, rowSpan: nextRow });
          } else if (event.key === "ArrowUp") {
            event.preventDefault();
            const nextRow = Math.max(1, currentSize.rowSpan - 1) as TopicCardRowSpan;
            onResizePreset(topicId, { colSpan: currentSize.colSpan, rowSpan: nextRow });
          } else if (event.key === "ArrowRight" && canSpanWide) {
            event.preventDefault();
            onResizePreset(topicId, { colSpan: 2, rowSpan: currentSize.rowSpan });
          } else if (event.key === "ArrowLeft") {
            event.preventDefault();
            onResizePreset(topicId, { colSpan: 1, rowSpan: currentSize.rowSpan });
          }
        }}
      >
        <svg viewBox="0 0 12 12" className="h-3 w-3" aria-hidden="true">
          <path d="M10.5 3.5L3.5 10.5M10.5 7.5L7.5 10.5" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      </button>
    </>
  );
});
