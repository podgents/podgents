import { Layers } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { TopicGrouping } from "@/lib/topicRail";

/** Default first; the catalogue dimensions follow the order the workspace is organized in. */
const GROUPINGS: readonly TopicGrouping[] = ["time", "project", "app", "group"];

/**
 * Grouping switcher beside the topic filters.
 *
 * One single choice at a time: the default time buckets (pinned / active / earlier), or a
 * catalogue dimension the list is reorganized by. App is offered only when the workspace has
 * apps at all; selecting one keeps it visible even if the list later has no match.
 */
export function TopicGroupMenu({
  value,
  onChange,
  appAvailable,
  boundary,
}: {
  value: TopicGrouping;
  onChange: (next: TopicGrouping) => void;
  appAvailable: boolean;
  boundary?: HTMLElement | null;
}) {
  const { t } = useI18n();

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          size="icon"
          variant="ghost"
          aria-label={t("topics.groupBy.open")}
          aria-haspopup="dialog"
        >
          <Layers className="ic" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      {/* Same collision boundary as the filter panel: align to the button without covering the global nav. */}
      <PopoverContent
        align="end"
        collisionBoundary={boundary ?? undefined}
        collisionPadding={14}
        className="tl-filter-pop w-[220px] p-3"
      >
        <div role="group" aria-label={t("topics.groupBy")} className="flex flex-col gap-2">
          <span className="px-0.5 text-micro text-ink-4">{t("topics.groupBy")}</span>
          <div className="flex flex-wrap gap-1.5">
            {GROUPINGS.filter((grouping) => grouping !== "app" || appAvailable || value === "app").map(
              (grouping) => {
                const active = value === grouping;
                return (
                  <button
                    key={grouping}
                    type="button"
                    className={cn("chip", active && "on")}
                    aria-pressed={active}
                    onClick={() => onChange(grouping)}
                  >
                    {t(`topics.groupBy.${grouping}`)}
                  </button>
                );
              },
            )}
          </div>
        </div>
      </PopoverContent>
    </Popover>
  );
}
