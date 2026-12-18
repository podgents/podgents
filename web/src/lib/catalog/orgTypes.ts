import type { VirtualDesktopPoolSummary } from "../vdesktop";
import type { MachineTool, RuntimeMCPServer, RuntimeSkill } from "./agentTypes";
import type { AgentTool, ToolQuota, Visibility } from "./tools";

/** Skills, work groups, projects, workspace links, and machine catalog contracts. */

export type SkillSource = "manual" | "repo" | "runtime" | "builtin";
export type ImportOnConflict = "fail" | "overwrite" | "rename" | "skip";

export interface SkillOrigin {
  kind?: SkillSource;
  provider?: string;
  url?: string;
  ref?: string;
  path?: string;
  package?: string;
  custom?: boolean;
  detected_from?: string;
  machine_id?: string;
  tool?: AgentTool;
}

export interface Skill {
  id: string;
  name: string;
  description?: string;
  content: string;
  version: number;
  source: SkillSource;
  is_builtin?: boolean;
  builtin_key?: string;
  origin?: SkillOrigin;
  auto_update: boolean;
  last_synced_at?: string;
  last_sync_status?: "ok" | "failed";
  last_sync_error?: string;
  last_checked_at?: string;
  update_available?: boolean;
  upstream_version?: string;
  upstream_hash?: string;
  last_check_error?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

export interface WorkGroupMember {
  id: string;
  name: string;
  enabled: boolean;
  available: boolean;
}

export type RoutingWhenKind = "outcome" | "judge" | "always";
export type RoutingAction = "handoff" | "choose" | "end" | "automation";

export interface RoutingRule {
  id: string;
  when: {
    kind: RoutingWhenKind;
    value?: string;
    condition?: string;
  };
  then: {
    action: RoutingAction;
    agent_ids: string[];
    automation_id?: string;
  };
}

export interface WorkGroup {
  id: string;
  name: string;
  description: string;
  group_prompt: string;
  members: WorkGroupMember[];
  first_handler_agent_id?: string;
  routing_rules: RoutingRule[];
  avatar: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  version: number;
  archived_at?: string;
  skipped_rules?: number;
}

export type TopicStatus = "todo" | "in_progress" | "awaiting_feedback" | "done" | "cancelled";

export interface ProjectTopic {
  id: string;
  title: string;
  visibility: Visibility;
  status: TopicStatus;
  created_at: string;
}

export interface Project {
  id: string;
  name: string;
  description: string;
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

/** Matches server-side project management authorization. */
export function canManageProject(
  session: { user?: { id: string } | null; role?: string | null; can: (point: string) => boolean },
  project: Pick<Project, "created_by">,
): boolean {
  if (!session.can("collab.project.manage")) return false;
  if (session.role === "admin" || session.role === "superadmin") return true;
  return Boolean(session.user?.id && project.created_by === session.user.id);
}

export interface WorkspaceLink {
  url: string;
  created_at?: string;
}

export type DaemonUpdateState =
  | "idle"
  | "pending"
  | "downloading"
  | "verifying"
  | "awaiting_approval"
  | "deferred"
  | "activating"
  | "failed"
  | "rolled_back"
  | "blocked";

export interface Machine {
  id: string;
  kind?: "user" | "desktop";
  owner_user_id?: string;
  owner_name?: string;
  revocation_reason?: "admin_revoked" | "user_disconnected" | "replaced" | "restored" | string;
  name: string;
  hostname?: string;
  os: string;
  arch: string;
  daemon_version?: string;
  daemon_state: "online" | "offline" | "unknown";
  last_seen_at?: string;
  tools: MachineTool[];
  tool_quotas?: ToolQuota[];
  runtime_skills: RuntimeSkill[];
  runtime_mcp_servers?: RuntimeMCPServer[];
  runtime_skills_probed_at?: string;
  tools_probed_at?: string;
  registrations: { workspace_id: string; state: "active" | "revoked" | "pending" }[];
  created_at: string;
  version: number;
  host_id?: string;
  update_capabilities?: string[];
  update_policy?: "unknown" | "auto" | "notify" | "off";
  desired_daemon_version?: string;
  update_state?: DaemonUpdateState;
  update_target_version?: string;
  update_error_code?: string;
  update_attempts?: number;
  update_deferred_seconds?: number;
  update_requested_at?: string;
  update_completed_at?: string;
  update_operation_id?: string;
  infra_version?: string;
  virtual_desktop?: {
    enabled: boolean;
    state: "off" | "preparing" | "starting" | "running" | "sleeping" | "error" | "unavailable";
    backend?: string;
    preferred_backend?: string;
    supported_backends?: string[];
    resolution?: string;
    profile?: string;
    idle_sleep_minutes?: number;
    mount_workspace?: boolean;
    image?: string;
    running_image?: string;
    image_digest?: string;
    progress?: number;
    error_reason?: string;
  };
  virtual_desktop_pool?: VirtualDesktopPoolSummary;
}
