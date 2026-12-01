import type { CSSProperties } from "react";
import { LayoutGrid, PanelLeft } from "lucide-react";

import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { TopicLayoutMode } from "@/lib/topicLayout";

export interface TopicLayoutSwitchProps {
  value: TopicLayoutMode;
  onChange: (next: TopicLayoutMode) => void;
  /** Icon-only pill for tight rail headers; defaults to showing icon + short label. */
  compact?: boolean;
  className?: string;
}

/**
 * Segmented layout switcher between the classic split view and the adaptive tiled card wall.
 */
export function TopicLayoutSwitch({ value, onChange, compact = false, className }: TopicLayoutSwitchProps) {
  const { t } = useI18n();
  const activeIdx = value === "cards" ? 1 : 0;

  return (
    <div
      role="group"
      aria-label={t("topics.layout.label")}
      className={cn("topic-layout-switch", compact && "is-compact", className)}
      style={{ "--layout-idx": activeIdx } as CSSProperties}
    >
      <span className="topic-layout-thumb" aria-hidden="true" />
      <button
        type="button"
        aria-pressed={value === "split"}
        aria-label={t("topics.layout.split")}
        title={t("topics.layout.split")}
        className="topic-layout-btn"
        onClick={() => onChange("split")}
      >
        <PanelLeft className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
        {compact ? null : <span>{t("topics.layout.split")}</span>}
      </button>
      <button
        type="button"
        aria-pressed={value === "cards"}
        aria-label={t("topics.layout.cards")}
        title={t("topics.layout.cards")}
        className="topic-layout-btn"
        onClick={() => onChange("cards")}
      >
        <LayoutGrid className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
        {compact ? null : <span>{t("topics.layout.cards")}</span>}
      </button>
    </div>
  );
}
