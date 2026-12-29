import type { ClientConfig } from "@/lib/api";
import type { Agent, DirectModelConfig, ModelService, Project, WorkGroup } from "@/lib/catalog";
import type { MessageAttachment, SubtopicSummary, Topic } from "@/lib/conversation";
import type { ApiFailure } from "@/lib/errors";
import type { Member } from "@/lib/identity";
import type { GridRect, TopicCardColSpan, TopicCardRowSpan, TopicLayoutMode } from "@/lib/topicLayout";
import type { describeWorkItems } from "@/lib/workQueue";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { TopicFilters } from "@/components/topics/TopicFilterMenu";
import type { CardResizeEdge } from "@/components/topics/TopicCard";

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
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  directModels?: DirectModelConfig | null;
  directModelsLoading?: boolean;
  modelService?: ModelService | null;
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
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  sizeScope: string;
  /** Suppress CSS entrance animations when mounted via the View Transition API. */
  skipEntrance?: boolean;
}

export const DRAG_ACTIVATION_PX = 5;
export const AUTO_SCROLL_EDGE_PX = 76;
export const AUTO_SCROLL_SPEED_PX = 18;

export interface ActiveDragState {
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

export interface ActiveResizeState {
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

export interface ActiveInteractionSession {
  mode: "drag" | "resize";
  id: string;
}

export interface PendingCardUpdate {
  id: string;
  title: string;
}

export interface CardDeckEntry {
  topic: Topic;
  clusterParentId?: string;
}

export function escapeAttrValue(value: string): string {
  return typeof CSS !== "undefined" && typeof CSS.escape === "function"
    ? CSS.escape(value)
    : value.replace(/["\\]/g, "\\$&");
}

export function collectTileElements(gridEl: HTMLElement | null): Map<string, HTMLElement> {
  const map = new Map<string, HTMLElement>();
  if (!gridEl) return map;
  gridEl.querySelectorAll<HTMLElement>("[data-topic-tile]").forEach((el) => {
    const id = el.dataset.topicTile;
    if (id) map.set(id, el);
  });
  return map;
}

/** Synthesizes an immediate renderable subtopic card from a parent's summary while full list data loads. */
export function synthesizeSubtopic(parent: Topic, summary: SubtopicSummary): Topic {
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
export function cardEdgeResizeCapabilities(
  rect: Pick<GridRect, "col" | "colSpan">,
  cols: number,
  canSpanWide: boolean,
): { canResizeLeft: boolean; canResizeRight: boolean } {
  return {
    canResizeLeft: canSpanWide && (rect.col > 0 || rect.colSpan === 2),
    canResizeRight: canSpanWide && (rect.col + rect.colSpan < cols || rect.colSpan === 2),
  };
}
