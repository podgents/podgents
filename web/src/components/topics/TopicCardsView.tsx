import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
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
  cardHeightForRows,
  cardWidthForCols,
  clampCardSize,
  clampResizeDimension,
  defaultCardSize,
  filterAndSortCardTopics,
  packTopicGrid,
  readGridPreferences,
  resolveGridDropSlot,
  resolveGridResizeSnap,
  topicFamilyAccent,
  writeGridPreferences,
  type GridItemInput,
  type GridLayoutResult,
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
  dirty: boolean;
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
  tileEl: HTMLElement | null;
  tileMap: Map<string, HTMLElement>;
  liveRects: Record<string, GridRect>;
  lastTargetRect: GridRect;
  scrollerBox: DOMRect | null;
}

interface ActiveResizeState {
  id: string;
  edge: CardResizeEdge;
  pointerId: number;
  dirty: boolean;
  startX: number;
  startY: number;
  pointerX: number;
  pointerY: number;
  originCol: number;
  originRow: number;
  originX: number;
  originY: number;
  originWidth: number;
  originHeight: number;
  originColSpan: TopicCardColSpan;
  originRowSpan: TopicCardRowSpan;
  resizesWidth: boolean;
  resizesHeight: boolean;
  fromLeft: boolean;
  canResizeHorizontal: boolean;
  minWidth: number;
  maxWidth: number;
  minHeight: number;
  maxHeight: number;
  snapCol: number;
  snapColSpan: TopicCardColSpan;
  snapRowSpan: TopicCardRowSpan;
  liveX: number;
  liveY: number;
  liveWidth: number;
  liveHeight: number;
  tileEl: HTMLElement | null;
  tileMap: Map<string, HTMLElement>;
  liveRects: Record<string, GridRect>;
  lastTargetRect: GridRect;
}

interface ActiveInteractionSession {
  mode: "drag" | "resize";
  id: string;
}

