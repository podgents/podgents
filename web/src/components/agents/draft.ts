import type {
  Agent,
  AgentRuntimeKind,
  AgentTool,
  AgentWrite,
  FailoverPolicy,
  RuntimePoolWrite,
  RuntimeSkillToggle,
  SchedulingMode,
  VariableOperation,
  Visibility,
} from "@/lib/catalog";
import { formatLaunchArgs, parseLaunchArgs } from "./launchArgs";

/**
 * Local draft and diff computation for agent configuration.
 *
 * A draft only describes what to save: existing secret values never enter the draft
 * (`value` is empty, `mode=keep`); a replacement writes a new value, and clearing uses
 * `mode=clear`. The save request turns the draft into keep/set/clear operations, and
 * masked values are never written back.
 */

export type VariableMode = VariableOperation;

export interface VariableDraft {
  key: string;
  secret: boolean;
  configured: boolean;
  mode: VariableMode;
  value: string;
}

export interface RuntimeSlotDraft {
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
  launchArgs: string;
}

export interface RuntimePoolDraft {
  scheduling_mode: SchedulingMode;
  failover: FailoverPolicy;
  slots: RuntimeSlotDraft[];
}

export interface AgentDraft {
  name: string;
  /** One-line responsibility; topic member lists include it in the prompt. */
  description: string;
  visibility: Visibility;
  runtime_kind: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model: string;
  thinking_level: string;
  fast_mode: boolean;
  role_prompt: string;
  work_dir: string;
  /** Editable text for custom launch args; parsed into an array on save, see launchArgs.ts. */
  launchArgs: string;
  runtime_pool: RuntimePoolDraft;
  enabled: boolean;
  skills: string[];
  followLatestSkills: string[];
  /** Runtime skill toggles; an empty array keeps the tool default (all enabled). */
  runtimeSkills: RuntimeSkillToggle[];
  mcp: string[];
  variables: VariableDraft[];
  avatar: string;
}

export function defaultFailoverPolicy(): FailoverPolicy {
  return {
    enabled: true,
    allow_cross_tool: true,
    max_attempts: 3,
    cooldown_seconds: 300,
  };
}

export function createRuntimeSlotDraft(
  overrides: Partial<RuntimeSlotDraft> = {},
  index = 0,
): RuntimeSlotDraft {
  const suffix = Math.random().toString(36).slice(2, 6);
  return {
    id: overrides.id ?? (index === 0 ? "primary" : `slot-${index + 1}-${suffix}`),
    enabled: overrides.enabled ?? true,
    priority: overrides.priority ?? index,
    weight: overrides.weight ?? 1,
    runtime_kind: overrides.runtime_kind ?? "machine",
    machine_id: overrides.machine_id ?? "",
    tool: overrides.tool ?? "claude-code",
    model: overrides.model ?? "",
    thinking_level: overrides.thinking_level ?? "",
    fast_mode: overrides.fast_mode ?? false,
    launchArgs: overrides.launchArgs ?? "",
  };
}

function defaultRuntimePoolDraft(primary?: Partial<RuntimeSlotDraft>): RuntimePoolDraft {
  return {
    scheduling_mode: "priority",
    failover: defaultFailoverPolicy(),
    slots: [createRuntimeSlotDraft({ id: "primary", priority: 0, weight: 1, ...primary }, 0)],
  };
}

/** Empty draft for a new agent: only the basics; the rest is filled in on the config page. */
export function emptyDraft(): AgentDraft {
  return {
    name: "",
    description: "",
    visibility: "private",
    runtime_kind: "machine",
    machine_id: "",
    tool: "claude-code",
    model: "",
    thinking_level: "",
    fast_mode: false,
    role_prompt: "",
    work_dir: "",
    launchArgs: "",
    runtime_pool: defaultRuntimePoolDraft(),
    enabled: true,
    skills: [],
    followLatestSkills: [],
    runtimeSkills: [],
    mcp: [],
    variables: [],
    avatar: "",
  };
}

