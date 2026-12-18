import { memo, type RefObject } from "react";
import { Columns3, RotateCcw, Search, SquarePen, X } from "lucide-react";

import { TopbarBotDock } from "@/components/shell/BotDock";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { QuickFilters } from "@/components/topics/QuickFilters";
import { TopicFilterMenu, type TopicFilters } from "@/components/topics/TopicFilterMenu";
import { TopicLayoutSwitch } from "@/components/topics/TopicLayoutSwitch";
import { Button } from "@/components/ui/button";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { useI18n } from "@/lib/i18n";
import type { TopicLayoutMode } from "@/lib/topicLayout";

export interface TopicCardsToolbarProps {
  filters: TopicFilters;
  query: string;
  runningTopicCount: number;
  projectOptions: Array<{ id: string; name: string }>;
  hasCustomLayout: boolean;
  searchInputRef: RefObject<HTMLInputElement | null>;
  onQueryChange: (value: string) => void;
  onFiltersChange: (next: TopicFilters) => void;
  onClearAll: () => void;
  onLayoutChange: (next: TopicLayoutMode) => void;
  onOpenPlaza?: () => void;
  onResetLayout: () => void;
  onOpenNew: () => void;
}

/** Header toolbar for the tiled TopicCardsView canvas. */
export const TopicCardsToolbar = memo(function TopicCardsToolbar({
  filters,
  query,
  runningTopicCount,
  projectOptions,
  hasCustomLayout,
  searchInputRef,
  onQueryChange,
  onFiltersChange,
  onClearAll,
  onLayoutChange,
  onOpenPlaza,
  onResetLayout,
  onOpenNew,
}: TopicCardsToolbarProps) {
  const { t } = useI18n();

  return (
    <header className="cards-head">
      <div className="cards-head-left">
        <SidebarTrigger className="desk:hidden" aria-label={t("nav.workspace")} />
        <h1 className="cards-title desk:sr-only">{t("nav.topics")}</h1>
        <TopicLayoutSwitch value="cards" onChange={onLayoutChange} />
        <span className="cards-head-sep hidden desk:block" aria-hidden="true" />
        <div className="cards-quick-filters hidden desk:flex">
          <QuickFilters
            value={filters}
            onChange={onFiltersChange}
            hasQuery={Boolean(query.trim())}
            onClear={onClearAll}
          />
        </div>
        {runningTopicCount > 0 || filters.runningOnly ? (
          <button
            type="button"
            className="cards-live-pill"
            aria-pressed={filters.runningOnly}
            onClick={() => onFiltersChange({ ...filters, runningOnly: !filters.runningOnly })}
          >
            <span className="cards-live-dot" aria-hidden="true" />
            <span>{t("topics.plaza.runningBadge", { count: runningTopicCount })}</span>
          </button>
        ) : null}
        <span className="ml-auto inline-flex items-center gap-1 desk:hidden">
          <TopbarBotDock compact />
          <NotificationBell />
        </span>
      </div>

      <div className="cards-head-controls">
        <div className="cards-search">
          <Search className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
          <input
            ref={searchInputRef}
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Escape") {
                if (query) {
                  event.preventDefault();
                  onQueryChange("");
                } else {
                  event.currentTarget.blur();
                }
              }
            }}
            placeholder={t("topics.search")}
            aria-label={t("topics.search")}
          />
          {query ? (
            <button
              type="button"
              className="text-ink-4 transition-colors hover:text-ink"
              aria-label={t("common.clear")}
              onClick={() => onQueryChange("")}
            >
              <X className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          ) : (
            <kbd className="cards-search-kbd hidden desk:inline" aria-hidden="true">/</kbd>
          )}
        </div>

        <TopicFilterMenu value={filters} onChange={onFiltersChange} projects={projectOptions} />

        {onOpenPlaza ? (
          <Button
            size="icon"
            variant="ghost"
            data-guide="topics-plaza"
            aria-label={t("topics.plaza.title")}
            title={t("topics.plaza.title")}
            onClick={onOpenPlaza}
            className="text-ink-3 hover:text-ink"
          >
            <Columns3 className="ic" aria-hidden="true" />
          </Button>
        ) : null}

        {hasCustomLayout ? (
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("topics.cards.resetLayout")}
            title={t("topics.cards.resetLayout")}
            onClick={onResetLayout}
            className="text-ink-3 hover:text-ink"
          >
            <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        ) : null}

        <Button
          size="sm"
          variant="primary"
          data-guide="topics-new"
          aria-label={t("topics.new")}
          title={t("topics.new")}
          onClick={onOpenNew}
          className="h-8 gap-1.5 rounded-[9px] px-2.5 text-mini font-medium shadow-none sm:px-3 desk:hidden"
        >
          <SquarePen className="size-3.5 flex-none" aria-hidden="true" />
          <span className="hidden sm:inline">{t("topics.new")}</span>
        </Button>
      </div>
    </header>
  );
});
