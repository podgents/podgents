import { useCallback, useMemo, useState } from "react";
import {
  Archive,
  ArchiveRestore,
  PanelRightOpen,
  Pause,
  Pencil,
  Play,
  Plus,
  Sparkles,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { ProjectLeadRoom } from "@/components/projects/ProjectLeadRoom";
import { ProjectOverviewTab } from "@/components/projects/ProjectOverviewTab";
import { ProjectTaskBoard } from "@/components/projects/ProjectTaskBoard";
import { ProjectTaskList } from "@/components/projects/ProjectTaskList";
import { ProjectTaskSheet } from "@/components/projects/ProjectTaskSheet";
import { memberName } from "@/components/settings/shared";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { BackLink, DetailHeader } from "@/components/shell/ModulePage";
import { NewTopicButton } from "@/components/shell/NewTopicButton";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { StatePanel } from "@/components/ui/state-panel";
import { useBelow } from "@/hooks/use-mobile";
import { useAgents, useMachines } from "@/hooks/useCatalog";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useAppEnvironmentIndex, useApps } from "@/hooks/useDelivery";
import { useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useProjectDetails } from "@/hooks/useProjectDetails";
import { useProjectTasks } from "@/hooks/useProjectTasks";
import { useProjectWorkbench } from "@/hooks/useProjectWorkbench";
import {
  canManageProject,
  type ProjectStatus,
  type ProjectTask,
  type ProjectTaskStatus,
} from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { useFormat } from "@/lib/useFormat";
import { useOptionalTopicDrawer } from "@/providers/topicDrawer";

type ProjectView = "board" | "list" | "overview" | "lead";

function statusToneOf(status?: ProjectStatus): "ok" | "warn" | "neutral" | "brand" {
  switch (status) {
    case "active":
      return "brand";
    case "completed":
      return "ok";
    case "paused":
      return "warn";
    default:
      return "neutral";
  }
}

/**
 * Project detail and Lead Agent development workbench.
 *
 * Classic projects without a Lead Agent show the overview directly; configuring a Lead Agent
 * unlocks the Kanban board, task list, and docked Lead Room conversation pane.
 */
