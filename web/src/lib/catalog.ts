import { request, requestPage, type ClientConfig } from "./api";
import type { BotSummary } from "./bot";
import type { Connection } from "./identity";
import type { AgentIntegrationSummary } from "./integrations";
import type { VirtualDesktopPoolSummary } from "./vdesktop";

/**
 * Contract mappings for agents, skills, work groups, projects, and machines.
 *
 * Fields map one-to-one to server JSON (Agent / Skill / WorkGroup / Project /
 * Machine in `contracts/api/v1/openapi.yaml`). Only fields consumed by the UI
 * are declared here; server rules are not duplicated. Permissions and usage
 * eligibility are still decided by the control plane.
 */

export type Visibility = "private" | "public";
export type AgentTool =
  | "claude-code"
  | "codex"
  | "pi"
  | "gemini"
  | "qoder"
  | "qoderclicn"
  | "cursor"
  | "codebuddy"
  | "qwen"
  | "kimi"
  | "copilot"
  | "opencode"
  | "deveco"
  | "codearts"
  | "openclaw"
  | "hermes"
  | "reasonix"
  | "kiro"
  | "traecli"
  | "grok"
  | "antigravity"
  | "qwenpaw"
  | "mcode"
  | "dsh"
  | "dim"
  | "zeroclaw"
  | "cline"
  | "kilo"
  | "goose"
  | "command-code"
  | "mistral-vibe"
  | "openhands";
export type VariableOperation = "keep" | "set" | "clear";

/** Stable identifier for what changed in a config version; the UI supplies localized labels. */
export type AgentConfigChange =
  | "name"
  | "visibility"
  | "machine"
  | "tool"
  | "model"
  | "thinking"
  | "fast_mode"
  | "launch_args"
  | "runtime_pool"
  | "role_prompt"
  | "work_dir"
  | "enabled"
  | "permissions"
  | "skills"
  | "runtime_skills"
  | "mcp"
  | "variables";

/**
 * A single agent config version record.
 *
 * `version` is only used to target a restore and to correlate run records;
 * the UI never shows it as "vN". A record is expressed as who changed what,
 * and when.
 */
export interface AgentConfigVersion {
  version: number;
  created_by: string;
  created_at: string;
  current: boolean;
  restored_from?: number;
  changes: AgentConfigChange[];
}

/** Restore result: the restored agent plus secret keys whose ciphertext is gone and must be re-entered. */
interface AgentRestoreResult extends Agent {
  unrestored_secrets: string[];
}

export interface AgentSkillRef {
  id: string;
  name: string;
  version: number;
  latest_version?: number;
  follow_latest?: boolean;
  available: boolean;
}

/** Runtime skill toggle owned by this agent only; it does not change the tool's local config. */
export interface RuntimeSkillToggle {
  tool: AgentTool;
  name: string;
  path: string;
  enabled: boolean;
}

/** Runtime skills reported by the machine (the tool's own directory or the shared Agent Skills library), without content. */
export interface RuntimeSkill {
  tool: AgentTool;
  name: string;
  description?: string;
  path: string;
  hash: string;
  updated_at?: string;
}

export interface AgentMcpRef {
  connection_id: string;
  name: string;
  endpoint?: string;
  available: boolean;
}

export interface AgentVariableRef {
  key: string;
  secret: boolean;
  configured: boolean;
  version?: number;
}

export interface VariableWrite {
  key: string;
  secret?: boolean;
  operation?: VariableOperation;
  value?: string;
}

export type CapabilityStatus = "supported" | "unsupported";

export interface ToolCapability {
  name: string;
  status: CapabilityStatus;
  note?: string;
}

/** Model and configurable options reported by the tool; fields match the server's `machine.ModelOption`. */
export interface ModelOption {
  id: string;
  label?: string;
  thinking_levels?: string[];
  default_thinking_level?: string;
  /** Non-empty means the model supports fast mode; the value is the tool-side tier id (e.g. Codex priority). */
  fast_tier?: string;
}

