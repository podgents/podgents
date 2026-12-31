import { type CSSProperties, type DragEvent } from "react";
import { ArrowUpRight, Lock, MoreHorizontal, Pin } from "lucide-react";

import { AgentAvatarStack } from "@/components/agents/AgentMark";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import { useSpotlight } from "@/hooks/useMotion";
import { cn } from "@/lib/cn";
import type { Topic, TopicStatus } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { projectColor } from "@/lib/projectColor";
import { previewText } from "@/lib/topicRail";
import { useFormat } from "@/lib/useFormat";
import { useUnread } from "@/providers/unread";

export interface PlazaMemberMeta {
  name: string;
  avatar?: string;
  color?: string;
}

export interface PlazaCardProps {
  topic: Topic;
  index: number;
  selected: boolean;
  manageable: boolean;
  dragging: boolean;
  landed: boolean;
  celebrate: boolean;
  currentUserId: string | null;
  projectLabel?: string;
  memberLookup: (userId: string) => PlazaMemberMeta | undefined;
  agentAvatarLookup?: (agentId: string) => string | undefined;
  onPeek: (topic: Topic) => void;
  onOpen: (topicId: string) => void;
  onStatusChange: (topic: Topic, next: TopicStatus) => void;
  onDragStart: (event: DragEvent<HTMLElement>, topic: Topic) => void;
  onDragEnd: () => void;
}

/**
 * Kanban topic card for the Topic Plaza board.
 * Supports pointer spotlight feedback, drag-and-drop status changes for managers,
 * and quick peek or direct navigation into the full topic conversation.
 */
