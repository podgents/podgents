import {
  ArchiveRestore,
  PanelRightOpen,
  Pause,
  Pencil,
  Play,
  Plus,
} from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import type { Project, ProjectStatus } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export type ProjectWorkbenchView = "board" | "list" | "overview" | "lead";

export interface ProjectWorkbenchBarProps {
  project: Project;
  activeView: ProjectWorkbenchView;
  viewOptions: { value: ProjectWorkbenchView; label: string }[];
  onViewChange: (view: ProjectWorkbenchView) => void;
  hasLead: boolean;
  canManage: boolean;
  narrow: boolean;
  leadDockOpen: boolean;
  onOpenLeadDock: () => void;
  backlogCount: number;
  showBacklog: boolean;
  onToggleBacklog: () => void;
  readyTodoCount: number;
  dispatchingReady: boolean;
  onDispatchReady: () => void;
  onNewTask: () => void;
  togglingPause: boolean;
  onTogglePause: () => void;
  archiving: boolean;
  onToggleArchived: () => void;
  onEdit: () => void;
}

/**
 * Single-row 48px workspace bar for the Lead Project Workbench, keeping navigation and primary
 * actions accessible while dedicating maximum viewport area to the board and Lead Room.
 */
export function ProjectWorkbenchBar({
  project,
  activeView,
  viewOptions,
  onViewChange,
  hasLead,
  canManage,
  narrow,
  leadDockOpen,
  onOpenLeadDock,
  backlogCount,
  showBacklog,
  onToggleBacklog,
  readyTodoCount,
  dispatchingReady,
  onDispatchReady,
  onNewTask,
  togglingPause,
  onTogglePause,
  archiving,
  onToggleArchived,
  onEdit,
}: ProjectWorkbenchBarProps) {
  const { t } = useI18n();
  const projectStatus: ProjectStatus = project.status ?? "active";

  return (
    <header className="flex h-12 flex-none items-center gap-2.5 border-b border-line-soft bg-surface/80 px-3.5 desk:px-5">
      <div className="flex min-w-0 items-center gap-2">
        <EntityAvatar
          value={project.avatar}
          name={project.name}
          size={22}
          fallback={<ProjectMark id={project.id} size={22} />}
        />
        <h1 className="m-0 max-w-[180px] truncate text-small font-semibold text-ink desk:max-w-[240px]">
          {project.name}
        </h1>
        {project.key ? <span className="hidden font-mono text-micro text-ink-4 sm:inline">{project.key}</span> : null}
        {project.archived_at ? (
          <Pill tone="neutral" size="sm">{t("projects.status.archived")}</Pill>
        ) : projectStatus === "paused" || projectStatus === "completed" ? (
          <Pill tone={projectStatus === "paused" ? "warn" : "ok"} size="sm">{t(`projects.status.${projectStatus}`)}</Pill>
        ) : null}
      </div>

      <span aria-hidden="true" className="hidden h-4 w-px flex-none bg-line-soft sm:block" />

      <Segmented<ProjectWorkbenchView>
        size="sm"
        value={activeView}
        onValueChange={onViewChange}
        label={t("nav.projects")}
        options={viewOptions}
      />

      <div className="ml-auto flex flex-none items-center gap-1.5">
        {activeView === "board" && (backlogCount > 0 || showBacklog) ? (
          <button
            type="button"
            aria-pressed={showBacklog}
            onClick={onToggleBacklog}
            className={cn(
              "inline-flex h-7 items-center rounded-pill border px-2.5 text-micro transition-colors",
              showBacklog
                ? "border-brand bg-sage-100 text-brand-soft"
                : "border-line bg-surface text-ink-3 hover:border-line-2 hover:text-ink",
            )}
          >
            {t("projects.tasks.showBacklog", { count: backlogCount })}
          </button>
        ) : null}

        {!project.archived_at && canManage ? (
          <>
            {hasLead && readyTodoCount > 0 ? (
              <Button variant="primary" size="sm" disabled={dispatchingReady} onClick={onDispatchReady}>
                <Play className="ic" aria-hidden="true" />
                {t("projects.tasks.dispatchReady", { count: readyTodoCount })}
              </Button>
            ) : null}
            <Button
              size="sm"
              variant={hasLead && readyTodoCount > 0 ? "default" : "primary"}
              onClick={onNewTask}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("projects.tasks.new")}
            </Button>
          </>
        ) : null}

        {canManage ? (
          project.archived_at ? (
            <Button size="sm" onClick={onToggleArchived} disabled={archiving}>
              <ArchiveRestore className="ic" aria-hidden="true" />
              {t("common.restore")}
            </Button>
          ) : (
            <>
              {hasLead ? (
                <Button
                  size="icon-sm"
                  variant="ghost"
                  disabled={togglingPause}
                  aria-label={t(projectStatus === "paused" ? "projects.status.active" : "projects.status.paused")}
                  title={t(projectStatus === "paused" ? "projects.status.active" : "projects.status.paused")}
                  onClick={onTogglePause}
                >
                  {projectStatus === "paused" ? <Play className="ic" aria-hidden="true" /> : <Pause className="ic" aria-hidden="true" />}
                </Button>
              ) : null}
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t("common.edit")}
                title={t("common.edit")}
                onClick={onEdit}
              >
                <Pencil className="ic" aria-hidden="true" />
              </Button>
            </>
          )
        ) : null}

        {!narrow && hasLead && !leadDockOpen ? (
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label={t("projects.leadRoom.title")}
            title={t("projects.leadRoom.title")}
            onClick={onOpenLeadDock}
          >
            <PanelRightOpen className="ic" aria-hidden="true" />
          </Button>
        ) : null}
      </div>
    </header>
  );
}