export type QuotaKind = "subscription" | "api_credit" | "workspace_quota" | "local_estimate" | "unknown";

export type QuotaStatus = "ok" | "warning" | "exhausted" | "unavailable" | "unconfigured";

export interface QuotaWindow {
  key: string;
  label?: string;
  used_percent?: number;
  remaining_percent?: number;
  used?: number;
  limit?: number;
  remaining?: number;
  unit?: string;
  resets_at?: string;
  window_seconds?: number;
}

export interface QuotaBalance {
  amount: number;
  limit?: number;
  used?: number;
  currency?: string;
  unlimited?: boolean;
}

export interface ToolQuota {
  tool: AgentTool;
  provider?: string;
  kind: QuotaKind;
  plan?: string;
  status: QuotaStatus;
  windows: QuotaWindow[];
  balance?: QuotaBalance;
  source?: string;
  detail?: string;
  detected_at: string;
}

export type SchedulingMode = "priority" | "round_robin" | "weighted" | "least_loaded" | "quota_aware";

export interface FailoverPolicy {
  enabled: boolean;
  allow_cross_tool: boolean;
  max_attempts: number;
  cooldown_seconds: number;
}

export interface RuntimeSlot {
  id: string;
  enabled: boolean;
  priority: number;
  weight: number;
  runtime_kind: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model: string;
  thinking_level: string;
  fast_mode: boolean;
  launch_args: string[];
  runtime?: AgentRuntime;
  model_service?: ModelServiceSummary;
  quota?: ToolQuota;
  cooldown_until?: string;
  cooldown_reason?: string;
  failure_count?: number;
}

export interface RuntimeSlotWrite {
  id: string;
  enabled: boolean;
  priority: number;
  weight: number;
  runtime_kind: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model?: string;
  thinking_level?: string;
  fast_mode?: boolean;
  launch_args?: string[];
}

export interface RuntimePool {
  scheduling_mode: SchedulingMode;
  failover: FailoverPolicy;
  slots: RuntimeSlot[];
}

export interface RuntimePoolWrite {
  scheduling_mode: SchedulingMode;
  failover: FailoverPolicy;
  slots: RuntimeSlotWrite[];
}

export interface MachineTool {
  tool: AgentTool;
  installed: boolean;
  version?: string;
  authenticated?: boolean;
  version_supported?: boolean;
  reason?: string;
  capabilities?: ToolCapability[];
  /** Model catalog reported by the tool; absent means it could not be read and the UI falls back to free input. */
  models?: ModelOption[];
  quota?: ToolQuota;
}

interface RuntimeBlocker {
  field: string;
  reason: string;
  detail: string;
}

type MachineState = "online" | "offline" | "unknown" | "revoked" | "missing";

export interface AgentRuntime {
  machine_state: MachineState;
  tool?: MachineTool;
  capabilities: ToolCapability[];
  blockers: RuntimeBlocker[];
}

/** Where the Agent executes: a user-connected machine with its own tool, or the platform Pi host. */
export type AgentRuntimeKind = "machine" | "official" | "local";

export type ModelServiceAPI = "openai-completions" | "openai-responses" | "anthropic-messages";

/** One selectable model of the workspace model service. */
export interface WorkspaceModel {
  id: string;
  name?: string;
  reasoning?: boolean;
  vision?: boolean;
  context_window?: number;
  max_tokens?: number;
  /** Levels the endpoint declares; empty means unreported and the standard set applies. */
  thinking_levels?: string[];
}

export interface ModelServiceSummary {
  configured: boolean;
  api?: ModelServiceAPI;
  models: number;
  default_model?: string;
}

export interface ModelService {
  base_url: string;
  api: ModelServiceAPI;
  models: WorkspaceModel[];
  default_model: string;
  api_key_configured: boolean;
  updated_at?: string;
}

export interface ModelServiceWrite {
  base_url: string;
  api: ModelServiceAPI;
  models: WorkspaceModel[];
  default_model?: string;
  api_key?: string;
}

