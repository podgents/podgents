import { memo } from "react";
import { ChevronDown, GitBranch } from "lucide-react";

import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import type { SubtopicSummary } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";

export interface TopicCardSubtopicDeckProps {
  topicId: string;
  subtopics: readonly SubtopicSummary[];
  doneSubtopics: number;
  totalSubtopics: number;
  subtopicsExpanded: boolean;
  anySubtopicRunning: boolean;
  onOpenSubtopic: (topicId: string) => void;
  onToggleSubtopics?: (topicId: string, subtopics?: readonly SubtopicSummary[]) => void;
}

/** Integrated parent-subtopic deck rail with quick-peek popover and grid unfold toggle. */
export const TopicCardSubtopicDeck = memo(function TopicCardSubtopicDeck({
  topicId,
  subtopics,
  doneSubtopics,
  totalSubtopics,
  subtopicsExpanded,
  anySubtopicRunning,
  onOpenSubtopic,
  onToggleSubtopics,
}: TopicCardSubtopicDeckProps) {
  const { t } = useI18n();

  return (
    <div
      className="tc-sub-deck"
      data-expanded={subtopicsExpanded ? "true" : undefined}
      data-sub-running={anySubtopicRunning ? "true" : undefined}
    >
      <Popover>
        <PopoverTrigger asChild>
          <button
            type="button"
            className="tc-sub-peek-btn"
            title={t("detail.subtopicsProgress", { done: doneSubtopics, total: totalSubtopics })}
            aria-label={t("detail.subtopicsProgress", { done: doneSubtopics, total: totalSubtopics })}
          >
            <GitBranch className="h-3 w-3 flex-none" aria-hidden="true" />
            <span className="tc-sub-dots" aria-hidden="true">
              {subtopics.slice(0, 6).map((sub) => (
                <i
                  key={sub.id}
                  className={cn(
                    "tc-sub-dot",
                    `is-${sub.status}`,
                    (sub.running_agents?.length ?? 0) > 0 && "is-running",
                  )}
                />
              ))}
            </span>
            <span className="mono text-[10.5px] font-medium">
              {doneSubtopics}/{totalSubtopics}
            </span>
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" side="top" className="w-[260px] p-2">
          <div className="mb-1.5 flex items-center justify-between px-1.5 text-tiny text-ink-3">
            <span>{t("detail.subtopics")}</span>
            <span className="mono">{doneSubtopics}/{totalSubtopics}</span>
          </div>
          <div className="flex flex-col gap-0.5">
            {subtopics.map((sub) => {
              const subRunning = (sub.running_agents?.length ?? 0) > 0;
              const subDormant = !sub.started_at && sub.status !== "done" && sub.status !== "cancelled";
              return (
                <button
                  key={sub.id}
                  type="button"
                  onClick={() => onOpenSubtopic(sub.id)}
                  className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-mini text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                >
                  <TopicStatusIcon status={sub.status} />
                  <span className="min-w-0 flex-1 truncate">{sub.title}</span>
                  {subRunning ? <span className="tc-sub-live-dot" aria-hidden="true" /> : null}
                  {!subRunning && subDormant ? (
                    <span className="flex-none text-[10px] text-ink-4">{t("subtopic.notStarted")}</span>
                  ) : null}
                </button>
              );
            })}
          </div>
        </PopoverContent>
      </Popover>

      {onToggleSubtopics && subtopics.length > 0 ? (
        <button
          type="button"
          className="tc-sub-toggle-btn"
          aria-expanded={subtopicsExpanded}
          aria-label={t(subtopicsExpanded ? "topics.cards.collapseSubtopics" : "topics.cards.expandSubtopics")}
          title={t(subtopicsExpanded ? "topics.cards.collapseSubtopics" : "topics.cards.expandSubtopics")}
          onClick={() => onToggleSubtopics(topicId, subtopics)}
        >
          <ChevronDown
            className={cn("h-3.5 w-3.5 transition-transform duration-200", subtopicsExpanded && "rotate-180")}
            aria-hidden="true"
          />
        </button>
      ) : null}
    </div>
  );
});