export function PlazaCard({
  topic,
  index,
  selected,
  manageable,
  dragging,
  landed,
  celebrate,
  currentUserId,
  projectLabel,
  memberLookup,
  agentAvatarLookup,
  onPeek,
  onOpen,
  onStatusChange,
  onDragStart,
  onDragEnd,
}: PlazaCardProps) {
  const { t } = useI18n();
  const format = useFormat();
  const unread = useUnread().isUnread(topic.id, topic.watermark);
  const { spotlightStyle, onMouseMove, onMouseLeave } = useSpotlight();

  const runningSet = new Set(topic.running_agents ?? []);
  const isRunning = runningSet.size > 0;
  const agents = topic.participants
    .filter((item) => item.kind === "agent")
    .map((item) => {
      const isDirectModel = Boolean(item.is_direct_model || topic.direct_model?.agent_id === item.id);
      return {
        id: item.id,
        name: item.name ?? "",
        avatar: item.avatar || agentAvatarLookup?.(item.id),
        isDirectModel,
        directModelTool: isDirectModel ? topic.direct_model?.tool : undefined,
        running: runningSet.has(item.id),
      };
    })
    .sort((a, b) => Number(b.running) - Number(a.running));

  const users = topic.participants.filter((item) => item.kind === "user");
  const visibleUsers = users.slice(0, 3);
  const hiddenUserCount = Math.max(0, users.length - visibleUsers.length);
  const visibleAgents = agents.slice(0, 3);

  const last = topic.last_message;
  const excerpt = last ? previewText(last.excerpt) : "";
  const attachmentText = last && last.attachments > 0 ? t("topics.preview.attachments", { count: last.attachments }) : "";
  const preview = excerpt || attachmentText || (last?.body_format === "attachment_only" ? t("topics.preview.attachment") : "");
  const previewAuthor =
    last && last.kind !== "system"
      ? last.kind === "user" && last.author_id === currentUserId
        ? t("common.you")
        : last.author_name
      : "";

  const progress = topic.subtopic_progress;
  const subPercent = progress && progress.total > 0 ? Math.round((progress.done / progress.total) * 100) : 0;
  const hasTopRow = Boolean(projectLabel) || isRunning || Boolean(topic.pinned_at) || topic.visibility === "private" || unread;

  const cardStyle: CSSProperties = {
    ...spotlightStyle,
    ["--card-i" as string]: Math.min(index, 8),
  };

  return (
    <article
      className="plaza-card"
      style={cardStyle}
      tabIndex={0}
      draggable={manageable}
      data-selected={selected ? "true" : undefined}
      data-running={isRunning ? "true" : undefined}
      data-dragging={dragging ? "true" : undefined}
      data-landed={landed ? "true" : undefined}
      aria-label={topic.title}
      onMouseMove={onMouseMove}
      onMouseLeave={onMouseLeave}
      onDragStart={(event) => {
        if (!manageable) {
          event.preventDefault();
          return;
        }
        onDragStart(event, topic);
      }}
      onDragEnd={onDragEnd}
      onClick={() => onPeek(topic)}
      onKeyDown={(event) => {
        if (event.target !== event.currentTarget) return;
        if (event.key === "Enter" || event.key === " ") {
          event.preventDefault();
          onPeek(topic);
        }
      }}
    >
      {celebrate ? (
        <span className="plaza-burst" aria-hidden="true">
          <i />
          <i />
          <i />
          <i />
        </span>
      ) : null}

      <div
        className="plaza-card-actions"
        onClick={(event) => event.stopPropagation()}
      >
        {manageable ? (
          <TopicStatusMenu
            status={topic.status}
            align="end"
            onSelect={(next) => onStatusChange(topic, next)}
            trigger={({ open }) => (
              <button
                type="button"
                className={cn("plaza-act-btn", open && "bg-surface-3 text-ink")}
                aria-label={t("detail.status")}
                title={t("detail.status")}
              >
                <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            )}
          />
        ) : null}
        <a
          href={`#/topics/${topic.id}`}
          className="plaza-act-btn"
          aria-label={t("topics.plaza.openTopic")}
          title={t("topics.plaza.openTopic")}
          onClick={(event) => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return;
            event.preventDefault();
            onOpen(topic.id);
          }}
        >
          <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
        </a>
      </div>

      {hasTopRow ? (
        <div className="plaza-card-top">
          {projectLabel && topic.project_id ? (
            <EntityLink
              kind="project"
              id={topic.project_id}
              name={projectLabel}
              variant="plain"
              className="plaza-project-tag hover:border-brand-400/50 hover:text-ink"
            >
              <span
                className="plaza-project-dot"
                style={{ background: projectColor(topic.project_id) }}
                aria-hidden="true"
              />
              <span className="truncate">{projectLabel}</span>
            </EntityLink>
          ) : null}
          {isRunning ? (
            <span className="plaza-running-chip" aria-label={t("topics.filter.running")}>
              <span className="plaza-wave" aria-hidden="true">
                <i />
                <i />
                <i />
              </span>
            </span>
          ) : null}
          {topic.pinned_at ? (
            <Pin className="h-3 w-3 flex-none text-ink-4" aria-label={t("topics.group.pinned")} />
          ) : null}
          {topic.visibility === "private" ? (
            <Lock className="h-3 w-3 flex-none text-ink-4" aria-label={t("topic.visibility.private")} />
          ) : null}
          {unread ? (
            <span
              className="size-1.5 flex-none animate-pop rounded-full bg-brand-500"
              aria-label={t("topics.unread")}
            />
          ) : null}
        </div>
      ) : null}

      <h3 className="plaza-card-title">{topic.title}</h3>

      {preview ? (
        <p className="plaza-card-preview">
          {previewAuthor ? (
            <span className="plaza-card-preview-who">{t("topics.preview.author", { name: previewAuthor })}</span>
          ) : null}
          {excerpt || preview}
        </p>
      ) : null}

      {progress && progress.total > 0 ? (
        <div className="plaza-sub-bar">
          <div className="plaza-sub-track" aria-hidden="true">
            <div className="plaza-sub-fill" style={{ width: `${subPercent}%` }} />
          </div>
          <span className="plaza-sub-num">
            {progress.done}/{progress.total}
          </span>
        </div>
      ) : null}

      <div className="plaza-card-foot">
        <div className="plaza-avatars">
          {visibleUsers.length > 0 ? (
            <span className="plaza-users">
              {visibleUsers.map((user) => {
                const meta = memberLookup(user.id);
                const label = meta?.name || user.name || user.id.slice(0, 6);
                return (
                  <UserAvatar
                    key={user.id}
                    name={label}
                    avatar={meta?.avatar}
                    color={meta?.color}
                    size={20}
                  />
                );
              })}
              {hiddenUserCount > 0 ? (
                <span className="grid h-5 min-w-5 place-items-center rounded-full bg-surface-3 px-1 text-[10px] font-medium text-ink-3">
                  +{hiddenUserCount}
                </span>
              ) : null}
            </span>
          ) : null}
          {visibleAgents.length > 0 ? <AgentAvatarStack agents={visibleAgents} size={20} interactive /> : null}
        </div>

        {topic.pending_work > 0 ? (
          <Pill tone="warn" size="sm" className="h-[18px] px-1.5 text-[10.5px]">
            {topic.pending_work}
          </Pill>
        ) : null}

        <span className="plaza-card-time">{format.relative(topic.updated_at)}</span>
      </div>
    </article>
  );
}
