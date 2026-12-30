import { useCallback, useMemo, useState } from "react";

import { targetToneOf, type AppHealthTone } from "@/components/apps/shared";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  createProjectTask,
  dispatchProjectTask,
  dispatchReadyProjectTasks,
  setProjectArchived,
  updateProject,
  updateProjectTask,
  type Project,
  type ProjectStatus,
  type ProjectTask,
  type ProjectTaskStatus,
} from "@/lib/catalog";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";

export interface UseProjectWorkbenchParams {
  config: ClientConfig;
  workspaceId: string;
  projectId: string;
  project: Project | null;
  allProjects: Project[];
  canManage: boolean;
  tasks: ProjectTask[];
  setTasks: (updater: ProjectTask[] | ((prev: ProjectTask[] | null) => ProjectTask[] | null)) => void;
  reloadProject: () => void;
  reloadTasks: () => void;
  apps: App[];
  environments: Environment[];
  envByApp?: Map<string, Map<string, { states: string[] }>>;
}

/**
 * Encapsulates derived metrics and task/lifecycle actions for ProjectDetailPage.
 */
export function useProjectWorkbench({
  config,
  workspaceId,
  projectId,
  project,
  allProjects,
  canManage,
  tasks,
  setTasks,
  reloadProject,
  reloadTasks,
  apps,
  environments,
  envByApp,
}: UseProjectWorkbenchParams) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [archiving, setArchiving] = useState(false);
  const [togglingPause, setTogglingPause] = useState(false);
  const [dispatchingId, setDispatchingId] = useState<string | null>(null);
  const [dispatchingReady, setDispatchingReady] = useState(false);

  const appsById = useMemo(() => new Map(apps.map((app) => [app.id, app])), [apps]);
  const linkedApps = useMemo(
    () => (project?.apps ?? []).map((appId) => appsById.get(appId)).filter((app): app is App => Boolean(app)),
    [project?.apps, appsById],
  );

  const appEnvRows = useMemo(() => {
    const map = new Map<string, { id: string; name: string; tone: AppHealthTone }[]>();
    for (const app of linkedApps) {
      const perEnv = envByApp?.get(app.id);
      const rows = environments
        .filter((env) => perEnv?.has(env.id))
        .map((env) => ({
          id: env.id,
          name: env.name,
          tone: targetToneOf(perEnv?.get(env.id)?.states ?? []),
        }));
      map.set(app.id, rows);
    }
    return map;
  }, [linkedApps, environments, envByApp]);

  const appOwners = useMemo(() => {
    const owners = new Map<string, Array<{ id: string; name: string }>>();
    for (const item of allProjects) {
      for (const appId of item.apps) {
        owners.set(appId, [...(owners.get(appId) ?? []), { id: item.id, name: item.name }]);
      }
    }
    return owners;
  }, [allProjects]);

  const readyTodoCount = useMemo(
    () => tasks.filter((item) => item.status === "todo" && item.ready && item.assignee?.kind === "agent").length,
    [tasks],
  );
  const runningCount = useMemo(
    () => tasks.filter((item) => (item.running_agents?.length ?? 0) > 0).length,
    [tasks],
  );
  const doneCount = useMemo(() => tasks.filter((item) => item.status === "done").length, [tasks]);
  const activeTaskCount = useMemo(() => tasks.filter((item) => item.status !== "cancelled").length, [tasks]);

  const toastError = useCallback(
    (error: unknown) => {
      const fail = error instanceof ApiFailure ? error : null;
      toast({ message: fail ? t(fail.messageKey) : t("error.internal_error"), tone: "error" });
    },
    [t, toast],
  );

  const toggleArchived = useCallback(async () => {
    if (!project || !canManage || archiving) return;
    setArchiving(true);
    try {
      const saved = await setProjectArchived(config, workspaceId, project.id, !project.archived_at);
      toast({ message: t(saved.archived_at ? "projects.archive.done" : "projects.restore.done", { name: saved.name }) });
      reloadProject();
    } catch (error) {
      toastError(error);
    } finally {
      setArchiving(false);
    }
  }, [archiving, canManage, config, project, reloadProject, t, toast, toastError, workspaceId]);

  const togglePause = useCallback(async () => {
    if (!project || !canManage || togglingPause) return;
    const nextStatus: ProjectStatus = project.status === "paused" ? "active" : "paused";
    setTogglingPause(true);
    try {
      await updateProject(
        config,
        workspaceId,
        project.id,
        { name: project.name, description: project.description, avatar: project.avatar, status: nextStatus },
        project.version,
      );
      reloadProject();
    } catch (error) {
      toastError(error);
    } finally {
      setTogglingPause(false);
    }
  }, [canManage, config, project, reloadProject, toastError, togglingPause, workspaceId]);

  const moveTask = useCallback(
    async (taskId: string, nextStatus: ProjectTaskStatus) => {
      const previous = tasks;
      const target = previous.find((item) => item.id === taskId);
      if (!target || target.status === nextStatus) return;
      setTasks((cur) => (cur ?? []).map((item) => (item.id === taskId ? { ...item, status: nextStatus } : item)));
      try {
        const updated = await updateProjectTask(config, workspaceId, projectId, taskId, { status: nextStatus }, target.version);
        setTasks((cur) => (cur ?? []).map((item) => (item.id === taskId ? updated : item)));
      } catch (error) {
        setTasks(previous);
        toastError(error);
      }
    },
    [config, projectId, setTasks, tasks, toastError, workspaceId],
  );

  const quickCreateTask = useCallback(
    async (title: string) => {
      try {
        const created = await createProjectTask(config, workspaceId, projectId, { title, status: "todo" });
        setTasks((cur) => [...(cur ?? []), created]);
        toast({ message: t("projects.tasks.created") });
      } catch (error) {
        toastError(error);
      }
    },
    [config, projectId, setTasks, t, toast, toastError, workspaceId],
  );

  const dispatchTask = useCallback(
    async (task: ProjectTask) => {
      setDispatchingId(task.id);
      try {
        const updated = await dispatchProjectTask(config, workspaceId, projectId, task.id);
        setTasks((cur) => (cur ?? []).map((item) => (item.id === task.id ? updated : item)));
        toast({ message: t("projects.tasks.dispatched", { key: updated.key }) });
      } catch (error) {
        toastError(error);
      } finally {
        setDispatchingId(null);
      }
    },
    [config, projectId, setTasks, t, toast, toastError, workspaceId],
  );

  const dispatchReady = useCallback(async () => {
    if (dispatchingReady || !canManage) return;
    setDispatchingReady(true);
    try {
      const res = await dispatchReadyProjectTasks(config, workspaceId, projectId);
      if (res.dispatched.length > 0) {
        toast({ message: t("projects.tasks.dispatchedMany", { count: res.dispatched.length }) });
      }
      reloadTasks();
    } catch (error) {
      toastError(error);
    } finally {
      setDispatchingReady(false);
    }
  }, [canManage, config, dispatchingReady, projectId, reloadTasks, t, toast, toastError, workspaceId]);

  return {
    linkedApps,
    appEnvRows,
    appOwners,
    readyTodoCount,
    runningCount,
    doneCount,
    activeTaskCount,
    archiving,
    togglingPause,
    dispatchingId,
    dispatchingReady,
    toggleArchived,
    togglePause,
    moveTask,
    quickCreateTask,
    dispatchTask,
    dispatchReady,
  };
}
