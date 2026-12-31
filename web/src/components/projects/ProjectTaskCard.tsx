import { memo } from "react";
import {
  AlertOctagon,
  Circle,
  CircleCheck,
  CircleDashed,
  CircleDot,
  CircleX,
  Eye,
  GitPullRequest,
  Lock,
  MessageSquare,
  Play,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import type { ProjectTask, ProjectTaskPriority, ProjectTaskStatus } from "@/lib/projects";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

/** Visual icon matching each project task status. */
export function TaskStatusIcon({ status, className }: { status: ProjectTaskStatus; className?: string }) {
  const { t } = useI18n();
  const label = t(`projects.tasks.status.${status}`);
  const Icon =
    status === "done"
      ? CircleCheck
      : status === "in_progress"
        ? CircleDot
        : status === "in_review"
          ? Eye
          : status === "blocked"
            ? AlertOctagon
            : status === "cancelled"
              ? CircleX
              : status === "todo"
                ? Circle
                : CircleDashed;
  const tone =
    status === "done"
      ? "text-ok"
      : status === "in_progress"
        ? "text-terra"
        : status === "in_review"
          ? "text-amber"
          : status === "blocked"
            ? "text-err"
            : "text-ink-4";

  return (
    <span title={label} className={cn("inline-flex flex-none items-center", tone, className)}>
      <Icon className="h-3.5 w-3.5" aria-hidden="true" />
      <span className="sr-only">{label}</span>
    </span>
  );
}

/** Compact priority dot indicating urgency without noisy label chrome. */
export function TaskPriorityDot({ priority }: { priority: ProjectTaskPriority }) {
  const { t } = useI18n();
  const label = t(`projects.tasks.priority.${priority}`);
  const tone =
    priority === "urgent"
      ? "bg-err"
      : priority === "high"
        ? "bg-amber"
        : priority === "medium"
          ? "bg-brand-solid"
          : "bg-ink-4/50";
  return <span title={label} aria-label={label} className={cn("inline-block size-2 flex-none rounded-full", tone)} />;
}

export interface ProjectTaskCardProps {
  task: ProjectTask;
  canManage: boolean;
  dispatching?: boolean;
  onSelect: (task: ProjectTask) => void;
  onDispatch?: (task: ProjectTask) => void;
  onOpenTopic?: (topicId: string) => void;
  onDragStart?: (task: ProjectTask) => void;
}

/** Compact draggable Kanban task card carrying only high-signal status, key, assignee, and execution controls. */
export const ProjectTaskCard = memo(function ProjectTaskCard({
  task,
  canManage,
  dispatching = false,
  onSelect,
  onDispatch,
  onOpenTopic,
  onDragStart,
}: ProjectTaskCardProps) {
  const { t } = useI18n();
  const isRunning = (task.running_agents?.length ?? 0) > 0;
  const canDispatch =
    canManage &&
    Boolean(onDispatch) &&
    task.assignee?.kind === "agent" &&
    task.status !== "done" &&
    task.status !== "cancelled" &&
    (task.status === "todo" || task.status === "blocked") &&
    task.blocked_by_count === 0;

  return (
    <div
      draggable={canManage}
      onDragStart={(e) => {
        e.dataTransfer.setData("text/plain", task.id);
        e.dataTransfer.effectAllowed = "move";
        onDragStart?.(task);
      }}
      onClick={() => onSelect(task)}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          onSelect(task);
        }
      }}
      className={cn(
        "group relative flex min-w-0 cursor-pointer flex-col gap-2 rounded-xl border bg-surface p-2.5 text-left transition-[border-color,box-shadow,background-color] duration-150",
        "focus-visible:outline-none focus-visible:shadow-ring",
        isRunning
          ? "border-terra/50 shadow-xs"
          : task.status === "blocked"
            ? "border-err-line/70 hover:border-err"
            : "border-line-soft hover:border-sage-300 hover:shadow-xs",
      )}
    >
      <div className="flex min-w-0 items-center gap-1.5">
        <TaskPriorityDot priority={task.priority} />
        <span className="shrink-0 font-mono text-micro font-medium text-ink-3">{task.key}</span>
        {isRunning ? (
          <span
            title={t("projects.tasks.running")}
            className="inline-flex items-center gap-1 rounded-pill bg-terra/12 px-1.5 py-0.5 text-[10px] font-medium text-terra"
          >
            <span className="size-1.5 animate-pulse rounded-full bg-terra" aria-hidden="true" />
            {t("projects.tasks.running")}
          </span>
        ) : null}
        {task.blocked_by_count > 0 ? (
          <span
            title={t("projects.tasks.waitingDeps", { count: task.blocked_by_count })}
            className="ml-auto inline-flex items-center gap-0.5 rounded-pill bg-surface-2 px-1.5 py-0.5 font-mono text-[10px] text-ink-4"
          >
            <Lock className="h-2.5 w-2.5" aria-hidden="true" />
            {task.blocked_by_count}
          </span>
        ) : task.pr_url ? (
          <a
            href={task.pr_url}
            target="_blank"
            rel="noreferrer noopener"
            aria-label={t("projects.tasks.field.prUrl")}
            title={task.pr_url}
            onClick={(e) => e.stopPropagation()}
            className="ml-auto inline-flex items-center rounded p-0.5 text-ink-4 hover:text-brand"
          >
            <GitPullRequest className="h-3.5 w-3.5" aria-hidden="true" />
          </a>
        ) : null}
      </div>

      <p className="m-0 line-clamp-2 text-small font-medium leading-snug text-ink">{task.title}</p>

      <div className="flex items-center justify-between gap-2 pt-0.5">
        <div className="flex min-w-0 items-center gap-1.5">
          {task.assignee ? (
            <>
              <span className={cn("inline-flex rounded-full", isRunning && "ring-2 ring-terra/50 ring-offset-1 ring-offset-surface")}>
                {task.assignee.kind === "agent" ? (
                  <EntityAvatar
                    value={task.assignee.avatar}
                    name={task.assignee.name ?? ""}
                    size={20}
                    fallback={<AgentMark agentId={task.assignee.id} name={task.assignee.name ?? ""} size={20} />}
                  />
                ) : (
                  <UserAvatar name={task.assignee.name ?? ""} avatar={task.assignee.avatar} size={20} />
                )}
              </span>
              <span className="truncate text-micro text-ink-3">{task.assignee.name}</span>
            </>
          ) : (
            <span className="text-micro text-ink-4">—</span>
          )}
        </div>

        <div className="flex flex-none items-center gap-1">
          {task.topic_id && onOpenTopic ? (
            <button
              type="button"
              title={t("projects.tasks.openExecution")}
              aria-label={t("projects.tasks.openExecution")}
              onClick={(e) => {
                e.stopPropagation();
                onOpenTopic(task.topic_id!);
              }}
              className="inline-flex size-6 items-center justify-center rounded-md text-ink-4 transition-colors hover:bg-surface-2 hover:text-ink"
            >
              <MessageSquare className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          ) : null}
          {canDispatch ? (
            <button
              type="button"
              disabled={dispatching}
              title={t("projects.tasks.dispatch")}
              aria-label={t("projects.tasks.dispatch")}
              onClick={(e) => {
                e.stopPropagation();
                onDispatch?.(task);
              }}
              className="inline-flex size-6 items-center justify-center rounded-md bg-sage-100 text-brand-soft transition-colors hover:bg-brand-solid hover:text-on-brand disabled:opacity-50"
            >
              <Play className="h-3 w-3" aria-hidden="true" />
            </button>
          ) : null}
        </div>
      </div>
    </div>
  );
});
