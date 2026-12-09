import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type PointerEvent as ReactPointerEvent,
} from "react";
import { ArrowUp, Columns3, PanelRight, RotateCcw, Search, SquarePen, X } from "lucide-react";

import { EmptyState } from "@/components/EmptyState";
import { ErrorNotice } from "@/components/ErrorNotice";
import { TopbarBotDock } from "@/components/shell/BotDock";
import { NotificationBell } from "@/components/shell/NotificationCenter";
import { QuickFilters } from "@/components/topics/QuickFilters";
import { TopicCard, type CardResizeEdge } from "@/components/topics/TopicCard";
import { TopicConversationPane } from "@/components/topics/TopicConversationPane";
import {
  TopicFilterMenu,
  countTopicFilters,
  topicProjectOptions,
  type TopicFilters,
} from "@/components/topics/TopicFilterMenu";
import { TopicLayoutSwitch } from "@/components/topics/TopicLayoutSwitch";
import { SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { StatePanel } from "@/components/ui/state-panel";
import type { ClientConfig } from "@/lib/api";
import type { Agent, Project, WorkGroup } from "@/lib/catalog";
import {
  listTopics,
  type MessageAttachment,
  type SubtopicSummary,
  type Topic,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import {
  CARD_GRID_GAP,
  CARD_MIN_COL_WIDTH,
  CARD_ROW_UNIT,
  clampCardSize,
  defaultCardSize,
  elasticPullDimension,
  filterAndSortCardTopics,
  packTopicGrid,
  readGridPreferences,
  resolveGridDropSlot,
  resolveGridResizeSnap,
  topicFamilyAccent,
  writeGridPreferences,
  type GridItemInput,
  type GridRect,
  type PinnedCardSlot,
  type TopicCardColSpan,
  type TopicCardRowSpan,
  type TopicCardSize,
  type TopicGridPreferences,
  type TopicLayoutMode,
} from "@/lib/topicLayout";
import type { describeWorkItems } from "@/lib/workQueue";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

const DRAG_ACTIVATION_PX = 5;
const AUTO_SCROLL_EDGE_PX = 76;
const AUTO_SCROLL_SPEED_PX = 18;

interface ActiveDragState {
  id: string;
  pointerId: number;
  activated: boolean;
  startX: number;
  startY: number;
  startScrollTop: number;
  pointerX: number;
  pointerY: number;
  originCol: number;
  originRow: number;
  originX: number;
  originY: number;
  width: number;
  height: number;
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
  targetCol: number;
  targetRow: number;
  maxRow: number;
}

interface DragPreviewSession {
  id: string;
  targetCol: number;
  targetRow: number;
}

interface ActiveResizeState {
  id: string;
  edge: CardResizeEdge;
  pointerId: number;
  startX: number;
  startY: number;
  originCol: number;
  originRow: number;
  originX: number;
  originY: number;
  originWidth: number;
  originHeight: number;
  originColSpan: TopicCardColSpan;
  originRowSpan: TopicCardRowSpan;
  canResizeLeft: boolean;
  canResizeRight: boolean;
  snapCol: number;
  snapColSpan: TopicCardColSpan;
  snapRowSpan: TopicCardRowSpan;
  liveX: number;
  liveY: number;
  liveWidth: number;
  liveHeight: number;
}

interface ResizePreviewSession {
  id: string;
  col: number;
  row: number;
  colSpan: TopicCardColSpan;
  rowSpan: TopicCardRowSpan;
}

interface PendingCardUpdate {
  id: string;
  title: string;
}

/** Synthesizes an immediate renderable subtopic card from a parent's summary while full list data loads. */
function synthesizeSubtopic(parent: Topic, summary: SubtopicSummary): Topic {
  return {
    id: summary.id,
    workspace_id: parent.workspace_id,
    parent_topic_id: parent.id,
    title: summary.title,
    visibility: summary.visibility,
    status: summary.status,
    mode: summary.mode,
    owner: summary.owner,
    participants: [
      {
        kind: summary.owner.kind,
        id: summary.owner.id,
        name: summary.owner.name,
        avatar: summary.owner.avatar,
        role: "owner",
      },
    ],
    project_id: parent.project_id,
    subtopics: [],
    watermark: 0,
    pending_work: 0,
    running_agents: summary.running_agents,
    started_at: summary.started_at,
    created_by: parent.created_by,
    created_at: summary.created_at,
    updated_at: summary.created_at,
    version: 1,
  };
}

/** Derive whether a grid card can resize leftward or rightward within the current columns. */
function cardEdgeResizeCapabilities(
  rect: Pick<GridRect, "col" | "colSpan">,
  cols: number,
  canSpanWide: boolean,
): { canResizeLeft: boolean; canResizeRight: boolean } {
  return {
    canResizeLeft: canSpanWide && (rect.col > 0 || rect.colSpan === 2),
    canResizeRight: canSpanWide && (rect.col + rect.colSpan < cols || rect.colSpan === 2),
  };
}

export interface TopicCardsViewProps {
  topics: Topic[];
  loading: boolean;
  failure: ApiFailure | null;
  hasMore: boolean;
  loadingMore: boolean;
  onLoadMore: () => void;
  onReload: () => Promise<void>;
  config: ClientConfig;
  stream: {
    events: EventEnvelope[];
    cursor: number;
    status: string;
    attempts: number;
    resetReason: string | null;
    retry: () => void;
  };
  currentUserId: string | null;
  currentUserName?: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  groups: WorkGroup[];
  projects: Project[];
  projectName: (id: string) => string | undefined;
  canManage: (topic: Topic) => boolean;
  filters: TopicFilters;
  onFiltersChange: (next: TopicFilters) => void;
  onLayoutChange: (next: TopicLayoutMode) => void;
  onOpenPlaza?: () => void;
  highlightedTopicId: string | null;
  creating: boolean;
  onOpenNew: () => void;
  onCloseNew: () => void;
  onCreatedTopic: (topic: Topic) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onReloadMachines?: () => void;
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  sizeScope: string;
  /** Suppress CSS entrance animations when mounted via the View Transition API. */
  skipEntrance?: boolean;
}

/**
 * Discrete bento grid canvas for the Topic Page.
 * Cards snap to uniform column and row spans, support drag-to-reposition with automatic local
 * position locking, and unfold parent-subtopic decks directly into adjacent grid cells.
 */
export function TopicCardsView({
  topics,
  loading,
  failure,
  hasMore,
  loadingMore,
  onLoadMore,
  onReload,
  config,
  stream,
  currentUserId,
  currentUserName = null,
  agents,
  members,
  machines,
  groups,
  projects,
  projectName,
  canManage,
  filters,
  onFiltersChange,
  onLayoutChange,
  onOpenPlaza,
  highlightedTopicId,
  creating,
  onOpenNew,
  onCloseNew,
  onCreatedTopic,
  onOpenRun,
  onReloadMachines,
  onSetPinned,
  onSetArchived,
  onPreviewAttachment,
  onDownloadAttachment,
  sizeScope,
  skipEntrance = false,
}: TopicCardsViewProps) {
  const { t } = useI18n();
  const { markRead } = useUnread();
  const [query, setQuery] = useState("");
  const [gridPrefs, setGridPrefs] = useState<TopicGridPreferences>(() => readGridPreferences(sizeScope));
  const [expandedParents, setExpandedParents] = useState<string[]>([]);
  const [subtopicsByParent, setSubtopicsByParent] = useState<Record<string, Topic[]>>({});
  const [hoveredFamilyId, setHoveredFamilyId] = useState<string | null>(null);
  const [unfoldOrigins, setUnfoldOrigins] = useState<Record<string, { x: number; y: number; seq: number }>>({});
  const [settledId, setSettledId] = useState<string | null>(null);

  const [dragPreview, setDragPreview] = useState<DragPreviewSession | null>(null);
  const [resizePreview, setResizePreview] = useState<ResizePreviewSession | null>(null);
  const activeDragRef = useRef<ActiveDragState | null>(null);
  const activeResizeRef = useRef<ActiveResizeState | null>(null);
  const dragRafRef = useRef<number | null>(null);
  const resizeRafRef = useRef<number | null>(null);
  const hudRef = useRef<HTMLDivElement | null>(null);
  const lastHudTextRef = useRef("");
  const settledTimerRef = useRef<number | null>(null);
  const unfoldTimerRef = useRef<number | null>(null);

  const [pendingUpdates, setPendingUpdates] = useState<PendingCardUpdate[]>([]);
  const [arrivedTopicId, setArrivedTopicId] = useState<string | null>(null);
  const arrivedTimerRef = useRef<number | null>(null);
  const subtopicStreamCursorRef = useRef(0);
  const loadingParentsRef = useRef(new Set<string>());

  useEffect(() => {
    return () => {
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
      if (settledTimerRef.current !== null) window.clearTimeout(settledTimerRef.current);
      if (unfoldTimerRef.current !== null) window.clearTimeout(unfoldTimerRef.current);
    };
  }, []);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const [gridNode, setGridNode] = useState<HTMLDivElement | null>(null);
  const [canvasWidth, setCanvasWidth] = useState(() =>
    typeof window === "undefined" ? 1200 : Math.min(1200, Math.max(280, window.innerWidth - 28)),
  );

  // Pressing `/` outside text inputs focuses the wall search bar for fast keyboard filtering.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (!searchInputRef.current) return;
      event.preventDefault();
      searchInputRef.current.focus();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [sheetTopic, setSheetTopic] = useState<{ id: string; detailOpen: boolean } | null>(null);
  const seenSnapshotRef = useRef<Map<string, { watermark: number; lastSeq: number }> | null>(null);
  const lastFilterSigRef = useRef("");
  const lastScrolledHighlightRef = useRef<string | null>(null);

  useEffect(() => {
    setGridPrefs(readGridPreferences(sizeScope));
  }, [sizeScope]);

  const commitGridPrefs = useCallback(
    (updater: (current: TopicGridPreferences) => TopicGridPreferences) => {
      setGridPrefs((current) => {
        const next = updater(current);
        writeGridPreferences(sizeScope, next);
        return next;
      });
    },
    [sizeScope],
  );

  const flashSettled = useCallback((topicId: string) => {
    setSettledId(topicId);
    if (settledTimerRef.current !== null) window.clearTimeout(settledTimerRef.current);
    settledTimerRef.current = window.setTimeout(() => {
      settledTimerRef.current = null;
      setSettledId((current) => (current === topicId ? null : current));
    }, 420);
  }, []);

  useEffect(() => {
    if (!gridNode || typeof ResizeObserver === "undefined") return;
    const measure = () => {
      const next = Math.floor(gridNode.clientWidth);
      if (next > 0) setCanvasWidth(next);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(gridNode);
    return () => observer.disconnect();
  }, [gridNode]);

  const visibleRootTopics = useMemo(
    () => filterAndSortCardTopics(topics, filters, query, currentUserId, projectName),
    [topics, filters, query, currentUserId, projectName],
  );

  const expandedParentSet = useMemo(() => new Set(expandedParents), [expandedParents]);

  const fetchSubtopicsForParent = useCallback(
    async (parentId: string) => {
      if (!config.workspaceId || !config.token || loadingParentsRef.current.has(parentId)) return;
      loadingParentsRef.current.add(parentId);
      try {
        const page = await listTopics(config, { parent_topic_id: parentId, limit: 100 });
        setSubtopicsByParent((current) => ({ ...current, [parentId]: page.items }));
      } catch {
        // Keep synthesized or previously cached subtopics on transient network failures.
      } finally {
        loadingParentsRef.current.delete(parentId);
      }
    },
    [config.baseUrl, config.workspaceId, config.token],
  );

  // Hydrate subtopics for any expanded parent or parent owning an independently pinned subtopic.
  const activeSubtopicParentIds = useMemo(() => {
    const ids = new Set<string>(expandedParents);
    for (const parent of visibleRootTopics) {
      if (parent.subtopics.some((sub) => Boolean(gridPrefs.pinned[sub.id]))) {
        ids.add(parent.id);
      }
    }
    return [...ids];
  }, [expandedParents, visibleRootTopics, gridPrefs.pinned]);

  useEffect(() => {
    for (const parentId of activeSubtopicParentIds) {
      if (!(parentId in subtopicsByParent)) {
        void fetchSubtopicsForParent(parentId);
      }
    }
  }, [activeSubtopicParentIds, subtopicsByParent, fetchSubtopicsForParent]);

  // Keep loaded subtopic lists fresh when SSE events arrive for expanded parents or their children.
  useEffect(() => {
    if (stream.cursor <= subtopicStreamCursorRef.current) return;
    subtopicStreamCursorRef.current = stream.cursor;
    if (activeSubtopicParentIds.length === 0) return;
    const watched = new Set<string>(activeSubtopicParentIds);
    for (const parentId of activeSubtopicParentIds) {
      for (const child of subtopicsByParent[parentId] ?? []) {
        watched.add(child.id);
      }
    }
    if (!stream.events.some((event) => event.subject?.topic_id && watched.has(event.subject.topic_id))) return;
    const timer = window.setTimeout(() => {
      for (const parentId of activeSubtopicParentIds) {
        void fetchSubtopicsForParent(parentId);
      }
    }, 600);
    return () => window.clearTimeout(timer);
  }, [stream.events, stream.cursor, activeSubtopicParentIds, subtopicsByParent, fetchSubtopicsForParent]);

  const parentTitleMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const topic of topics) map.set(topic.id, topic.title);
    return map;
  }, [topics]);

  // Build ordered visible deck: root topics interleaved with expanded (or independently pinned) subtopics.
  const visibleDeck = useMemo(() => {
    const items: Array<{ topic: Topic; clusterParentId?: string }> = [];
    const seen = new Set<string>();
    const familyVisible = new Set<string>();

    for (const root of visibleRootTopics) {
      if (seen.has(root.id)) continue;
      seen.add(root.id);
      items.push({ topic: root });

      const isExpanded = expandedParentSet.has(root.id);
      const loadedChildren = subtopicsByParent[root.id];
      const childMap = new Map<string, Topic>();
      if (loadedChildren) {
        for (const child of loadedChildren) childMap.set(child.id, child);
      }
      for (const summary of root.subtopics) {
        if (!childMap.has(summary.id)) {
          childMap.set(summary.id, synthesizeSubtopic(root, summary));
        }
      }

      const children = [...childMap.values()].filter((child) => !child.archived_at);
      for (const child of children) {
        if (seen.has(child.id)) continue;
        const detachedPinned = Boolean(gridPrefs.pinned[child.id]);
        if (!isExpanded && !detachedPinned) continue;
        seen.add(child.id);
        familyVisible.add(root.id);
        items.push({
          topic: child,
          clusterParentId: detachedPinned ? undefined : root.id,
        });
      }
    }

    return { items, familyVisible };
  }, [visibleRootTopics, expandedParentSet, subtopicsByParent, gridPrefs.pinned]);

  const visibleTopics = useMemo(() => visibleDeck.items.map((entry) => entry.topic), [visibleDeck.items]);

  const projectOptions = useMemo(() => topicProjectOptions(topics, projectName), [topics, projectName]);
  const activeFilterCount = countTopicFilters(filters);
  const runningTopicCount = useMemo(
    () =>
      topics.filter(
        (item) =>
          !item.archived_at &&
          ((item.running_agents?.length ?? 0) > 0 ||
            item.subtopics.some((sub) => (sub.running_agents?.length ?? 0) > 0)),
      ).length,
    [topics],
  );

  // Build grid packing inputs with live drag/resize preview overrides.
  const gridItems = useMemo<GridItemInput[]>(
    () =>
      visibleDeck.items.map(({ topic, clusterParentId }) => {
        const baseSize = gridPrefs.sizes[topic.id] ?? defaultCardSize(topic);
        const size =
          resizePreview && resizePreview.id === topic.id
            ? { colSpan: resizePreview.colSpan, rowSpan: resizePreview.rowSpan }
            : baseSize;

        let pinned: PinnedCardSlot | undefined = gridPrefs.pinned[topic.id];
        if (dragPreview && dragPreview.id === topic.id) {
          pinned = { col: dragPreview.targetCol, row: dragPreview.targetRow };
        } else if (resizePreview && resizePreview.id === topic.id && pinned) {
          pinned = { col: resizePreview.col, row: resizePreview.row };
        }

        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      }),
    [visibleDeck.items, gridPrefs.sizes, gridPrefs.pinned, dragPreview, resizePreview],
  );

  const priorityId =
    dragPreview?.id ?? (resizePreview && gridPrefs.pinned[resizePreview.id] ? resizePreview.id : null);

  const gridLayout = useMemo(
    () =>
      packTopicGrid(gridItems, canvasWidth, {
        gap: CARD_GRID_GAP,
        minColWidth: CARD_MIN_COL_WIDTH,
        rowUnit: CARD_ROW_UNIT,
        priorityId,
      }),
    [gridItems, canvasWidth, priorityId],
  );

  const gridLayoutRef = useRef(gridLayout);
  gridLayoutRef.current = gridLayout;
  const gridPrefsRef = useRef(gridPrefs);
  gridPrefsRef.current = gridPrefs;
  const visibleDeckRef = useRef(visibleDeck.items);
  visibleDeckRef.current = visibleDeck.items;
  const canvasWidthRef = useRef(canvasWidth);
  canvasWidthRef.current = canvasWidth;

  const visualIndexById = useMemo(() => {
    const indexes = new Map<string, number>();
    visibleTopics.forEach((topic, index) => indexes.set(topic.id, index));
    return indexes;
  }, [visibleTopics]);

  /**
   * Keep DOM order stable while activity or dragging moves cards visually so each card's
   * live MessageStream preserves its scroll position and never remounts.
   */
  const renderedTopics = useMemo(
    () =>
      [...visibleTopics].sort((left, right) => {
        const createdAt = left.created_at.localeCompare(right.created_at);
        return createdAt !== 0 ? createdAt : left.id.localeCompare(right.id);
      }),
    [visibleTopics],
  );

  const canSpanWide = gridLayout.cols >= 2;
  const filterSig = useMemo(() => JSON.stringify({ filters, query }), [filters, query]);

  // Scroll a newly highlighted topic card into view only when the target id changes.
  useEffect(() => {
    if (!highlightedTopicId) {
      lastScrolledHighlightRef.current = null;
      return;
    }
    if (!gridLayout.rects[highlightedTopicId] || lastScrolledHighlightRef.current === highlightedTopicId) return;
    lastScrolledHighlightRef.current = highlightedTopicId;
    const tile = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${highlightedTopicId}"]`);
    tile?.scrollIntoView?.({ behavior: "smooth", block: "nearest" });
  }, [highlightedTopicId, gridLayout.rects, gridNode]);

  // Detect new topic activity while scrolled down and show a floating top reminder.
  useEffect(() => {
    if (loading && topics.length === 0) return;
    const nextSnapshot = new Map<string, { watermark: number; lastSeq: number }>();
    for (const item of topics) {
      nextSnapshot.set(item.id, {
        watermark: item.watermark,
        lastSeq: item.last_message?.sequence ?? 0,
      });
    }

    if (seenSnapshotRef.current === null) {
      seenSnapshotRef.current = nextSnapshot;
      lastFilterSigRef.current = filterSig;
      return;
    }

    if (lastFilterSigRef.current !== filterSig) {
      lastFilterSigRef.current = filterSig;
      seenSnapshotRef.current = nextSnapshot;
      setPendingUpdates([]);
      return;
    }

    const scroller = scrollerRef.current;
    const scrollTop = scroller?.scrollTop ?? 0;
    const clientHeight = scroller?.clientHeight ?? 0;
    const prevSnapshot = seenSnapshotRef.current;
    seenSnapshotRef.current = nextSnapshot;

    if (scrollTop <= 60) return;

    const fresh: PendingCardUpdate[] = [];
    for (const topic of visibleRootTopics) {
      const prev = prevSnapshot.get(topic.id);
      if (!prev) continue;
      const lastSeq = topic.last_message?.sequence ?? 0;
      const grew = topic.watermark > prev.watermark || lastSeq > prev.lastSeq;
      if (!grew) continue;
      if (topic.last_message?.author_id === currentUserId) continue;
      if (sheetTopic?.id === topic.id) continue;
      const rect = gridLayout.rects[topic.id];
      const outOfView =
        !rect ||
        rect.y + rect.height <= scrollTop + 32 ||
        (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      if (outOfView) {
        fresh.push({ id: topic.id, title: topic.title });
      }
    }

    if (fresh.length > 0) {
      setPendingUpdates((current) => {
        const seen = new Set(fresh.map((item) => item.id));
        return [...fresh, ...current.filter((item) => !seen.has(item.id))];
      });
    }
  }, [topics, visibleRootTopics, loading, filterSig, currentUserId, sheetTopic?.id, gridLayout.rects]);

  const handleCanvasScroll = useCallback(() => {
    if (pendingUpdates.length === 0) return;
    const scroller = scrollerRef.current;
    if (!scroller) return;
    const scrollTop = scroller.scrollTop;
    if (scrollTop <= 40) {
      setPendingUpdates([]);
      return;
    }
    const clientHeight = scroller.clientHeight;
    setPendingUpdates((current) => {
      const remaining = current.filter((item) => {
        const rect = gridLayout.rects[item.id];
        if (!rect) return true;
        return rect.y + rect.height <= scrollTop + 32 || (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      });
      return remaining.length === current.length ? current : remaining;
    });
  }, [pendingUpdates.length, gridLayout.rects]);

  const openTopicSidebar = useCallback(
    (topicId: string, detailOpen: boolean) => {
      const target = visibleTopics.find((item) => item.id === topicId) ?? topics.find((item) => item.id === topicId);
      if (target) markRead(target.id, target.watermark);
      setSheetTopic({ id: topicId, detailOpen });
      setPendingUpdates((current) => current.filter((item) => item.id !== topicId));
    },
    [visibleTopics, topics, markRead],
  );

  const spotlightTopic = useCallback(
    (topicId: string) => {
      const scroller = scrollerRef.current;
      const rect = gridLayoutRef.current.rects[topicId];
      if (scroller && rect) {
        scroller.scrollTo?.({ top: Math.max(0, rect.y - 16), behavior: "smooth" });
      }
      setArrivedTopicId(topicId);
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
      arrivedTimerRef.current = window.setTimeout(() => {
        arrivedTimerRef.current = null;
        setArrivedTopicId((current) => (current === topicId ? null : current));
      }, 1800);
    },
    [],
  );

  const jumpToLatestUpdate = useCallback(() => {
    const lead = pendingUpdates[0];
    if (!lead) return;
    const target = topics.find((item) => item.id === lead.id);
    if (target) markRead(lead.id, target.watermark);
    spotlightTopic(lead.id);
    setPendingUpdates((current) => current.filter((item) => item.id !== lead.id));
  }, [pendingUpdates, markRead, topics, spotlightTopic]);

  /** Persists displaced pinned card positions after a drop or resize while protecting narrow-screen columns. */
  const syncDisplacedPins = useCallback(
    (
      basePrefs: TopicGridPreferences,
      activeId: string,
      nextActivePin?: PinnedCardSlot,
      nextActiveSize?: TopicCardSize,
    ): TopicGridPreferences => {
      const nextSizes = nextActiveSize ? { ...basePrefs.sizes, [activeId]: nextActiveSize } : { ...basePrefs.sizes };
      const nextPinned = { ...basePrefs.pinned };
      if (nextActivePin) nextPinned[activeId] = nextActivePin;

      const items: GridItemInput[] = visibleDeckRef.current.map(({ topic, clusterParentId }) => {
        const size = nextSizes[topic.id] ?? defaultCardSize(topic);
        const pinned = nextPinned[topic.id];
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      });

      const resolved = packTopicGrid(items, canvasWidthRef.current, {
        gap: CARD_GRID_GAP,
        minColWidth: CARD_MIN_COL_WIDTH,
        rowUnit: CARD_ROW_UNIT,
        priorityId: activeId,
      });

      for (const [id, saved] of Object.entries(nextPinned)) {
        const rect = resolved.rects[id];
        if (!rect) continue;
        // Preserve saved column preference when viewport temporarily narrows below saved.col.
        if (saved.col <= resolved.cols - rect.colSpan) {
          nextPinned[id] = { col: rect.col, row: rect.row };
        }
      }

      return { sizes: nextSizes, pinned: nextPinned };
    },
    [],
  );

  const updateCardSize = useCallback(
    (topicId: string, next: TopicCardSize) => {
      const clamped = clampCardSize(next);
      commitGridPrefs((current) => syncDisplacedPins(current, topicId, undefined, clamped));
      flashSettled(topicId);
    },
    [commitGridPrefs, syncDisplacedPins, flashSettled],
  );

  const resetCardSize = useCallback(
    (topicId: string) => {
      commitGridPrefs((current) => {
        if (!(topicId in current.sizes)) return current;
        const { [topicId]: _removed, ...restSizes } = current.sizes;
        return { ...current, sizes: restSizes };
      });
    },
    [commitGridPrefs],
  );

  const unpinCardPosition = useCallback(
    (topicId: string) => {
      commitGridPrefs((current) => {
        if (!(topicId in current.pinned)) return current;
        const { [topicId]: _removed, ...restPinned } = current.pinned;
        return { ...current, pinned: restPinned };
      });
    },
    [commitGridPrefs],
  );

  const resetLayout = useCallback(() => {
    commitGridPrefs(() => ({ sizes: {}, pinned: {} }));
  }, [commitGridPrefs]);

  const toggleSubtopics = useCallback(
    (parentId: string, knownSubtopics?: readonly SubtopicSummary[]) => {
      const currentlyExpanded = expandedParentSet.has(parentId);
      if (currentlyExpanded) {
        setExpandedParents((current) => current.filter((id) => id !== parentId));
        return;
      }
      const parentRect = gridLayoutRef.current.rects[parentId];
      const parentTopic = topics.find((item) => item.id === parentId);
      const summaries = knownSubtopics ?? parentTopic?.subtopics ?? [];
      if (parentRect && summaries.length > 0) {
        const nextOrigins: Record<string, { x: number; y: number; seq: number }> = {};
        summaries.forEach((sub, idx) => {
          if (!gridPrefsRef.current.pinned[sub.id]) {
            nextOrigins[sub.id] = { x: parentRect.x, y: parentRect.y, seq: idx };
          }
        });
        setUnfoldOrigins(nextOrigins);
        if (unfoldTimerRef.current !== null) window.clearTimeout(unfoldTimerRef.current);
        unfoldTimerRef.current = window.setTimeout(() => {
          unfoldTimerRef.current = null;
          setUnfoldOrigins({});
        }, 640);
      }
      setExpandedParents((current) => (current.includes(parentId) ? current : [...current, parentId]));
      void fetchSubtopicsForParent(parentId);
    },
    [expandedParentSet, topics, fetchSubtopicsForParent],
  );

  const handleLocateOrOpenSubtopic = useCallback(
    (subId: string) => {
      if (gridLayoutRef.current.rects[subId]) {
        spotlightTopic(subId);
        return;
      }
      openTopicSidebar(subId, false);
    },
    [spotlightTopic, openTopicSidebar],
  );

  // ---- Drag-to-reposition & auto-pin interaction ----
  const startCardDrag = useCallback((event: ReactPointerEvent<HTMLElement>, topicId: string) => {
    if (event.button !== 0 || event.pointerType === "touch") return;
    if (activeResizeRef.current || activeDragRef.current) return;
    const rect = gridLayoutRef.current.rects[topicId];
    if (!rect) return;

    let maxOtherRowEnd = 0;
    for (const [id, itemRect] of Object.entries(gridLayoutRef.current.rects)) {
      if (id === topicId) continue;
      const end = itemRect.row + itemRect.rowSpan;
      if (end > maxOtherRowEnd) maxOtherRowEnd = end;
    }

    activeDragRef.current = {
      id: topicId,
      pointerId: event.pointerId,
      activated: false,
      startX: event.clientX,
      startY: event.clientY,
      startScrollTop: scrollerRef.current?.scrollTop ?? 0,
      pointerX: event.clientX,
      pointerY: event.clientY,
      originCol: rect.col,
      originRow: rect.row,
      originX: rect.x,
      originY: rect.y,
      width: rect.width,
      height: rect.height,
      colSpan: rect.colSpan,
      rowSpan: rect.rowSpan,
      targetCol: rect.col,
      targetRow: rect.row,
      maxRow: Math.max(0, maxOtherRowEnd),
    };

    const stopAutoScroll = () => {
      if (dragRafRef.current !== null) {
        window.cancelAnimationFrame(dragRafRef.current);
        dragRafRef.current = null;
      }
    };

    const paintDraggedPosition = (drag: ActiveDragState) => {
      const scrollDelta = (scrollerRef.current?.scrollTop ?? 0) - drag.startScrollTop;
      const liveX = drag.originX + (drag.pointerX - drag.startX);
      const liveY = Math.max(-16, drag.originY + (drag.pointerY - drag.startY) + scrollDelta);

      const tileEl = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${drag.id}"]`);
      if (tileEl) {
        tileEl.style.transform = `translate3d(${liveX}px, ${liveY}px, 0) scale(1.018)`;
      }

      const layout = gridLayoutRef.current;
      const nextSlot = resolveGridDropSlot({
        x: liveX,
        y: liveY,
        colSpan: drag.colSpan,
        cols: layout.cols,
        colWidth: layout.colWidth,
        maxRow: drag.maxRow,
        gap: CARD_GRID_GAP,
        rowUnit: CARD_ROW_UNIT,
      });

      if (nextSlot.col !== drag.targetCol || nextSlot.row !== drag.targetRow) {
        drag.targetCol = nextSlot.col;
        drag.targetRow = nextSlot.row;
        setDragPreview({ id: drag.id, targetCol: nextSlot.col, targetRow: nextSlot.row });
      }
    };

    const autoScrollTick = () => {
      const drag = activeDragRef.current;
      const scroller = scrollerRef.current;
      if (!drag || !drag.activated || !scroller) {
        dragRafRef.current = null;
        return;
      }
      const box = scroller.getBoundingClientRect();
      const topDist = box.top + AUTO_SCROLL_EDGE_PX - drag.pointerY;
      const bottomDist = drag.pointerY - (box.bottom - AUTO_SCROLL_EDGE_PX);
      const strength =
        topDist > 0
          ? -Math.min(1, topDist / AUTO_SCROLL_EDGE_PX)
          : bottomDist > 0
            ? Math.min(1, bottomDist / AUTO_SCROLL_EDGE_PX)
            : 0;
      if (strength !== 0) {
        const before = scroller.scrollTop;
        scroller.scrollTop = Math.max(0, before + Math.round(strength * AUTO_SCROLL_SPEED_PX));
        if (scroller.scrollTop !== before) paintDraggedPosition(drag);
      }
      dragRafRef.current = window.requestAnimationFrame(autoScrollTick);
    };

    const cleanup = () => {
      stopAutoScroll();
      document.body.classList.remove("tc-dragging");
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
      window.removeEventListener("pointercancel", onCancel);
      window.removeEventListener("keydown", onKeyDown);
    };

    const restoreTileTransform = (id: string) => {
      const targetRect = gridLayoutRef.current.rects[id];
      const tileEl = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${id}"]`);
      if (tileEl && targetRect) {
        tileEl.style.transform = `translate3d(${targetRect.x}px, ${targetRect.y}px, 0)`;
      }
    };

    const onMove = (moveEvent: PointerEvent) => {
      const drag = activeDragRef.current;
      if (!drag || moveEvent.pointerId !== drag.pointerId) return;
      drag.pointerX = moveEvent.clientX;
      drag.pointerY = moveEvent.clientY;
      if (!drag.activated) {
        const dist = Math.hypot(moveEvent.clientX - drag.startX, moveEvent.clientY - drag.startY);
        if (dist < DRAG_ACTIVATION_PX) return;
        drag.activated = true;
        document.body.classList.add("tc-dragging");
        setDragPreview({ id: drag.id, targetCol: drag.targetCol, targetRow: drag.targetRow });
        if (dragRafRef.current === null) {
          dragRafRef.current = window.requestAnimationFrame(autoScrollTick);
        }
      }
      paintDraggedPosition(drag);
    };

    const onCancel = () => {
      const drag = activeDragRef.current;
      activeDragRef.current = null;
      cleanup();
      if (drag?.activated) {
        setDragPreview(null);
        restoreTileTransform(drag.id);
      }
    };

    const onKeyDown = (keyEvent: KeyboardEvent) => {
      if (keyEvent.key === "Escape") onCancel();
    };

    const onUp = (upEvent: PointerEvent) => {
      const drag = activeDragRef.current;
      if (!drag || upEvent.pointerId !== drag.pointerId) return;
      activeDragRef.current = null;
      cleanup();
      if (!drag.activated) return;

      const finalSlot: PinnedCardSlot = { col: drag.targetCol, row: drag.targetRow };
      setDragPreview(null);
      restoreTileTransform(drag.id);
      commitGridPrefs((current) => syncDisplacedPins(current, drag.id, finalSlot));
      flashSettled(drag.id);
    };

    window.addEventListener("pointermove", onMove, { passive: true });
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", onCancel);
    window.addEventListener("keydown", onKeyDown);
  }, [gridNode, commitGridPrefs, syncDisplacedPins, flashSettled]);

  // ---- Discrete grid resize interaction with elastic rubber-band feedback & live reflow ----
  const startResize = useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => {
      if (event.button !== 0 || activeDragRef.current || activeResizeRef.current) return;
      const layout = gridLayoutRef.current;
      const rect = layout.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();

      const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(rect, layout.cols, layout.cols >= 2);
      document.body.classList.add("tc-resizing");
      document.body.dataset.resizeEdge = edge;
      activeResizeRef.current = {
        id: topicId,
        edge,
        pointerId: event.pointerId,
        startX: event.clientX,
        startY: event.clientY,
        originCol: rect.col,
        originRow: rect.row,
        originX: rect.x,
        originY: rect.y,
        originWidth: rect.width,
        originHeight: rect.height,
        originColSpan: rect.colSpan,
        originRowSpan: rect.rowSpan,
        canResizeLeft,
        canResizeRight,
        snapCol: rect.col,
        snapColSpan: rect.colSpan,
        snapRowSpan: rect.rowSpan,
        liveX: rect.x,
        liveY: rect.y,
        liveWidth: rect.width,
        liveHeight: rect.height,
      };
      lastHudTextRef.current = "";
      setResizePreview({
        id: topicId,
        col: rect.col,
        row: rect.row,
        colSpan: rect.colSpan,
        rowSpan: rect.rowSpan,
      });
    },
    [],
  );

  const resizingId = resizePreview?.id ?? null;

  useLayoutEffect(() => {
    if (!resizingId) return;

    const paintFrame = () => {
      resizeRafRef.current = null;
      const current = activeResizeRef.current;
      if (!current || !gridNode) return;

      const tileEl = gridNode.querySelector<HTMLElement>(`[data-topic-tile="${current.id}"]`);
      if (tileEl) {
        tileEl.style.transform = `translate3d(${current.liveX}px, ${current.liveY}px, 0)`;
        tileEl.style.width = `${current.liveWidth}px`;
        tileEl.style.height = `${current.liveHeight}px`;
      }

      const hudEl = hudRef.current;
      if (hudEl) {
        const hudX = current.liveX + current.liveWidth / 2;
        const hudY = current.liveY + current.liveHeight - 12;
        hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
        const nextText = t("topics.cards.sizeGrid", {
          cols: current.snapColSpan,
          rows: current.snapRowSpan,
        });
        if (nextText !== lastHudTextRef.current) {
          hudEl.textContent = nextText;
          lastHudTextRef.current = nextText;
        }
      }
    };

    paintFrame();

    const handleMove = (event: PointerEvent) => {
      const current = activeResizeRef.current;
      if (!current || event.pointerId !== current.pointerId) return;
      const layout = gridLayoutRef.current;
      const resizesWidth = current.edge !== "bottom";
      const resizesHeight = current.edge !== "left" && current.edge !== "right";
      const fromLeft = current.edge === "left" || current.edge === "bottom-left";
      const canResizeHorizontal = fromLeft ? current.canResizeLeft : current.canResizeRight;

      const rawWidth = resizesWidth
        ? fromLeft
          ? current.originWidth + (current.startX - event.clientX)
          : current.originWidth + (event.clientX - current.startX)
        : current.originWidth;
      const rawHeight = resizesHeight ? current.originHeight + (event.clientY - current.startY) : current.originHeight;

      const snap = resolveGridResizeSnap({
        rawWidth,
        rawHeight,
        originCol: current.originCol,
        originSpan: current.originColSpan,
        currentColSpan: current.snapColSpan,
        currentRowSpan: current.snapRowSpan,
        cols: layout.cols,
        colWidth: layout.colWidth,
        resizesWidth,
        resizesHeight,
        fromLeft,
        canResizeHorizontal,
        gap: CARD_GRID_GAP,
        rowUnit: CARD_ROW_UNIT,
      });

      const liveWidth = resizesWidth && canResizeHorizontal ? elasticPullDimension(snap.width, rawWidth, 14) : snap.width;
      const liveHeight = resizesHeight ? elasticPullDimension(snap.height, rawHeight, 16) : snap.height;
      const snappedX = snap.col * (layout.colWidth + CARD_GRID_GAP);
      const liveX = fromLeft ? current.originX + current.originWidth - liveWidth : snappedX;

      const changedSnap =
        snap.col !== current.snapCol ||
        snap.colSpan !== current.snapColSpan ||
        snap.rowSpan !== current.snapRowSpan;

      current.snapCol = snap.col;
      current.snapColSpan = snap.colSpan;
      current.snapRowSpan = snap.rowSpan;
      current.liveX = liveX;
      current.liveY = current.originY;
      current.liveWidth = liveWidth;
      current.liveHeight = liveHeight;

      if (changedSnap) {
        setResizePreview({
          id: current.id,
          col: snap.col,
          row: current.originRow,
          colSpan: snap.colSpan,
          rowSpan: snap.rowSpan,
        });
      }

      if (resizeRafRef.current === null) {
        resizeRafRef.current = window.requestAnimationFrame(paintFrame);
      }
    };

    const finish = (commit: boolean) => {
      if (resizeRafRef.current !== null) {
        window.cancelAnimationFrame(resizeRafRef.current);
        resizeRafRef.current = null;
      }
      document.body.classList.remove("tc-resizing");
      delete document.body.dataset.resizeEdge;
      const current = activeResizeRef.current;
      activeResizeRef.current = null;
      setResizePreview(null);
      if (!current) return;

      const restoreResizeTile = () => {
        const rect = gridLayoutRef.current.rects[current.id];
        const tileEl = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${current.id}"]`);
        if (tileEl && rect) {
          tileEl.style.width = `${rect.width}px`;
          tileEl.style.height = `${rect.height}px`;
          tileEl.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
        }
      };

      if (commit) {
        const nextSize: TopicCardSize = { colSpan: current.snapColSpan, rowSpan: current.snapRowSpan };
        const wasPinned = Boolean(gridPrefsRef.current.pinned[current.id]);
        const nextPin =
          wasPinned && current.snapCol !== current.originCol
            ? { col: current.snapCol, row: current.originRow }
            : undefined;
        restoreResizeTile();
        commitGridPrefs((prefs) => syncDisplacedPins(prefs, current.id, nextPin, nextSize));
        flashSettled(current.id);
      } else {
        restoreResizeTile();
      }
    };

    const handleUp = (event: PointerEvent) => {
      const current = activeResizeRef.current;
      if (!current || event.pointerId !== current.pointerId) return;
      finish(true);
    };
    const handleCancel = () => finish(false);
    const handleKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") finish(false);
    };

    window.addEventListener("pointermove", handleMove, { passive: true });
    window.addEventListener("pointerup", handleUp);
    window.addEventListener("pointercancel", handleCancel);
    window.addEventListener("keydown", handleKey);
    return () => {
      if (resizeRafRef.current !== null) {
        window.cancelAnimationFrame(resizeRafRef.current);
        resizeRafRef.current = null;
      }
      document.body.classList.remove("tc-resizing");
      delete document.body.dataset.resizeEdge;
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
      window.removeEventListener("pointercancel", handleCancel);
      window.removeEventListener("keydown", handleKey);
    };
  }, [resizingId, gridNode, commitGridPrefs, syncDisplacedPins, flashSettled, t]);

  const clearAll = () => {
    onFiltersChange({
      mine: false,
      statuses: [],
      visibility: "any",
      pendingOnly: false,
      runningOnly: false,
      projectIds: [],
      archivedOnly: false,
    });
    setQuery("");
  };

  const hasCustomLayout =
    Object.keys(gridPrefs.sizes).length > 0 || Object.keys(gridPrefs.pinned).length > 0;
  const openDetailCard = useCallback((item: Topic) => openTopicSidebar(item.id, true), [openTopicSidebar]);
  const openFocusCard = useCallback((id: string) => openTopicSidebar(id, false), [openTopicSidebar]);
  const handleCardTopicUpdated = useCallback(() => {
    void onReload();
    for (const parentId of activeSubtopicParentIds) {
      void fetchSubtopicsForParent(parentId);
    }
  }, [onReload, activeSubtopicParentIds, fetchSubtopicsForParent]);

  const activeGhostRect: GridRect | null = useMemo(() => {
    if (dragPreview) return gridLayout.rects[dragPreview.id] ?? null;
    if (resizePreview) return gridLayout.rects[resizePreview.id] ?? null;
    return null;
  }, [dragPreview, resizePreview, gridLayout.rects]);

  const interacting = Boolean(dragPreview || resizePreview);
  const backdropRows = interacting ? Math.max(gridLayout.rows + 1, 3) : 0;

  return (
    <div
      className="cards-page"
      data-stream-status={stream.status}
      data-layout-vt={skipEntrance ? "true" : undefined}
    >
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
              onClear={clearAll}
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
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Escape") {
                  if (query) {
                    event.preventDefault();
                    setQuery("");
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
                onClick={() => setQuery("")}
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
              onClick={resetLayout}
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

      {stream.status === "reconnecting" ? (
        <div className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-5 py-1.5 text-tiny text-warn" role="status">
          <span className="sdot warn" aria-hidden="true" />
          {t("chat.stream.reconnecting")}
        </div>
      ) : stream.status === "error" ? (
        <div className="flex items-center gap-2 border-b border-err-line bg-err-bg px-5 py-1.5 text-tiny text-err" role="status">
          <span className="sdot err" aria-hidden="true" />
          {t("chat.stream.offline")}
          <button type="button" className="ml-auto font-semibold underline" onClick={stream.retry}>
            {t("common.refresh")}
          </button>
        </div>
      ) : null}

      <div className="cards-stage-wrap">
        {pendingUpdates.length > 0 ? (
          <div className="tc-new-updates-wrap">
            <div className="tc-new-updates-bar" role="status" aria-live="polite">
              <span className="tc-unread-dot" aria-hidden="true" />
              <span className="tc-new-updates-label">
                {pendingUpdates.length === 1
                  ? t("topics.cards.newUpdateSingle", { title: pendingUpdates[0]!.title })
                  : t("topics.cards.newUpdateMulti", { count: pendingUpdates.length })}
              </span>
              <div className="tc-new-updates-actions">
                <button
                  type="button"
                  className="tc-new-updates-btn is-primary"
                  onClick={jumpToLatestUpdate}
                >
                  <ArrowUp className="h-3 w-3 flex-none" aria-hidden="true" />
                  <span>{t("topics.cards.jumpToUpdate")}</span>
                </button>
                <button
                  type="button"
                  className="tc-new-updates-btn hidden desk:inline-flex"
                  onClick={() => openTopicSidebar(pendingUpdates[0]!.id, true)}
                >
                  <PanelRight className="h-3 w-3 flex-none" aria-hidden="true" />
                  <span>{t("topics.cards.openDetail")}</span>
                </button>
                <button
                  type="button"
                  className="tc-new-updates-close"
                  aria-label={t("common.close")}
                  onClick={() => setPendingUpdates([])}
                >
                  <X className="h-3 w-3" aria-hidden="true" />
                </button>
              </div>
            </div>
          </div>
        ) : null}

        <div ref={scrollerRef} className="cards-canvas" onScroll={handleCanvasScroll}>
          {failure ? (
            <div className="mb-4">
              <ErrorNotice failure={failure} onRetry={() => void onReload()} />
            </div>
          ) : null}

          {loading && topics.length === 0 ? (
            <div className="grid min-h-[50vh] place-items-center">
              <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
            </div>
          ) : visibleRootTopics.length === 0 ? (
            <div className="grid min-h-[55vh] place-items-center">
              {activeFilterCount > 0 || query.trim() || filters.runningOnly ? (
                <EmptyState
                  title={t("topics.filter.emptyTitle")}
                  prop="bubble"
                  action={
                    <Button size="sm" variant="secondary" onClick={clearAll}>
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
                ref={setGridNode}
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
                {/* Architectural grid cell slots illuminated softly during drag or resize */}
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
                    {Array.from({ length: gridLayout.cols * backdropRows }, (_, cellIdx) => {
                      const col = cellIdx % gridLayout.cols;
                      const row = Math.floor(cellIdx / gridLayout.cols);
                      const covered =
                        activeGhostRect !== null &&
                        col >= activeGhostRect.col &&
                        col < activeGhostRect.col + activeGhostRect.colSpan &&
                        row >= activeGhostRect.row &&
                        row < activeGhostRect.row + activeGhostRect.rowSpan;
                      return (
                        <span
                          key={cellIdx}
                          className="tc-grid-cell"
                          data-covered={covered ? "true" : undefined}
                        />
                      );
                    })}
                  </div>
                ) : null}

                {/* Discrete magnetic snap target preview */}
                {activeGhostRect ? (
                  <div
                    aria-hidden="true"
                    className="tc-snap-ghost"
                    data-mode={dragPreview ? "drag" : "resize"}
                    style={{
                      transform: `translate3d(${activeGhostRect.x}px, ${activeGhostRect.y}px, 0)`,
                      width: `${activeGhostRect.width}px`,
                      height: `${activeGhostRect.height}px`,
                    }}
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

                  const parentId = topic.parent_topic_id ?? null;
                  const familyRootId = parentId ?? (visibleDeck.familyVisible.has(topic.id) ? topic.id : null);
                  const familyAccent = familyRootId ? topicFamilyAccent(familyRootId) : undefined;
                  const familyActive = Boolean(familyRootId && hoveredFamilyId === familyRootId);
                  const isPositionPinned = Boolean(gridPrefs.pinned[topic.id]);
                  const hasCustomSize = Boolean(gridPrefs.sizes[topic.id]);
                  const unfoldOrigin = unfoldOrigins[topic.id];
                  const unfoldStyle: CSSProperties | undefined = unfoldOrigin
                    ? ({
                        ["--tc-unfold-dx" as string]: `${unfoldOrigin.x - rect.x}px`,
                        ["--tc-unfold-dy" as string]: `${unfoldOrigin.y - rect.y}px`,
                        ["--tc-unfold-delay" as string]: `${Math.min(unfoldOrigin.seq, 5) * 45}ms`,
                      } as CSSProperties)
                    : undefined;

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
                      settled={settledId === topic.id}
                      detailOpen={sheetTopic?.id === topic.id}
                      rect={rect}
                      canSpanWide={canSpanWide}
                      canResizeLeft={canResizeLeft}
                      canResizeRight={canResizeRight}
                      resizing={resizingId === topic.id}
                      dragging={dragPreview?.id === topic.id}
                      positionPinned={isPositionPinned}
                      hasCustomSize={hasCustomSize}
                      subtopicsExpanded={expandedParentSet.has(topic.id)}
                      parentTitle={parentId ? parentTitleMap.get(parentId) : undefined}
                      familyAccent={familyAccent}
                      familyActive={familyActive}
                      unfolding={Boolean(unfoldOrigin)}
                      unfoldStyle={unfoldStyle}
                      onFamilyHover={
                        familyRootId
                          ? (active) => setHoveredFamilyId(active ? familyRootId : null)
                          : undefined
                      }
                      onDragStart={startCardDrag}
                      onUnpinPosition={unpinCardPosition}
                      onToggleSubtopics={toggleSubtopics}
                      onLocateParent={parentId ? () => spotlightTopic(parentId) : undefined}
                      onResizePreset={updateCardSize}
                      onResizeStart={startResize}
                      onResetSize={resetCardSize}
                      onSetPinned={onSetPinned}
                      onSetArchived={onSetArchived}
                      onOpenDetail={openDetailCard}
                      onOpenFocus={openFocusCard}
                      onOpenSubtopic={handleLocateOrOpenSubtopic}
                      onOpenRun={onOpenRun}
                      onOpenSubtopicDialog={setSubtopicTarget}
                      onPreviewAttachment={onPreviewAttachment}
                      onDownloadAttachment={onDownloadAttachment}
                      onTopicUpdated={handleCardTopicUpdated}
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
      </div>

      <NewTopicDialog
        open={creating}
        config={config}
        currentUserId={currentUserId}
        agents={agents}
        members={members}
        groups={groups}
        projects={projects}
        onClose={onCloseNew}
        onCreated={(created) => {
          onCloseNew();
          onCreatedTopic(created);
        }}
      />

      {subtopicTarget ? (
        <SubtopicDialog
          open
          config={config}
          topic={subtopicTarget}
          agents={agents}
          members={members}
          onClose={() => setSubtopicTarget(null)}
          onCreated={(subtopic) => {
            const parentId = subtopicTarget.id;
            setSubtopicTarget(null);
            setExpandedParents((current) => (current.includes(parentId) ? current : [...current, parentId]));
            setSubtopicsByParent((current) => {
              const existing = current[parentId] ?? [];
              return {
                ...current,
                [parentId]: [...existing.filter((item) => item.id !== subtopic.id), subtopic],
              };
            });
            void onReload();
            void fetchSubtopicsForParent(parentId);
            openTopicSidebar(subtopic.id, false);
          }}
        />
      ) : null}

      <Sheet open={Boolean(sheetTopic)} onOpenChange={(open) => { if (!open) setSheetTopic(null); }}>
        <SheetContent
          side="right"
          showClose={false}
          className="tc-sheet-content flex w-full max-w-none flex-col gap-0 overflow-hidden border-l border-line bg-surface p-0 desk:w-[min(95vw,1120px)]"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>
              {visibleTopics.find((item) => item.id === sheetTopic?.id)?.title ?? t("chat.detail")}
            </SheetTitle>
            <SheetDescription>{t("topics.rail.description")}</SheetDescription>
          </SheetHeader>
          {sheetTopic ? (
            <TopicConversationPane
              embedded
              config={config}
              topicId={sheetTopic.id}
              stream={stream}
              currentUserId={currentUserId}
              currentUserName={currentUserName}
              agents={agents}
              members={members}
              machines={machines}
              groups={groups}
              projects={projects}
              projectName={projectName}
              canManageTopic={canManage}
              defaultDetailOpen={sheetTopic.detailOpen}
              onClose={() => setSheetTopic(null)}
              onSelectTopic={(nextId) =>
                setSheetTopic((current) => (current ? { ...current, id: nextId } : { id: nextId, detailOpen: false }))
              }
              onOpenRun={onOpenRun}
              onPreviewAttachment={onPreviewAttachment}
              onDownloadAttachment={onDownloadAttachment}
              onReloadMachines={onReloadMachines}
              onTopicMutated={handleCardTopicUpdated}
            />
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}