function poolFromAgent(agent: Agent): RuntimePoolDraft {
  const pool = agent.runtime_pool;
  if (pool && pool.slots && pool.slots.length > 0) {
    return {
      scheduling_mode: pool.scheduling_mode || "priority",
      failover: {
        enabled: pool.failover?.enabled ?? true,
        allow_cross_tool: pool.failover?.allow_cross_tool ?? true,
        max_attempts: pool.failover?.max_attempts || 3,
        cooldown_seconds: pool.failover?.cooldown_seconds ?? 300,
      },
      slots: pool.slots.map((slot, index) => ({
        id: slot.id || (index === 0 ? "primary" : `slot-${index + 1}`),
        enabled: slot.enabled ?? true,
        priority: slot.priority ?? index,
        weight: slot.weight > 0 ? slot.weight : 1,
        runtime_kind: slot.runtime_kind || "machine",
        machine_id: slot.machine_id || "",
        tool: slot.tool || agent.tool,
        model: slot.model || "",
        thinking_level: slot.thinking_level ?? "",
        fast_mode: slot.fast_mode ?? false,
        launchArgs: formatLaunchArgs(slot.launch_args ?? []),
      })),
    };
  }
  return defaultRuntimePoolDraft({
    runtime_kind: agent.runtime_kind ?? "machine",
    machine_id: agent.machine_id,
    tool: agent.tool,
    model: agent.model,
    thinking_level: agent.thinking_level ?? "",
    fast_mode: agent.fast_mode ?? false,
    launchArgs: formatLaunchArgs(agent.launch_args ?? []),
  });
}

export function draftFrom(agent: Agent): AgentDraft {
  return {
    name: agent.name,
    description: agent.description ?? "",
    visibility: agent.visibility,
    runtime_kind: agent.runtime_kind ?? "machine",
    machine_id: agent.machine_id,
    tool: agent.tool,
    model: agent.model,
    thinking_level: agent.thinking_level ?? "",
    fast_mode: agent.fast_mode ?? false,
    role_prompt: agent.role_prompt,
    work_dir: agent.work_dir,
    launchArgs: formatLaunchArgs(agent.launch_args ?? []),
    runtime_pool: poolFromAgent(agent),
    enabled: agent.enabled,
    skills: agent.skills.map((skill) => skill.id),
    followLatestSkills: agent.skills.filter((skill) => skill.follow_latest).map((skill) => skill.id),
    runtimeSkills: agent.runtime_skills ?? [],
    mcp: agent.mcp_servers.map((server) => server.connection_id),
    avatar: agent.avatar ?? "",
    variables: agent.variables.map((variable) => ({
      key: variable.key,
      secret: variable.secret,
      configured: variable.configured,
      mode: "keep" as const,
      value: "",
    })),
  };
}

/**
 * Picks the canonical primary slot (lowest priority among enabled slots, else first slot)
 * and keeps top-level runtime fields synchronized with it.
 */
export function primaryPoolSlot(pool: RuntimePoolDraft): RuntimeSlotDraft | undefined {
  if (!pool.slots.length) return undefined;
  const enabled = pool.slots.filter((slot) => slot.enabled);
  const candidates = enabled.length > 0 ? enabled : pool.slots;
  return [...candidates].sort((a, b) => a.priority - b.priority)[0];
}

const RUNTIME_PRIMARY_KEYS: ReadonlySet<keyof AgentDraft> = new Set([
  "runtime_kind",
  "machine_id",
  "tool",
  "model",
  "thinking_level",
  "fast_mode",
  "launchArgs",
]);

/**
 * Applies a partial update to AgentDraft while keeping the top-level primary runtime fields
 * synchronized with slot 0 / the primary enabled slot in `runtime_pool`.
 */
export function applyDraftPatch(current: AgentDraft, patch: Partial<AgentDraft>): AgentDraft {
  const next: AgentDraft = { ...current, ...patch };
  if (patch.runtime_pool) {
    const primary = primaryPoolSlot(patch.runtime_pool);
    if (primary) {
      next.runtime_kind = primary.runtime_kind;
      next.machine_id = primary.runtime_kind === "official" ? "" : primary.machine_id;
      next.tool = primary.tool;
      next.model = primary.model;
      next.thinking_level = primary.thinking_level;
      next.fast_mode = primary.fast_mode;
      next.launchArgs = primary.launchArgs;
    }
    return next;
  }

  const touchedRuntime = (Object.keys(patch) as (keyof AgentDraft)[]).some((key) => RUNTIME_PRIMARY_KEYS.has(key));
  if (touchedRuntime) {
    const slots = current.runtime_pool.slots.length > 0
      ? current.runtime_pool.slots.map((slot, index) => {
          if (index !== 0) return { ...slot };
          return {
            ...slot,
            runtime_kind: next.runtime_kind,
            machine_id: next.runtime_kind === "official" ? "" : next.machine_id,
            tool: next.tool,
            model: next.model,
            thinking_level: next.thinking_level,
            fast_mode: next.fast_mode,
            launchArgs: next.launchArgs,
          };
        })
      : [
          createRuntimeSlotDraft({
            runtime_kind: next.runtime_kind,
            machine_id: next.runtime_kind === "official" ? "" : next.machine_id,
            tool: next.tool,
            model: next.model,
            thinking_level: next.thinking_level,
            fast_mode: next.fast_mode,
            launchArgs: next.launchArgs,
          }),
        ];
    next.runtime_pool = {
      ...current.runtime_pool,
      slots,
    };
  }
  return next;
}