/** How official model usage is capped: independently per member or from one shared pool. */
export type ModelQuotaMode = "per_member" | "shared";

/** Rolling window a quota measures: 24 hours / 7 days / 30 days ending now. */
export type ModelQuotaPeriod = "day" | "week" | "month";

export interface ModelQuotaOverride {
  user_id: string;
  /** Replaces the policy limit for this member; 0 means unlimited. */
  token_limit: number;
}

export interface ModelQuotaPolicy {
  enabled: boolean;
  mode: ModelQuotaMode;
  period: ModelQuotaPeriod;
  /** Token cap (input + output); 0 means unlimited. */
  token_limit: number;
  overrides: ModelQuotaOverride[];
  updated_at?: string;
}

export interface ModelQuotaWrite {
  enabled: boolean;
  mode: ModelQuotaMode;
  period: ModelQuotaPeriod;
  token_limit: number;
  overrides: ModelQuotaOverride[];
}

/** Token counts of official model attempts; usage_samples < attempts means some attempts did not report usage. */
export interface ModelUsageCounts {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
  attempts: number;
  usage_samples: number;
}

export interface ModelUsageMember extends ModelUsageCounts {
  user_id: string;
  name: string;
  /** Effective per-member cap; 0 means unlimited or not applicable in shared mode. */
  token_limit: number;
  override: boolean;
}

export interface ModelUsageModel extends ModelUsageCounts {
  model: string;
}

export interface ModelUsage {
  policy: ModelQuotaPolicy;
  window: { from: string; to: string };
  totals: ModelUsageCounts;
  members: ModelUsageMember[];
  models: ModelUsageModel[];
}

export interface Agent {
  id: string;
  name: string;
  /** One-line responsibility shown in member lists and the agent list. */
  description?: string;
  visibility: Visibility;
  public: boolean;
  enabled: boolean;
  config_version: number;
  /** Older control planes omit this; missing means "machine". */
  runtime_kind?: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model: string;
  thinking_level: string;
  fast_mode: boolean;
  /** Custom launch args appended one by one to the end of the tool command line. */
  launch_args: string[];
  runtime_pool?: RuntimePool;
  role_prompt: string;
  work_dir: string;
  /** This user's own operation grants for the agent; other users' grants are not returned. */
  my_permission_points: string[];
  /** Permission points the current user's role allows them to grant themselves. */
  grantable_permission_points: string[];
  /** Whether the current user can trigger this agent (usage eligibility, separate from grants). */
  can_use: boolean;
  skills: AgentSkillRef[];
  runtime_skills: RuntimeSkillToggle[];
  mcp_servers: AgentMcpRef[];
  variables: AgentVariableRef[];
  /** Avatar value (`set:`/`emoji:`/`upload:`; empty means unset). */
  avatar: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  /** Set when the agent is archived: config, versions and grants stay, the default list leaves it out. */
  archived_at?: string;
  runtime?: AgentRuntime;
  /** Present only for the official runtime: workspace model endpoint status. */
  model_service?: ModelServiceSummary;
  /** Lightweight Bot summary when Bot mode has been configured for this agent. */
  bot?: BotSummary;
  /** Lightweight external integrations summary hydrated on agent reads. */
  integrations?: AgentIntegrationSummary[];
}

/** Whether the viewer may put an agent into a topic or roster; the server rejects the rest. */
export function agentUsable(agent: Agent): boolean {
  return agent.enabled && agent.can_use;
}

export interface AgentWrite {
  name: string;
  description?: string;
  runtime_kind?: AgentRuntimeKind;
  visibility: Visibility;
  /** Resolved by the server for the official runtime; the client sends it for machine Agents. */
  machine_id: string;
  tool: AgentTool;
  model?: string;
  thinking_level?: string;
  fast_mode?: boolean;
  launch_args?: string[];
  runtime_pool?: RuntimePoolWrite;
  role_prompt?: string;
  work_dir?: string;
  skills?: string[];
  follow_latest_skills?: string[];
  runtime_skills?: RuntimeSkillToggle[];
  mcp_servers?: string[];
  variables?: VariableWrite[];
  enabled?: boolean;
  avatar?: string;
}