export function ProjectDetailPage({ projectId }: { projectId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const topicDrawer = useOptionalTopicDrawer();
  const narrow = useBelow(1100);
  const workspaceId = session.config.workspaceId ?? "";

  const metaState = useMeta(session.config);
  const stream = useEventStream(session.config, Boolean(workspaceId && session.config.token), {
    stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta),
  });
  const { project, allProjects, loading, failure, reload } = useProjectDetails(session.config, projectId, stream);
  const hasLead = Boolean(project?.lead_agent_id);
  const tasksState = useProjectTasks(session.config, projectId, {
    enabled: Boolean(project && (hasLead || (project.task_counts?.total ?? 0) > 0)),
    stream,
  });

  const { members } = useMembers(session.config);
  const agentsState = useAgents(session.config);
  const machinesState = useMachines(session.config);
  const appsState = useApps(session.config);
  const environmentsState = useEnvironments(session.config);
  const environments = environmentsState.data ?? [];
  const envIndex = useAppEnvironmentIndex(session.config, environments);

  const [viewFor, setViewFor] = useState<{ projectId: string; value: ProjectView } | null>(null);
  const [leadDockOpen, setLeadDockOpen] = useState(true);
  const [showBacklog, setShowBacklog] = useState(false);
  const [editing, setEditing] = useState(false);
  const [taskSheet, setTaskSheet] = useState<{ open: boolean; task: ProjectTask | null; status: ProjectTaskStatus }>({
    open: false,
    task: null,
    status: "todo",
  });

  usePageCrumb(project ? [project.name] : null);

  const creator = members.find((member) => member.user_id === project?.created_by);
  const creatorLabel = creator ? memberName(creator) : project?.created_by.slice(0, 8) ?? "";
  const canManage = Boolean(project && canManageProject(session, project));
  const canCreateTopic = canManage && session.can("collab.topic.create");
  const envKnown = Boolean(envIndex.data) || environments.length === 0;

  const wb = useProjectWorkbench({
    config: session.config,
    workspaceId,
    projectId,
    project,
    allProjects,
    canManage,
    tasks: tasksState.tasks,
    setTasks: tasksState.setTasks,
    reloadProject: reload,
    reloadTasks: tasksState.reload,
    apps: appsState.data ?? [],
    environments,
    envByApp: envIndex.data?.byApp,
  });

  const activeView: ProjectView = useMemo(() => {
    const current = viewFor?.projectId === projectId ? viewFor.value : hasLead ? "board" : "overview";
    if (!hasLead && current === "lead") return "overview";
    if (!narrow && current === "lead") return "board";
    return current;
  }, [viewFor, projectId, hasLead, narrow]);

  const back = () => navigate("projects");

  const openTaskTopic = useCallback(
    (topicId: string) => {
      if (topicDrawer) topicDrawer.openTopic(topicId);
      else navigate(`topics/${topicId}`);
    },
    [topicDrawer],
  );

  const openNewTask = useCallback(
    (status: ProjectTaskStatus = "todo") => setTaskSheet({ open: true, task: null, status }),
    [],
  );

  if (loading && !project) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }
  if (failure && !project) {
    return (
      <PagePad wide>
        {failure.code === "not_found" ? (
          <StatePanel
            kind="notFound"
            title={t("projects.notFound.title")}
            body={t("projects.notFound.body")}
            action={<Button size="sm" variant="primary" onClick={back}>{t("projects.back")}</Button>}
          />
        ) : (
          <ErrorNotice failure={failure} onRetry={reload} />
        )}
      </PagePad>
    );
  }
  if (!project) return null;

  const tasks = tasksState.tasks;
  const backlogCount = tasks.filter((item) => item.status === "backlog").length;
  const showWorkbench = hasLead || tasks.length > 0;
  const projectStatus: ProjectStatus = project.status ?? "active";
  const viewOptions: { value: ProjectView; label: string }[] = [
    { value: "board", label: t("projects.view.board") },
    { value: "list", label: t("projects.view.list") },
    { value: "overview", label: t("projects.view.overview") },
    ...(narrow && hasLead ? [{ value: "lead" as const, label: t("projects.view.lead") }] : []),
  ];

  return (
    <>
      <PageScaffold
        wide={!showWorkbench}
        bleed={showWorkbench}
        fill={showWorkbench}
        header={
          <>
            <div className="mb-2">
              <BackLink label={t("projects.back")} onClick={back} />
            </div>
            <DetailHeader
              wash
              media={
                <EntityAvatar
                  value={project.avatar}
                  name={project.name}
                  size={showWorkbench ? 48 : 56}
                  fallback={<ProjectMark id={project.id} size={showWorkbench ? 48 : 56} />}
                />
              }
              title={project.name}
              badges={
                <div className="flex flex-wrap items-center gap-1.5">
                  {project.key ? <Pill tone="neutral" size="sm" className="font-mono">{project.key}</Pill> : null}
                  {project.archived_at ? (
                    <Pill tone="neutral" size="sm">{t("projects.status.archived")}</Pill>
                  ) : hasLead || projectStatus !== "active" ? (
                    <Pill tone={statusToneOf(projectStatus)} size="sm">{t(`projects.status.${projectStatus}`)}</Pill>
                  ) : null}
                  {hasLead && project.dispatch_mode ? (
                    <Pill tone="neutral" size="sm">{t(`projects.dispatch.${project.dispatch_mode}`)}</Pill>
                  ) : null}
                  {wb.activeTaskCount > 0 ? (
                    <Pill tone={wb.runningCount > 0 ? "brand" : "neutral"} size="sm" className="font-mono">
                      {wb.runningCount > 0 ? <span className="mr-1 inline-block size-1.5 animate-pulse rounded-full bg-terra" /> : null}
                      {t("projects.tasks.progress", { done: wb.doneCount, total: wb.activeTaskCount })}
                    </Pill>
                  ) : null}
                </div>
              }
              subtitle={project.description || undefined}
              meta={
                <>
                  {hasLead ? (
                    <a href={`#/agents/${project.lead_agent_id}`} className="inline-flex items-center gap-1.5 text-ink-2 hover:text-ink">
                      <EntityAvatar
                        value={project.lead_agent_avatar}
                        name={project.lead_agent_name ?? "Lead"}
                        size={18}
                        fallback={<AgentMark agentId={project.lead_agent_id!} name={project.lead_agent_name ?? "Lead"} size={18} />}
                      />
                      <span>{project.lead_agent_name}</span>
                    </a>
                  ) : (
                    <span className="inline-flex items-center gap-1.5">
                      <UserAvatar name={creatorLabel} avatar={creator?.avatar} color={creator?.avatar_color} size={20} />
                      {t("projects.createdBy", { name: creatorLabel })}
                    </span>
                  )}
                  <span>{t("projects.updated", { time: format.relative(project.updated_at) })}</span>
                </>
              }
              actions={
                <>
                  {!project.archived_at && canManage ? (
                    hasLead ? (
                      <>
                        {wb.readyTodoCount > 0 ? (
                          <Button variant="primary" size="sm" disabled={wb.dispatchingReady} onClick={() => void wb.dispatchReady()}>
                            <Play className="ic" aria-hidden="true" />
                            {t("projects.tasks.dispatchReady", { count: wb.readyTodoCount })}
                          </Button>
                        ) : null}
                        <Button size="sm" variant={wb.readyTodoCount > 0 ? "default" : "primary"} onClick={() => openNewTask("todo")}>
                          <Plus className="ic" aria-hidden="true" />
                          {t("projects.tasks.new")}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          disabled={wb.togglingPause}
                          aria-label={t(projectStatus === "paused" ? "projects.status.active" : "projects.status.paused")}
                          title={t(projectStatus === "paused" ? "projects.status.active" : "projects.status.paused")}
                          onClick={() => void wb.togglePause()}
                        >
                          {projectStatus === "paused" ? <Play className="ic" aria-hidden="true" /> : <Pause className="ic" aria-hidden="true" />}
                        </Button>
                      </>
                    ) : (
                      <>
                        <Button size="sm" variant="default" onClick={() => setEditing(true)}>
                          <Sparkles className="ic" aria-hidden="true" />
                          {t("projects.assignLead")}
                        </Button>
                        {canCreateTopic ? <NewTopicButton projectId={project.id} /> : null}
                      </>
                    )
                  ) : null}
                  {canManage ? (
                    project.archived_at ? (
                      <Button onClick={() => void wb.toggleArchived()} disabled={wb.archiving}>
                        <ArchiveRestore className="ic" aria-hidden="true" />
                        {t("common.restore")}
                      </Button>
                    ) : (
                      <>
                        <Button onClick={() => setEditing(true)}>
                          <Pencil className="ic" aria-hidden="true" />
                          {t("common.edit")}
                        </Button>
                        <Button size="icon" variant="ghost" aria-label={t("common.archive")} title={t("common.archive")} onClick={() => void wb.toggleArchived()} disabled={wb.archiving}>
                          <Archive className="ic" aria-hidden="true" />
                        </Button>
                      </>
                    )
                  ) : null}
                </>
              }
            />
          </>
        }
        tabs={
          showWorkbench ? (
            <div className="mt-2.5 flex items-center justify-between gap-2">
              <Segmented<ProjectView>
                size="sm"
                value={activeView}
                onValueChange={(value) => setViewFor({ projectId, value })}
                label={t("nav.projects")}
                options={viewOptions}
              />
              <div className="flex items-center gap-2">
                {activeView === "board" && (backlogCount > 0 || showBacklog) ? (
                  <button
                    type="button"
                    aria-pressed={showBacklog}
                    onClick={() => setShowBacklog((v) => !v)}
                    className={cn(
                      "inline-flex h-7 items-center gap-1.5 rounded-pill border px-2.5 text-micro transition-colors",
                      showBacklog
                        ? "border-brand bg-sage-100 text-brand-soft"
                        : "border-line bg-surface text-ink-3 hover:border-line-2 hover:text-ink",
                    )}
                  >
                    {t("projects.tasks.showBacklog", { count: backlogCount })}
                  </button>
                ) : null}
                {!narrow && hasLead && !leadDockOpen ? (
                  <Button size="sm" variant="ghost" onClick={() => setLeadDockOpen(true)}>
                    <PanelRightOpen className="ic" aria-hidden="true" />
                    {t("projects.leadRoom.title")}
                  </Button>
                ) : null}
              </div>
            </div>
          ) : undefined
        }
      >
        {failure ? <ErrorNotice failure={failure} onRetry={reload} className="mb-3" /> : null}

        {!showWorkbench ? (
          <ProjectOverviewTab
            project={project}
            linkedApps={wb.linkedApps}
            appOwners={wb.appOwners}
            appEnvRows={wb.appEnvRows}
            envKnown={envKnown}
            canManage={canManage}
            canCreateTopic={canCreateTopic}
          />
        ) : (
          <div className="flex min-h-0 flex-1 gap-3.5">
            <div className="flex min-h-0 min-w-0 flex-1 flex-col">
              {activeView === "board" ? (
                <ProjectTaskBoard
                  tasks={tasks}
                  canManage={canManage && !project.archived_at}
                  dispatchingId={wb.dispatchingId}
                  showBacklog={showBacklog}
                  onSelectTask={(task) => setTaskSheet({ open: true, task, status: task.status })}
                  onCreateInStatus={openNewTask}
                  onMoveTask={(id, st) => void wb.moveTask(id, st)}
                  onDispatchTask={(task) => void wb.dispatchTask(task)}
                  onOpenTopic={openTaskTopic}
                />
              ) : activeView === "list" ? (
                <div className="min-h-0 flex-1 overflow-y-auto pr-1">
                  <ProjectTaskList
                    tasks={tasks}
                    canManage={canManage && !project.archived_at}
                    dispatchingId={wb.dispatchingId}
                    onSelectTask={(task) => setTaskSheet({ open: true, task, status: task.status })}
                    onQuickCreate={wb.quickCreateTask}
                    onDispatchTask={(task) => void wb.dispatchTask(task)}
                    onOpenTopic={openTaskTopic}
                  />
                </div>
              ) : activeView === "lead" && hasLead ? (
                <div className="flex min-h-0 flex-1 flex-col">
                  <ProjectLeadRoom
                    config={session.config}
                    project={project}
                    stream={stream}
                    agents={agentsState.data ?? []}
                    members={members}
                    machines={machinesState.data ?? []}
                    currentUserId={session.user?.id ?? null}
                    onOpenTaskTopic={openTaskTopic}
                    onCreateTask={canManage && !project.archived_at ? () => openNewTask("todo") : undefined}
                  />
                </div>
              ) : (
                <div className="min-h-0 flex-1 overflow-y-auto pr-1">
                  <ProjectOverviewTab
                    project={project}
                    linkedApps={wb.linkedApps}
                    appOwners={wb.appOwners}
                    appEnvRows={wb.appEnvRows}
                    envKnown={envKnown}
                    canManage={canManage}
                    canCreateTopic={canCreateTopic}
                  />
                </div>
              )}
            </div>

            {!narrow && hasLead && leadDockOpen && project.lead_topic_id ? (
              <aside className="flex h-full min-h-0 w-[348px] flex-none flex-col">
                <ProjectLeadRoom
                  config={session.config}
                  project={project}
                  stream={stream}
                  agents={agentsState.data ?? []}
                  members={members}
                  machines={machinesState.data ?? []}
                  currentUserId={session.user?.id ?? null}
                  onOpenTaskTopic={openTaskTopic}
                  onCreateTask={canManage && !project.archived_at ? () => openNewTask("todo") : undefined}
                  onCollapse={() => setLeadDockOpen(false)}
                />
              </aside>
            ) : null}
          </div>
        )}
      </PageScaffold>

      <ProjectEditorSheet
        open={editing}
        project={project}
        onClose={() => setEditing(false)}
        onSaved={() => {
          setEditing(false);
          reload();
        }}
        onDeleted={() => {
          setEditing(false);
          navigate("projects");
        }}
      />

      <ProjectTaskSheet
        open={taskSheet.open}
        projectId={project.id}
        projectName={project.name}
        task={taskSheet.task}
        defaultStatus={taskSheet.status}
        allTasks={tasks}
        agents={agentsState.data ?? []}
        members={members}
        canManage={canManage && !project.archived_at}
        onClose={() => setTaskSheet((cur) => ({ ...cur, open: false }))}
        onSaved={(saved) => {
          tasksState.setTasks((cur) => {
            const list = cur ?? [];
            return list.some((item) => item.id === saved.id)
              ? list.map((item) => (item.id === saved.id ? saved : item))
              : [...list, saved];
          });
          setTaskSheet((cur) => ({ ...cur, open: false }));
          reload();
        }}
        onDeleted={(taskId) => {
          tasksState.setTasks((cur) => (cur ?? []).filter((item) => item.id !== taskId));
          setTaskSheet((cur) => ({ ...cur, open: false }));
          reload();
        }}
        onOpenTopic={(topicId) => {
          setTaskSheet((cur) => ({ ...cur, open: false }));
          openTaskTopic(topicId);
        }}
      />
    </>
  );
}
