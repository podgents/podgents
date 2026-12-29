import { createWorkspaceResourceClient, deleteJson, encodeSegment, getJson, patchJson, postJson, putJson, wsGet, wsPost, wsPut, type ClientConfig } from "./api";
import type { BotSummary } from "./bot";
import type { Connection } from "./identity";
import type { AgentIntegrationSummary } from "./integrations";
import type { VirtualDesktopPoolSummary } from "./vdesktop";

/** Agent tools, agents, model service, skills, work groups, projects, machines, and catalog APIs. */

export type Visibility = "private" | "public";
export type VariableOperation = "keep" | "set" | "clear";
export type AgentTool = "claude-code" | "codex" | "pi" | "gemini" | "qoder" | "qoderclicn" | "cursor" | "codebuddy" | "qwen" | "kimi" | "copilot" | "opencode" | "deveco" | "codearts" | "openclaw" | "hermes" | "reasonix" | "kiro" | "traecli" | "grok" | "antigravity" | "qwenpaw" | "mcode" | "dsh" | "dim" | "zeroclaw" | "cline" | "kilo" | "goose" | "command-code" | "mistral-vibe" | "crush";
export type CapabilityStatus = "supported" | "unsupported";
export type QuotaKind = "subscription" | "api_credit" | "workspace_quota" | "local_estimate" | "unknown";
export type QuotaStatus = "ok" | "warning" | "exhausted" | "unavailable" | "unconfigured";

export interface ToolCapability { name: string; status: CapabilityStatus; note?: string; }
export interface ModelOption { id: string; label?: string; thinking_levels?: string[]; default_thinking_level?: string; fast_tier?: string; }
export interface QuotaWindow { key: string; label?: string; used_percent?: number; remaining_percent?: number; used?: number; limit?: number; remaining?: number; unit?: string; resets_at?: string; window_seconds?: number; }
export interface QuotaBalance { amount: number; limit?: number; used?: number; currency?: string; unlimited?: boolean; }
export interface ToolQuota { tool: AgentTool; provider?: string; kind: QuotaKind; plan?: string; status: QuotaStatus; windows: QuotaWindow[]; balance?: QuotaBalance; source?: string; detail?: string; detected_at: string; }

const TOOL_NAMES: Record<AgentTool, string> = {
  "claude-code": "Claude Code", codex: "Codex", pi: "Pi", gemini: "Gemini CLI", qoder: "Qoder CLI", qoderclicn: "Qoder CN CLI",
  cursor: "Cursor Agent", codebuddy: "CodeBuddy Code", qwen: "Qwen Code", kimi: "Kimi Code CLI", copilot: "GitHub Copilot CLI",
  opencode: "OpenCode", deveco: "DevEco Code", codearts: "CodeArts Agent", openclaw: "OpenClaw", hermes: "Hermes", reasonix: "Reasonix",
  kiro: "Kiro CLI", traecli: "TRAE CLI", grok: "Grok Build CLI", antigravity: "Antigravity", qwenpaw: "QwenPaw", mcode: "MiniMax Code",
  dsh: "DSH", dim: "DimCode", zeroclaw: "ZeroClaw", cline: "Cline CLI", kilo: "Kilo Code CLI", goose: "Goose", "command-code": "Command Code", "mistral-vibe": "Mistral Vibe", crush: "Crush",
};
export const AGENT_TOOLS: AgentTool[] = Object.keys(TOOL_NAMES) as AgentTool[];
export const TOOL_META: Record<AgentTool, { name: string }> = Object.fromEntries(AGENT_TOOLS.map((t) => [t, { name: TOOL_NAMES[t] }])) as Record<AgentTool, { name: string }>;

export type AgentConfigChange = "name" | "visibility" | "machine" | "tool" | "model" | "thinking" | "fast_mode" | "launch_args" | "runtime_pool" | "role_prompt" | "work_dir" | "enabled" | "permissions" | "skills" | "runtime_skills" | "mcp" | "variables";
export type SchedulingMode = "priority" | "round_robin" | "weighted" | "least_loaded" | "quota_aware";
export type AgentRuntimeKind = "machine" | "official" | "local";
export type ModelServiceAPI = "openai-completions" | "openai-responses" | "anthropic-messages";
export type ModelQuotaMode = "per_member" | "shared";
export type ModelQuotaPeriod = "day" | "week" | "month";