export type SkillSource = "manual" | "repo" | "runtime" | "builtin";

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
  /** When enabled the control plane pulls the latest content by source; always false for manual skills. */
  auto_update: boolean;
  /** Time of the last sync attempt (updated on both success and failure). */
  last_synced_at?: string;
  last_sync_status?: "ok" | "failed";
  /** Sync failure reason code; display only, never contains upstream text. */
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
  /** Set when the group is archived: roster, rules and existing topics stay, the default list leaves it out. */
  archived_at?: string;
  /** Automation rules left out of a duplicate because their recipe cannot run under the new group. */
  skipped_rules?: number;
}

interface WorkGroupWrite {
  name: string;
  description?: string;
  group_prompt?: string;
  members: string[];
  first_handler_agent_id?: string;
  routing_rules?: RoutingRule[];
  avatar?: string;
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
  /** Set when the project is archived: linked apps and topics stay, the default list leaves it out. */
  archived_at?: string;
}

interface ProjectWrite {
  name: string;
  description?: string;
  avatar?: string;
  /** Public links; when omitted the server keeps existing values, an empty array clears them. */
  links?: string[];
  /** Linked app IDs; when provided the server reconciles links atomically with project fields. */
  apps?: string[];
}

/** Matches server-side project management authorization: collab.project.manage plus creator or admin/superadmin role. */
export function canManageProject(
  session: { user?: { id: string } | null; role?: string | null; can: (point: string) => boolean },
  project: Pick<Project, "created_by">,
): boolean {
  if (!session.can("collab.project.manage")) return false;
  if (session.role === "admin" || session.role === "superadmin") return true;
  return Boolean(session.user?.id && project.created_by === session.user.id);
}

/**
 * Public link candidates already recorded in the workspace; auto-recorded when
 * a project saves links, so other projects can select them directly.
 */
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
  /** `user` for a Daemon the member connected, `desktop` for the one the desktop app carries. */
  kind?: "user" | "desktop";
  /** Member who owns a desktop local runtime. */
  owner_user_id?: string;
  owner_name?: string;
  /** Why a registration was revoked: admin_revoked, user_disconnected, replaced, or restored. */
  revocation_reason?: "admin_revoked" | "user_disconnected" | "replaced" | "restored" | string;
  /** User-editable display name. */
  name: string;
  /** Hostname self-reported by the daemon on connect; read-only, renaming does not change it. */
  hostname?: string;
  os: string;
  arch: string;
  daemon_version?: string;
  daemon_state: "online" | "offline" | "unknown";
  last_seen_at?: string;
  tools: MachineTool[];
  tool_quotas?: ToolQuota[];
  runtime_skills: RuntimeSkill[];
  /** Runtime MCP servers found by the last probe (name/transport/source only). */
  runtime_mcp_servers?: RuntimeMCPServer[];
  /** Completion time of the last on-demand probe; empty means it has not run yet. */
  runtime_skills_probed_at?: string;
  /** When the last requested tool re-detection came back; empty means it was never requested. */
  tools_probed_at?: string;
  registrations: { workspace_id: string; state: "active" | "revoked" | "pending" }[];
  created_at: string;
  version: number;
  /** Update channel: read-only mirror of local policy, desired version, and the latest update stage. */
  host_id?: string;
  update_capabilities?: string[];
  // Older control planes do not return these fields: treat missing values as "unknown/idle" and never claim "up to date".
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

function workspacePath(workspaceId: string, suffix = ""): string {
  return `/api/v1/workspaces/${encodeURIComponent(workspaceId)}${suffix}`;
}

// —— Agent ——

/** `archived` selects the set-aside list; the default list only carries agents in use. */
export function listAgents(config: ClientConfig, workspaceId: string, signal?: AbortSignal, archived = false) {
  const suffix = archived ? "?archived=true" : "";
  return request<Agent[]>(config, workspacePath(workspaceId, `/agents${suffix}`), { signal });
}

