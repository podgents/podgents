import { Fragment, useMemo, useRef, useState, type DragEvent } from "react";
import { Activity, Archive, ArchiveRestore, ChevronRight, Columns3, GripVertical, Lock, Pin, PinOff, Search, SquarePen } from "lucide-react";

import { AgentAvatarStack } from "@/components/agents/AgentMark";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { QuickFilters } from "@/components/topics/QuickFilters";
import { TopicGroupMenu } from "@/components/topics/TopicGroupMenu";
import { TopicLayoutSwitch } from "@/components/topics/TopicLayoutSwitch";
import type { TopicLayoutMode } from "@/lib/topicLayout";
import {
  EMPTY_TOPIC_FILTERS,
  TopicFilterMenu,
  countTopicFilters,
  topicProjectOptions,
  type TopicFilters,
} from "@/components/topics/TopicFilterMenu";
import { Button } from "@/components/ui/button";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { EmptyHint } from "@/components/ui/empty";
import { Pill } from "@/components/ui/pill";
import { useTopicOrder } from "@/hooks/useTopicOrder";
import { useI18n } from "@/lib/i18n";
import { useUnread } from "@/providers/unread";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";
import {
  groupTopicsByDimension,
  previewText,
  reorderTopicIds,
  sortTopicGroup,
  topicGroupOf,
  type TopicAppOption,
  type TopicGroupKey,
  type TopicGrouping,
} from "@/lib/topicRail";
import type { Topic } from "@/lib/conversation";

export interface TopicRailProps {
  topics: Topic[];
  selectedId: string | null;
  /** True when the main canvas is showing the centered single-page new topic composer. */
  creating?: boolean;
  loading: boolean;
  currentUserId: string | null;
  projectName: (id: string) => string | undefined;
  /** Optional fallback lookup when list rows omit participant avatars. */
  agentAvatar?: (id: string) => string | undefined;
  onSelect: (topicId: string) => void;
  onNew: () => void;
  /** Opens the workspace-wide Topic Plaza Kanban page. */
  onOpenPlaza?: () => void;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  /** Pinning/archiving are management actions gated like status changes; no inline entry when not permitted, and the server re-validates. */
  canManage?: (topic: Topic) => boolean;
  onSetPinned?: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived?: (topic: Topic, archived: boolean) => Promise<void>;
  /** Filter conditions shared by every rail instance and by the server list scope. */
  filters: TopicFilters;
  onFiltersChange: (next: TopicFilters) => void;
  /** Manual order scope (workspace and person): dragging reorders for that person only. */
  orderScope?: string;
  /** Apps the viewer can see: the app grouping places a topic under every app linked to its project. */
  apps?: readonly TopicAppOption[];
  layoutMode?: TopicLayoutMode;
  onLayoutChange?: (next: TopicLayoutMode) => void;
}

interface DragState {
  id: string;
  group: TopicGroupKey;
  /** Row the pointer is over, and which edge of it the dragged row would land on. */
  target: string | null;
  place: "before" | "after";
}

/**
 * Left topic list (prototype `.topic-list`).
 *
 * A funnel button sits right of the title: participation, status, visibility, pending, and
 * project can each be toggled independently, in any combination (see `TopicFilterMenu`).
 * A small running toggle beside the grouping and filter buttons keeps only topics with an
 * executing agent. Quick-filter chips (prototype `.tl-filters`) above the list cover the most
 * common views: all / mine / in progress / pending, plus collapsed archived. The grouping
 * button reorganizes the same rows by time, project, app, or work group without changing which
 * rows are listed.
 *
 * Rows read only server-returned topic fields: the newest message as a one-line preview,
 * agents executing right now, participation, status, visibility, project, pinned/archived
 * timestamps. Without them a row shows in-flight work items and subtopic progress, never a
 * fabricated summary.
 */
