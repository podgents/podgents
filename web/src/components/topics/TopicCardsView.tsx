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
import type { MessageAttachment, Topic } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import {
  CARD_GRID_GAP,
  CARD_MIN_COL_WIDTH,
  clampCardSize,
  defaultCardSize,
  filterAndSortCardTopics,
  packTopicMasonry,
  readCardSizes,
  resolveResizeHeightSnap,
  resolveResizeWidthSnap,
  writeCardSizes,
  type ResizeSiblingRect,
  type TopicCardSize,
  type TopicCardSpan,
  type TopicLayoutMode,
} from "@/lib/topicLayout";
import type { describeWorkItems } from "@/lib/workQueue";
import { useUnread } from "@/providers/unread";
import type { EventEnvelope } from "@contracts/event-envelope";

interface ActiveResize {
  id: string;
  edge: CardResizeEdge;
  startX: number;
  startY: number;
  originX: number;
  originY: number;
  originWidth: number;
  originHeight: number;
  originSpan: TopicCardSpan;
  canResizeLeft: boolean;
  canResizeRight: boolean;
  siblings: ResizeSiblingRect[];
  liveX: number;
  liveY: number;
  liveWidth: number;
  liveHeight: number;
  ghostX: number;
  ghostWidth: number;
  snapSize: TopicCardSize;
  snappedHeight: boolean;
  snappedWidth: boolean;
  guideY: number | null;
  guideMinX: number;
  guideMaxX: number;
  alignedIds: string[];
  guideX: number | null;
}

interface PendingCardUpdate {
  id: string;
  title: string;
}

