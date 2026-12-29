import {
  bundledThinkingLevelsOf,
  modelOptionOf,
  modelOptionsOf,
} from "@/components/agents/modelOptions";
import { activeMachines, usableTools } from "@/components/agents/runtime";
import {
  TOOL_META,
  type AgentRuntimeKind,
  type AgentTool,
  type DirectModelConfig,
  type DirectModelInfo,
  type DirectModelInput,
  type DirectModelPreset,
  type Machine,
  type ModelOption,
  type ModelService,
} from "@/lib/catalog";

/** Standard thinking levels offered as a fallback when no model catalog reports explicit options. */
export const FALLBACK_THINKING_LEVELS = ["low", "medium", "high", "xhigh"];

export interface DirectModelDraft {
  preset_id?: string;
  runtime_kind?: AgentRuntimeKind;
  machine_id?: string;
  tool?: AgentTool;
  model?: string;
  thinking_level?: string;
  fast_mode?: boolean;
}

export interface ResolvedDirectModelView {
  preset?: DirectModelPreset;
  label: string;
  runtime_kind: AgentRuntimeKind;
  machine_id: string;
  tool: AgentTool;
  model: string;
  thinking_level: string;
  fast_mode: boolean;
  machine?: Machine;
  availableModels: ModelOption[];
  thinkingLevels: string[];
  fastTier: string;
  customized: boolean;
}

/** Returns selectable models for a given runtime target. */
export function modelsForRuntime(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): ModelOption[] {
  if (runtimeKind === "official" || runtimeKind === "local") {
    return (modelService?.models ?? []).map((item) => ({
      id: item.id,
      label: item.name || item.id,
      thinking_levels: bundledThinkingLevelsOf(item),
    }));
  }
  const machine = machines?.find((item) => item.id === machineId);
  if (!machine || !tool) return [];
  return modelOptionsOf(machine.tools.find((entry) => entry.tool === tool));
}

/** Returns valid thinking levels for a specific model on the given runtime target. */
export function thinkingLevelsForModel(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  modelId: string,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): { levels: string[]; fastTier: string } {
  if (runtimeKind === "official" || runtimeKind === "local") {
    const wsModel = modelService?.models.find((item) => item.id === modelId);
    return {
      levels: bundledThinkingLevelsOf(wsModel),
      fastTier: "",
    };
  }
  const models = modelsForRuntime(runtimeKind, machineId, tool, machines, modelService);
  const selected = modelOptionOf(models, modelId);
  return {
    levels: selected?.thinking_levels ?? [],
    fastTier: selected?.fast_tier ?? "",
  };
}

/** Collects thinking level choices for a runtime target when no single model is locked yet. */
export function thinkingLevelsForRuntime(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): string[] {
  const models = modelsForRuntime(runtimeKind, machineId, tool, machines, modelService);
  const seen = new Set<string>();
  for (const model of models) {
    for (const level of model.thinking_levels ?? []) {
      if (level) seen.add(level);
    }
  }
  if (seen.size > 0) return Array.from(seen);
  return FALLBACK_THINKING_LEVELS;
}

/** Resolves effective runtime settings for a preset row inside workspace settings. */
export function resolvePresetRuntime(
  config: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode"
  >,
  preset: DirectModelPreset,
) {
  const runtime_kind: AgentRuntimeKind = preset.runtime_kind || config.default_runtime_kind || "machine";
  const machine_id =
    runtime_kind === "machine" ? (preset.machine_id ?? config.default_machine_id ?? "") : "";
  const tool: AgentTool =
    runtime_kind === "machine" ? (preset.tool || config.default_tool || "claude-code") : "pi";
  const thinking_level = preset.thinking_level ?? config.default_thinking_level ?? "";
  const fast_mode = preset.fast_mode !== undefined ? preset.fast_mode : config.default_fast_mode;
  return { runtime_kind, machine_id, tool, thinking_level, fast_mode };
}

/** Resolves a composer or topic direct-model draft against workspace defaults, machines, and model service. */
export function resolveDirectModelDraft(
  config: DirectModelConfig | null | undefined,
  draft: DirectModelDraft | null | undefined,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): ResolvedDirectModelView | null {
  if (!draft) return null;
  const preset = draft.preset_id
    ? config?.models.find((item) => item.id === draft.preset_id)
    : undefined;
  if (!preset && !draft.model) return null;

  const baseKind: AgentRuntimeKind =
    preset?.runtime_kind || config?.default_runtime_kind || "machine";
  const runtime_kind: AgentRuntimeKind = draft.runtime_kind || baseKind;

  const baseMachine =
    baseKind === "machine" ? (preset?.machine_id || config?.default_machine_id || "") : "";
  const machine_id =
    runtime_kind === "official"
      ? ""
      : runtime_kind === "local"
        ? (draft.machine_id ?? "")
        : draft.machine_id !== undefined
          ? draft.machine_id
          : runtime_kind === baseKind
            ? baseMachine
            : "";

  const baseTool: AgentTool =
    baseKind === "machine" ? (preset?.tool || config?.default_tool || "claude-code") : "pi";
  const tool: AgentTool =
    runtime_kind === "machine"
      ? (draft.tool || (runtime_kind === baseKind ? baseTool : firstUsableTool(machines, machine_id) || "claude-code"))
      : "pi";

  const baseModel = preset?.model || "";
  const model = draft.model !== undefined ? draft.model : baseModel;

  const baseThinking = preset?.thinking_level ?? config?.default_thinking_level ?? "";
  const thinking_level = draft.thinking_level !== undefined ? draft.thinking_level : baseThinking;

  const baseFast = preset?.fast_mode !== undefined ? preset.fast_mode : Boolean(config?.default_fast_mode);
  const fast_mode = draft.fast_mode !== undefined ? draft.fast_mode : baseFast;

  const availableModels = modelsForRuntime(runtime_kind, machine_id, tool, machines, modelService);
  const { levels, fastTier } = thinkingLevelsForModel(
    runtime_kind,
    machine_id,
    tool,
    model,
    machines,
    modelService,
  );
  const matchedOption = modelOptionOf(availableModels, model);
  const label =
    draft.model && draft.model !== baseModel
      ? (matchedOption?.label || draft.model)
      : (preset?.label || matchedOption?.label || model);

  const customized = Boolean(
    (draft.runtime_kind && draft.runtime_kind !== baseKind) ||
      (draft.machine_id !== undefined && draft.machine_id !== baseMachine) ||
      (draft.tool && draft.tool !== baseTool) ||
      (draft.model !== undefined && draft.model !== baseModel) ||
      (draft.thinking_level !== undefined && draft.thinking_level !== baseThinking) ||
      (draft.fast_mode !== undefined && draft.fast_mode !== baseFast),
  );

  return {
    preset,
    label,
    runtime_kind,
    machine_id,
    tool,
    model,
    thinking_level,
    fast_mode,
    machine: machines?.find((item) => item.id === machine_id),
    availableModels,
    thinkingLevels: levels,
    fastTier,
    customized,
  };
}