export function TopicRail({
  topics,
  selectedId,
  creating = false,
  loading,
  currentUserId,
  projectName,
  agentAvatar,
  onSelect,
  onNew,
  onOpenPlaza,
  hasMore,
  loadingMore,
  onLoadMore,
  canManage,
  onSetPinned,
  onSetArchived,
  filters,
  onFiltersChange,
  orderScope = "default",
  apps = [],
  layoutMode = "split",
  onLayoutChange,
}: TopicRailProps) {
  const { t } = useI18n();
  const format = useFormat();
  const [grouping, setGrouping] = useState<TopicGrouping>("time");
  const [query, setQuery] = useState("");
  /** Topic currently submitting pin/archive: only one at a time to avoid version races. */
  const [busyId, setBusyId] = useState<string | null>(null);
  /** The rail itself as the filter panel's collision boundary (see TopicFilterMenu's boundary docs). */
  const [rail, setRail] = useState<HTMLElement | null>(null);
  const [drag, setDrag] = useState<DragState | null>(null);
  const scroller = useRef<HTMLDivElement | null>(null);
  const { order, saveGroup, reset, reordered } = useTopicOrder(orderScope);
  const activeFilters = countTopicFilters(filters);
  const projects = useMemo(() => topicProjectOptions(topics, projectName), [topics, projectName]);
  const appsByProject = useMemo(() => {
    const index = new Map<string, TopicAppOption[]>();
    for (const app of apps) {
      for (const projectId of app.projectIds) {
        const linked = index.get(projectId);
        if (linked) linked.push(app);
        else index.set(projectId, [app]);
      }
    }
    return index;
  }, [apps]);

  // Order first, filter after: dropping a row is based on the whole group, so hidden rows never lose their place.
  const groups = useMemo(() => {
    const now = Date.now();
    const buckets: Record<TopicGroupKey, Topic[]> = { pinned: [], active: [], earlier: [] };
    for (const topic of topics) buckets[topicGroupOf(topic, now)].push(topic);
    return {
      pinned: sortTopicGroup(buckets.pinned, order, "pinned"),
      active: sortTopicGroup(buckets.active, order, "active"),
      earlier: sortTopicGroup(buckets.earlier, order, "earlier"),
    };
  }, [topics, order]);

  const visible = useMemo(() => {
    const term = query.trim().toLowerCase();
    const keep = (topic: Topic) => {
      const archived = Boolean(topic.archived_at);
      if (filters.archivedOnly !== archived) return false;
      if (filters.mine) {
        const mine =
          topic.created_by === currentUserId ||
          topic.participants.some((item) => item.kind === "user" && item.id === currentUserId);
        if (!mine) return false;
      }
      if (filters.statuses.length > 0 && !filters.statuses.includes(topic.status)) return false;
      if (filters.visibility !== "any" && topic.visibility !== filters.visibility) return false;
      if (filters.runningOnly && (topic.running_agents?.length ?? 0) === 0) return false;
      if (filters.pendingOnly && !(topic.pending_work > 0)) return false;
      if (filters.projectIds.length > 0 && !(topic.project_id && filters.projectIds.includes(topic.project_id))) return false;
      if (!term) return true;
      if (topic.title.toLowerCase().includes(term)) return true;
      return topic.participants.some((item) => item.name?.toLowerCase().includes(term));
    };
    return {
      pinned: groups.pinned.filter(keep),
      active: groups.active.filter(keep),
      earlier: groups.earlier.filter(keep),
    };
  }, [groups, filters, query, currentUserId]);
  const visibleCount = visible.pinned.length + visible.active.length + visible.earlier.length;
  // Catalogue grouping only rearranges the rows that passed the filters; time keeps its manual order.
  const dimensionGroups = useMemo(() => {
    if (grouping === "time") return null;
    return groupTopicsByDimension(
      [...visible.pinned, ...visible.active, ...visible.earlier],
      grouping,
      {
        projectName,
        projectApps: (projectId) => appsByProject.get(projectId) ?? [],
      },
      t(`topics.group.none.${grouping}`),
      format.locale,
    );
  }, [appsByProject, format.locale, grouping, projectName, t, visible]);

  const clearAll = () => {
    onFiltersChange(EMPTY_TOPIC_FILTERS);
    setQuery("");
  };

  const runAction = async (topic: Topic, action: () => Promise<void>) => {
    setBusyId(topic.id);
    try {
      await action();
    } finally {
      setBusyId(null);
    }
  };

  const groupIds = (group: TopicGroupKey) => groups[group].map((topic) => topic.id);

  const startDrag = (event: DragEvent<HTMLButtonElement>, topic: Topic, group: TopicGroupKey) => {
    const row = event.currentTarget.closest<HTMLElement>(".tl-item");
    if (row) {
      // Drag the whole row, not the 14px handle it was picked up from.
      const box = row.getBoundingClientRect();
      event.dataTransfer.setDragImage(row, event.clientX - box.left, event.clientY - box.top);
    }
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", topic.id);
    setDrag({ id: topic.id, group, target: null, place: "before" });
  };

  const dragOver = (event: DragEvent<HTMLElement>, topic: Topic, group: TopicGroupKey) => {
    const element = scroller.current;
    if (element) {
      // Keep the list scrolling while a row is held near an edge.
      const box = element.getBoundingClientRect();
      if (event.clientY < box.top + 56) element.scrollTop -= 14;
      else if (event.clientY > box.bottom - 56) element.scrollTop += 14;
    }
    if (!drag || drag.group !== group || drag.id === topic.id) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    const rect = event.currentTarget.getBoundingClientRect();
    const place = event.clientY < rect.top + rect.height / 2 ? "before" : "after";
    setDrag((current) => {
      if (!current || (current.target === topic.id && current.place === place)) return current;
      return { ...current, target: topic.id, place };
    });
  };

  const drop = (event: DragEvent<HTMLElement>, group: TopicGroupKey) => {
    event.preventDefault();
    const target = drag?.target;
    const place = drag?.place ?? "before";
    setDrag(null);
    if (!drag || drag.group !== group || !target || target === drag.id) return;
    saveGroup(group, reorderTopicIds(groupIds(group), drag.id, target, place));
  };

  /** Keyboard equivalent of dragging: move the focused row one step within its group. */
  const nudge = (topic: Topic, group: TopicGroupKey, delta: -1 | 1) => {
    const ids = groupIds(group);
    const neighbour = ids[ids.indexOf(topic.id) + delta];
    if (!neighbour) return;
    saveGroup(group, reorderTopicIds(ids, topic.id, neighbour, delta < 0 ? "before" : "after"));
  };

  const renderRows = (items: Topic[], label: string, timeOf: (topic: Topic) => string, reorderable: boolean) => {
    if (items.length === 0) return null;
    return (
      <>
        <div className="tl-group">{label}</div>
        {items.map((topic) => (
          <TopicRow
            key={topic.id}
            topic={topic}
            group={topicGroupOf(topic, Date.now())}
            reorderable={reorderable}
            active={topic.id === selectedId}
            currentUserId={currentUserId}
            project={topic.project_id ? projectName(topic.project_id) : undefined}
            agentAvatar={agentAvatar}
            onSelect={onSelect}
            time={timeOf(topic)}
            busy={busyId === topic.id}
            manage={canManage ? canManage(topic) : Boolean(onSetPinned || onSetArchived)}
            onSetPinned={onSetPinned}
            onSetArchived={onSetArchived}
            runAction={runAction}
            drag={drag}
            onStartDrag={startDrag}
            onDragOver={dragOver}
            onDrop={drop}
            onDragEnd={() => setDrag(null)}
            onNudge={nudge}
          />
        ))}
      </>
    );
  };

  return (
    <aside ref={setRail} className="topic-list" aria-label={t("nav.topics")}>
      <div className="tl-head">
        <div className="row">
          <h2 className="desk:sr-only">{t("nav.topics")}</h2>
          {onLayoutChange ? (
            <TopicLayoutSwitch value={layoutMode} onChange={onLayoutChange} />
          ) : null}
          <span className="grow" />
          <TopicGroupMenu
            value={grouping}
            onChange={setGrouping}
            appAvailable={apps.length > 0}
            boundary={rail}
          />
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("topics.filter.running")}
            title={t("topics.filter.running")}
            aria-pressed={filters.runningOnly}
            onClick={() => onFiltersChange({ ...filters, runningOnly: !filters.runningOnly })}
            className={cn(
              filters.runningOnly && "bg-surface-3 text-run hover:bg-surface-3 hover:text-run",
            )}
          >
            <Activity className="ic" aria-hidden="true" />
          </Button>
          <TopicFilterMenu
            value={filters}
            onChange={onFiltersChange}
            projects={projects}
            boundary={rail}
            reordered={reordered}
            onResetOrder={reset}
          />
          <Button
            size="sm"
            variant={creating ? "secondary" : "ghost"}
            data-guide="topics-new"
            onClick={onNew}
            aria-label={t("topics.new")}
            aria-pressed={creating || undefined}
            title={t("topics.new")}
            className={cn(
              "h-7 gap-1.5 rounded-lg border px-2 text-mini font-medium shadow-none transition-colors duration-150",
              creating
                ? "border-line-2 bg-surface text-ink"
                : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-3/60 hover:text-ink",
            )}
          >
            <SquarePen className="size-3.5 flex-none" aria-hidden="true" />
            <span className="tl-new-label">{t("topics.new")}</span>
          </Button>
        </div>
        {onOpenPlaza ? (
          <button
            type="button"
            data-guide="topics-plaza"
            className="tl-plaza-entry"
            onClick={onOpenPlaza}
          >
            <span className="tl-plaza-entry-ic" aria-hidden="true">
              <Columns3 className="h-3.5 w-3.5" />
            </span>
            <span className="tl-plaza-entry-label">{t("topics.plaza.title")}</span>
            {topics.some((item) => !item.archived_at && (item.running_agents?.length ?? 0) > 0) ? (
              <span className="tl-plaza-entry-pulse" aria-hidden="true" />
            ) : null}
            <ChevronRight className="tl-plaza-entry-arrow h-3.5 w-3.5" aria-hidden="true" />
          </button>
        ) : null}
        <div className="search-box" style={{ minWidth: 0 }}>
          <Search className="ic" aria-hidden="true" />
          <input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("topics.search")}
            aria-label={t("topics.search")}
          />
        </div>
        <QuickFilters value={filters} onChange={onFiltersChange} hasQuery={Boolean(query.trim())} onClear={clearAll} />
        {activeFilters > 0 || query.trim() ? (
          <div className="tl-filter-summary">
            <span>{t("topics.filter.activeCount", { count: activeFilters + (query.trim() ? 1 : 0) })}</span>
            <button type="button" onClick={clearAll}>
              {t("topics.filter.clear")}
            </button>
          </div>
        ) : null}
      </div>

      <div className="tl-items" ref={scroller}>
        {loading && topics.length === 0 ? (
          <div className="flex items-center justify-center gap-2 px-3 py-6 text-mini text-ink-3">
            <MosaicSpinner size={12} />
            {t("common.loading")}
          </div>
        ) : visibleCount === 0 ? (
          <EmptyHint
            className="py-8"
            title={t("topics.filter.emptyTitle")}
            action={
              <Button size="sm" variant="ghost" onClick={clearAll}>
                {t("topics.filter.clear")}
              </Button>
            }
          />
        ) : dimensionGroups ? (
          dimensionGroups.map((group) => (
            <Fragment key={group.key}>
              {renderRows(
                group.items,
                group.label,
                (topic) =>
                  topicGroupOf(topic, Date.now()) === "earlier"
                    ? format.date(topic.updated_at)
                    : format.time(topic.updated_at),
                false,
              )}
            </Fragment>
          ))
        ) : (
          <>
            {renderRows(visible.pinned, t("topics.group.pinned"), (topic) => format.time(topic.updated_at), true)}
            {renderRows(visible.active, t("topics.group.active"), (topic) => format.time(topic.updated_at), true)}
            {renderRows(visible.earlier, t("topics.group.earlier"), (topic) => format.date(topic.updated_at), true)}
          </>
        )}
        {hasMore ? (
          <div className="px-3 pb-3 pt-1">
            {(query.trim() || activeFilters > 0) ? (
              <p className="m-0 mb-1 text-center text-micro text-ink-4">
                {t("topics.searchScope", { count: topics.length })}
              </p>
            ) : null}
            <AutoLoadMore hasMore loading={loadingMore} onLoadMore={onLoadMore} root={scroller} />
          </div>
        ) : null}
      </div>
    </aside>
  );
}