function escapeAttrValue(value: string): string {
  return typeof CSS !== "undefined" && typeof CSS.escape === "function"
    ? CSS.escape(value)
    : value.replace(/["\\]/g, "\\$&");
}

function collectTileElements(gridEl: HTMLElement | null): Map<string, HTMLElement> {
  const map = new Map<string, HTMLElement>();
  if (!gridEl) return map;
  gridEl.querySelectorAll<HTMLElement>("[data-topic-tile]").forEach((el) => {
    const id = el.dataset.topicTile;
    if (id) map.set(id, el);
  });
  return map;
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
  const [unfoldOrigins, setUnfoldOrigins] = useState<Record<string, { x: number; y: number; seq: number }>>({});

  const [activeInteraction, setActiveInteraction] = useState<ActiveInteractionSession | null>(null);
  const activeDragRef = useRef<ActiveDragState | null>(null);
  const activeResizeRef = useRef<ActiveResizeState | null>(null);
  const dragRafRef = useRef<number | null>(null);
  const resizeRafRef = useRef<number | null>(null);
  const ghostRef = useRef<HTMLDivElement | null>(null);
  const hudRef = useRef<HTMLDivElement | null>(null);
  const lastHudTextRef = useRef("");
  const hoveredFamilyRef = useRef<string | null>(null);
  const prevRectsRef = useRef<Record<string, GridRect>>({});
  const settlingTimersRef = useRef<Map<HTMLElement, number>>(new Map());
  const cancelInteractionRef = useRef<(() => void) | null>(null);
  const unfoldTimerRef = useRef<number | null>(null);

  const [pendingUpdates, setPendingUpdates] = useState<PendingCardUpdate[]>([]);
  const [arrivedTopicId, setArrivedTopicId] = useState<string | null>(null);
  const arrivedTimerRef = useRef<number | null>(null);
  const subtopicStreamCursorRef = useRef(0);
  const loadingParentsRef = useRef(new Set<string>());

  useEffect(() => {
    return () => {
      cancelInteractionRef.current?.();
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
      if (unfoldTimerRef.current !== null) window.clearTimeout(unfoldTimerRef.current);
      for (const timerId of settlingTimersRef.current.values()) {
        window.clearTimeout(timerId);
      }
      settlingTimersRef.current.clear();
    };
  }, []);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const gridNodeRef = useRef<HTMLDivElement | null>(null);
  const [gridNode, setGridNode] = useState<HTMLDivElement | null>(null);
  const handleGridRef = useCallback((node: HTMLDivElement | null) => {
    gridNodeRef.current = node;
    setGridNode(node);
  }, []);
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

  /** Enables smooth size and position settling transitions briefly on a single tile without React re-renders. */
  const markTileSettling = useCallback((tileEl: HTMLElement | null) => {
    if (!tileEl) return;
    const timers = settlingTimersRef.current;
    const existing = timers.get(tileEl);
    if (existing !== undefined) window.clearTimeout(existing);
    tileEl.dataset.settling = "true";
    const timerId = window.setTimeout(() => {
      timers.delete(tileEl);
      delete tileEl.dataset.settling;
    }, 280);
    timers.set(tileEl, timerId);
  }, []);

  /** Highlights an expanded parent-subtopic cluster via DOM attributes to avoid hover re-renders. */
  const handleFamilyHover = useCallback((familyId: string | null) => {
    if (activeDragRef.current?.activated || activeResizeRef.current) return;
    const prev = hoveredFamilyRef.current;
    if (prev === familyId) return;
    const gridEl = gridNodeRef.current;
    if (gridEl && prev) {
      gridEl.querySelectorAll<HTMLElement>(`[data-family-root="${escapeAttrValue(prev)}"]`).forEach((el) => {
        delete el.dataset.familyActive;
      });
    }
    hoveredFamilyRef.current = familyId;
    if (gridEl && familyId) {
      gridEl.querySelectorAll<HTMLElement>(`[data-family-root="${escapeAttrValue(familyId)}"]`).forEach((el) => {
        el.dataset.familyActive = "true";
      });
    }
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

  // Build committed discrete grid inputs (live drag/resize reflow runs directly on the DOM).
  const gridItems = useMemo<GridItemInput[]>(
    () =>
      visibleDeck.items.map(({ topic, clusterParentId }) => {
        const size = gridPrefs.sizes[topic.id] ?? defaultCardSize(topic);
        const pinned = gridPrefs.pinned[topic.id];
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      }),
    [visibleDeck.items, gridPrefs.sizes, gridPrefs.pinned],
  );

  // Preserve rect object identity for unchanged cards so React.memo skips stationary tiles.
  const gridLayout = useMemo(() => {
    const next = packTopicGrid(gridItems, canvasWidth, {
      gap: CARD_GRID_GAP,
      minColWidth: CARD_MIN_COL_WIDTH,
      rowUnit: CARD_ROW_UNIT,
    });
    const prevRects = prevRectsRef.current;
    const stabilized: Record<string, GridRect> = {};
    for (const [id, rect] of Object.entries(next.rects)) {
      const prev = prevRects[id];
      if (
        prev &&
        prev.col === rect.col &&
        prev.row === rect.row &&
        prev.colSpan === rect.colSpan &&
        prev.rowSpan === rect.rowSpan &&
        prev.x === rect.x &&
        prev.y === rect.y &&
        prev.width === rect.width &&
        prev.height === rect.height &&
        prev.pinned === rect.pinned
      ) {
        stabilized[id] = prev;
      } else {
        stabilized[id] = rect;
      }
    }
    prevRectsRef.current = stabilized;
    return { ...next, rects: stabilized };
  }, [gridItems, canvasWidth]);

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
      const tileEl = gridNodeRef.current?.querySelector<HTMLElement>(
        `[data-topic-tile="${escapeAttrValue(topicId)}"]`,
      );
      markTileSettling(tileEl ?? null);
      commitGridPrefs((current) => syncDisplacedPins(current, topicId, undefined, clamped));
    },
    [commitGridPrefs, syncDisplacedPins, markTileSettling],
  );

  const resetCardSize = useCallback(
    (topicId: string) => {
      const tileEl = gridNodeRef.current?.querySelector<HTMLElement>(
        `[data-topic-tile="${escapeAttrValue(topicId)}"]`,
      );
      markTileSettling(tileEl ?? null);
      commitGridPrefs((current) => {
        if (!(topicId in current.sizes)) return current;
        const { [topicId]: _removed, ...restSizes } = current.sizes;
        return { ...current, sizes: restSizes };
      });
    },
    [commitGridPrefs, markTileSettling],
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

  /** Computes live preview reflow in-memory and moves displaced sibling tiles directly on the DOM. */
  const runLiveReflow = useCallback(
    (
      activeId: string,
      mode: "drag" | "resize",
      override: {
        col: number;
        row: number;
        colSpan: TopicCardColSpan;
        rowSpan: TopicCardRowSpan;
      },
      tileMap: Map<string, HTMLElement>,
      liveRects: Record<string, GridRect>,
    ): GridLayoutResult => {
      const prefs = gridPrefsRef.current;
      const items: GridItemInput[] = visibleDeckRef.current.map(({ topic, clusterParentId }) => {
        const baseSize = prefs.sizes[topic.id] ?? defaultCardSize(topic);
        const size =
          topic.id === activeId ? { colSpan: override.colSpan, rowSpan: override.rowSpan } : baseSize;
        let pinned: PinnedCardSlot | undefined = prefs.pinned[topic.id];
        if (topic.id === activeId) {
          if (mode === "drag") {
            pinned = { col: override.col, row: override.row };
          } else if (pinned) {
            pinned = { col: override.col, row: override.row };
          }
        }
        return {
          id: topic.id,
          colSpan: size.colSpan,
          rowSpan: size.rowSpan,
          pinned,
          clusterParentId: pinned ? undefined : clusterParentId,
        };
      });

      const priorityId = mode === "drag" ? activeId : prefs.pinned[activeId] ? activeId : null;
      const preview = packTopicGrid(items, canvasWidthRef.current, {
        gap: CARD_GRID_GAP,
        minColWidth: CARD_MIN_COL_WIDTH,
        rowUnit: CARD_ROW_UNIT,
        priorityId,
      });

      for (const [id, rect] of Object.entries(preview.rects)) {
        if (id === activeId) continue;
        const prev = liveRects[id];
        if (!prev || prev.x !== rect.x || prev.y !== rect.y) {
          const el = tileMap.get(id);
          if (el) {
            el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
          }
        }
        liveRects[id] = rect;
      }
      if (preview.rects[activeId]) {
        liveRects[activeId] = preview.rects[activeId]!;
      }

      const targetRect = preview.rects[activeId];
      const ghostEl = ghostRef.current;
      if (ghostEl && targetRect) {
        ghostEl.style.transform = `translate3d(${targetRect.x}px, ${targetRect.y}px, 0)`;
        ghostEl.style.width = `${targetRect.width}px`;
        ghostEl.style.height = `${targetRect.height}px`;
      }

      const gridEl = gridNodeRef.current;
      if (gridEl) {
        const minRows = Math.max(preview.rows + 2, 4);
        const nextH = Math.max(
          preview.totalHeight,
          minRows * CARD_ROW_UNIT + (minRows - 1) * CARD_GRID_GAP,
        );
        gridEl.style.height = `${nextH}px`;
      }

      return preview;
    },
    [],
  );

  /** Restores all displaced sibling tiles and grid height to the committed layout after cancellation. */
  const restoreCommittedSiblings = useCallback(
    (activeId: string, tileMap: Map<string, HTMLElement>) => {
      const committed = gridLayoutRef.current;
      for (const [id, el] of tileMap.entries()) {
        if (id === activeId) continue;
        const rect = committed.rects[id];
        if (rect) {
          el.style.transform = `translate3d(${rect.x}px, ${rect.y}px, 0)`;
        }
      }
      if (gridNodeRef.current) {
        gridNodeRef.current.style.height = `${committed.totalHeight}px`;
      }
    },
    [],
  );

  // Position snap ghost and resize HUD on initial mount before first paint.
  useLayoutEffect(() => {
    if (!activeInteraction) return;
    const ghostEl = ghostRef.current;
    if (activeInteraction.mode === "drag" && activeDragRef.current) {
      const target = activeDragRef.current.lastTargetRect;
      if (ghostEl && target) {
        ghostEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        ghostEl.style.width = `${target.width}px`;
        ghostEl.style.height = `${target.height}px`;
      }
    } else if (activeInteraction.mode === "resize" && activeResizeRef.current) {
      const current = activeResizeRef.current;
      const target = current.lastTargetRect;
      if (ghostEl && target) {
        ghostEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        ghostEl.style.width = `${target.width}px`;
        ghostEl.style.height = `${target.height}px`;
      }
      const hudEl = hudRef.current;
      if (hudEl) {
        const hudX = current.liveX + current.liveWidth / 2;
        const hudY = current.liveY + current.liveHeight - 12;
        hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
        const text = t("topics.cards.sizeGrid", {
          cols: current.snapColSpan,
          rows: current.snapRowSpan,
        });
        hudEl.textContent = text;
        lastHudTextRef.current = text;
      }
    }
  }, [activeInteraction, t]);

  // ---- Direct-DOM rAF drag-to-reposition & auto-pin interaction ----
  const startCardDrag = useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string) => {
      if (event.button !== 0 || event.pointerType === "touch") return;
      if (activeResizeRef.current || activeDragRef.current) return;
      const layout = gridLayoutRef.current;
      const rect = layout.rects[topicId];
      if (!rect) return;

      let maxOtherRowEnd = 0;
      for (const [id, itemRect] of Object.entries(layout.rects)) {
        if (id === topicId) continue;
        const end = itemRect.row + itemRect.rowSpan;
        if (end > maxOtherRowEnd) maxOtherRowEnd = end;
      }

      activeDragRef.current = {
        id: topicId,
        pointerId: event.pointerId,
        activated: false,
        dirty: false,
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
        tileEl: null,
        tileMap: new Map(),
        liveRects: {},
        lastTargetRect: rect,
        scrollerBox: null,
      };

      const stopDragRaf = () => {
        if (dragRafRef.current !== null) {
          window.cancelAnimationFrame(dragRafRef.current);
          dragRafRef.current = null;
        }
      };

      const computeAutoScrollStrength = (drag: ActiveDragState): number => {
        const box = drag.scrollerBox;
        if (!box) return 0;
        const topDist = box.top + AUTO_SCROLL_EDGE_PX - drag.pointerY;
        const bottomDist = drag.pointerY - (box.bottom - AUTO_SCROLL_EDGE_PX);
        if (topDist > 0) return -Math.min(1, topDist / AUTO_SCROLL_EDGE_PX);
        if (bottomDist > 0) return Math.min(1, bottomDist / AUTO_SCROLL_EDGE_PX);
        return 0;
      };

      const paintDraggedFrame = (drag: ActiveDragState) => {
        const scrollDelta = (scrollerRef.current?.scrollTop ?? 0) - drag.startScrollTop;
        const liveX = drag.originX + (drag.pointerX - drag.startX);
        const liveY = Math.max(-16, drag.originY + (drag.pointerY - drag.startY) + scrollDelta);

        if (drag.tileEl) {
          drag.tileEl.style.transform = `translate3d(${liveX}px, ${liveY}px, 0) scale(1.018)`;
        }

        const currentLayout = gridLayoutRef.current;
        const nextSlot = resolveGridDropSlot({
          x: liveX,
          y: liveY,
          colSpan: drag.colSpan,
          cols: currentLayout.cols,
          colWidth: currentLayout.colWidth,
          maxRow: drag.maxRow,
          currentSlot: { col: drag.targetCol, row: drag.targetRow },
          gap: CARD_GRID_GAP,
          rowUnit: CARD_ROW_UNIT,
        });

        if (nextSlot.col !== drag.targetCol || nextSlot.row !== drag.targetRow) {
          drag.targetCol = nextSlot.col;
          drag.targetRow = nextSlot.row;
          const preview = runLiveReflow(
            drag.id,
            "drag",
            { col: nextSlot.col, row: nextSlot.row, colSpan: drag.colSpan, rowSpan: drag.rowSpan },
            drag.tileMap,
            drag.liveRects,
          );
          if (preview.rects[drag.id]) {
            drag.lastTargetRect = preview.rects[drag.id]!;
          }
        }
      };

      const tickDrag = () => {
        dragRafRef.current = null;
        const drag = activeDragRef.current;
        if (!drag || !drag.activated) return;

        const scroller = scrollerRef.current;
        const strength = computeAutoScrollStrength(drag);
        if (scroller && strength !== 0) {
          const before = scroller.scrollTop;
          scroller.scrollTop = Math.max(0, before + Math.round(strength * AUTO_SCROLL_SPEED_PX));
          if (scroller.scrollTop !== before) drag.dirty = true;
        }

        if (drag.dirty) {
          drag.dirty = false;
          paintDraggedFrame(drag);
        }

        if (strength !== 0) {
          dragRafRef.current = window.requestAnimationFrame(tickDrag);
        }
      };

      const cleanup = () => {
        stopDragRaf();
        cancelInteractionRef.current = null;
        document.body.classList.remove("tc-dragging");
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onUp);
        window.removeEventListener("pointercancel", onCancel);
        window.removeEventListener("keydown", onKeyDown);
      };

      const glideTileTo = (tileEl: HTMLElement | null, target: GridRect | undefined) => {
        if (!tileEl || !target) return;
        delete tileEl.dataset.dragging;
        markTileSettling(tileEl);
        // Commit the active transition rule at the current cursor pose before animating to the slot.
        void tileEl.offsetWidth;
        tileEl.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
      };

      const onMove = (moveEvent: PointerEvent) => {
        const drag = activeDragRef.current;
        if (!drag || moveEvent.pointerId !== drag.pointerId) return;
        drag.pointerX = moveEvent.clientX;
        drag.pointerY = moveEvent.clientY;
        if (!drag.activated) {
          const dist = Math.hypot(moveEvent.clientX - drag.startX, moveEvent.clientY - drag.startY);
          if (dist < DRAG_ACTIVATION_PX) return;
          handleFamilyHover(null);
          drag.tileMap = collectTileElements(gridNodeRef.current);
          drag.tileEl = drag.tileMap.get(drag.id) ?? null;
          drag.liveRects = { ...gridLayoutRef.current.rects };
          drag.scrollerBox = scrollerRef.current?.getBoundingClientRect() ?? null;
          drag.activated = true;
          if (drag.tileEl) drag.tileEl.dataset.dragging = "true";
          document.body.classList.add("tc-dragging");
          setActiveInteraction({ mode: "drag", id: drag.id });
          paintDraggedFrame(drag);
          if (computeAutoScrollStrength(drag) !== 0 && dragRafRef.current === null) {
            dragRafRef.current = window.requestAnimationFrame(tickDrag);
          }
          return;
        }
        drag.dirty = true;
        if (dragRafRef.current === null) {
          dragRafRef.current = window.requestAnimationFrame(tickDrag);
        }
      };

      const onCancel = () => {
        const drag = activeDragRef.current;
        activeDragRef.current = null;
        cleanup();
        if (drag?.activated) {
          glideTileTo(drag.tileEl, gridLayoutRef.current.rects[drag.id]);
          restoreCommittedSiblings(drag.id, drag.tileMap);
          setActiveInteraction(null);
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

        if (drag.dirty) {
          drag.dirty = false;
          paintDraggedFrame(drag);
        }

        const finalSlot: PinnedCardSlot = { col: drag.targetCol, row: drag.targetRow };
        glideTileTo(drag.tileEl, drag.lastTargetRect);
        setActiveInteraction(null);
        commitGridPrefs((current) => syncDisplacedPins(current, drag.id, finalSlot));
      };

      cancelInteractionRef.current = onCancel;
      window.addEventListener("pointermove", onMove, { passive: true });
      window.addEventListener("pointerup", onUp);
      window.addEventListener("pointercancel", onCancel);
      window.addEventListener("keydown", onKeyDown);
    },
    [
      commitGridPrefs,
      syncDisplacedPins,
      handleFamilyHover,
      markTileSettling,
      runLiveReflow,
      restoreCommittedSiblings,
    ],
  );

  // ---- Direct-DOM 1:1 discrete grid resize with rAF coalescing & smooth release settle ----
  const startResize = useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => {
      if (event.button !== 0 || activeDragRef.current || activeResizeRef.current) return;
      const layout = gridLayoutRef.current;
      const rect = layout.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();

      handleFamilyHover(null);

      const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(rect, layout.cols, layout.cols >= 2);
      const resizesWidth = edge !== "bottom";
      const resizesHeight = edge !== "left" && edge !== "right";
      const fromLeft = edge === "left" || edge === "bottom-left";
      const canResizeHorizontal = fromLeft ? canResizeLeft : canResizeRight;
      const rightEdgeCol = rect.col + rect.colSpan;
      const canExpandWide = fromLeft
        ? canResizeHorizontal && rightEdgeCol >= 2
        : canResizeHorizontal && rect.col + 2 <= layout.cols;

      const tileMap = collectTileElements(gridNodeRef.current);
      const tileEl = tileMap.get(topicId) ?? null;

      if (tileEl) tileEl.dataset.resizing = "true";
      document.body.classList.add("tc-resizing");
      document.body.dataset.resizeEdge = edge;
      lastHudTextRef.current = "";

      activeResizeRef.current = {
        id: topicId,
        edge,
        pointerId: event.pointerId,
        dirty: false,
        startX: event.clientX,
        startY: event.clientY,
        pointerX: event.clientX,
        pointerY: event.clientY,
        originCol: rect.col,
        originRow: rect.row,
        originX: rect.x,
        originY: rect.y,
        originWidth: rect.width,
        originHeight: rect.height,
        originColSpan: rect.colSpan,
        originRowSpan: rect.rowSpan,
        resizesWidth,
        resizesHeight,
        fromLeft,
        canResizeHorizontal,
        minWidth: layout.colWidth,
        maxWidth: canExpandWide ? cardWidthForCols(2, layout.colWidth, CARD_GRID_GAP) : layout.colWidth,
        minHeight: cardHeightForRows(1, CARD_ROW_UNIT, CARD_GRID_GAP),
        maxHeight: cardHeightForRows(3, CARD_ROW_UNIT, CARD_GRID_GAP),
        snapCol: rect.col,
        snapColSpan: rect.colSpan,
        snapRowSpan: rect.rowSpan,
        liveX: rect.x,
        liveY: rect.y,
        liveWidth: rect.width,
        liveHeight: rect.height,
        tileEl,
        tileMap,
        liveRects: { ...layout.rects },
        lastTargetRect: rect,
      };
      setActiveInteraction({ mode: "resize", id: topicId });

      const paintResizeFrame = (current: ActiveResizeState) => {
        const currentLayout = gridLayoutRef.current;
        const rawWidth = current.resizesWidth
          ? current.fromLeft
            ? current.originWidth + (current.startX - current.pointerX)
            : current.originWidth + (current.pointerX - current.startX)
          : current.originWidth;
        const rawHeight = current.resizesHeight
          ? current.originHeight + (current.pointerY - current.startY)
          : current.originHeight;

        const snap = resolveGridResizeSnap({
          rawWidth,
          rawHeight,
          originCol: current.originCol,
          originSpan: current.originColSpan,
          currentColSpan: current.snapColSpan,
          currentRowSpan: current.snapRowSpan,
          cols: currentLayout.cols,
          colWidth: currentLayout.colWidth,
          resizesWidth: current.resizesWidth,
          resizesHeight: current.resizesHeight,
          fromLeft: current.fromLeft,
          canResizeHorizontal: current.canResizeHorizontal,
          gap: CARD_GRID_GAP,
          rowUnit: CARD_ROW_UNIT,
        });

        const liveWidth =
          current.resizesWidth && current.canResizeHorizontal
            ? clampResizeDimension(rawWidth, current.minWidth, current.maxWidth, 16)
            : current.originWidth;
        const liveHeight = current.resizesHeight
          ? clampResizeDimension(rawHeight, current.minHeight, current.maxHeight, 18)
          : current.originHeight;
        const liveX = current.fromLeft ? current.originX + current.originWidth - liveWidth : current.originX;
        const liveY = current.originY;

        current.liveX = liveX;
        current.liveY = liveY;
        current.liveWidth = liveWidth;
        current.liveHeight = liveHeight;

        if (current.tileEl) {
          current.tileEl.style.transform = `translate3d(${liveX}px, ${liveY}px, 0)`;
          current.tileEl.style.width = `${liveWidth}px`;
          current.tileEl.style.height = `${liveHeight}px`;
        }

        const hudEl = hudRef.current;
        if (hudEl) {
          const hudX = liveX + liveWidth / 2;
          const hudY = liveY + liveHeight - 12;
          hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
          const nextText = t("topics.cards.sizeGrid", {
            cols: snap.colSpan,
            rows: snap.rowSpan,
          });
          if (nextText !== lastHudTextRef.current) {
            hudEl.textContent = nextText;
            lastHudTextRef.current = nextText;
          }
        }

        if (
          snap.col !== current.snapCol ||
          snap.colSpan !== current.snapColSpan ||
          snap.rowSpan !== current.snapRowSpan
        ) {
          current.snapCol = snap.col;
          current.snapColSpan = snap.colSpan;
          current.snapRowSpan = snap.rowSpan;
          const preview = runLiveReflow(
            current.id,
            "resize",
            {
              col: snap.col,
              row: current.originRow,
              colSpan: snap.colSpan,
              rowSpan: snap.rowSpan,
            },
            current.tileMap,
            current.liveRects,
          );
          if (preview.rects[current.id]) {
            current.lastTargetRect = preview.rects[current.id]!;
          }
        }
      };

      const tickResize = () => {
        resizeRafRef.current = null;
        const current = activeResizeRef.current;
        if (!current || !current.dirty) return;
        current.dirty = false;
        paintResizeFrame(current);
      };

      const cleanup = () => {
        if (resizeRafRef.current !== null) {
          window.cancelAnimationFrame(resizeRafRef.current);
          resizeRafRef.current = null;
        }
        cancelInteractionRef.current = null;
        document.body.classList.remove("tc-resizing");
        delete document.body.dataset.resizeEdge;
        window.removeEventListener("pointermove", handleMove);
        window.removeEventListener("pointerup", handleUp);
        window.removeEventListener("pointercancel", handleCancel);
        window.removeEventListener("keydown", handleKey);
      };

      const glideResizedTileTo = (el: HTMLElement | null, target: GridRect | undefined) => {
        if (!el || !target) return;
        delete el.dataset.resizing;
        markTileSettling(el);
        void el.offsetWidth;
        el.style.transform = `translate3d(${target.x}px, ${target.y}px, 0)`;
        el.style.width = `${target.width}px`;
        el.style.height = `${target.height}px`;
      };

      const handleMove = (moveEvent: PointerEvent) => {
        const current = activeResizeRef.current;
        if (!current || moveEvent.pointerId !== current.pointerId) return;
        current.pointerX = moveEvent.clientX;
        current.pointerY = moveEvent.clientY;
        current.dirty = true;
        if (resizeRafRef.current === null) {
          resizeRafRef.current = window.requestAnimationFrame(tickResize);
        }
      };

      const finish = (commit: boolean) => {
        const current = activeResizeRef.current;
        activeResizeRef.current = null;
        cleanup();
        if (!current) return;

        if (commit) {
          if (current.dirty) {
            current.dirty = false;
            paintResizeFrame(current);
          }
          const nextSize: TopicCardSize = { colSpan: current.snapColSpan, rowSpan: current.snapRowSpan };
          const wasPinned = Boolean(gridPrefsRef.current.pinned[current.id]);
          const nextPin =
            wasPinned && current.snapCol !== current.originCol
              ? { col: current.snapCol, row: current.originRow }
              : undefined;
          const changed =
            current.snapColSpan !== current.originColSpan ||
            current.snapRowSpan !== current.originRowSpan ||
            current.snapCol !== current.originCol;
          glideResizedTileTo(current.tileEl, current.lastTargetRect);
          setActiveInteraction(null);
          if (changed) {
            commitGridPrefs((prefs) => syncDisplacedPins(prefs, current.id, nextPin, nextSize));
          }
        } else {
          glideResizedTileTo(current.tileEl, gridLayoutRef.current.rects[current.id]);
          restoreCommittedSiblings(current.id, current.tileMap);
          setActiveInteraction(null);
        }
      };

      const handleUp = (upEvent: PointerEvent) => {
        const current = activeResizeRef.current;
        if (!current || upEvent.pointerId !== current.pointerId) return;
        finish(true);
      };
      const handleCancel = () => finish(false);
      const handleKey = (keyEvent: KeyboardEvent) => {
        if (keyEvent.key === "Escape") finish(false);
      };

      cancelInteractionRef.current = handleCancel;
      window.addEventListener("pointermove", handleMove, { passive: true });
      window.addEventListener("pointerup", handleUp);
      window.addEventListener("pointercancel", handleCancel);
      window.addEventListener("keydown", handleKey);
    },
    [
      commitGridPrefs,
      syncDisplacedPins,
      handleFamilyHover,
      markTileSettling,
      runLiveReflow,
      restoreCommittedSiblings,
      t,
    ],
  );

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

  const interacting = activeInteraction !== null;
  const draggingId = activeInteraction?.mode === "drag" ? activeInteraction.id : null;
  const resizingId = activeInteraction?.mode === "resize" ? activeInteraction.id : null;
  const backdropRows = interacting ? Math.max(gridLayout.rows + 2, 4) : 0;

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
                ref={handleGridRef}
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
                {/* Static architectural grid cell slots illuminated softly during drag or resize */}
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
                    {Array.from({ length: gridLayout.cols * backdropRows }, (_, cellIdx) => (
                      <span key={cellIdx} className="tc-grid-cell" />
                    ))}
                  </div>
                ) : null}

                {/* Discrete magnetic snap target preview positioned directly via DOM */}
                {interacting ? (
                  <div
                    ref={ghostRef}
                    aria-hidden="true"
                    className="tc-snap-ghost"
                    data-mode={activeInteraction.mode}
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

                  const parentId = topic.parent_topic_id ?? undefined;
                  const familyRootId = parentId ?? (visibleDeck.familyVisible.has(topic.id) ? topic.id : undefined);
                  const familyAccent = familyRootId ? topicFamilyAccent(familyRootId) : undefined;
                  const isPositionPinned = Boolean(gridPrefs.pinned[topic.id]);
                  const hasCustomSize = Boolean(gridPrefs.sizes[topic.id]);
                  const unfoldOrigin = unfoldOrigins[topic.id];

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
                      detailOpen={sheetTopic?.id === topic.id}
                      rect={rect}
                      canSpanWide={canSpanWide}
                      canResizeLeft={canResizeLeft}
                      canResizeRight={canResizeRight}
                      resizing={resizingId === topic.id}
                      dragging={draggingId === topic.id}
                      positionPinned={isPositionPinned}
                      hasCustomSize={hasCustomSize}
                      subtopicsExpanded={expandedParentSet.has(topic.id)}
                      parentId={parentId}
                      parentTitle={parentId ? parentTitleMap.get(parentId) : undefined}
                      familyRootId={familyRootId}
                      familyAccent={familyAccent}
                      unfoldDx={unfoldOrigin ? unfoldOrigin.x - rect.x : undefined}
                      unfoldDy={unfoldOrigin ? unfoldOrigin.y - rect.y : undefined}
                      unfoldDelay={unfoldOrigin ? Math.min(unfoldOrigin.seq, 5) * 45 : undefined}
                      onFamilyHover={handleFamilyHover}
                      onDragStart={startCardDrag}
                      onUnpinPosition={unpinCardPosition}
                      onToggleSubtopics={toggleSubtopics}
                      onLocateParent={spotlightTopic}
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
