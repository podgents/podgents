import { memo, useState } from "react";

import {
  CARD_COL_SPANS,
  CARD_ROW_SPANS,
  type TopicCardColSpan,
  type TopicCardSize,
} from "@/lib/topicLayout";

export interface CardSizeMatrixProps {
  current: TopicCardSize;
  canSpanWide: boolean;
  label: string;
  formatSize: (cols: number, rows: number) => string;
  onSelect: (size: TopicCardSize) => void;
}

/** Interactive visual 2x3 grid matrix picker for discrete card dimensions. */
export const CardSizeMatrix = memo(function CardSizeMatrix({
  current,
  canSpanWide,
  label,
  formatSize,
  onSelect,
}: CardSizeMatrixProps) {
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
});
