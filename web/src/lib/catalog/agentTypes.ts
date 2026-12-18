import type { BotSummary } from "../bot";
import type { AgentIntegrationSummary } from "../integrations";
import type {
  AgentTool,
  ModelOption,
  ToolCapability,
  ToolQuota,
  VariableOperation,
  Visibility,
} from "./tools";

/** Agent, runtime pool, workspace model service, and runtime MCP contract types. */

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

export interface AgentConfigVersion {
  version: number;
  created_by: string;
  created_at: string;
  current: boolean;
  restored_from?: number;
  changes: AgentConfigChange[];
}

export interface AgentSkillRef {
  id: string;
  name: string;
  version: number;
  latest_version?: number;
  follow_latest?: boolean;
  available: boolean;
}

export interface RuntimeSkillToggle {
  tool: AgentTool;
  name: string;
  path: string;
  enabled: boolean;
}

export interface RuntimeSkill {
  tool: AgentTool;
  name: string;
  description?: string;
  path: string;
  hash: string;
  updated_at?: string;
}

export interface RuntimeMCPServer {
  tool: AgentTool;
  name: string;
  transport?: string;
  source?: string;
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

export type SchedulingMode = "priority" | "round_robin" | "weighted" | "least_loaded" | "quota_aware";

export interface FailoverPolicy {
  enabled: boolean;
  allow_cross_tool: boolean;
  max_attempts: number;
  cooldown_seconds: number;
}

export type AgentRuntimeKind = "machine" | "official" | "local";

export interface MachineTool {
  tool: AgentTool;
  installed: boolean;
  version?: string;
  authenticated?: boolean;
  version_supported?: boolean;
  reason?: string;
  capabilities?: ToolCapability[];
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

export type ModelServiceAPI = "openai-completions" | "openai-responses" | "anthropic-messages";

export interface WorkspaceModel {
  id: string;
  name?: string;
  reasoning?: boolean;
  vision?: boolean;
  context_window?: number;
  max_tokens?: number;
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

export type ModelQuotaMode = "per_member" | "shared";
export type ModelQuotaPeriod = "day" | "week" | "month";

export interface ModelQuotaOverride {
  user_id: string;
  token_limit: number;
}

export interface ModelQuotaPolicy {
  enabled: boolean;
  mode: ModelQuotaMode;
  period: ModelQuotaPeriod;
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

export interface Agent {
  id: string;
  name: string;
  description?: string;
  visibility: Visibility;
  public: boolean;
  enabled: boolean;
  config_version: number;
  runtime_kind?: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model: string;
  thinking_level: string;
  fast_mode: boolean;
  launch_args: string[];
  runtime_pool?: RuntimePool;
  role_prompt: string;
  work_dir: string;
  my_permission_points: string[];
  grantable_permission_points: string[];
  can_use: boolean;
  skills: AgentSkillRef[];
  runtime_skills: RuntimeSkillToggle[];
  mcp_servers: AgentMcpRef[];
  variables: AgentVariableRef[];
  avatar: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  archived_at?: string;
  runtime?: AgentRuntime;
  model_service?: ModelServiceSummary;
  bot?: BotSummary;
  integrations?: AgentIntegrationSummary[];
}

/** Reports whether the viewer may add an agent into a topic or roster. */
export function agentUsable(agent: Agent): boolean {
  return agent.enabled && agent.can_use;
}

export interface AgentWrite {
  name: string;
  description?: string;
  runtime_kind?: AgentRuntimeKind;
  visibility: Visibility;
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