function symmetricDifference(a: string[], b: string[]): number {
  const left = new Set(a);
  const right = new Set(b);
  let count = 0;
  for (const item of left) if (!right.has(item)) count += 1;
  for (const item of right) if (!left.has(item)) count += 1;
  return count;
}

function variablesChanged(base: VariableDraft[], next: VariableDraft[]): number {
  const baseByKey = new Map(base.map((variable) => [variable.key, variable]));
  const nextKeys = new Set(next.map((variable) => variable.key));
  let count = 0;
  for (const variable of next) {
    const previous = baseByKey.get(variable.key);
    if (!previous) {
      count += 1;
      continue;
    }
    if (previous.secret !== variable.secret) count += 1;
    else if (variable.mode !== "keep") count += 1;
  }
  for (const variable of base) {
    if (!nextKeys.has(variable.key)) count += 1;
  }
  return count;
}

function normalizedExtraPoolSignature(pool: RuntimePoolDraft): string {
  return JSON.stringify({
    scheduling_mode: pool.scheduling_mode,
    failover: pool.failover,
    primaryMeta: pool.slots[0]
      ? {
          id: pool.slots[0].id,
          enabled: pool.slots[0].enabled,
          priority: pool.slots[0].priority,
          weight: pool.slots[0].weight,
        }
      : null,
    extraSlots: pool.slots.slice(1).map((slot) => ({
      ...slot,
      launchArgs: parseLaunchArgs(slot.launchArgs).args,
    })),
  });
}

/** Count of unsaved items: one each per field, permission, skill, connection, variable, or pool policy/backup changes. */
export function countChanges(base: AgentDraft, draft: AgentDraft): number {
  let count = 0;
  if (base.name !== draft.name) count += 1;
  if (base.description !== draft.description) count += 1;
  if (base.visibility !== draft.visibility) count += 1;
  if (base.runtime_kind !== draft.runtime_kind) count += 1;
  if (base.machine_id !== draft.machine_id) count += 1;
  if (base.tool !== draft.tool) count += 1;
  if (base.model !== draft.model) count += 1;
  if (base.thinking_level !== draft.thinking_level) count += 1;
  if (base.fast_mode !== draft.fast_mode) count += 1;
  if (base.role_prompt !== draft.role_prompt) count += 1;
  if (base.work_dir !== draft.work_dir) count += 1;
  if (launchArgsChanged(base.launchArgs, draft.launchArgs)) count += 1;
  if (normalizedExtraPoolSignature(base.runtime_pool) !== normalizedExtraPoolSignature(draft.runtime_pool)) count += 1;
  if (base.enabled !== draft.enabled) count += 1;
  if (base.avatar !== draft.avatar) count += 1;
  count += symmetricDifference(base.skills, draft.skills);
  count += symmetricDifference(base.followLatestSkills, draft.followLatestSkills);
  count += runtimeSkillChanges(base.runtimeSkills, draft.runtimeSkills);
  count += symmetricDifference(base.mcp, draft.mcp);
  count += variablesChanged(base.variables, draft.variables);
  return count;
}

/** Runtime skills compare by path and toggle; renaming alone is not a change. */
function runtimeSkillChanges(base: RuntimeSkillToggle[], next: RuntimeSkillToggle[]): number {
  const baseByPath = new Map(base.map((item) => [item.path, item.enabled]));
  const nextByPath = new Map(next.map((item) => [item.path, item.enabled]));
  let count = 0;
  for (const [path, enabled] of nextByPath) {
    if (!baseByPath.has(path) || baseByPath.get(path) !== enabled) count += 1;
  }
  for (const path of baseByPath.keys()) {
    if (!nextByPath.has(path)) count += 1;
  }
  return count;
}

export function isDirty(base: AgentDraft, draft: AgentDraft): boolean {
  return countChanges(base, draft) > 0;
}

/** Launch args compare as parsed arrays; extra spaces or quote style are not a change. */
function launchArgsChanged(base: string, next: string): boolean {
  const before = parseLaunchArgs(base);
  const after = parseLaunchArgs(next);
  if (before.invalid || after.invalid) return base.trim() !== next.trim();
  return JSON.stringify(before.args) !== JSON.stringify(after.args);
}

