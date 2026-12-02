import type { CSSProperties } from "react";
import { LayoutGrid, PanelLeft } from "lucide-react";

import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { TopicLayoutMode } from "@/lib/topicLayout";

export interface TopicLayoutSwitchProps {
  value: TopicLayoutMode;
  onChange: (next: TopicLayoutMode) => void;
  /** Tighter sizing for the narrow split-view rail header. */
  compact?: boolean;
  className?: string;
}

/**
 * Icon-only segmented switcher between the default tiled card wall and classic split view.
 */
export function TopicLayoutSwitch({ value, onChange, compact = false, className }: TopicLayoutSwitchProps) {
  const { t } = useI18n();
  const activeIdx = value === "split" ? 1 : 0;

  return (
    <div
      role="group"
      data-guide="topics-layout"
      aria-label={t("topics.layout.label")}
      className={cn("topic-layout-switch", compact && "is-compact", className)}
      style={{ "--layout-idx": activeIdx } as CSSProperties}
    >
      <span className="topic-layout-thumb" aria-hidden="true" />
      <button
        type="button"
        aria-pressed={value === "cards"}
        aria-label={t("topics.layout.cards")}
        title={t("topics.layout.cards")}
        className="topic-layout-btn"
        onClick={() => onChange("cards")}
      >
        <LayoutGrid className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
      </button>
      <button
        type="button"
        aria-pressed={value === "split"}
        aria-label={t("topics.layout.split")}
        title={t("topics.layout.split")}
        className="topic-layout-btn"
        onClick={() => onChange("split")}
      >
        <PanelLeft className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
      </button>
    </div>
  );
}