export interface AgentConfigVersion { version: number; created_by: string; created_at: string; current: boolean; restored_from?: number; changes: AgentConfigChange[]; }
export interface AgentSkillRef { id: string; name: string; version: number; latest_version?: number; follow_latest?: boolean; available: boolean; }
export interface RuntimeSkillToggle { tool: AgentTool; name: string; path: string; enabled: boolean; }
export interface RuntimeSkill { tool: AgentTool; name: string; description?: string; path: string; hash: string; updated_at?: string; }
export interface RuntimeMCPServer { tool: AgentTool; name: string; transport?: string; source?: string; }
export interface AgentMcpRef { connection_id: string; name: string; endpoint?: string; available: boolean; }
export interface AgentVariableRef { key: string; secret: boolean; configured: boolean; version?: number; }
export interface VariableWrite { key: string; secret?: boolean; operation?: VariableOperation; value?: string; }
export interface FailoverPolicy { enabled: boolean; allow_cross_tool: boolean; max_attempts: number; cooldown_seconds: number; }
export interface MachineTool { tool: AgentTool; installed: boolean; version?: string; authenticated?: boolean; version_supported?: boolean; reason?: string; capabilities?: ToolCapability[]; models?: ModelOption[]; quota?: ToolQuota; }
export interface AgentRuntime { machine_state: "online" | "offline" | "unknown" | "revoked" | "missing"; tool?: MachineTool; capabilities: ToolCapability[]; blockers: { field: string; reason: string; detail: string }[]; }
export interface WorkspaceModel { id: string; name?: string; reasoning?: boolean; vision?: boolean; context_window?: number; max_tokens?: number; thinking_levels?: string[]; }
export interface ModelServiceSummary { configured: boolean; api?: ModelServiceAPI; models: number; default_model?: string; }
export interface ModelService { base_url: string; api: ModelServiceAPI; models: WorkspaceModel[]; default_model: string; api_key_configured: boolean; updated_at?: string; }
export interface ModelServiceWrite extends Pick<ModelService, "base_url" | "api" | "models"> { default_model?: string; api_key?: string; }
export interface DirectModelPreset { id: string; label: string; model: string; runtime_kind?: AgentRuntimeKind; machine_id?: string; tool?: AgentTool; thinking_level?: string; fast_mode?: boolean; }
export interface DirectModelConfig { default_runtime_kind: AgentRuntimeKind; default_machine_id?: string; default_tool?: AgentTool; default_thinking_level?: string; default_fast_mode: boolean; default_model_id?: string; models: DirectModelPreset[]; service_models?: WorkspaceModel[]; updated_at?: string; }
export type DirectModelConfigWrite = Omit<DirectModelConfig, "updated_at" | "service_models">;
export interface DirectModelInput { preset_id?: string; runtime_kind?: AgentRuntimeKind; machine_id?: string; tool?: AgentTool; model?: string; thinking_level?: string; fast_mode?: boolean; }
export interface DirectModelInfo { agent_id: string; preset_id?: string; label: string; runtime_kind: AgentRuntimeKind; machine_id?: string; tool: AgentTool; model: string; thinking_level?: string; fast_mode: boolean; }
export interface ModelQuotaOverride { user_id: string; token_limit: number; }
export interface ModelQuotaWrite { enabled: boolean; mode: ModelQuotaMode; period: ModelQuotaPeriod; token_limit: number; overrides: ModelQuotaOverride[]; }
export interface ModelQuotaPolicy extends ModelQuotaWrite { updated_at?: string; }
export interface ModelUsageCounts { input_tokens: number; output_tokens: number; total_tokens: number; attempts: number; usage_samples: number; }
export interface ModelUsageMember extends ModelUsageCounts { user_id: string; name: string; token_limit: number; override: boolean; }
export interface ModelUsageModel extends ModelUsageCounts { model: string; }
export interface ModelUsage { policy: ModelQuotaPolicy; window: { from: string; to: string }; totals: ModelUsageCounts; members: ModelUsageMember[]; models: ModelUsageModel[]; }
export interface RuntimeSlotWrite { id: string; enabled: boolean; priority: number; weight: number; runtime_kind: AgentRuntimeKind; machine_id: string; tool: AgentTool; model?: string; thinking_level?: string; fast_mode?: boolean; launch_args?: string[]; }
export interface RuntimeSlot extends Omit<RuntimeSlotWrite, "model" | "thinking_level" | "fast_mode" | "launch_args"> { model: string; thinking_level: string; fast_mode: boolean; launch_args: string[]; runtime?: AgentRuntime; model_service?: ModelServiceSummary; quota?: ToolQuota; cooldown_until?: string; cooldown_reason?: string; failure_count?: number; }
export interface RuntimePool { scheduling_mode: SchedulingMode; failover: FailoverPolicy; slots: RuntimeSlot[]; }
export interface RuntimePoolWrite { scheduling_mode: SchedulingMode; failover: FailoverPolicy; slots: RuntimeSlotWrite[]; }
export interface Agent {
  id: string; name: string; description?: string; visibility: Visibility; public: boolean; enabled: boolean; config_version: number;
  runtime_kind?: AgentRuntimeKind; machine_id: string; tool: AgentTool; model: string; thinking_level: string; fast_mode: boolean;
  launch_args: string[]; runtime_pool?: RuntimePool; role_prompt: string; work_dir: string; my_permission_points: string[];
  grantable_permission_points: string[]; can_use: boolean; skills: AgentSkillRef[]; runtime_skills: RuntimeSkillToggle[];
  mcp_servers: AgentMcpRef[]; variables: AgentVariableRef[]; avatar: string; created_by: string; created_at: string; updated_at: string;
  archived_at?: string; runtime?: AgentRuntime; model_service?: ModelServiceSummary; bot?: BotSummary; integrations?: AgentIntegrationSummary[];
}
export const agentUsable = (agent: Agent): boolean => agent.enabled && agent.can_use;
export interface AgentWrite extends Pick<Agent, "name" | "description" | "runtime_kind" | "visibility" | "machine_id" | "tool">, Partial<Pick<Agent, "model" | "thinking_level" | "fast_mode" | "launch_args" | "role_prompt" | "work_dir" | "runtime_skills" | "enabled" | "avatar">> {
  runtime_pool?: RuntimePoolWrite; skills?: string[]; follow_latest_skills?: string[]; mcp_servers?: string[]; variables?: VariableWrite[];
}