const VARIABLE_KEY = /^[A-Za-z_][A-Za-z0-9_]{0,63}$/;

interface VariableIssue {
  index: number;
  reason: "invalid_key" | "duplicate_key" | "value_required";
}

export function variableIssues(variables: VariableDraft[]): VariableIssue[] {
  const seen = new Set<string>();
  const issues: VariableIssue[] = [];
  variables.forEach((variable, index) => {
    const key = variable.key.trim();
    if (!VARIABLE_KEY.test(key)) {
      issues.push({ index, reason: "invalid_key" });
      return;
    }
    if (seen.has(key)) {
      issues.push({ index, reason: "duplicate_key" });
      return;
    }
    seen.add(key);
    if (variable.mode === "set" && variable.value === "") {
      issues.push({ index, reason: "value_required" });
    }
  });
  return issues;
}

function toRuntimePoolWrite(draft: AgentDraft): RuntimePoolWrite {
  const slots = draft.runtime_pool.slots.length > 0
    ? draft.runtime_pool.slots
    : [
        createRuntimeSlotDraft({
          runtime_kind: draft.runtime_kind,
          machine_id: draft.runtime_kind === "official" ? "" : draft.machine_id,
          tool: draft.tool,
          model: draft.model.trim(),
          thinking_level: draft.thinking_level,
          fast_mode: draft.fast_mode,
          launchArgs: draft.launchArgs,
        }),
      ];

  return {
    scheduling_mode: draft.runtime_pool.scheduling_mode,
    failover: {
      enabled: draft.runtime_pool.failover.enabled,
      allow_cross_tool: draft.runtime_pool.failover.allow_cross_tool,
      max_attempts: Math.max(1, draft.runtime_pool.failover.max_attempts || 3),
      cooldown_seconds: Math.max(0, draft.runtime_pool.failover.cooldown_seconds ?? 300),
    },
    slots: slots.map((slot, index) => {
      // When only 1 slot exists, prefer top-level draft runtime fields so direct top-level mutations always win.
      const source =
        slots.length === 1 && index === 0
          ? {
              ...slot,
              runtime_kind: draft.runtime_kind,
              machine_id: draft.runtime_kind === "official" ? "" : draft.machine_id,
              tool: draft.tool,
              model: draft.model,
              thinking_level: draft.thinking_level,
              fast_mode: draft.fast_mode,
              launchArgs: draft.launchArgs,
            }
          : slot;
      return {
        id: source.id || (index === 0 ? "primary" : `slot-${index + 1}`),
        enabled: source.enabled,
        priority: index,
        weight: Math.max(1, source.weight || 1),
        runtime_kind: source.runtime_kind,
        machine_id: source.runtime_kind === "official" ? "" : source.machine_id,
        tool: source.tool,
        model: source.model.trim(),
        thinking_level: source.thinking_level,
        fast_mode: source.fast_mode,
        launch_args: parseLaunchArgs(source.launchArgs).args,
      };
    }),
  };
}

/** Build the save request. Stale skills/connections are still submitted so the server rejects them instead of silently dropping them. */
export function toAgentWrite(draft: AgentDraft): AgentWrite {
  return {
    name: draft.name.trim(),
    description: draft.description.trim(),
    visibility: draft.visibility,
    runtime_kind: draft.runtime_kind,
    machine_id: draft.runtime_kind === "official" ? "" : draft.machine_id,
    tool: draft.tool,
    model: draft.model.trim(),
    thinking_level: draft.thinking_level,
    fast_mode: draft.fast_mode,
    role_prompt: draft.role_prompt,
    work_dir: draft.work_dir.trim(),
    launch_args: parseLaunchArgs(draft.launchArgs).args,
    runtime_pool: toRuntimePoolWrite(draft),
    skills: [...draft.skills],
    follow_latest_skills: draft.followLatestSkills.filter((id) => draft.skills.includes(id)),
    runtime_skills: draft.runtimeSkills.map((item) => ({ ...item })),
    mcp_servers: [...draft.mcp],
    variables: draft.variables.map((variable) => {
      const key = variable.key.trim();
      if (variable.mode === "clear") return { key, secret: variable.secret, operation: "clear" as const };
      if (variable.mode === "set") {
        return { key, secret: variable.secret, operation: "set" as const, value: variable.value };
      }
      // Unconfigured variables have no value to keep: the server requires a previous value for keep, so submit as clear.
      return { key, secret: variable.secret, operation: variable.configured ? ("keep" as const) : ("clear" as const) };
    }),
    enabled: draft.enabled,
    avatar: draft.avatar,
  };
}
