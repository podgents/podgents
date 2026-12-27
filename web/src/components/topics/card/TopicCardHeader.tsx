import { memo, type PointerEvent as ReactPointerEvent } from "react";
import {
  Anchor,
  CornerDownRight,
  GripVertical,
  Lock,
  Maximize2,
  PanelRight,
  Pin,
  PinOff,
} from "lucide-react";

import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import type { Directory } from "@/components/topics/directory";
import { cn } from "@/lib/cn";
import type { SubtopicSummary, Topic, TopicStatus } from "@/lib/conversation";

type TopicParticipant = Topic["participants"][number];
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";
import type { PresenceEntry } from "@/lib/presence";
import type { TopicCardSize } from "@/lib/topicLayout";
import { TopicCardMenu } from "./TopicCardMenu";
import { TopicCardPresenceRow } from "./TopicCardPresenceRow";

export interface TopicCardHeaderProps {
  topic: Topic;
  embedded: boolean;
  canManage: boolean;
  isSubtopicCard: boolean;
  pinned: boolean;
  archived: boolean;
  unread: boolean;
  detailOpen: boolean;
  positionPinned: boolean;
  hasCustomSize: boolean;
  canSpanWide: boolean;
  currentSize: TopicCardSize | null;
  reserveWidgetChrome: boolean | "compact" | "full";
  statusAriaLabel?: string;
  parentId?: string;
  parentTitle?: string;
  draggable: boolean;
  renaming: boolean;
  titleDraft: string;
  busyAction: boolean;
  directory: Directory;
  presence: Map<string, PresenceEntry>;
  userParticipants: TopicParticipant[];
  agentParticipants: TopicParticipant[];
  visibleAgents: TopicParticipant[];
  foldedAgentCount: number;
  liveAgentId?: string;
  latestRunByAgent: Map<string, string>;
  hasCancelAll: boolean;
  cancellingAll: boolean;
  projectLabel?: string;
  progress?: { done: number; total: number };
  subtopics: readonly SubtopicSummary[];
  onPointerDown: (event: ReactPointerEvent<HTMLElement>) => void;
  onAcknowledge: () => void;
  onTitleDraftChange: (value: string) => void;
  onStartRename: () => void;
  onCancelRename: () => void;
  onCommitTitle: () => void;
  onChangeStatus: (status: TopicStatus) => void;
  onLocateParent?: (parentId: string) => void;
  onUnpinPosition?: (topicId: string) => void;
  onResizePreset?: (topicId: string, size: TopicCardSize) => void;
  onResetSize?: (topicId: string) => void;
  onTogglePinned: () => void;
  onToggleArchive: () => void;
  onOpenFocus: (topicId: string) => void;
  onOpenDetail: (topic: Topic) => void;
  onOpenSubtopicDialog: (topic: Topic) => void;
  onCancelAll: () => void;
  onOpenRun: (topicId: string, runId: string) => void;
  onOpenSubtopic: (topicId: string) => void;
  onMentionAgent: (agentName: string) => void;
}