export type SkillSource = "manual" | "repo" | "runtime" | "builtin";
export type ImportOnConflict = "fail" | "overwrite" | "rename" | "skip";
export type RoutingWhenKind = "outcome" | "judge" | "always";
export type RoutingAction = "handoff" | "choose" | "end" | "automation";
export type TopicStatus = "todo" | "in_progress" | "awaiting_feedback" | "done" | "cancelled";
export type DaemonUpdateState = "idle" | "pending" | "downloading" | "verifying" | "awaiting_approval" | "deferred" | "activating" | "failed" | "rolled_back" | "blocked";
export interface SkillOrigin { kind?: SkillSource; provider?: string; url?: string; ref?: string; path?: string; package?: string; custom?: boolean; detected_from?: string; machine_id?: string; tool?: AgentTool; }
export interface Skill {
  id: string; name: string; description?: string; content: string; version: number; source: SkillSource; is_builtin?: boolean; builtin_key?: string;
  origin?: SkillOrigin; auto_update: boolean; last_synced_at?: string; last_sync_status?: "ok" | "failed"; last_sync_error?: string;
  last_checked_at?: string; update_available?: boolean; upstream_version?: string; upstream_hash?: string; last_check_error?: string;
  created_by?: string; created_at: string; updated_at: string;
}
export interface WorkGroupMember { id: string; name: string; enabled: boolean; available: boolean; }
export interface RoutingRule { id: string; when: { kind: RoutingWhenKind; value?: string; condition?: string }; then: { action: RoutingAction; agent_ids: string[]; automation_id?: string }; }
export interface WorkGroup { id: string; name: string; description: string; group_prompt: string; members: WorkGroupMember[]; first_handler_agent_id?: string; routing_rules: RoutingRule[]; avatar: string; created_by: string; created_at: string; updated_at: string; version: number; archived_at?: string; skipped_rules?: number; }
export interface ProjectTopic { id: string; title: string; visibility: Visibility; status: TopicStatus; created_at: string; }
export interface Project { id: string; name: string; description: string; links: string[]; apps: string[]; topics?: ProjectTopic[]; avatar: string; created_by: string; created_at: string; updated_at: string; version: number; archived_at?: string; }
export const canManageProject = (s: { user?: { id: string } | null; role?: string | null; can: (p: string) => boolean }, p: Pick<Project, "created_by">): boolean =>
  s.can("collab.project.manage") && (s.role === "admin" || s.role === "superadmin" || Boolean(s.user?.id && p.created_by === s.user.id));