/** One window of the agent list, with the server's page headers and filter totals. */
export function listAgentsPage(
  config: ClientConfig,
  workspaceId: string,
  window: { limit?: number; cursor?: string },
  signal?: AbortSignal,
  archived = false,
) {
  const query = new URLSearchParams();
  if (window.limit !== undefined) query.set("limit", String(window.limit));
  if (window.cursor) query.set("cursor", window.cursor);
  if (archived) query.set("archived", "true");
  const suffix = query.toString() ? `?${query.toString()}` : "";
  return requestPage<Agent[]>(config, workspacePath(workspaceId, `/agents${suffix}`), { signal });
}

export function getAgent(config: ClientConfig, workspaceId: string, agentId: string, signal?: AbortSignal) {
  return request<Agent>(config, workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}`), { signal });
}

export function createAgent(config: ClientConfig, workspaceId: string, body: AgentWrite) {
  return request<Agent>(config, workspacePath(workspaceId, "/agents"), { method: "POST", body });
}

export function updateAgent(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  body: AgentWrite,
  ifMatch: number,
) {
  return request<Agent>(config, workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}`), {
    method: "PUT",
    body,
    ifMatch,
  });
}

/** Config version records (newest first): only answers who changed what, and when. */
export function listAgentVersions(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  signal?: AbortSignal,
) {
  return request<AgentConfigVersion[]>(
    config,
    workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}/versions`),
    { signal },
  );
}

/** Copy the saved configuration into a new agent; secrets are kept only as unset keys. */
export function duplicateAgent(config: ClientConfig, workspaceId: string, agentId: string) {
  return request<Agent>(config, workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}/duplicate`), {
    method: "POST",
  });
}

/** Archive or restore an agent: only the archived marker changes; the configuration stays as it is. */
export function setAgentArchived(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  archived: boolean,
) {
  return request<Agent>(config, workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}`), {
    method: "PATCH",
    body: { archived },
  });
}

/** Restore a historical config by appending a new version; history and in-flight runs are unaffected. */
export function restoreAgentVersion(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  version: number,
  ifMatch: number,
) {
  return request<AgentRestoreResult>(
    config,
    workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}/versions/${version}/restore`),
    { method: "POST", ifMatch },
  );
}

/** This user's operation grants for the agent: only their own record is readable/writable; the creator's grants are not shared. */
interface AgentPermissionGrant {
  agent_id: string;
  user_id: string;
  permission_points: string[];
  grantable_permission_points: string[];
  can_use: boolean;
  updated_at?: string;
}

export function setAgentPermissionGrant(
  config: ClientConfig,
  workspaceId: string,
  agentId: string,
  permissionPoints: string[],
) {
  return request<AgentPermissionGrant>(
    config,
    workspacePath(workspaceId, `/agents/${encodeURIComponent(agentId)}/permissions`),
    { method: "PUT", body: { permission_points: permissionPoints } },
  );
}

// —— Workspace model service (official runtime) ——

export function getModelService(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<ModelService>(config, workspacePath(workspaceId, "/model-service"), { signal });
}

export function saveModelService(config: ClientConfig, workspaceId: string, body: ModelServiceWrite) {
  return request<ModelService>(config, workspacePath(workspaceId, "/model-service"), { method: "PUT", body });
}

/**
 * Check the endpoint with the values currently in the form and return the models it reports.
 * The key may be left empty when one is already stored.
 */
export function testModelService(config: ClientConfig, workspaceId: string, body: ModelServiceWrite) {
  return request<{ ok: boolean; models: WorkspaceModel[] }>(
    config,
    workspacePath(workspaceId, "/model-service/test"),
    { method: "POST", body },
  );
}

export function getModelUsage(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<ModelUsage>(config, workspacePath(workspaceId, "/model-usage"), { signal });
}

export function saveModelQuota(config: ClientConfig, workspaceId: string, body: ModelQuotaWrite) {
  return request<ModelUsage>(config, workspacePath(workspaceId, "/model-quota"), { method: "PUT", body });
}

