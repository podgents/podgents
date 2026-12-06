import { SlidersHorizontal } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import type { TopicStatus } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";

/** Fixed status order: matches the server state machine and is never reordered from list data. */
const TOPIC_STATUSES: readonly TopicStatus[] = [
  "todo",
  "in_progress",
  "awaiting_feedback",
  "done",
  "cancelled",
];

export type TopicVisibilityFilter = "any" | "public" | "private";

/**
 * Topic list filters: each dimension toggles independently and conditions are ANDed;
 * an empty value means that dimension is unrestricted — free-form filtering, not limited to fixed single-choice chips.
 */
export interface TopicFilters {
  /** Only topics I created or joined. */
  mine: boolean;
  /** Multi-select statuses; empty means any. */
  statuses: TopicStatus[];
  /** Single-select visibility. */
  visibility: TopicVisibilityFilter;
  /** Only topics with pending work items. */
  pendingOnly: boolean;
  /** Set by the running toggle beside the group and filter buttons; not part of this panel. */
  runningOnly: boolean;
  /** Multi-select projects; empty means any. */
  projectIds: string[];
  /** Archived only; when off, only unarchived are listed — the two never coexist. */
  archivedOnly: boolean;
}

export const EMPTY_TOPIC_FILTERS: TopicFilters = {
  mine: false,
  statuses: [],
  visibility: "any",
  pendingOnly: false,
  runningOnly: false,
  projectIds: [],
  archivedOnly: false,
};

/** Number of active conditions in this panel; the standalone running toggle is not counted. */
export function countTopicFilters(filters: TopicFilters): number {
  return (
    (filters.mine ? 1 : 0) +
    (filters.statuses.length > 0 ? 1 : 0) +
    (filters.visibility !== "any" ? 1 : 0) +
    (filters.pendingOnly ? 1 : 0) +
    (filters.projectIds.length > 0 ? 1 : 0) +
    (filters.archivedOnly ? 1 : 0)
  );
}

interface TopicProjectOption {
  id: string;
  name: string;
}

export interface TopicFilterMenuProps {
  value: TopicFilters;
  onChange: (next: TopicFilters) => void;
  /** Lists only projects that actually appear in topics and have a resolvable name; hides the group when there are none. */
  projects: TopicProjectOption[];
  /**
   * Collision boundary (topic bar element): when the panel avoids viewport edges, right-aligning
   * to the funnel button keeps pushing it left until it covers the global nav. Clamping it to the
   * topic bar keeps the panel aligned with the search box inside the bar.
   */
  boundary?: HTMLElement | null;
  /** True once the list has been dragged into a custom order; the reset line appears only then. */
  reordered?: boolean;
  onResetOrder?: () => void;
}

/**
 * Funnel button next to the topic bar title plus the free-form filter panel.
 *
 * Each chip in the panel is an independent toggle: participation, statuses (multi-select),
 * visibility, pending, and projects (multi-select) combine freely and are intersected;
 * the panel stays open for continuous adjustment.
 */
