import {
  createWorkspaceResourceClient,
  deleteJson,
  encodeSegment,
  getJson,
  patchJson,
  postJson,
  putJson,
  type ClientConfig,
} from "./api";
import type { TopicStatus, Visibility } from "./catalog";

export type ProjectStatus = "planned" | "active" | "paused" | "completed" | "cancelled";
export type ProjectDispatchMode = "review_before_dispatch" | "autonomous";
export type ProjectMemberRole = "worker" | "reviewer";
export type ProjectTaskStatus = "backlog" | "todo" | "in_progress" | "in_review" | "blocked" | "done" | "cancelled";
export type ProjectTaskPriority = "urgent" | "high" | "medium" | "low";

export interface ProjectRepository {
  name?: string;
  url: string;
  default_branch?: string;
}

export interface ProjectMember {
  agent_id: string;
  name?: string;
  avatar?: string;
  description?: string;
  role: ProjectMemberRole;
  enabled: boolean;
}

export interface ProjectMemberInput {
  agent_id: string;
  role?: ProjectMemberRole;
}

export interface ProjectTaskCounts {
  total: number;
  backlog: number;
  todo: number;
  in_progress: number;
  in_review: number;
  blocked: number;
  done: number;
  cancelled: number;
  running: number;
}

export interface ProjectTopic {
  id: string;
  title: string;
  visibility: Visibility;
  status: TopicStatus;
  created_at: string;
}

export interface Project {
  id: string;
  key?: string;
  name: string;
  description: string;
  status?: ProjectStatus;
  lead_agent_id?: string;
  lead_agent_name?: string;
  lead_agent_avatar?: string;
  lead_topic_id?: string;
  lead_delegated_by?: string;
  dispatch_mode?: ProjectDispatchMode;
  brief?: string;
  repositories?: ProjectRepository[];
  members?: ProjectMember[];
  max_parallel_tasks?: number;
  task_counts?: ProjectTaskCounts;
  links: string[];
  apps: string[];
  topics?: ProjectTopic[];
  avatar: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  version: number;
  archived_at?: string;
}

export interface ProjectWrite {
  name: string;
  key?: string;
  description?: string;
  status?: ProjectStatus;
  lead_agent_id?: string;
  dispatch_mode?: ProjectDispatchMode;
  brief?: string;
  repositories?: ProjectRepository[];
  members?: ProjectMemberInput[];
  max_parallel_tasks?: number;
  avatar?: string;
  links?: string[];
  apps?: string[];
}

export interface ProjectTaskActor {
  kind: "agent" | "user";
  id: string;
  name?: string;
  avatar?: string;
}

export interface ProjectTask {
  id: string;
  project_id: string;
  seq: number;
  key: string;
  parent_task_id?: string;
  title: string;
  spec: string;
  status: ProjectTaskStatus;
  priority: ProjectTaskPriority;
  assignee?: ProjectTaskActor;
  reviewer?: ProjectTaskActor;
  depends_on: string[];
  ready: boolean;
  blocked_by_count: number;
  topic_id?: string;
  running_agents?: string[];
  branch?: string;
  pr_url?: string;
  result_summary?: string;
  blocked_reason?: string;
  position: number;
  version: number;
  started_at?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
}

export interface ProjectTaskWrite {
  title: string;
  spec?: string;
  status?: ProjectTaskStatus;
  priority?: ProjectTaskPriority;
  parent_task_id?: string;
  assignee_kind?: "agent" | "user";
  assignee_id?: string;
  reviewer_kind?: "agent" | "user";
  reviewer_id?: string;
  depends_on?: string[];
  position?: number;
}

export interface ProjectTaskPatch {
  title?: string;
  spec?: string;
  status?: ProjectTaskStatus;
  priority?: ProjectTaskPriority;
  parent_task_id?: string;
  assignee_kind?: string;
  assignee_id?: string;
  reviewer_kind?: string;
  reviewer_id?: string;
  depends_on?: string[];
  branch?: string;
  pr_url?: string;
  result_summary?: string;
  blocked_reason?: string;
  position?: number;
}

export interface ProjectTaskDispatch {
  instruction?: string;
  force?: boolean;
}

export interface ProjectTaskReport {
  status?: "in_progress" | "in_review" | "blocked" | "done";
  branch?: string;
  pr_url?: string;
  result_summary?: string;
  blocked_reason?: string;
}

export interface DispatchReadyResult {
  dispatched: ProjectTask[];
  skipped: number;
}

export interface ProjectTaskListFilter {
  status?: ProjectTaskStatus;
  priority?: ProjectTaskPriority;
  assignee_id?: string;
  ready?: boolean;
}

