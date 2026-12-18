import type { ConfirmBlock, FormBlock } from "../richBlocks";

/** Automation recipe, trigger, run, and shadow-evaluation contract types and presets. */

export type WorkflowStepKind = "agent" | "condition" | "loop" | "break" | "handoff" | "human_gate";

export interface WorkflowStep {
  id: string;
  kind: WorkflowStepKind;
  agent_id?: string;
  /** How an agent step picks its executor; handoff steps always use group rules. */
  target?: "first" | "fixed" | "rule";
  /** Handoff outcome or rule-step outcome. */
  outcome?: string;
  /** Handoff note; rule steps use it as context for the decision. */
  note?: string;
  instruction?: string;
  gate?: ConfirmBlock | FormBlock;
  condition?: string;
  max_iterations?: number;
  true_steps?: WorkflowStep[];
  false_steps?: WorkflowStep[];
  body?: WorkflowStep[];
}

export type WorkflowScheduleMode = "cron" | "at" | "interval";
export type WorkflowEvent = "topic.created" | "message.posted" | "handoff.created";

export interface WorkflowTrigger {
  kind: "manual" | "schedule" | "event";
  event?: WorkflowEvent;
  mode?: WorkflowScheduleMode;
  cron?: string;
  at?: string;
  interval_minutes?: number;
  timezone?: string;
}

export type WorkflowColor = "terra" | "jade" | "sky" | "amber" | "plum" | "sage";
export type WorkflowIcon =
  | "sparkles"
  | "bot"
  | "cloud"
  | "leaf"
  | "sun"
  | "moon"
  | "zap"
  | "globe"
  | "palette"
  | "code"
  | "chart"
  | "mail"
  | "bell"
  | "compass"
  | "hammer"
  | "rocket";

export type WorkflowRunStatus = "queued" | "running" | "waiting" | "succeeded" | "failed" | "cancelled";

export interface Workflow {
  id: string;
  workspace_id: string;
  work_group_id?: string;
  work_group_name?: string;
  bot_agent_id?: string;
  target_topic_id?: string;
  silent_on_no_reply?: boolean;
  slot_id?: string;
  name: string;
  description: string;
  icon: WorkflowIcon;
  color: WorkflowColor;
  enabled: boolean;
  /** Keep this automation's run topic out of topic lists; it stays reachable from the run record. */
  hide_topic?: boolean;
  trigger: WorkflowTrigger;
  steps: WorkflowStep[];
  next_run_at?: string;
  last_run_at?: string;
  last_run_status?: WorkflowRunStatus;
  run_count: number;
  created_by: string;
  created_at: string;
  updated_at: string;
  /** Set when the recipe is archived: the schedule stops, the definition and history stay. */
  archived_at?: string;
  version: number;
}

export interface WorkflowWrite {
  work_group_id: string;
  bot_agent_id?: string;
  target_topic_id?: string;
  silent_on_no_reply?: boolean;
  slot_id?: string;
  name: string;
  description: string;
  icon: WorkflowIcon;
  color: WorkflowColor;
  enabled: boolean;
  hide_topic?: boolean;
  trigger: WorkflowTrigger;
  steps: WorkflowStep[];
}

export interface WorkflowRun {
  id: string;
  workspace_id: string;
  workflow_id: string;
  status: WorkflowRunStatus;
  trigger: "manual" | "schedule" | "event" | "handoff";
  topic_id?: string;
  definition_version?: number;
  input: string;
  output: string;
  error: string;
  created_by?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  steps?: WorkflowRunStep[];
}

export interface WorkflowRunStep {
  id: string;
  step_id: string;
  parent_step_id?: string;
  kind: WorkflowStepKind;
  status: "running" | "waiting" | "succeeded" | "failed" | "skipped";
  message_id?: string;
  block_id?: string;
  result?: {
    actor_id: string;
    message_id: string;
    block_id: string;
    kind: "form" | "confirm";
    decision: "confirmed" | "submitted" | "cancelled";
    values?: Record<string, unknown>;
    note?: string;
  };
  iteration?: number;
  input?: string;
  output?: string;
  error?: string;
  decision_id?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
}

export type ShadowDraft = Pick<WorkflowWrite, "steps" | "work_group_id">;

export interface ShadowStep {
  step_id: string;
  kind: WorkflowStepKind;
  rounds?: number[];
  input?: string;
  target?: WorkflowStep["target"];
  agent_id?: string;
  outcome?: string;
  max_iterations?: number;
  decision?: boolean;
  source: "recorded" | "sample" | "local" | "fixed" | "unknown";
  excerpt?: string;
  match?: string;
  evidence_step?: number;
  no_match?: boolean;
  changed?: boolean;
}

export interface ShadowResult {
  run_id: string;
  definition_version: number;
  current_version: number;
  before: ShadowStep[];
  after: ShadowStep[];
  first_change?: number;
  first_divergence?: number;
  stopped?: "missing_sample" | "unknown_condition" | "shadow_limit";
}

export const WORKFLOW_COLORS: WorkflowColor[] = ["terra", "jade", "sky", "amber", "plum", "sage"];

export const WORKFLOW_ICONS: WorkflowIcon[] = [
  "sparkles",
  "bot",
  "cloud",
  "leaf",
  "sun",
  "moon",
  "zap",
  "globe",
  "palette",
  "code",
  "chart",
  "mail",
  "bell",
  "compass",
  "hammer",
  "rocket",
];

/** Common cron expressions exposed as presets; the editor still accepts a custom expression. */
export const CRON_PRESETS: { cron: string; key: string }[] = [
  { cron: "0 9 * * *", key: "automation.cron.daily9" },
  { cron: "0 9 * * 1-5", key: "automation.cron.weekdays9" },
  { cron: "0 18 * * 1-5", key: "automation.cron.weekdays18" },
  { cron: "0 10 * * 1", key: "automation.cron.monday10" },
  { cron: "0 18 * * 5", key: "automation.cron.friday18" },
  { cron: "0 * * * *", key: "automation.cron.hourly" },
];

export function cronPresetKey(cron: string | undefined): string | null {
  return CRON_PRESETS.find((preset) => preset.cron === (cron ?? "").trim())?.key ?? null;
}