/** Unified card header: drag grip, lineage/status trigger, inline rename, actions, and presence row. */
export const TopicCardHeader = memo(function TopicCardHeader({
  topic,
  embedded,
  canManage,
  isSubtopicCard,
  pinned,
  archived,
  unread,
  detailOpen,
  positionPinned,
  hasCustomSize,
  canSpanWide,
  currentSize,
  reserveWidgetChrome,
  statusAriaLabel,
  parentId,
  parentTitle,
  draggable,
  renaming,
  titleDraft,
  busyAction,
  directory,
  presence,
  userParticipants,
  agentParticipants,
  visibleAgents,
  foldedAgentCount,
  liveAgentId,
  latestRunByAgent,
  hasCancelAll,
  cancellingAll,
  projectLabel,
  progress,
  subtopics,
  onPointerDown,
  onAcknowledge,
  onTitleDraftChange,
  onStartRename,
  onCancelRename,
  onCommitTitle,
  onChangeStatus,
  onLocateParent,
  onUnpinPosition,
  onResizePreset,
  onResetSize,
  onTogglePinned,
  onToggleArchive,
  onOpenFocus,
  onOpenDetail,
  onOpenSubtopicDialog,
  onCancelAll,
  onOpenRun,
  onOpenSubtopic,
  onMentionAgent,
}: TopicCardHeaderProps) {
  const { t } = useI18n();

  return (
    <header className={cn("tc-head", draggable && "is-draggable")} onPointerDown={onPointerDown}>
      <div
        className={cn(
          "tc-head-top",
          (reserveWidgetChrome === true || reserveWidgetChrome === "full") && "pr-14",
          reserveWidgetChrome === "compact" && "pr-8",
        )}
      >
        <div className="tc-head-main">
          {draggable ? (
            <span className="tc-drag-grip" title={t("topics.cards.dragCard")} aria-hidden="true">
              <GripVertical className="h-3.5 w-3.5" />
            </span>
          ) : null}

          {!embedded && parentId && onLocateParent ? (
            <button
              type="button"
              className="tc-parent-dot"
              title={parentTitle ? t("topics.cards.locateParent", { title: parentTitle }) : undefined}
              aria-label={parentTitle ? t("topics.cards.locateParent", { title: parentTitle }) : t("detail.subtopics")}
              onClick={() => onLocateParent(parentId)}
            >
              <CornerDownRight className="h-3 w-3" aria-hidden="true" />
            </button>
          ) : null}

          <TopicStatusMenu
            status={topic.status}
            onSelect={onChangeStatus}
            trigger={({ open }) => (
              <button
                type="button"
                disabled={!canManage}
                title={t(`topic.status.${topic.status}`)}
                aria-label={statusAriaLabel ?? `${t("detail.status")} ${t(`topic.status.${topic.status}`)}`}
                aria-expanded={open}
                className={cn("tc-status-btn", open && "is-open")}
              >
                <TopicStatusIcon status={topic.status} />
              </button>
            )}
          />

          {renaming ? (
            <input
              className="tc-title-input"
              value={titleDraft}
              autoFocus
              aria-label={t("topic.rename")}
              onChange={(event) => onTitleDraftChange(event.target.value)}
              onKeyDown={(event) => {
                if (isImeComposing(event)) return;
                if (event.key === "Enter") {
                  event.preventDefault();
                  onCommitTitle();
                }
                if (event.key === "Escape") {
                  event.preventDefault();
                  onCancelRename();
                }
              }}
              onBlur={onCommitTitle}
            />
          ) : (
            <h3 className="tc-title" title={topic.title}>
              <button
                type="button"
                className="tc-title-btn"
                onClick={() => {
                  onAcknowledge();
                  onOpenFocus(topic.id);
                }}
              >
                {topic.title}
              </button>
            </h3>
          )}

          {topic.visibility === "private" ? (
            <Lock className="h-3 w-3 flex-none text-ink-4" aria-label={t("topic.visibility.private")} />
          ) : null}
          {unread ? <span className="tc-unread-dot" aria-label={t("topics.unread")} /> : null}
        </div>

        <div className="tc-head-actions">
          {!embedded && positionPinned && onUnpinPosition ? (
            <button
              type="button"
              className="tc-icon-btn is-anchored"
              title={t("topics.cards.pinnedPosition")}
              aria-label={t("topics.cards.pinnedPosition")}
              aria-pressed={true}
              onClick={() => onUnpinPosition(topic.id)}
            >
              <Anchor className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          ) : null}

          {!embedded && canManage && !isSubtopicCard ? (
            <button
              type="button"
              className={cn("tc-icon-btn tc-hover-act group/pin", pinned && "is-pinned")}
              disabled={busyAction}
              title={t(pinned ? "topics.unpin" : "topics.pin")}
              aria-label={t(pinned ? "topics.unpin" : "topics.pin")}
              aria-pressed={pinned}
              onClick={onTogglePinned}
            >
              {pinned ? (
                <>
                  <Pin className="h-3.5 w-3.5 group-hover/pin:hidden" aria-hidden="true" />
                  <PinOff className="hidden h-3.5 w-3.5 group-hover/pin:block" aria-hidden="true" />
                </>
              ) : (
                <Pin className="h-3.5 w-3.5" aria-hidden="true" />
              )}
            </button>
          ) : null}

          <button
            type="button"
            className="tc-icon-btn tc-hover-act"
            title={t("topics.cards.focusSplit")}
            aria-label={t("topics.cards.focusSplit")}
            onClick={() => onOpenFocus(topic.id)}
          >
            <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
          </button>

          <button
            type="button"
            className={cn("tc-icon-btn", detailOpen && "is-active")}
            title={t("chat.detail")}
            aria-label={t("chat.detail")}
            aria-expanded={detailOpen}
            onClick={() => {
              onAcknowledge();
              onOpenDetail(topic);
            }}
          >
            <PanelRight className="h-3.5 w-3.5" aria-hidden="true" />
          </button>

          <TopicCardMenu
            topic={topic}
            embedded={embedded}
            canManage={canManage}
            pinned={pinned}
            archived={archived}
            positionPinned={positionPinned}
            hasCustomSize={hasCustomSize}
            canSpanWide={canSpanWide}
            currentSize={currentSize}
            onResizePreset={onResizePreset}
            onResetSize={onResetSize}
            onUnpinPosition={onUnpinPosition}
            onTogglePinned={onTogglePinned}
            onStartRename={onStartRename}
            onOpenSubtopicDialog={onOpenSubtopicDialog}
            onToggleArchive={onToggleArchive}
          />
        </div>
      </div>

      <TopicCardPresenceRow
        topic={topic}
        embedded={embedded}
        directory={directory}
        presence={presence}
        userParticipants={userParticipants}
        agentParticipants={agentParticipants}
        visibleAgents={visibleAgents}
        foldedAgentCount={foldedAgentCount}
        liveAgentId={liveAgentId}
        latestRunByAgent={latestRunByAgent}
        hasCancelAll={hasCancelAll}
        cancellingAll={cancellingAll}
        projectLabel={projectLabel}
        progress={progress}
        subtopics={subtopics}
        onCancelAll={onCancelAll}
        onOpenRun={onOpenRun}
        onOpenSubtopic={onOpenSubtopic}
        onMentionAgent={onMentionAgent}
      />
    </header>
  );
});