// —— Skill catalog ——

export function listSkills(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Skill[]>(config, workspacePath(workspaceId, "/skills"), { signal });
}

export function createSkill(
  config: ClientConfig,
  workspaceId: string,
  body: { name: string; description?: string; content: string },
) {
  return request<Skill>(config, workspacePath(workspaceId, "/skills"), { method: "POST", body });
}

export function updateSkill(
  config: ClientConfig,
  workspaceId: string,
  skillId: string,
  body: { name?: string; description?: string; content?: string; auto_update?: boolean },
  ifMatch: number,
) {
  return request<Skill>(config, workspacePath(workspaceId, `/skills/${encodeURIComponent(skillId)}`), {
    method: "PATCH",
    body,
    ifMatch,
  });
}

export type ImportOnConflict = "fail" | "overwrite" | "rename" | "skip";

interface SkillImportRequest {
  source: "repo" | "runtime";
  url?: string;
  allow_custom?: boolean;
  machine_id?: string;
  path?: string;
  /** Runtime-source batch import: submit multiple paths at once; the server fetches content from the machine in batches. */
  paths?: string[];
  on_conflict?: ImportOnConflict;
}

/** Batch import result: each item applies the name-conflict policy independently; one failure does not affect the others. */
interface SkillImportBatchItemResult extends Omit<SkillImportResult, "status"> {
  /** failed only appears in batch imports: a single failure does not stop other skills in the batch. */
  status: SkillImportResult["status"] | "failed";
}

interface SkillImportBatchResult {
  items: { path: string; tool?: string; name?: string; result: SkillImportBatchItemResult }[];
}

interface SkillImportResult {
  status: "created" | "updated" | "skipped" | "conflict";
  reason?: string;
  skill?: Skill;
  existing_skill_id?: string;
  existing_skill_name?: string;
  existing_skill_version?: number;
}

/** Import from a repository: name conflicts are reported per on_conflict instead of throwing. */
export function importSkill(config: ClientConfig, workspaceId: string, body: SkillImportRequest) {
  return request<SkillImportResult>(config, workspacePath(workspaceId, "/skills/import"), {
    method: "POST",
    body,
  });
}

/** Runtime skill batch import: returns a result per path. */
export function importRuntimeSkills(config: ClientConfig, workspaceId: string, body: SkillImportRequest) {
  return request<SkillImportBatchResult>(config, workspacePath(workspaceId, "/skills/import"), {
    method: "POST",
    body,
  });
}

export function checkSkillUpdates(config: ClientConfig, workspaceId: string) {
  return request<Skill[]>(config, workspacePath(workspaceId, "/skills/check-updates"), {
    method: "POST",
    body: {},
  });
}

export function checkSkillUpdate(config: ClientConfig, workspaceId: string, skillId: string) {
  return request<Skill>(config, workspacePath(workspaceId, `/skills/${encodeURIComponent(skillId)}/check-update`), {
    method: "POST",
    body: {},
  });
}

export function applySkillUpdate(config: ClientConfig, workspaceId: string, skillId: string, ifMatch: number) {
  return request<Skill>(config, workspacePath(workspaceId, `/skills/${encodeURIComponent(skillId)}/update`), {
    method: "POST",
    body: {},
    ifMatch,
  });
}

export function linkSkillSource(
  config: ClientConfig,
  workspaceId: string,
  skillId: string,
  body: { url: string; allow_custom?: boolean },
  ifMatch: number,
) {
  return request<Skill>(config, workspacePath(workspaceId, `/skills/${encodeURIComponent(skillId)}/source`), {
    method: "PUT",
    body,
    ifMatch,
  });
}

/** Runtime MCP servers discovered on the machine (name/transport/source only; secrets stay on the machine). */
export interface RuntimeMCPServer {
  tool: AgentTool;
  name: string;
  transport?: string;
  source?: string;
}