export interface WorkspaceLink { url: string; created_at?: string; }
export interface Machine {
  id: string; kind?: "user" | "desktop"; owner_user_id?: string; owner_name?: string; revocation_reason?: "admin_revoked" | "user_disconnected" | "replaced" | "restored" | string;
  name: string; hostname?: string; os: string; arch: string; daemon_version?: string; daemon_state: "online" | "offline" | "unknown";
  last_seen_at?: string; tools: MachineTool[]; tool_quotas?: ToolQuota[]; runtime_skills: RuntimeSkill[]; runtime_mcp_servers?: RuntimeMCPServer[];
  runtime_skills_probed_at?: string; tools_probed_at?: string; registrations: { workspace_id: string; state: "active" | "revoked" | "pending" }[];
  created_at: string; version: number; host_id?: string; update_capabilities?: string[]; update_policy?: "unknown" | "auto" | "notify" | "off";
  desired_daemon_version?: string; update_state?: DaemonUpdateState; update_target_version?: string; update_error_code?: string;
  update_attempts?: number; update_deferred_seconds?: number; update_requested_at?: string; update_completed_at?: string; update_operation_id?: string; infra_version?: string;
  virtual_desktop?: { enabled: boolean; state: "off" | "preparing" | "starting" | "running" | "sleeping" | "error" | "unavailable"; backend?: string; preferred_backend?: string; supported_backends?: string[]; resolution?: string; profile?: string; idle_sleep_minutes?: number; mount_workspace?: boolean; image?: string; running_image?: string; image_digest?: string; progress?: number; error_reason?: string };
  virtual_desktop_pool?: VirtualDesktopPoolSummary;
}

const agents = createWorkspaceResourceClient("/agents");
const skills = createWorkspaceResourceClient("/skills");
const workGroups = createWorkspaceResourceClient("/work-groups");
const projects = createWorkspaceResourceClient("/projects");
const machines = createWorkspaceResourceClient("/machines");

type AgentRestoreResult = Agent & { unrestored_secrets: string[] };
type AgentPermissionGrant = { agent_id: string; user_id: string; permission_points: string[]; grantable_permission_points: string[]; can_use: boolean; updated_at?: string };
type SkillImportRequest = { source: "repo" | "runtime"; url?: string; allow_custom?: boolean; machine_id?: string; path?: string; paths?: string[]; on_conflict?: ImportOnConflict };
type SkillImportResult = { status: "created" | "updated" | "skipped" | "conflict"; reason?: string; skill?: Skill; existing_skill_id?: string; existing_skill_name?: string; existing_skill_version?: number };
type SkillImportBatchResult = { items: { path: string; tool?: string; name?: string; result: Omit<SkillImportResult, "status"> & { status: SkillImportResult["status"] | "failed" } }[] };
type WorkGroupWrite = { name: string; description?: string; group_prompt?: string; members: string[]; first_handler_agent_id?: string; routing_rules?: RoutingRule[]; avatar?: string };
type ProjectWrite = { name: string; description?: string; avatar?: string; links?: string[]; apps?: string[] };