/** Derive whether a masonry card can resize leftward or rightward within the current grid. */
function cardEdgeResizeCapabilities(
  rect: { x: number; colSpan: TopicCardSpan },
  colWidth: number,
  cols: number,
  canSpanWide: boolean,
): { canResizeLeft: boolean; canResizeRight: boolean } {
  const stride = colWidth + CARD_GRID_GAP;
  const colIndex = stride > 0 ? Math.round(rect.x / stride) : 0;
  return {
    canResizeLeft: canSpanWide && (colIndex > 0 || rect.colSpan === 2),
    canResizeRight: canSpanWide && (colIndex + rect.colSpan < cols || rect.colSpan === 2),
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
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null; retry: () => void };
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
 * Tiled adaptive masonry wall for the Topic Page.
 * Every topic renders as a self-contained, resizable card that reflows smoothly like a waterfall.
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
  const [customSizes, setCustomSizes] = useState<Record<string, TopicCardSize>>(() => readCardSizes(sizeScope));
  const [resizingId, setResizingId] = useState<string | null>(null);
  const activeResizeRef = useRef<ActiveResize | null>(null);
  const rafIdRef = useRef<number | null>(null);
  const ghostRef = useRef<HTMLDivElement | null>(null);
  const hGuideRef = useRef<HTMLDivElement | null>(null);
  const vGuideRef = useRef<HTMLDivElement | null>(null);
  const hudRef = useRef<HTMLDivElement | null>(null);
  const alignedElsRef = useRef<HTMLElement[]>([]);
  const lastHudTextRef = useRef<string>("");
  const [pendingUpdates, setPendingUpdates] = useState<PendingCardUpdate[]>([]);
  const [arrivedTopicId, setArrivedTopicId] = useState<string | null>(null);
  const arrivedTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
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

  // Shared slide-over conversation sheet & subtopic dialog state.
  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [sheetTopic, setSheetTopic] = useState<{ id: string; detailOpen: boolean } | null>(null);
  const seenSnapshotRef = useRef<Map<string, { watermark: number; lastSeq: number }> | null>(null);
  const lastFilterSigRef = useRef("");
  const lastScrolledHighlightRef = useRef<string | null>(null);

  useEffect(() => {
    setCustomSizes(readCardSizes(sizeScope));
  }, [sizeScope]);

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

  const visibleTopics = useMemo(
    () => filterAndSortCardTopics(topics, filters, query, currentUserId, projectName),
    [topics, filters, query, currentUserId, projectName],
  );

  const projectOptions = useMemo(() => topicProjectOptions(topics, projectName), [topics, projectName]);
  const activeFilterCount = countTopicFilters(filters);
  const runningTopicCount = useMemo(
    () => topics.filter((item) => !item.archived_at && (item.running_agents?.length ?? 0) > 0).length,
    [topics],
  );

  const masonryItems = useMemo(
    () =>
      visibleTopics.map((topic) => {
        const size = customSizes[topic.id] ?? defaultCardSize(topic);
        return {
          id: topic.id,
          colSpan: size.colSpan,
          height: size.height,
        };
      }),
    [visibleTopics, customSizes],
  );

  const masonry = useMemo(
    () => packTopicMasonry(masonryItems, canvasWidth, CARD_GRID_GAP, CARD_MIN_COL_WIDTH),
    [masonryItems, canvasWidth],
  );
  const visualIndexById = useMemo(() => {
    const indexes = new Map<string, number>();
    visibleTopics.forEach((topic, index) => indexes.set(topic.id, index));
    return indexes;
  }, [visibleTopics]);
  /**
   * Keep DOM order stable while activity reorders the masonry: cards are absolutely
   * positioned, so rendering them by creation sequence moves them visually without
   * re-parenting their message streams, which would reset each stream's scroll.
   */
  const renderedTopics = useMemo(
    () =>
      [...visibleTopics].sort((left, right) => {
        const createdAt = left.created_at.localeCompare(right.created_at);
        return createdAt !== 0 ? createdAt : left.id.localeCompare(right.id);
      }),
    [visibleTopics],
  );
  const canSpanWide = masonry.cols >= 2;
  const filterSig = useMemo(() => JSON.stringify({ filters, query }), [filters, query]);

  // Scroll a newly highlighted topic card into view only when the target id changes,
  // never on subsequent masonry reflows caused by live updates or card resizing.
  useEffect(() => {
    if (!highlightedTopicId) {
      lastScrolledHighlightRef.current = null;
      return;
    }
    if (!masonry.rects[highlightedTopicId] || lastScrolledHighlightRef.current === highlightedTopicId) return;
    lastScrolledHighlightRef.current = highlightedTopicId;
    const tile = gridNode?.querySelector<HTMLElement>(`[data-topic-tile="${highlightedTopicId}"]`);
    tile?.scrollIntoView?.({ behavior: "smooth", block: "nearest" });
  }, [highlightedTopicId, masonry.rects, gridNode]);

  // Detect new topic activity while the user is scrolled down and show a floating top reminder
  // instead of jumping the viewport back to the top.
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
    for (const topic of visibleTopics) {
      const prev = prevSnapshot.get(topic.id);
      if (!prev) continue;
      const lastSeq = topic.last_message?.sequence ?? 0;
      const grew = topic.watermark > prev.watermark || lastSeq > prev.lastSeq;
      if (!grew) continue;
      if (topic.last_message?.author_id === currentUserId) continue;
      if (sheetTopic?.id === topic.id) continue;
      const rect = masonry.rects[topic.id];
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
  }, [topics, visibleTopics, loading, filterSig, currentUserId, sheetTopic?.id, masonry.rects]);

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
        const rect = masonry.rects[item.id];
        if (!rect) return true;
        return rect.y + rect.height <= scrollTop + 32 || (clientHeight > 0 && rect.y >= scrollTop + clientHeight - 32);
      });
      return remaining.length === current.length ? current : remaining;
    });
  }, [pendingUpdates.length, masonry.rects]);

  const openTopicSidebar = useCallback(
    (topicId: string, detailOpen: boolean) => {
      const target = topics.find((item) => item.id === topicId);
      if (target) markRead(target.id, target.watermark);
      setSheetTopic({ id: topicId, detailOpen });
      setPendingUpdates((current) => current.filter((item) => item.id !== topicId));
    },
    [topics, markRead],
  );

  const jumpToLatestUpdate = useCallback(() => {
    const lead = pendingUpdates[0];
    if (!lead) return;
    const scroller = scrollerRef.current;
    if (scroller) {
      const rect = masonry.rects[lead.id];
      const targetTop = rect ? Math.max(0, rect.y - 16) : 0;
      scroller.scrollTo?.({ top: targetTop, behavior: "smooth" });
      markRead(lead.id, topics.find((item) => item.id === lead.id)?.watermark ?? 0);
    }
    setArrivedTopicId(lead.id);
    if (arrivedTimerRef.current !== null) window.clearTimeout(arrivedTimerRef.current);
    arrivedTimerRef.current = window.setTimeout(() => {
      setArrivedTopicId((current) => (current === lead.id ? null : current));
    }, 1800);
    setPendingUpdates((current) => current.filter((item) => item.id !== lead.id));
  }, [pendingUpdates, masonry.rects, markRead, topics]);

  const updateCardSize = useCallback(
    (topicId: string, next: TopicCardSize) => {
      const clamped = clampCardSize(next);
      setCustomSizes((current) => {
        const updated = { ...current, [topicId]: clamped };
        writeCardSizes(sizeScope, updated);
        return updated;
      });
    },
    [sizeScope],
  );

  const resetCardSize = useCallback(
    (topicId: string) => {
      setCustomSizes((current) => {
        if (!(topicId in current)) return current;
        const { [topicId]: _removed, ...rest } = current;
        writeCardSizes(sizeScope, rest);
        return rest;
      });
    },
    [sizeScope],
  );

  const resetAllSizes = useCallback(() => {
    setCustomSizes({});
    writeCardSizes(sizeScope, {});
  }, [sizeScope]);

  const startResize = useCallback(
    (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => {
      if (event.button !== 0) return;
      const rect = masonry.rects[topicId];
      if (!rect) return;
      event.preventDefault();
      event.stopPropagation();
      const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(
        rect,
        masonry.colWidth,
        masonry.cols,
        canSpanWide,
      );
      const siblings: ResizeSiblingRect[] = [];
      for (const [id, itemRect] of Object.entries(masonry.rects)) {
        if (id === topicId) continue;
        siblings.push({
          id,
          x: itemRect.x,
          y: itemRect.y,
          width: itemRect.width,
          height: itemRect.height,
        });
      }
      document.body.classList.add("tc-resizing");
      document.body.dataset.resizeEdge = edge;
      activeResizeRef.current = {
        id: topicId,
        edge,
        startX: event.clientX,
        startY: event.clientY,
        originX: rect.x,
        originY: rect.y,
        originWidth: rect.width,
        originHeight: rect.height,
        originSpan: rect.colSpan,
        canResizeLeft,
        canResizeRight,
        siblings,
        liveX: rect.x,
        liveY: rect.y,
        liveWidth: rect.width,
        liveHeight: rect.height,
        ghostX: rect.x,
        ghostWidth: rect.width,
        snapSize: { colSpan: rect.colSpan, height: rect.height },
        snappedHeight: false,
        snappedWidth: false,
        guideY: null,
        guideMinX: 0,
        guideMaxX: 0,
        alignedIds: [],
        guideX: null,
      };
      lastHudTextRef.current = "";
      setResizingId(topicId);
    },
    [masonry.rects, masonry.colWidth, masonry.cols, canSpanWide],
  );

  // Direct DOM + rAF resize pipeline: avoids React re-renders and layout thrashing during pointermove.
  useLayoutEffect(() => {
    if (!resizingId) return;
    const colWidth = masonry.colWidth;
    const maxWidth = canSpanWide ? colWidth * 2 + CARD_GRID_GAP : colWidth;

    const clearAlignedHighlights = () => {
      for (const el of alignedElsRef.current) {
        delete el.dataset.snapAligned;
      }
      alignedElsRef.current = [];
    };

    const paintFrame = () => {
      rafIdRef.current = null;
      const current = activeResizeRef.current;
      if (!current || !gridNode) return;

      const tileEl = gridNode.querySelector<HTMLElement>(`[data-topic-tile="${current.id}"]`);
      if (tileEl) {
        tileEl.style.transform = `translate3d(${current.liveX}px, ${current.liveY}px, 0)`;
        tileEl.style.width = `${current.liveWidth}px`;
        tileEl.style.height = `${current.liveHeight}px`;
        if (current.snappedHeight || current.snappedWidth) {
          tileEl.dataset.snap = "true";
        } else {
          delete tileEl.dataset.snap;
        }
      }

      const ghostEl = ghostRef.current;
      if (ghostEl) {
        ghostEl.style.transform = `translate3d(${current.ghostX}px, ${current.originY}px, 0)`;
        ghostEl.style.width = `${current.ghostWidth}px`;
        ghostEl.style.height = `${current.snapSize.height}px`;
      }

      const hGuideEl = hGuideRef.current;
      clearAlignedHighlights();
      if (hGuideEl) {
        if (current.guideY !== null) {
          hGuideEl.style.transform = `translate3d(${current.guideMinX}px, ${current.guideY}px, 0)`;
          hGuideEl.style.width = `${Math.max(0, current.guideMaxX - current.guideMinX)}px`;
          hGuideEl.dataset.visible = "true";
          const nextAligned: HTMLElement[] = [];
          for (const id of current.alignedIds) {
            const el = gridNode.querySelector<HTMLElement>(`[data-topic-tile="${id}"]`);
            if (el) {
              el.dataset.snapAligned = "true";
              nextAligned.push(el);
            }
          }
          alignedElsRef.current = nextAligned;
        } else {
          delete hGuideEl.dataset.visible;
        }
      }

      const vGuideEl = vGuideRef.current;
      if (vGuideEl) {
        if (current.guideX !== null) {
          vGuideEl.style.transform = `translate3d(${current.guideX}px, ${current.originY}px, 0)`;
          vGuideEl.style.height = `${current.liveHeight}px`;
          vGuideEl.dataset.visible = "true";
        } else {
          delete vGuideEl.dataset.visible;
        }
      }

      const hudEl = hudRef.current;
      if (hudEl) {
        const hudX = current.liveX + current.liveWidth / 2;
        const hudY = current.liveY + current.liveHeight - 10;
        hudEl.style.transform = `translate3d(${hudX}px, ${hudY}px, 0) translate(-50%, -100%)`;
        const nextText = `${t("topics.cards.cols", { cols: current.snapSize.colSpan })} · ${current.snapSize.height}px`;
        if (nextText !== lastHudTextRef.current) {
          hudEl.textContent = nextText;
          lastHudTextRef.current = nextText;
        }
        if (current.snappedHeight || current.snappedWidth) {
          hudEl.dataset.snapped = "true";
        } else {
          delete hudEl.dataset.snapped;
        }
      }
    };

    // Paint initial ghost & HUD frame right after pointerdown mounts them.
    paintFrame();

    const handleMove = (event: PointerEvent) => {
      const current = activeResizeRef.current;
      if (!current) return;
      const bypass = event.altKey;
      const resizesWidth = current.edge !== "bottom";
      const resizesHeight = current.edge !== "left" && current.edge !== "right";
      const fromLeft = current.edge === "left" || current.edge === "bottom-left";

      let nextWidth = current.originWidth;
      let nextX = current.originX;
      let nextSpan: TopicCardSpan = current.originSpan;
      let snappedWidth = false;
      let guideX: number | null = null;
      let ghostWidth = current.originWidth;
      let ghostX = current.originX;

      if (resizesWidth) {
        if (fromLeft) {
          const rightAnchor = current.originX + current.originWidth;
          const minLeft = current.canResizeLeft ? Math.max(0, rightAnchor - maxWidth) : current.originX;
          const maxLeftWidth = rightAnchor - minLeft;
          const rawWidth = current.originWidth + (current.startX - event.clientX);
          const widthSnap = resolveResizeWidthSnap(
            rawWidth,
            colWidth,
            CARD_GRID_GAP,
            maxLeftWidth,
            current.canResizeLeft && canSpanWide,
            current.snapSize.colSpan,
            bypass,
          );
          nextWidth = widthSnap.width;
          nextX = rightAnchor - nextWidth;
          nextSpan = widthSnap.colSpan;
          snappedWidth = widthSnap.snapped;
          ghostWidth = nextSpan * colWidth + (nextSpan - 1) * CARD_GRID_GAP;
          ghostX = Math.max(0, rightAnchor - ghostWidth);
          if (snappedWidth) guideX = nextX;
        } else {
          const maxRightWidth = current.canResizeRight ? maxWidth : current.originWidth;
          const rawWidth = current.originWidth + (event.clientX - current.startX);
          const widthSnap = resolveResizeWidthSnap(
            rawWidth,
            colWidth,
            CARD_GRID_GAP,
            maxRightWidth,
            current.canResizeRight && canSpanWide,
            current.snapSize.colSpan,
            bypass,
          );
          nextWidth = widthSnap.width;
          nextX = current.originX;
          nextSpan = widthSnap.colSpan;
          snappedWidth = widthSnap.snapped;
          ghostWidth = nextSpan * colWidth + (nextSpan - 1) * CARD_GRID_GAP;
          ghostX = current.originX;
          if (snappedWidth) guideX = nextX + nextWidth;
        }
      }

      let nextHeight = current.originHeight;
      let snappedHeight = false;
      let guideY: number | null = null;
      let guideMinX = 0;
      let guideMaxX = 0;
      let alignedIds: string[] = [];

      if (resizesHeight) {
        const rawHeight = current.originHeight + (event.clientY - current.startY);
        const heightSnap = resolveResizeHeightSnap(
          rawHeight,
          current.originX,
          current.originY,
          nextX,
          nextWidth,
          current.siblings,
          bypass,
        );
        nextHeight = heightSnap.height;
        snappedHeight = heightSnap.snapped;
        guideY = heightSnap.guideY;
        guideMinX = heightSnap.guideMinX;
        guideMaxX = heightSnap.guideMaxX;
        alignedIds = heightSnap.alignedIds;
      }

      current.liveX = nextX;
      current.liveY = current.originY;
      current.liveWidth = nextWidth;
      current.liveHeight = nextHeight;
      current.ghostX = ghostX;
      current.ghostWidth = ghostWidth;
      current.snapSize = { colSpan: nextSpan, height: Math.round(nextHeight) };
      current.snappedHeight = snappedHeight;
      current.snappedWidth = snappedWidth;
      current.guideY = guideY;
      current.guideMinX = guideMinX;
      current.guideMaxX = guideMaxX;
      current.alignedIds = alignedIds;
      current.guideX = guideX;

      if (rafIdRef.current === null) {
        rafIdRef.current = window.requestAnimationFrame(paintFrame);
      }
    };

    const handleUp = () => {
      if (rafIdRef.current !== null) {
        window.cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = null;
      }
      clearAlignedHighlights();
      document.body.classList.remove("tc-resizing");
      delete document.body.dataset.resizeEdge;
      const current = activeResizeRef.current;
      activeResizeRef.current = null;
      if (current && gridNode) {
        const tileEl = gridNode.querySelector<HTMLElement>(`[data-topic-tile="${current.id}"]`);
        if (tileEl) delete tileEl.dataset.snap;
      }
      setResizingId(null);
      if (current) {
        updateCardSize(current.id, current.snapSize);
      }
    };

    window.addEventListener("pointermove", handleMove, { passive: true });
    window.addEventListener("pointerup", handleUp);
    window.addEventListener("pointercancel", handleUp);
    return () => {
      if (rafIdRef.current !== null) {
        window.cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = null;
      }
      clearAlignedHighlights();
      document.body.classList.remove("tc-resizing");
      delete document.body.dataset.resizeEdge;
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
      window.removeEventListener("pointercancel", handleUp);
    };
  }, [resizingId, gridNode, masonry.colWidth, canSpanWide, updateCardSize, t]);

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

  const hasCustomSizes = Object.keys(customSizes).length > 0;
  const openDetailCard = useCallback((item: Topic) => openTopicSidebar(item.id, true), [openTopicSidebar]);
  const openFocusCard = useCallback((id: string) => openTopicSidebar(id, false), [openTopicSidebar]);
  const openSubtopicCard = useCallback((subId: string) => openTopicSidebar(subId, false), [openTopicSidebar]);
  const handleCardTopicUpdated = useCallback(() => {
    void onReload();
  }, [onReload]);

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

          {hasCustomSizes ? (
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("topics.cards.resetSizes")}
              title={t("topics.cards.resetSizes")}
              onClick={resetAllSizes}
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
          ) : visibleTopics.length === 0 ? (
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
                className="cards-masonry"
                style={{ height: `${masonry.totalHeight}px` }}
              >
                {resizingId ? (
                  <>
                    <div ref={ghostRef} className="tc-resize-ghost" aria-hidden="true" />
                    <div ref={hGuideRef} className="tc-snap-guide-h" aria-hidden="true" />
                    <div ref={vGuideRef} className="tc-snap-guide-v" aria-hidden="true" />
                    <div ref={hudRef} className="tc-resize-hud" aria-hidden="true" />
                  </>
                ) : null}

                {renderedTopics.map((topic) => {
                  const rect = masonry.rects[topic.id];
                  if (!rect) return null;
                  const index = visualIndexById.get(topic.id) ?? 0;
                  const { canResizeLeft, canResizeRight } = cardEdgeResizeCapabilities(
                    rect,
                    masonry.colWidth,
                    masonry.cols,
                    canSpanWide,
                  );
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
                      onResizePreset={updateCardSize}
                      onResizeStart={startResize}
                      onResetSize={resetCardSize}
                      onSetPinned={onSetPinned}
                      onSetArchived={onSetArchived}
                      onOpenDetail={openDetailCard}
                      onOpenFocus={openFocusCard}
                      onOpenSubtopic={openSubtopicCard}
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

      {/* Modals & slide-over conversation sheet triggered directly from cards */}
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
            setSubtopicTarget(null);
            void onReload();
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
              {topics.find((item) => item.id === sheetTopic?.id)?.title ?? t("chat.detail")}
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
              onTopicMutated={() => void onReload()}
            />
          ) : null}
        </SheetContent>
      </Sheet>
    </div>
  );
}
