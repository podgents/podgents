import { useCallback, useMemo, useState, type CSSProperties } from "react";
import {
  Archive,
  ArchiveRestore,
  Pencil,
  Sparkles,
} from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { ProjectMark } from "@/components/avatars/EntityMarks";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import { ProjectLeadRoom } from "@/components/projects/ProjectLeadRoom";
import { ProjectLeadSplitter, useLeadDockWidth } from "@/components/projects/ProjectLeadSplitter";
import { ProjectOverviewTab } from "@/components/projects/ProjectOverviewTab";
import { ProjectTaskBoard } from "@/components/projects/ProjectTaskBoard";
import { ProjectTaskList } from "@/components/projects/ProjectTaskList";
import { ProjectTaskSheet } from "@/components/projects/ProjectTaskSheet";
import { ProjectWorkbenchBar, type ProjectWorkbenchView } from "@/components/projects/ProjectWorkbenchBar";
import { memberName } from "@/components/settings/shared";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { BackLink, DetailHeader } from "@/components/shell/ModulePage";
import { NewTopicButton } from "@/components/shell/NewTopicButton";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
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
  type ProjectTask,
  type ProjectTaskStatus,
} from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { TopicParticipant } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { useFormat } from "@/lib/useFormat";
import { useOptionalTopicDrawer } from "@/providers/topicDrawer";

type ProjectView = ProjectWorkbenchView;

/**
 * Project detail and Lead Agent development workbench.
 *
 * Classic projects without a Lead Agent show the overview layout; configuring a Lead Agent
 * switches to a focused full-height workbench with a compact single-row top bar and a
 * drag-resizable Lead Room split pane.
 */
