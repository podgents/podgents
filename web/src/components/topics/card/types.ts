import type { PointerEvent as ReactPointerEvent } from "react";

import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import type {
  Message,
  MessageAttachment,
  SubtopicSummary,
  Topic,
  TopicStatus,
} from "@/lib/conversation";
import type { Member } from "@/lib/identity";
import type { GridRect, TopicCardSize } from "@/lib/topicLayout";
import type { describeWorkItems } from "@/lib/workQueue";
import type { EventEnvelope } from "@contracts/event-envelope";

export type CardResizeEdge = "left" | "right" | "bottom" | "bottom-left" | "bottom-right";

export interface TopicCardProps {
  topic: Topic;
  index: number;
  config: ClientConfig;
  stream: { events: EventEnvelope[]; cursor: number; status: string; attempts: number; resetReason: string | null };
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines: Parameters<typeof describeWorkItems>[3];
  projectName: (id: string) => string | undefined;
  canManage: boolean;
  highlighted?: boolean;
  arrived?: boolean;
  detailOpen?: boolean;
  /** Render inside an existing Console WidgetShell without outer grid slot positioning or resize handles. */
  embedded?: boolean;
  /** Compact header/feed density for shorter embedded Console widgets (e.g. 2x2, 3x2). */
  compact?: boolean;
  /** Reserve right padding in the header for WidgetShell hover controls in console zones. */
  reserveWidgetChrome?: boolean | "compact" | "full";
  /** Optional fallback messages shown while live conversation hydration is pending. */
  fallbackMessages?: Message[];
  /** Optional accessible label overrides when hosted inside the Console desktop. */
  statusAriaLabel?: string;
  quickReplyAriaLabel?: string;
  sendAriaLabel?: string;
  /** Optional status mutation handler overriding the default versioned patch. */
  onStatusChange?: (status: TopicStatus) => Promise<void>;
  rect?: GridRect;
  canSpanWide?: boolean;
  canResizeLeft?: boolean;
  canResizeRight?: boolean;
  resizing?: boolean;
  dragging?: boolean;
  positionPinned?: boolean;
  hasCustomSize?: boolean;
  subtopicsExpanded?: boolean;
  parentId?: string;
  parentTitle?: string;
  familyRootId?: string;
  familyAccent?: string;
  unfoldDx?: number;
  unfoldDy?: number;
  unfoldDelay?: number;
  onFamilyHover?: (familyId: string | null) => void;
  onDragStart?: (event: ReactPointerEvent<HTMLElement>, topicId: string) => void;
  onUnpinPosition?: (topicId: string) => void;
  onToggleSubtopics?: (topicId: string, subtopics?: readonly SubtopicSummary[]) => void;
  onLocateParent?: (parentId: string) => void;
  onResizePreset?: (topicId: string, size: TopicCardSize) => void;
  onResizeStart?: (event: ReactPointerEvent<HTMLElement>, topicId: string, edge: CardResizeEdge) => void;
  onResetSize?: (topicId: string) => void;
  onSetPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  onSetArchived: (topic: Topic, archived: boolean) => Promise<void>;
  onOpenDetail: (topic: Topic) => void;
  onOpenFocus: (topicId: string) => void;
  onOpenSubtopic: (topicId: string) => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onOpenSubtopicDialog: (topic: Topic) => void;
  onPreviewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownloadAttachment: (attachment: MessageAttachment) => void;
  onTopicUpdated: () => void;
}