export const listAgents = (c: ClientConfig, ws: string, s?: AbortSignal, archived = false) => agents.list<Agent[]>(c, ws, archived ? { archived: true } : undefined, s);
export const listAgentsPage = (c: ClientConfig, ws: string, win: { limit?: number; cursor?: string }, s?: AbortSignal, archived = false) => agents.listPage<Agent[]>(c, ws, { limit: win.limit, cursor: win.cursor, archived: archived ? true : undefined }, s);
export const getAgent = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => agents.get<Agent>(c, ws, id, s);
export const createAgent = (c: ClientConfig, ws: string, body: AgentWrite) => agents.create<Agent>(c, ws, body);
export const updateAgent = (c: ClientConfig, ws: string, id: string, body: AgentWrite, ifMatch: number) => agents.put<Agent>(c, ws, id, body, { ifMatch });
export const listAgentVersions = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => getJson<AgentConfigVersion[]>(c, agents.item(ws, id, "/versions"), s);
export const duplicateAgent = (c: ClientConfig, ws: string, id: string) => postJson<Agent>(c, agents.item(ws, id, "/duplicate"));
export const setAgentArchived = (c: ClientConfig, ws: string, id: string, archived: boolean) => agents.patch<Agent>(c, ws, id, { archived });
export const restoreAgentVersion = (c: ClientConfig, ws: string, id: string, ver: number, ifMatch: number) => postJson<AgentRestoreResult>(c, agents.item(ws, id, `/versions/${ver}/restore`), undefined, { ifMatch });
export const setAgentPermissionGrant = (c: ClientConfig, ws: string, id: string, permissionPoints: string[]) => putJson<AgentPermissionGrant>(c, agents.item(ws, id, "/permissions"), { permission_points: permissionPoints });
export const getModelService = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<ModelService>(c, ws, "/model-service", undefined, s);
export const saveModelService = (c: ClientConfig, ws: string, body: ModelServiceWrite) => wsPut<ModelService>(c, ws, "/model-service", body);
export const testModelService = (c: ClientConfig, ws: string, body: ModelServiceWrite) => wsPost<{ ok: boolean; models: WorkspaceModel[] }>(c, ws, "/model-service/test", body);
export const getDirectModels = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<DirectModelConfig>(c, ws, "/direct-models", undefined, s);
export const saveDirectModels = (c: ClientConfig, ws: string, body: DirectModelConfigWrite) => wsPut<DirectModelConfig>(c, ws, "/direct-models", body);
export const getModelUsage = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<ModelUsage>(c, ws, "/model-usage", undefined, s);
export const saveModelQuota = (c: ClientConfig, ws: string, body: ModelQuotaWrite) => wsPut<ModelUsage>(c, ws, "/model-quota", body);

export const listSkills = (c: ClientConfig, ws: string, s?: AbortSignal) => skills.list<Skill[]>(c, ws, undefined, s);
export const createSkill = (c: ClientConfig, ws: string, body: { name: string; description?: string; content: string }) => skills.create<Skill>(c, ws, body);
export const updateSkill = (c: ClientConfig, ws: string, id: string, body: { name?: string; description?: string; content?: string; auto_update?: boolean }, ifMatch: number) => skills.patch<Skill>(c, ws, id, body, { ifMatch });
export const importSkill = (c: ClientConfig, ws: string, body: SkillImportRequest) => postJson<SkillImportResult>(c, skills.base(ws, "/import"), body);
export const importRuntimeSkills = (c: ClientConfig, ws: string, body: SkillImportRequest) => postJson<SkillImportBatchResult>(c, skills.base(ws, "/import"), body);
export const checkSkillUpdates = (c: ClientConfig, ws: string) => postJson<Skill[]>(c, skills.base(ws, "/check-updates"), {});
export const checkSkillUpdate = (c: ClientConfig, ws: string, id: string) => postJson<Skill>(c, skills.item(ws, id, "/check-update"), {});
export const applySkillUpdate = (c: ClientConfig, ws: string, id: string, ifMatch: number) => postJson<Skill>(c, skills.item(ws, id, "/update"), {}, { ifMatch });
export const linkSkillSource = (c: ClientConfig, ws: string, id: string, body: { url: string; allow_custom?: boolean }, ifMatch: number) => putJson<Skill>(c, skills.item(ws, id, "/source"), body, { ifMatch });
export const deleteSkill = (c: ClientConfig, ws: string, id: string, ifMatch: number) => skills.remove(c, ws, id, { ifMatch });
export const listRuntimeMCPServers = (c: ClientConfig, ws: string, machineId: string, s?: AbortSignal) => getJson<RuntimeMCPServer[]>(c, machines.item(ws, machineId, "/runtime-mcp-servers"), s);
export const listRuntimeSkills = (c: ClientConfig, ws: string, machineId: string, s?: AbortSignal) => getJson<RuntimeSkill[]>(c, machines.item(ws, machineId, "/runtime-skills"), s);