function TopicRow({
  topic,
  group,
  reorderable,
  active,
  currentUserId,
  project,
  agentAvatar,
  time,
  busy,
  manage,
  onSelect,
  onSetPinned,
  onSetArchived,
  runAction,
  drag,
  onStartDrag,
  onDragOver,
  onDrop,
  onDragEnd,
  onNudge,
}: {
  topic: Topic;
  group: TopicGroupKey;
  /** Manual order only applies to the default time grouping; catalogue groups sort themselves. */
  reorderable: boolean;
  active: boolean;
  currentUserId: string | null;
  project?: string;
  agentAvatar?: (id: string) => string | undefined;
  time: string;
  busy: boolean;
  manage: boolean;
  onSelect: (id: string) => void;
  onSetPinned?: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived?: (topic: Topic, archived: boolean) => Promise<void>;
  runAction: (topic: Topic, action: () => Promise<void>) => Promise<void>;
  drag: DragState | null;
  onStartDrag: (event: DragEvent<HTMLButtonElement>, topic: Topic, group: TopicGroupKey) => void;
  onDragOver: (event: DragEvent<HTMLElement>, topic: Topic, group: TopicGroupKey) => void;
  onDrop: (event: DragEvent<HTMLElement>, group: TopicGroupKey) => void;
  onDragEnd: () => void;
  onNudge: (topic: Topic, group: TopicGroupKey, delta: -1 | 1) => void;
}) {
  const { t } = useI18n();
  // Unread: the list watermark exceeds the local read watermark (see UnreadProvider).
  const unread = useUnread().isUnread(topic.id, topic.watermark);
  const running = new Set(topic.running_agents ?? []);
  const agents = topic.participants
    .filter((item) => item.kind === "agent")
    .map((item) => {
      const isDirectModel = Boolean(item.is_direct_model || topic.direct_model?.agent_id === item.id);
      return {
        id: item.id,
        name: item.name ?? "",
        avatar: item.avatar || agentAvatar?.(item.id),
        isDirectModel,
        directModelTool: isDirectModel ? topic.direct_model?.tool : undefined,
        running: running.has(item.id),
      };
    })
    // Executing agents lead the stack so they are neither covered by nor hidden behind idle ones.
    .sort((a, b) => Number(b.running) - Number(a.running));
  const progress = topic.subtopic_progress;
  const inFlight = topic.pending_work > 0;
  const pinned = Boolean(topic.pinned_at);
  const archived = Boolean(topic.archived_at);
  const last = topic.last_message;
  const excerpt = last ? previewText(last.excerpt) : "";
  const attachments = last && last.attachments > 0 ? t("topics.preview.attachments", { count: last.attachments }) : "";
  const preview = excerpt || attachments || (last?.body_format === "attachment_only" ? t("topics.preview.attachment") : "");
  const author =
    last && last.kind !== "system"
      ? last.kind === "user" && last.author_id === currentUserId
        ? t("common.you")
        : last.author_name
      : "";
  const dropping = drag && drag.group === group && drag.target === topic.id && drag.id !== topic.id;
  /** The meta row renders only when it has content; an empty row should not open a gap between the title and the next row. */
  const hasMeta = agents.length > 0 || Boolean(project) || Boolean(progress && progress.total > 0) || inFlight;

  return (
    <div
      className={cn("tl-item", active && "on")}
      data-pinned={pinned ? "true" : undefined}
      data-running={running.size > 0 ? "true" : undefined}
      data-dragging={drag?.id === topic.id ? "true" : undefined}
      data-drop={dropping ? drag.place : undefined}
      onDragOver={(event) => onDragOver(event, topic, group)}
      onDrop={(event) => onDrop(event, group)}
    >
      <button
        type="button"
        className="tl-main"
        aria-current={active ? "true" : undefined}
        onClick={() => onSelect(topic.id)}
      >
        <div className="t">
          <TopicStatusIcon status={topic.status} />
          <span className="ellipsis">{topic.title}</span>
          {unread ? <span className="sr-only"> · {t("topics.unread")}</span> : null}
          {topic.visibility === "private" ? (
            <span title={t("topic.visibility.private")} className="vis-ic text-ink-4">
              <Lock className="h-3 w-3" aria-hidden="true" />
            </span>
          ) : null}
          {unread ? (
            <span className="size-1.5 flex-none animate-pop rounded-full bg-brand-500" aria-hidden="true" />
          ) : null}
          <span className="time">{time}</span>
        </div>
        {preview ? (
          <div className="p" data-kind={last?.kind}>
            {author ? <span className="p-who">{t("topics.preview.author", { name: author })}</span> : null}
            {excerpt || preview}
          </div>
        ) : null}
        {hasMeta ? (
          <div className="m">
            {agents.length > 0 ? <AgentAvatarStack agents={agents} size={20} /> : null}
            {project ? <span className="tag ml-1">{project}</span> : null}
            {progress && progress.total > 0 ? (
              <span className="tag">
                <svg viewBox="0 0 24 24" className="ic h-3 w-3" aria-hidden="true">
                  <path d="M6 3v12a3 3 0 0 0 3 3h9" />
                  <path d="m14 14 4 4-4 4" />
                </svg>
                {progress.done}/{progress.total}
              </span>
            ) : null}
            <span className="grow" />
            {inFlight ? (
              <Pill tone="warn" size="sm" className="h-5 gap-1 px-1.5 text-tiny">
                {t("topics.pendingWork", { count: topic.pending_work })}
              </Pill>
            ) : null}
          </div>
        ) : null}
      </button>
      <div className="tl-actions">
        {reorderable ? (
          <button
            type="button"
            className="icon-btn tl-grip"
            draggable
            title={t("topics.sort.handle")}
            aria-label={t("topics.sort.handle")}
            onDragStart={(event) => onStartDrag(event, topic, group)}
            onDragEnd={onDragEnd}
            onKeyDown={(event) => {
              if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
              event.preventDefault();
              onNudge(topic, group, event.key === "ArrowUp" ? -1 : 1);
            }}
          >
            <GripVertical className="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        ) : null}
        {manage && onSetPinned ? (
          <button
            type="button"
            className="icon-btn"
            title={t(pinned ? "topics.unpin" : "topics.pin")}
            aria-label={t(pinned ? "topics.unpin" : "topics.pin")}
            aria-pressed={pinned}
            disabled={busy}
            onClick={() => void runAction(topic, () => onSetPinned(topic, !pinned))}
          >
            {pinned ? <PinOff className="h-3.5 w-3.5" aria-hidden="true" /> : <Pin className="h-3.5 w-3.5" aria-hidden="true" />}
          </button>
        ) : null}
        {manage && onSetArchived ? (
          <button
            type="button"
            className="icon-btn"
            title={t(archived ? "topics.restore" : "topics.archive")}
            aria-label={t(archived ? "topics.restore" : "topics.archive")}
            aria-pressed={archived}
            disabled={busy}
            onClick={() => void runAction(topic, () => onSetArchived(topic, !archived))}
          >
            {archived ? <ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" /> : <Archive className="h-3.5 w-3.5" aria-hidden="true" />}
          </button>
        ) : null}
      </div>
    </div>
  );
}