export function ProjectDetailPage({ projectId }: { projectId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const topicDrawer = useOptionalTopicDrawer();
  const narrow = useBelow(1024);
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
  const leadDock = useLeadDockWidth();
  const [showBacklog, setShowBacklog] = useState(false);
  const [editing, setEditing] = useState(false);
  const [taskSheet, setTaskSheet] = useState<{ open: boolean; task: ProjectTask | null; status: ProjectTaskStatus }>({
    open: false,
    task: null,
    status: "todo",
  });
  const [openRun, setOpenRun] = useState<{ topicId: string; runId: string; participants?: TopicParticipant[] } | null>(null);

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

  const openRunDetail = useCallback(
    (topicId: string, runId: string, participants?: TopicParticipant[]) => {
      setOpenRun({ topicId, runId, participants });
    },
    [],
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
  const showDockedLead = !narrow && hasLead && leadDockOpen && Boolean(project.lead_topic_id);
  const viewOptions: { value: ProjectView; label: string }[] = [
    { value: "board", label: t("projects.view.board") },
    { value: "list", label: t("projects.view.list") },
    { value: "overview", label: t("projects.view.overview") },
    ...(narrow && hasLead ? [{ value: "lead" as const, label: t("projects.view.lead") }] : []),
  ];

  return (
    <>
      {!showWorkbench ? (
        <PageScaffold
          wide
          header={
            <>
              <div className="mb-3">
                <BackLink label={t("projects.back")} onClick={back} />
              </div>
              <DetailHeader
                wash
                media={
                  <EntityAvatar
                    value={project.avatar}
                    name={project.name}
                    size={56}
                    fallback={<ProjectMark id={project.id} size={56} />}
                  />
                }
                title={project.name}
                badges={project.archived_at ? <Pill tone="neutral" size="sm">{t("projects.status.archived")}</Pill> : undefined}
                subtitle={project.description || undefined}
                meta={
                  <>
                    <span className="inline-flex items-center gap-1.5">
                      <UserAvatar name={creatorLabel} avatar={creator?.avatar} color={creator?.avatar_color} size={20} />
                      {t("projects.createdBy", { name: creatorLabel })}
                    </span>
                    <span>{t("projects.updated", { time: format.relative(project.updated_at) })}</span>
                  </>
                }
                actions={
                  <>
                    {!project.archived_at && canManage ? (
                      <>
                        <Button size="sm" variant="default" onClick={() => setEditing(true)}>
                          <Sparkles className="ic" aria-hidden="true" />
                          {t("projects.assignLead")}
                        </Button>
                        {canCreateTopic ? <NewTopicButton projectId={project.id} /> : null}
                      </>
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
        >
          {failure ? <ErrorNotice failure={failure} onRetry={reload} className="mb-3" /> : null}
          <ProjectOverviewTab
            project={project}
            linkedApps={wb.linkedApps}
            appOwners={wb.appOwners}
            appEnvRows={wb.appEnvRows}
            envKnown={envKnown}
            canManage={canManage}
            canCreateTopic={canCreateTopic}
          />
        </PageScaffold>
      ) : (
        <div className="flex h-full min-h-0 flex-col overflow-hidden">
          <ProjectWorkbenchBar
            project={project}
            activeView={activeView}
            viewOptions={viewOptions}
            onViewChange={(value) => setViewFor({ projectId, value })}
            hasLead={hasLead}
            canManage={canManage}
            narrow={narrow}
            leadDockOpen={leadDockOpen}
            onOpenLeadDock={() => setLeadDockOpen(true)}
            backlogCount={backlogCount}
            showBacklog={showBacklog}
            onToggleBacklog={() => setShowBacklog((v) => !v)}
            readyTodoCount={wb.readyTodoCount}
            dispatchingReady={wb.dispatchingReady}
            onDispatchReady={() => void wb.dispatchReady()}
            onNewTask={() => openNewTask("todo")}
            togglingPause={wb.togglingPause}
            onTogglePause={() => void wb.togglePause()}
            archiving={wb.archiving}
            onToggleArchived={() => void wb.toggleArchived()}
            onEdit={() => setEditing(true)}
          />

          {failure ? (
            <div className="flex-none px-4 pt-2">
              <ErrorNotice failure={failure} onRetry={reload} />
            </div>
          ) : null}

          <div
            data-lead-split=""
            className="flex min-h-0 flex-1 overflow-hidden"
            style={{ "--lead-w": `${leadDock.width}px` } as CSSProperties}
          >
            <div className={cn("project-pane flex min-h-0 min-w-0 flex-1 flex-col", activeView !== "lead" && "p-3 desk:p-4")}>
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
                <div className="min-h-0 flex-1 overflow-y-auto pr-0.5">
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
                    onOpenRun={openRunDetail}
                    onCreateTask={canManage && !project.archived_at ? () => openNewTask("todo") : undefined}
                  />
                </div>
              ) : (
                <div className="min-h-0 flex-1 overflow-y-auto pr-0.5">
                  <ProjectOverviewTab
                    project={project}
                    linkedApps={wb.linkedApps}
                    appOwners={wb.appOwners}
                    appEnvRows={wb.appEnvRows}
                    envKnown={envKnown}
                    canManage={canManage}
                    canCreateTopic={canCreateTopic}
                    showSummary
                  />
                </div>
              )}
            </div>

            {showDockedLead ? (
              <aside
                className="relative flex h-full min-h-0 flex-none flex-col border-l border-line-soft"
                style={{ width: "min(var(--lead-w, 440px), 65%, calc(100% - 320px))" }}
              >
                <ProjectLeadSplitter width={leadDock.width} onResize={leadDock.resize} />
                <ProjectLeadRoom
                  config={session.config}
                  project={project}
                  stream={stream}
                  agents={agentsState.data ?? []}
                  members={members}
                  machines={machinesState.data ?? []}
                  currentUserId={session.user?.id ?? null}
                  onOpenTaskTopic={openTaskTopic}
                  onOpenRun={openRunDetail}
                  onCreateTask={canManage && !project.archived_at ? () => openNewTask("todo") : undefined}
                  onCollapse={() => setLeadDockOpen(false)}
                />
              </aside>
            ) : null}
          </div>
        </div>
      )}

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
        stream={stream}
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
        onOpenRun={(topicId, runId) => openRunDetail(topicId, runId)}
      />

      {openRun ? (
        <RunDetailDialog
          key={openRun.runId}
          config={session.config}
          topicId={openRun.topicId}
          runId={openRun.runId}
          participants={openRun.participants}
          onClose={() => setOpenRun(null)}
        />
      ) : null}
    </>
  );
}