/** Converts a UI draft into the minimal DirectModelInput expected by POST/PATCH /topics. */
export function toDirectModelInput(draft: DirectModelDraft | null | undefined): DirectModelInput | undefined {
  if (!draft) return undefined;
  const input: DirectModelInput = {};
  if (draft.preset_id) input.preset_id = draft.preset_id;
  if (draft.runtime_kind) input.runtime_kind = draft.runtime_kind;
  if (draft.machine_id !== undefined) input.machine_id = draft.machine_id;
  if (draft.tool) input.tool = draft.tool;
  if (draft.model !== undefined && draft.model.trim()) input.model = draft.model.trim();
  if (draft.thinking_level !== undefined) input.thinking_level = draft.thinking_level;
  if (draft.fast_mode !== undefined) input.fast_mode = draft.fast_mode;
  if (!input.preset_id && !input.model) return undefined;
  return input;
}

/** Hydrates an editable draft from a persisted topic direct-model snapshot. */
export function draftFromTopicDirectModel(
  info: DirectModelInfo,
  config: DirectModelConfig | null | undefined,
): DirectModelDraft {
  const currentFast = Boolean(info.fast_mode);
  const preset = info.preset_id ? config?.models.find((item) => item.id === info.preset_id) : undefined;
  if (!preset) {
    return {
      runtime_kind: info.runtime_kind,
      machine_id: info.machine_id ?? "",
      tool: info.tool,
      model: info.model,
      thinking_level: info.thinking_level ?? "",
      fast_mode: currentFast,
    };
  }
  const base = resolvePresetRuntime(
    config ?? { default_runtime_kind: "machine", default_fast_mode: false },
    preset,
  );
  const draft: DirectModelDraft = { preset_id: preset.id };
  if (info.runtime_kind !== base.runtime_kind) draft.runtime_kind = info.runtime_kind;
  if ((info.machine_id ?? "") !== base.machine_id) draft.machine_id = info.machine_id ?? "";
  if (info.tool !== base.tool) draft.tool = info.tool;
  if (info.model !== preset.model) draft.model = info.model;
  if ((info.thinking_level ?? "") !== base.thinking_level) draft.thinking_level = info.thinking_level ?? "";
  if (currentFast !== Boolean(base.fast_mode)) draft.fast_mode = currentFast;
  return draft;
}

/** Generates a clean unique preset slug from a display name or model ID. */
export function slugifyPresetId(source: string, existingIds: Iterable<string>): string {
  const used = new Set(existingIds);
  const base =
    source
      .trim()
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, "-")
      .replace(/^-+|-+$/g, "")
      .slice(0, 48) || "model";
  if (!used.has(base)) return base;
  for (let i = 2; i < 1000; i += 1) {
    const candidate = `${base}-${i}`;
    if (!used.has(candidate)) return candidate;
  }
  return `${base}-${Date.now()}`;
}

/** Compact summary label for a preset's overridden runtime fields. */
export function presetOverrideSummary(
  preset: DirectModelPreset,
  machines: Machine[] | null | undefined,
  runtimeLabels: Record<AgentRuntimeKind, string>,
): string {
  const parts: string[] = [];
  if (preset.runtime_kind) parts.push(runtimeLabels[preset.runtime_kind]);
  if (preset.tool) parts.push(TOOL_META[preset.tool]?.name ?? preset.tool);
  if (preset.machine_id) {
    const name = machines?.find((item) => item.id === preset.machine_id)?.name;
    if (name) parts.push(name);
  }
  if (preset.thinking_level) parts.push(preset.thinking_level);
  if (preset.fast_mode !== undefined) parts.push(preset.fast_mode ? "fast" : "std");
  return parts.join(" · ");
}

function firstUsableTool(machines: Machine[] | null | undefined, machineId: string): AgentTool | undefined {
  const machine = activeMachines(machines).find((item) => item.id === machineId);
  return usableTools(machine)[0]?.tool;
}