export const PROJECT_STATUSES: readonly ProjectStatus[] = ["planned", "active", "paused", "completed", "cancelled"];
export const PROJECT_TASK_STATUSES: readonly ProjectTaskStatus[] = [
  "backlog",
  "todo",
  "in_progress",
  "in_review",
  "blocked",
  "done",
  "cancelled",
];
export const PROJECT_BOARD_COLUMNS: readonly ProjectTaskStatus[] = [
  "todo",
  "in_progress",
  "in_review",
  "blocked",
  "done",
];
export const PROJECT_TASK_PRIORITIES: readonly ProjectTaskPriority[] = ["urgent", "high", "medium", "low"];

const projectsClient = createWorkspaceResourceClient("/projects");

export const listProjects = (c: ClientConfig, ws: string, s?: AbortSignal, archived = false) =>
  projectsClient.list<Project[]>(c, ws, archived ? { archived: true } : undefined, s);
export const setProjectArchived = (c: ClientConfig, ws: string, id: string, archived: boolean) =>
  patchJson<Project>(c, projectsClient.item(ws, id, "/archive"), { archived });
export const getProject = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) =>
  projectsClient.get<Project>(c, ws, id, s);
export const createProject = (c: ClientConfig, ws: string, body: ProjectWrite) =>
  projectsClient.create<Project>(c, ws, body);
export const updateProject = (c: ClientConfig, ws: string, id: string, body: ProjectWrite, ifMatch: number) =>
  projectsClient.patch<Project>(c, ws, id, body, { ifMatch });
export const deleteProject = (c: ClientConfig, ws: string, id: string) => projectsClient.remove(c, ws, id);
export const linkProjectApp = (c: ClientConfig, ws: string, projectId: string, appId: string) =>
  putJson<Project>(c, projectsClient.item(ws, projectId, `/apps/${encodeSegment(appId)}`));
export const unlinkProjectApp = (c: ClientConfig, ws: string, projectId: string, appId: string) =>
  deleteJson<Project>(c, projectsClient.item(ws, projectId, `/apps/${encodeSegment(appId)}`));

export const listProjectTasks = (
  c: ClientConfig,
  ws: string,
  projectId: string,
  filter?: ProjectTaskListFilter,
  s?: AbortSignal,
) => {
  const params = new URLSearchParams();
  if (filter?.status) params.set("status", filter.status);
  if (filter?.priority) params.set("priority", filter.priority);
  if (filter?.assignee_id) params.set("assignee_id", filter.assignee_id);
  if (filter?.ready !== undefined) params.set("ready", String(filter.ready));
  const query = params.toString();
  return getJson<ProjectTask[]>(c, projectsClient.item(ws, projectId, `/tasks${query ? `?${query}` : ""}`), s);
};

export const getProjectTask = (c: ClientConfig, ws: string, projectId: string, taskId: string, s?: AbortSignal) =>
  getJson<ProjectTask>(c, projectsClient.item(ws, projectId, `/tasks/${encodeSegment(taskId)}`), s);

export const createProjectTask = (c: ClientConfig, ws: string, projectId: string, body: ProjectTaskWrite) =>
  postJson<ProjectTask>(c, projectsClient.item(ws, projectId, "/tasks"), body);

export const updateProjectTask = (
  c: ClientConfig,
  ws: string,
  projectId: string,
  taskId: string,
  body: ProjectTaskPatch,
  ifMatch?: number,
) =>
  patchJson<ProjectTask>(
    c,
    projectsClient.item(ws, projectId, `/tasks/${encodeSegment(taskId)}`),
    body,
    ifMatch !== undefined ? { ifMatch } : undefined,
  );

export const deleteProjectTask = (c: ClientConfig, ws: string, projectId: string, taskId: string) =>
  deleteJson<void>(c, projectsClient.item(ws, projectId, `/tasks/${encodeSegment(taskId)}`));

export const dispatchProjectTask = (
  c: ClientConfig,
  ws: string,
  projectId: string,
  taskId: string,
  body?: ProjectTaskDispatch,
) => postJson<ProjectTask>(c, projectsClient.item(ws, projectId, `/tasks/${encodeSegment(taskId)}/dispatch`), body ?? {});

export const dispatchReadyProjectTasks = (c: ClientConfig, ws: string, projectId: string) =>
  postJson<DispatchReadyResult>(c, projectsClient.item(ws, projectId, "/tasks/dispatch-ready"), {});

export const reportProjectTask = (
  c: ClientConfig,
  ws: string,
  projectId: string,
  taskId: string,
  body: ProjectTaskReport,
) => postJson<ProjectTask>(c, projectsClient.item(ws, projectId, `/tasks/${encodeSegment(taskId)}/report`), body);