export function listRuntimeMCPServers(
  config: ClientConfig,
  workspaceId: string,
  machineId: string,
  signal?: AbortSignal,
) {
  return request<RuntimeMCPServer[]>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}/runtime-mcp-servers`),
    { signal },
  );
}

export function listRuntimeSkills(
  config: ClientConfig,
  workspaceId: string,
  machineId: string,
  signal?: AbortSignal,
) {
  return request<RuntimeSkill[]>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}/runtime-skills`),
    { signal },
  );
}

export function deleteSkill(config: ClientConfig, workspaceId: string, skillId: string, ifMatch: number) {
  return request<void>(config, workspacePath(workspaceId, `/skills/${encodeURIComponent(skillId)}`), {
    method: "DELETE",
    ifMatch,
  });
}

// —— Work groups ——

/** `archived` selects the set-aside list; the default list only carries groups in use. */
export function listWorkGroups(
  config: ClientConfig,
  workspaceId: string,
  signal?: AbortSignal,
  archived = false,
) {
  const suffix = archived ? "?archived=true" : "";
  return request<WorkGroup[]>(config, workspacePath(workspaceId, `/work-groups${suffix}`), { signal });
}

/** Archive or restore a work group: only the marker changes, the roster and rules stay. */
export function setWorkGroupArchived(
  config: ClientConfig,
  workspaceId: string,
  groupId: string,
  archived: boolean,
) {
  return request<WorkGroup>(
    config,
    workspacePath(workspaceId, `/work-groups/${encodeURIComponent(groupId)}/archive`),
    { method: "PATCH", body: { archived } },
  );
}

export function createWorkGroup(config: ClientConfig, workspaceId: string, body: WorkGroupWrite) {
  return request<WorkGroup>(config, workspacePath(workspaceId, "/work-groups"), { method: "POST", body });
}

export function updateWorkGroup(
  config: ClientConfig,
  workspaceId: string,
  groupId: string,
  body: WorkGroupWrite,
  ifMatch: number,
) {
  return request<WorkGroup>(config, workspacePath(workspaceId, `/work-groups/${encodeURIComponent(groupId)}`), {
    method: "PUT",
    body,
    ifMatch,
  });
}

/** Copy a work group's roster, prompt, first handler and routing rules into a new group. */
export function duplicateWorkGroup(config: ClientConfig, workspaceId: string, groupId: string) {
  return request<WorkGroup>(config, workspacePath(workspaceId, `/work-groups/${encodeURIComponent(groupId)}/duplicate`), {
    method: "POST",
  });
}

export function deleteWorkGroup(config: ClientConfig, workspaceId: string, groupId: string) {
  return request<void>(config, workspacePath(workspaceId, `/work-groups/${encodeURIComponent(groupId)}`), {
    method: "DELETE",
  });
}

// —— Projects ——

/** `archived` selects the set-aside list; the default list only carries projects in use. */
export function listProjects(config: ClientConfig, workspaceId: string, signal?: AbortSignal, archived = false) {
  const suffix = archived ? "?archived=true" : "";
  return request<Project[]>(config, workspacePath(workspaceId, `/projects${suffix}`), { signal });
}

/** Archive or restore a project: only the marker changes, linked apps and topics stay. */
export function setProjectArchived(
  config: ClientConfig,
  workspaceId: string,
  projectId: string,
  archived: boolean,
) {
  return request<Project>(config, workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}/archive`), {
    method: "PATCH",
    body: { archived },
  });
}

export function listWorkspaceLinks(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<WorkspaceLink[]>(config, workspacePath(workspaceId, "/links"), { signal });
}

export function getProject(config: ClientConfig, workspaceId: string, projectId: string, signal?: AbortSignal) {
  return request<Project>(config, workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}`), {
    signal,
  });
}

export function createProject(config: ClientConfig, workspaceId: string, body: ProjectWrite) {
  return request<Project>(config, workspacePath(workspaceId, "/projects"), { method: "POST", body });
}