export const listWorkGroups = (c: ClientConfig, ws: string, s?: AbortSignal, archived = false) => workGroups.list<WorkGroup[]>(c, ws, archived ? { archived: true } : undefined, s);
export const setWorkGroupArchived = (c: ClientConfig, ws: string, id: string, archived: boolean) => patchJson<WorkGroup>(c, workGroups.item(ws, id, "/archive"), { archived });
export const createWorkGroup = (c: ClientConfig, ws: string, body: WorkGroupWrite) => workGroups.create<WorkGroup>(c, ws, body);
export const updateWorkGroup = (c: ClientConfig, ws: string, id: string, body: WorkGroupWrite, ifMatch: number) => workGroups.put<WorkGroup>(c, ws, id, body, { ifMatch });
export const duplicateWorkGroup = (c: ClientConfig, ws: string, id: string) => postJson<WorkGroup>(c, workGroups.item(ws, id, "/duplicate"));
export const deleteWorkGroup = (c: ClientConfig, ws: string, id: string) => workGroups.remove(c, ws, id);
export const listProjects = (c: ClientConfig, ws: string, s?: AbortSignal, archived = false) => projects.list<Project[]>(c, ws, archived ? { archived: true } : undefined, s);
export const setProjectArchived = (c: ClientConfig, ws: string, id: string, archived: boolean) => patchJson<Project>(c, projects.item(ws, id, "/archive"), { archived });
export const listWorkspaceLinks = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<WorkspaceLink[]>(c, ws, "/links", undefined, s);
export const getProject = (c: ClientConfig, ws: string, id: string, s?: AbortSignal) => projects.get<Project>(c, ws, id, s);
export const createProject = (c: ClientConfig, ws: string, body: ProjectWrite) => projects.create<Project>(c, ws, body);
export const updateProject = (c: ClientConfig, ws: string, id: string, body: ProjectWrite, ifMatch: number) => projects.patch<Project>(c, ws, id, body, { ifMatch });
export const deleteProject = (c: ClientConfig, ws: string, id: string) => projects.remove(c, ws, id);
export const linkProjectApp = (c: ClientConfig, ws: string, projectId: string, appId: string) => putJson<Project>(c, projects.item(ws, projectId, `/apps/${encodeSegment(appId)}`));
export const unlinkProjectApp = (c: ClientConfig, ws: string, projectId: string, appId: string) => deleteJson<Project>(c, projects.item(ws, projectId, `/apps/${encodeSegment(appId)}`));
export const listMachines = (c: ClientConfig, ws: string, s?: AbortSignal) => machines.list<Machine[]>(c, ws, undefined, s);
export const probeMachineTools = (c: ClientConfig, ws: string, id: string) => postJson<{ requested: boolean }>(c, machines.item(ws, id, "/tool-probe"));
export const listMcpConnections = (c: ClientConfig, ws: string, s?: AbortSignal) => wsGet<Connection[]>(c, ws, "/connections", undefined, s);