export function TopicFilterMenu({ value, onChange, projects, boundary, reordered = false, onResetOrder }: TopicFilterMenuProps) {
  const { t } = useI18n();
  const count = countTopicFilters(value);

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          size="icon"
          variant="ghost"
          className="relative overflow-visible"
          aria-label={t("topics.filter.open")}
          aria-haspopup="dialog"
          data-active={count > 0 ? "true" : undefined}
        >
          <SlidersHorizontal className="ic" aria-hidden="true" />
          {count > 0 ? (
            <span
              aria-hidden="true"
              className="absolute -right-1 -top-1 grid h-[15px] min-w-[15px] place-items-center rounded-full bg-brand-solid px-1 text-[10px] font-semibold leading-none text-on-brand"
            >
              {count}
            </span>
          ) : null}
        </Button>
      </PopoverTrigger>
      {/* Panel width is slightly under the topic bar's 288px inner width: with the collision
          boundary set it won't cover the left global nav, and it won't be pushed to the screen's
          left edge for being wider than the space left of the button. */}
      <PopoverContent
        align="end"
        collisionBoundary={boundary ?? undefined}
        collisionPadding={14}
        className="tl-filter-pop max-h-[min(460px,70dvh)] w-[min(260px,calc(100vw-24px))] overflow-y-auto p-3"
      >
        <div className="mb-2 flex items-center gap-2">
          <span className="text-body font-semibold text-ink">{t("topics.filter.title")}</span>
          <span className="grow" />
          <button
            type="button"
            className="rounded-[6px] px-1.5 py-0.5 text-mini text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink disabled:pointer-events-none disabled:opacity-50"
            onClick={() => onChange(EMPTY_TOPIC_FILTERS)}
            disabled={count === 0}
          >
            {t("topics.filter.clear")}
          </button>
        </div>

        <FilterGroup label={t("topics.filter.scope")}>
          <FilterToggle active={!value.mine} onClick={() => onChange({ ...value, mine: false })}>
            {t("topics.filter.all")}
          </FilterToggle>
          <FilterToggle active={value.mine} onClick={() => onChange({ ...value, mine: true })}>
            {t("topics.filter.mine")}
          </FilterToggle>
        </FilterGroup>

        <FilterGroup label={t("topics.filter.status")}>
          {TOPIC_STATUSES.map((status) => (
            <FilterToggle
              key={status}
              active={value.statuses.includes(status)}
              onClick={() =>
                onChange({
                  ...value,
                  statuses: value.statuses.includes(status)
                    ? value.statuses.filter((item) => item !== status)
                    : [...value.statuses, status],
                })
              }
            >
              {t(`topic.status.${status}`)}
            </FilterToggle>
          ))}
        </FilterGroup>

        <FilterGroup label={t("topics.filter.visibility")}>
          <FilterToggle
            active={value.visibility === "any"}
            onClick={() => onChange({ ...value, visibility: "any" })}
          >
            {t("topics.filter.all")}
          </FilterToggle>
          <FilterToggle
            active={value.visibility === "public"}
            onClick={() => onChange({ ...value, visibility: "public" })}
          >
            {t("topic.visibility.public")}
          </FilterToggle>
          <FilterToggle
            active={value.visibility === "private"}
            onClick={() => onChange({ ...value, visibility: "private" })}
          >
            {t("topic.visibility.private")}
          </FilterToggle>
        </FilterGroup>

        <FilterGroup label={t("topics.filter.other")}>
          <FilterToggle active={value.pendingOnly} onClick={() => onChange({ ...value, pendingOnly: !value.pendingOnly })}>
            {t("topics.filter.pending")}
          </FilterToggle>
          <FilterToggle active={value.archivedOnly} onClick={() => onChange({ ...value, archivedOnly: !value.archivedOnly })}>
            {t("topics.filter.archived")}
          </FilterToggle>
        </FilterGroup>

        {projects.length > 0 ? (
          <FilterGroup label={t("topics.filter.project")}>
            {projects.map((project) => (
              <FilterToggle
                key={project.id}
                active={value.projectIds.includes(project.id)}
                onClick={() =>
                  onChange({
                    ...value,
                    projectIds: value.projectIds.includes(project.id)
                      ? value.projectIds.filter((item) => item !== project.id)
                      : [...value.projectIds, project.id],
                  })
                }
              >
                {project.name}
              </FilterToggle>
            ))}
          </FilterGroup>
        ) : null}
        {reordered && onResetOrder ? (
          <div className="mt-1 flex items-center justify-between border-t border-line pt-2">
            <span className="text-micro text-ink-4">{t("topics.sort.custom")}</span>
            <button
              type="button"
              className="rounded-[6px] px-1.5 py-0.5 text-mini text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
              onClick={onResetOrder}
            >
              {t("topics.sort.reset")}
            </button>
          </div>
        ) : null}
      </PopoverContent>
    </Popover>
  );
}

function FilterGroup({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div role="group" aria-label={label} className="mb-2 last:mb-0">
      <div className="mb-1 px-0.5 text-micro text-ink-4">{label}</div>
      <div className="flex flex-wrap gap-1.5">{children}</div>
    </div>
  );
}

function FilterToggle({ active, onClick, children }: { active: boolean; onClick: () => void; children: React.ReactNode }) {
  return (
    <button type="button" className={cn("chip", active && "on")} aria-pressed={active} onClick={onClick}>
      {children}
    </button>
  );
}

/** Derives project options from real topics: unnamed projects are skipped so internal IDs never appear in the filter panel. */
export function topicProjectOptions(
  topics: readonly { project_id?: string | null }[],
  projectName: (id: string) => string | undefined,
): TopicProjectOption[] {
  const map = new Map<string, string>();
  for (const topic of topics) {
    if (!topic.project_id || map.has(topic.project_id)) continue;
    const name = projectName(topic.project_id);
    if (name) map.set(topic.project_id, name);
  }
  return [...map.entries()].map(([id, name]) => ({ id, name }));
}