export function updateProject(
  config: ClientConfig,
  workspaceId: string,
  projectId: string,
  body: ProjectWrite,
  ifMatch: number,
) {
  return request<Project>(config, workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}`), {
    method: "PATCH",
    body,
    ifMatch,
  });
}

export function deleteProject(config: ClientConfig, workspaceId: string, projectId: string) {
  return request<void>(config, workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}`), {
    method: "DELETE",
  });
}

/** Link an app; when the app catalog is not wired up the server returns `unavailable`. */
export function linkProjectApp(config: ClientConfig, workspaceId: string, projectId: string, appId: string) {
  return request<Project>(
    config,
    workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}/apps/${encodeURIComponent(appId)}`),
    { method: "PUT" },
  );
}

export function unlinkProjectApp(config: ClientConfig, workspaceId: string, projectId: string, appId: string) {
  return request<Project>(
    config,
    workspacePath(workspaceId, `/projects/${encodeURIComponent(projectId)}/apps/${encodeURIComponent(appId)}`),
    { method: "DELETE" },
  );
}

// —— Machines ——

export function listMachines(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Machine[]>(config, workspacePath(workspaceId, "/machines"), { signal });
}

/** Ask a machine to re-detect its tool catalog; the new models arrive with the next heartbeat, not in this response. */
export function probeMachineTools(config: ClientConfig, workspaceId: string, machineId: string) {
  return request<{ requested: boolean }>(
    config,
    workspacePath(workspaceId, `/machines/${encodeURIComponent(machineId)}/tool-probe`),
    { method: "POST" },
  );
}

export function listMcpConnections(config: ClientConfig, workspaceId: string, signal?: AbortSignal) {
  return request<Connection[]>(config, workspacePath(workspaceId, "/connections"), { signal });
}

/** Tool metadata (display name) from the `UI.TOOLS` prototype; not used for permission or status checks. */
export const TOOL_META: Record<AgentTool, { name: string }> = {
  "claude-code": { name: "Claude Code" },
  "codex": { name: "Codex" },
  "pi": { name: "Pi" },
  "gemini": { name: "Gemini CLI" },
  "qoder": { name: "Qoder CLI" },
  "qoderclicn": { name: "Qoder CN CLI" },
  "cursor": { name: "Cursor Agent" },
  "codebuddy": { name: "CodeBuddy Code" },
  "qwen": { name: "Qwen Code" },
  "kimi": { name: "Kimi Code CLI" },
  "copilot": { name: "GitHub Copilot CLI" },
  "opencode": { name: "OpenCode" },
  "deveco": { name: "DevEco Code" },
  "codearts": { name: "CodeArts Agent" },
  "openclaw": { name: "OpenClaw" },
  "hermes": { name: "Hermes" },
  "reasonix": { name: "Reasonix" },
  "kiro": { name: "Kiro CLI" },
  "traecli": { name: "TRAE CLI" },
  "grok": { name: "Grok Build CLI" },
  "antigravity": { name: "Antigravity" },
  "qwenpaw": { name: "QwenPaw" },
  "mcode": { name: "MiniMax Code" },
  "dsh": { name: "DSH" },
  "dim": { name: "DimCode" },
  "zeroclaw": { name: "ZeroClaw" },
  "cline": { name: "Cline CLI" },
  "kilo": { name: "Kilo Code CLI" },
  "goose": { name: "Goose" },
  "command-code": { name: "Command Code" },
  "mistral-vibe": { name: "Mistral Vibe" },
  "openhands": { name: "OpenHands" },
};

export const AGENT_TOOLS: AgentTool[] = [
  "claude-code",
  "codex",
  "pi",
  "gemini",
  "qoder",
  "qoderclicn",
  "cursor",
  "codebuddy",
  "qwen",
  "kimi",
  "copilot",
  "opencode",
  "deveco",
  "codearts",
  "openclaw",
  "hermes",
  "reasonix",
  "kiro",
  "traecli",
  "grok",
  "antigravity",
  "qwenpaw",
  "mcode",
  "dsh",
  "dim",
  "zeroclaw",
  "cline",
  "kilo",
  "goose",
  "command-code",
  "mistral-vibe",
  "openhands",
];
