import {
  Archive,
  ArchiveRestore,
  ListTodo,
  MoreHorizontal,
  PanelRightOpen,
  Pause,
  Pencil,
  Play,
  Plus,
} from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuSeparator } from "@/components/ui/menu";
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
 * Compact workspace bar for the Lead Project Workbench.
 *
 * Desktop keeps identity, view tabs, primary actions, and an overflow menu in a single 48px row.
 * Narrow viewports give view tabs (including Lead Room) their own dedicated row and fold secondary
 * actions into the overflow menu so tabs stay unobstructed at 375–390px.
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
  const hasBacklogToggle = activeView === "board" && (backlogCount > 0 || showBacklog);
  const canDispatchReady = !project.archived_at && canManage && hasLead && readyTodoCount > 0;
  const hasOverflowMenu = canManage || (narrow && hasBacklogToggle);

  const overflowMenu = hasOverflowMenu ? (
    <Menu
      align="end"
      trigger={() => (
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("common.more")}
          title={t("common.more")}
        >
          <MoreHorizontal className="ic" aria-hidden="true" />
        </Button>
      )}
    >
      {() => (
        <>
          {narrow && canDispatchReady ? (
            <MenuItem
              icon={<Play className="h-3.5 w-3.5" aria-hidden="true" />}
              disabled={dispatchingReady}
              onSelect={onDispatchReady}
            >
              {t("projects.tasks.dispatchReady", { count: readyTodoCount })}
            </MenuItem>
          ) : null}
          {narrow && hasBacklogToggle ? (
            <MenuItem
              icon={<ListTodo className="h-3.5 w-3.5" aria-hidden="true" />}
              active={showBacklog}
              onSelect={onToggleBacklog}
            >
              {t("projects.tasks.showBacklog", { count: backlogCount })}
            </MenuItem>
          ) : null}
          {narrow && (canDispatchReady || hasBacklogToggle) && canManage ? <MenuSeparator /> : null}

          {canManage && !project.archived_at ? (
            <>
              <MenuItem icon={<Pencil className="h-3.5 w-3.5" aria-hidden="true" />} onSelect={onEdit}>
                {t("common.edit")}
              </MenuItem>
              {hasLead ? (
                <MenuItem
                  icon={
                    projectStatus === "paused" ? (
                      <Play className="h-3.5 w-3.5" aria-hidden="true" />
                    ) : (
                      <Pause className="h-3.5 w-3.5" aria-hidden="true" />
                    )
                  }
                  disabled={togglingPause}
                  onSelect={onTogglePause}
                >
                  {t(projectStatus === "paused" ? "projects.status.active" : "projects.status.paused")}
                </MenuItem>
              ) : null}
              <MenuSeparator />
              <MenuItem
                icon={<Archive className="h-3.5 w-3.5" aria-hidden="true" />}
                disabled={archiving}
                onSelect={onToggleArchived}
              >
                {t("common.archive")}
              </MenuItem>
            </>
          ) : canManage && project.archived_at ? (
            <MenuItem
              icon={<ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" />}
              disabled={archiving}
              onSelect={onToggleArchived}
            >
              {t("common.restore")}
            </MenuItem>
          ) : null}
        </>
      )}
    </Menu>
  ) : null;

  return (
    <header className="flex flex-none flex-col border-b border-line-soft bg-surface/80">
      <div className={cn("flex items-center gap-2 px-3.5 desk:px-5", narrow ? "h-11" : "h-12 gap-2.5")}>
        <div className={cn("flex min-w-0 items-center gap-2", narrow && "flex-1")}>
          <EntityAvatar
            value={project.avatar}
            name={project.name}
            size={22}
            fallback={<ProjectMark id={project.id} size={22} />}
          />
          <h1 className={cn("m-0 truncate text-small font-semibold text-ink", !narrow && "max-w-[200px] desk:max-w-[240px]")}>
            {project.name}
          </h1>
          {!narrow && project.key ? (
            <span className="hidden font-mono text-micro text-ink-4 sm:inline">{project.key}</span>
          ) : null}
          {project.archived_at ? (
            <Pill tone="neutral" size="sm">{t("projects.status.archived")}</Pill>
          ) : projectStatus === "paused" || projectStatus === "completed" ? (
            <Pill tone={projectStatus === "paused" ? "warn" : "ok"} size="sm">{t(`projects.status.${projectStatus}`)}</Pill>
          ) : null}
        </div>

        {!narrow ? (
          <>
            <span aria-hidden="true" className="h-4 w-px flex-none bg-line-soft" />
            <Segmented<ProjectWorkbenchView>
              size="sm"
              value={activeView}
              onValueChange={onViewChange}
              label={t("nav.projects")}
              options={viewOptions}
            />
          </>
        ) : null}

        <div className="ml-auto flex flex-none items-center gap-1.5">
          {!narrow && hasBacklogToggle ? (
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
            narrow ? (
              <Button
                size="icon-sm"
                variant="primary"
                aria-label={t("projects.tasks.new")}
                title={t("projects.tasks.new")}
                onClick={onNewTask}
              >
                <Plus className="ic" aria-hidden="true" />
              </Button>
            ) : (
              <>
                {canDispatchReady ? (
                  <Button variant="primary" size="sm" disabled={dispatchingReady} onClick={onDispatchReady}>
                    <Play className="ic" aria-hidden="true" />
                    {t("projects.tasks.dispatchReady", { count: readyTodoCount })}
                  </Button>
                ) : null}
                <Button
                  size="sm"
                  variant={canDispatchReady ? "default" : "primary"}
                  onClick={onNewTask}
                >
                  <Plus className="ic" aria-hidden="true" />
                  {t("projects.tasks.new")}
                </Button>
              </>
            )
          ) : null}

          {!narrow && canManage && project.archived_at ? (
            <Button size="sm" onClick={onToggleArchived} disabled={archiving}>
              <ArchiveRestore className="ic" aria-hidden="true" />
              {t("common.restore")}
            </Button>
          ) : null}

          {overflowMenu}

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
      </div>

      {narrow ? (
        <div className="flex items-center overflow-x-auto px-3.5 pb-2">
          <Segmented<ProjectWorkbenchView>
            size="sm"
            value={activeView}
            onValueChange={onViewChange}
            label={t("nav.projects")}
            options={viewOptions}
          />
        </div>
      ) : null}
    </header>
  );
}
