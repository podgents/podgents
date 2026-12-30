import { useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { ProjectTaskCard, TaskStatusIcon } from "@/components/projects/ProjectTaskCard";
import { Button } from "@/components/ui/button";
import { PROJECT_BOARD_COLUMNS, type ProjectTask, type ProjectTaskStatus } from "@/lib/projects";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export interface ProjectTaskBoardProps {
  tasks: ProjectTask[];
  canManage: boolean;
  dispatchingId: string | null;
  showBacklog?: boolean;
  onSelectTask: (task: ProjectTask) => void;
  onCreateInStatus: (status: ProjectTaskStatus) => void;
  onMoveTask: (taskId: string, status: ProjectTaskStatus) => void;
  onDispatchTask: (task: ProjectTask) => void;
  onOpenTopic: (topicId: string) => void;
}

/**
 * Kanban board organizing project tasks across workflow columns with drag-and-drop transitions.
 */
export function ProjectTaskBoard({
  tasks,
  canManage,
  dispatchingId,
  showBacklog = false,
  onSelectTask,
  onCreateInStatus,
  onMoveTask,
  onDispatchTask,
  onOpenTopic,
}: ProjectTaskBoardProps) {
  const { t } = useI18n();
  const [dragTaskId, setDragTaskId] = useState<string | null>(null);
  const [dragOverCol, setDragOverCol] = useState<ProjectTaskStatus | null>(null);

  const hasBlocked = useMemo(() => tasks.some((item) => item.status === "blocked"), [tasks]);
  const columns = useMemo<ProjectTaskStatus[]>(() => {
    const core = PROJECT_BOARD_COLUMNS.filter((st) => st !== "blocked" || hasBlocked || Boolean(dragTaskId));
    return showBacklog ? ["backlog", ...core] : core;
  }, [dragTaskId, hasBlocked, showBacklog]);
  const byStatus = useMemo(() => {
    const map = new Map<ProjectTaskStatus, ProjectTask[]>();
    for (const st of columns) map.set(st, []);
    for (const task of tasks) {
      map.get(task.status)?.push(task);
    }
    return map;
  }, [columns, tasks]);

  return (
    <div className="flex min-h-0 flex-1 gap-2.5 overflow-x-auto pb-1">
      {columns.map((status) => {
        const items = byStatus.get(status) ?? [];
        const dropping = dragOverCol === status;
        return (
          <section
            key={status}
            aria-label={t(`projects.tasks.status.${status}`)}
            onDragOver={(e) => {
              if (!canManage) return;
              e.preventDefault();
              e.dataTransfer.dropEffect = "move";
              if (dragOverCol !== status) setDragOverCol(status);
            }}
            onDragLeave={(e) => {
              if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
                setDragOverCol((cur) => (cur === status ? null : cur));
              }
            }}
            onDrop={(e) => {
              e.preventDefault();
              const taskId = e.dataTransfer.getData("text/plain") || dragTaskId;
              setDragTaskId(null);
              setDragOverCol(null);
              if (taskId && canManage) {
                const existing = tasks.find((item) => item.id === taskId);
                if (existing && existing.status !== status) {
                  onMoveTask(taskId, status);
                }
              }
            }}
            className={cn(
              "flex min-h-0 w-[196px] flex-none flex-col rounded-2xl border bg-surface-2/60 p-2.5 transition-colors duration-150 2xl:w-[228px]",
              dropping ? "border-brand bg-sage-50/70" : "border-line-soft",
            )}
          >
            <header className="mb-2 flex flex-none items-center gap-1.5 px-1">
              <TaskStatusIcon status={status} />
              <span className="truncate text-mini font-semibold text-ink">
                {t(`projects.tasks.status.${status}`)}
              </span>
              <span className="font-mono text-micro text-ink-4">{items.length}</span>
              {canManage ? (
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  className="ml-auto size-6 text-ink-4 hover:text-ink"
                  aria-label={t("projects.tasks.new")}
                  onClick={() => onCreateInStatus(status)}
                >
                  <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              ) : null}
            </header>

            <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto pr-0.5">
              {items.map((task) => (
                <ProjectTaskCard
                  key={task.id}
                  task={task}
                  canManage={canManage}
                  dispatching={dispatchingId === task.id}
                  onSelect={onSelectTask}
                  onDispatch={onDispatchTask}
                  onOpenTopic={onOpenTopic}
                  onDragStart={(item) => setDragTaskId(item.id)}
                />
              ))}
            </div>
          </section>
        );
      })}
    </div>
  );
}
