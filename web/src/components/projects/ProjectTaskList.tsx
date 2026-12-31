import { useMemo, useState } from "react";
import { GitPullRequest, Lock, MessageSquare, Play, Plus, Search } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { TaskPriorityDot, TaskStatusIcon } from "@/components/projects/ProjectTaskCard";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import type { ProjectTask, ProjectTaskStatus } from "@/lib/projects";
import { cn } from "@/lib/cn";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";

type ListFilter = "open" | "all" | "done";

export interface ProjectTaskListProps {
  tasks: ProjectTask[];
  canManage: boolean;
  dispatchingId: string | null;
  onSelectTask: (task: ProjectTask) => void;
  onQuickCreate: (title: string) => Promise<void>;
  onDispatchTask: (task: ProjectTask) => void;
  onOpenTopic: (topicId: string) => void;
}

const isClosed = (s: ProjectTaskStatus) => s === "done" || s === "cancelled";

/** Dense scannable task list with quick filter and inline task creation. */
export function ProjectTaskList({
  tasks,
  canManage,
  dispatchingId,
  onSelectTask,
  onQuickCreate,
  onDispatchTask,
  onOpenTopic,
}: ProjectTaskListProps) {
  const { t } = useI18n();
  const format = useFormat();
  const [filter, setFilter] = useState<ListFilter>("open");
  const [query, setQuery] = useState("");
  const [quickTitle, setQuickTitle] = useState("");
  const [adding, setAdding] = useState(false);

  const visible = useMemo(() => {
    const kw = query.trim().toLowerCase();
    return tasks
      .filter((item) => (filter === "all" ? true : filter === "open" ? !isClosed(item.status) : isClosed(item.status)))
      .filter((item) =>
        kw ? item.key.toLowerCase().includes(kw) || item.title.toLowerCase().includes(kw) : true,
      );
  }, [tasks, filter, query]);

  const submitQuickAdd = async () => {
    const trimmed = quickTitle.trim();
    if (!trimmed || adding) return;
    setAdding(true);
    try {
      await onQuickCreate(trimmed);
      setQuickTitle("");
    } finally {
      setAdding(false);
    }
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Segmented<ListFilter>
          size="sm"
          value={filter}
          onValueChange={setFilter}
          label={t("projects.topicFilter.label")}
          options={[
            { value: "open", label: t("projects.topicFilter.open") },
            { value: "all", label: t("projects.topicFilter.all") },
            { value: "done", label: t("projects.topicFilter.closed") },
          ]}
        />
        <div className="relative ml-auto w-full sm:w-[220px]">
          <Search className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-4" aria-hidden="true" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("common.search")}
            aria-label={t("common.search")}
            className="h-8 pl-8 text-mini"
          />
        </div>
      </div>

      <div className="overflow-hidden rounded-2xl border border-line-soft bg-surface">
        {canManage ? (
          <div className="flex items-center gap-2 border-b border-line-soft px-3 py-2">
            <Plus className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
            <input
              type="text"
              value={quickTitle}
              disabled={adding}
              onChange={(e) => setQuickTitle(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void submitQuickAdd();
                }
              }}
              placeholder={t("projects.tasks.quickAdd")}
              className="min-w-0 flex-1 bg-transparent text-small text-ink placeholder:text-ink-4 focus:outline-none"
            />
            {quickTitle.trim() ? (
              <Button size="sm" variant="primary" disabled={adding} onClick={() => void submitQuickAdd()}>
                {t("common.add")}
              </Button>
            ) : null}
          </div>
        ) : null}

        {visible.length === 0 ? (
          <EmptyHint className="py-10" title={t("projects.tasks.empty")} />
        ) : (
          <div className="divide-y divide-line-soft">
            {visible.map((task) => {
              const isRunning = (task.running_agents?.length ?? 0) > 0;
              const canDispatch =
                canManage &&
                task.assignee?.kind === "agent" &&
                (task.status === "todo" || task.status === "blocked") &&
                task.blocked_by_count === 0;
              return (
                <div
                  key={task.id}
                  role="button"
                  tabIndex={0}
                  onClick={() => onSelectTask(task)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      onSelectTask(task);
                    }
                  }}
                  className="project-list-row group flex cursor-pointer items-center gap-3 px-3 py-2.5 transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <TaskStatusIcon status={task.status} />
                  <TaskPriorityDot priority={task.priority} />
                  <span className="project-list-key w-14 flex-none font-mono text-micro text-ink-3">{task.key}</span>
                  <span className="min-w-0 flex-1 truncate text-small font-medium text-ink">{task.title}</span>

                  {isRunning ? (
                    <span
                      title={t("projects.tasks.running")}
                      aria-label={t("projects.tasks.running")}
                      className="project-list-running inline-flex flex-none items-center gap-1 rounded-pill bg-terra/12 px-2 py-0.5 text-[10.5px] font-medium text-terra"
                    >
                      <span className="size-1.5 animate-pulse rounded-full bg-terra" aria-hidden="true" />
                      <span className="project-list-running-label">{t("projects.tasks.running")}</span>
                    </span>
                  ) : task.blocked_by_count > 0 ? (
                    <span className="inline-flex flex-none items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-micro text-ink-4">
                      <Lock className="h-3 w-3" aria-hidden="true" />
                      {task.blocked_by_count}
                    </span>
                  ) : null}

                  {task.pr_url ? (
                    <a
                      href={task.pr_url}
                      target="_blank"
                      rel="noreferrer noopener"
                      onClick={(e) => e.stopPropagation()}
                      className="flex-none text-ink-4 hover:text-brand"
                      aria-label={t("projects.tasks.field.prUrl")}
                    >
                      <GitPullRequest className="h-3.5 w-3.5" aria-hidden="true" />
                    </a>
                  ) : null}

                  <div className="project-list-assignee hidden w-28 flex-none items-center gap-1.5 sm:flex">
                    {task.assignee ? (
                      <>
                        {task.assignee.kind === "agent" ? (
                          <EntityAvatar
                            value={task.assignee.avatar}
                            name={task.assignee.name ?? ""}
                            size={18}
                            fallback={<AgentMark agentId={task.assignee.id} name={task.assignee.name ?? ""} size={18} />}
                          />
                        ) : (
                          <UserAvatar name={task.assignee.name ?? ""} avatar={task.assignee.avatar} size={18} />
                        )}
                        <span className="truncate text-micro text-ink-3">{task.assignee.name}</span>
                      </>
                    ) : (
                      <span className="text-micro text-ink-4">—</span>
                    )}
                  </div>

                  <span className="project-list-updated hidden w-16 flex-none text-right text-micro tabular-nums text-ink-4 md:inline">
                    {format.relative(task.updated_at)}
                  </span>

                  {task.topic_id || canDispatch ? (
                    <div className="flex flex-none items-center justify-end gap-1">
                      {task.topic_id ? (
                        <button
                          type="button"
                          title={t("projects.tasks.openExecution")}
                          aria-label={t("projects.tasks.openExecution")}
                          onClick={(e) => {
                            e.stopPropagation();
                            onOpenTopic(task.topic_id!);
                          }}
                          className="inline-flex size-6 items-center justify-center rounded-md text-ink-4 hover:bg-surface hover:text-ink"
                        >
                          <MessageSquare className="h-3.5 w-3.5" aria-hidden="true" />
                        </button>
                      ) : null}
                      {canDispatch ? (
                        <button
                          type="button"
                          disabled={dispatchingId === task.id}
                          title={t("projects.tasks.dispatch")}
                          aria-label={t("projects.tasks.dispatch")}
                          onClick={(e) => {
                            e.stopPropagation();
                            onDispatchTask(task);
                          }}
                          className={cn(
                            "inline-flex size-6 items-center justify-center rounded-md bg-sage-100 text-brand-soft hover:bg-brand-solid hover:text-on-brand disabled:opacity-50",
                          )}
                        >
                          <Play className="h-3 w-3" aria-hidden="true" />
                        </button>
                      ) : null}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
