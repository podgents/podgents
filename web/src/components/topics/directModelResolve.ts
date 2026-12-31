import {
  bundledThinkingLevelsOf,
  compatibleThinkingLevel,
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
  type WorkspaceModel,
} from "@/lib/catalog";

export interface DirectModelDraft {
  preset_id?: string;
  runtime_kind?: AgentRuntimeKind;
  machine_id?: string;
  tool?: AgentTool;
  model?: string;
  thinking_level?: string;
  fast_mode?: boolean;
}

export interface ModelCapabilities {
  option?: ModelOption;
  thinkingLevels: string[];
  defaultThinkingLevel: string;
  fastTier: string;
}

export interface RuntimeCapabilities {
  models: ModelOption[];
  thinkingLevels: string[];
  supportsFastMode: boolean;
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

/** Returns bundled-Pi workspace models from either full modelService or direct-models response. */
export function bundledModelsOf(
  config: Pick<DirectModelConfig, "service_models"> | null | undefined,
  modelService: ModelService | null | undefined,
): WorkspaceModel[] {
  if (modelService?.models?.length) return modelService.models;
  return config?.service_models ?? [];
}

/** Returns selectable models reported by a given runtime target. */
export function modelsForRuntime(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
  config?: Pick<DirectModelConfig, "service_models"> | null,
): ModelOption[] {
  if (runtimeKind === "official" || runtimeKind === "local") {
    return bundledModelsOf(config, modelService).map((item) => ({
      id: item.id,
      label: item.name || item.id,
      thinking_levels: bundledThinkingLevelsOf(item),
    }));
  }
  const machine = machines?.find((item) => item.id === machineId);
  if (!machine || !tool) return [];
  return modelOptionsOf(machine.tools.find((entry) => entry.tool === tool));
}

/** Returns exact thinking levels and fast-tier support for a specific model on a runtime target. */
export function modelCapabilitiesOf(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  modelId: string,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
  config?: Pick<DirectModelConfig, "service_models"> | null,
): ModelCapabilities {
  if (runtimeKind === "official" || runtimeKind === "local") {
    const wsModels = bundledModelsOf(config, modelService);
    const wsModel = wsModels.find((item) => item.id === modelId);
    const levels = bundledThinkingLevelsOf(wsModel);
    return {
      option: wsModel ? { id: wsModel.id, label: wsModel.name || wsModel.id, thinking_levels: levels } : undefined,
      thinkingLevels: levels,
      defaultThinkingLevel: "",
      fastTier: "",
    };
  }
  const models = modelsForRuntime(runtimeKind, machineId, tool, machines, modelService, config);
  const selected = modelOptionOf(models, modelId);
  return {
    option: selected,
    thinkingLevels: selected?.thinking_levels ?? [],
    defaultThinkingLevel: selected?.default_thinking_level ?? "",
    fastTier: selected?.fast_tier ?? "",
  };
}

/** Collects models, thinking levels, and fast-mode availability for a runtime target. */
export function runtimeCapabilitiesOf(
  runtimeKind: AgentRuntimeKind,
  machineId: string,
  tool: AgentTool | undefined,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
  config?: Pick<DirectModelConfig, "service_models"> | null,
): RuntimeCapabilities {
  const models = modelsForRuntime(runtimeKind, machineId, tool, machines, modelService, config);
  const seen = new Set<string>();
  let supportsFastMode = false;
  for (const model of models) {
    for (const level of model.thinking_levels ?? []) {
      if (level) seen.add(level);
    }
    if (runtimeKind === "machine" && model.fast_tier) {
      supportsFastMode = true;
    }
  }
  return {
    models,
    thinkingLevels: Array.from(seen),
    supportsFastMode,
  };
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
  const fast_mode =
    runtime_kind === "machine"
      ? (preset.fast_mode !== undefined ? preset.fast_mode : config.default_fast_mode)
      : false;
  return { runtime_kind, machine_id, tool, thinking_level, fast_mode };
}

/** Reconciles cascading preset edits in workspace settings so model, thinking, and fast mode stay valid. */
export function reconcilePresetPatch(
  defaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >,
  preset: DirectModelPreset,
  patch: Partial<DirectModelPreset>,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): Partial<DirectModelPreset> {
  const prevResolved = resolvePresetRuntime(defaults, preset);
  const prevModels = modelsForRuntime(
    prevResolved.runtime_kind,
    prevResolved.machine_id,
    prevResolved.tool,
    machines,
    modelService,
    defaults,
  );
  const prevOption = modelOptionOf(prevModels, preset.model);
  const labelMatchedPrevModel =
    !preset.label.trim() ||
    preset.label.trim() === preset.model ||
    Boolean(prevOption?.label && preset.label.trim() === prevOption.label);

  const next: DirectModelPreset = { ...preset, ...patch };
  const targetChanged =
    "runtime_kind" in patch || "machine_id" in patch || "tool" in patch;

  const nextKind: AgentRuntimeKind = next.runtime_kind || defaults.default_runtime_kind || "machine";
  if (nextKind !== "machine") {
    next.machine_id = undefined;
    next.tool = undefined;
    next.fast_mode = undefined;
  } else if ("machine_id" in patch || "runtime_kind" in patch) {
    const effMachineId = next.machine_id ?? defaults.default_machine_id ?? "";
    const effMachine = activeMachines(machines).find((item) => item.id === effMachineId);
    const nextTools = usableTools(effMachine);
    const effTool = next.tool || defaults.default_tool || "";
    if (effMachine && nextTools.length > 0 && !nextTools.some((item) => item.tool === effTool)) {
      next.tool = nextTools[0]?.tool;
    }
  }

  const nextResolved = resolvePresetRuntime(defaults, next);
  const nextModels = modelsForRuntime(
    nextResolved.runtime_kind,
    nextResolved.machine_id,
    nextResolved.tool,
    machines,
    modelService,
    defaults,
  );

  const runtimeOrToolChanged =
    prevResolved.runtime_kind !== nextResolved.runtime_kind ||
    prevResolved.tool !== nextResolved.tool;
  const modelIncompatible =
    targetChanged &&
    Boolean(next.model) &&
    (nextModels.length > 0 ? !nextModels.some((item) => item.id === next.model) : runtimeOrToolChanged);

  if (modelIncompatible) {
    next.model = "";
    if (labelMatchedPrevModel) next.label = "";
    next.thinking_level = undefined;
    next.fast_mode = undefined;
  }

  const nextCaps = modelCapabilitiesOf(
    nextResolved.runtime_kind,
    nextResolved.machine_id,
    nextResolved.tool,
    next.model,
    machines,
    modelService,
    defaults,
  );

  if ("model" in patch && next.model && labelMatchedPrevModel) {
    next.label = nextCaps.option?.label || next.model;
  }

  if (next.model) {
    if (nextCaps.option && next.thinking_level && !nextCaps.thinkingLevels.includes(next.thinking_level)) {
      next.thinking_level = undefined;
    }
    if (nextResolved.runtime_kind !== "machine" || (nextCaps.option && !nextCaps.fastTier)) {
      next.fast_mode = undefined;
    }
  } else {
    const rtCaps = runtimeCapabilitiesOf(
      nextResolved.runtime_kind,
      nextResolved.machine_id,
      nextResolved.tool,
      machines,
      modelService,
      defaults,
    );
    if (rtCaps.models.length > 0 && next.thinking_level && !rtCaps.thinkingLevels.includes(next.thinking_level)) {
      next.thinking_level = undefined;
    }
    if (nextResolved.runtime_kind !== "machine" || (rtCaps.models.length > 0 && !rtCaps.supportsFastMode)) {
      next.fast_mode = undefined;
    }
  }

  return {
    label: next.label,
    model: next.model,
    runtime_kind: next.runtime_kind,
    machine_id: next.machine_id,
    tool: next.tool,
    thinking_level: next.thinking_level,
    fast_mode: next.fast_mode,
  };
}

/**
 * Reconciles presets inheriting workspace defaults after default runtime, machine, or tool changes.
 * Clears models no longer offered by the new target so the user explicitly reselects a valid model.
 */
export function reconcilePresetsForDefaultChange(
  prevDefaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >,
  nextDefaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >,
  presets: DirectModelPreset[],
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): DirectModelPreset[] {
  return presets.map((preset) => {
    const prevResolved = resolvePresetRuntime(prevDefaults, preset);
    const nextResolved = resolvePresetRuntime(nextDefaults, preset);
    const targetChanged =
      prevResolved.runtime_kind !== nextResolved.runtime_kind ||
      prevResolved.machine_id !== nextResolved.machine_id ||
      prevResolved.tool !== nextResolved.tool;
    if (!targetChanged) return preset;

    const prevModels = modelsForRuntime(
      prevResolved.runtime_kind,
      prevResolved.machine_id,
      prevResolved.tool,
      machines,
      modelService,
      prevDefaults,
    );
    const prevOption = modelOptionOf(prevModels, preset.model);
    const labelMatchedPrevModel =
      !preset.label.trim() ||
      preset.label.trim() === preset.model ||
      Boolean(prevOption?.label && preset.label.trim() === prevOption.label);

    const nextModels = modelsForRuntime(
      nextResolved.runtime_kind,
      nextResolved.machine_id,
      nextResolved.tool,
      machines,
      modelService,
      nextDefaults,
    );
    const runtimeOrToolChanged =
      prevResolved.runtime_kind !== nextResolved.runtime_kind ||
      prevResolved.tool !== nextResolved.tool;

    const next: DirectModelPreset = { ...preset };
    if (nextResolved.runtime_kind !== "machine") {
      next.fast_mode = undefined;
    }

    const modelIncompatible =
      Boolean(next.model) &&
      (nextModels.length > 0 ? !nextModels.some((item) => item.id === next.model) : runtimeOrToolChanged);
    if (modelIncompatible) {
      next.model = "";
      if (labelMatchedPrevModel) next.label = "";
      next.thinking_level = undefined;
      next.fast_mode = undefined;
      return next;
    }

    if (next.model) {
      const caps = modelCapabilitiesOf(
        nextResolved.runtime_kind,
        nextResolved.machine_id,
        nextResolved.tool,
        next.model,
        machines,
        modelService,
        nextDefaults,
      );
      if (caps.option && next.thinking_level && !caps.thinkingLevels.includes(next.thinking_level)) {
        next.thinking_level = undefined;
      }
      if (nextResolved.runtime_kind !== "machine" || (caps.option && !caps.fastTier)) {
        next.fast_mode = undefined;
      }
    }
    return next;
  });
}

/**
 * Returns true when a machine-backed preset targets a known machine that does not offer
 * the resolved tool. Returns false when machines have not loaded yet.
 */
export function isPresetToolUnsupported(
  defaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >,
  preset: DirectModelPreset,
  machines: Machine[] | null | undefined,
): boolean {
  const resolved = resolvePresetRuntime(defaults, preset);
  if (resolved.runtime_kind !== "machine" || !resolved.machine_id || !resolved.tool) return false;
  const machine = machines?.find((item) => item.id === resolved.machine_id);
  if (!machine) return false;
  return !usableTools(machine).some((item) => item.tool === resolved.tool);
}

/** Returns true when a preset has no model selected or references a model absent from a loaded catalog. */
export function isPresetModelInvalid(
  defaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >,
  preset: DirectModelPreset,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
): boolean {
  const model = preset.model.trim();
  if (!model) return true;
  const resolved = resolvePresetRuntime(defaults, preset);
  const available = modelsForRuntime(
    resolved.runtime_kind,
    resolved.machine_id,
    resolved.tool,
    machines,
    modelService,
    defaults,
  );
  return available.length > 0 && !available.some((item) => item.id === model);
}

/** Reconciles cascading overrides in the composer or active-topic runtime popover. */
export function reconcileTopicDraftPatch(
  config: DirectModelConfig | null | undefined,
  currentDraft: DirectModelDraft | null | undefined,
  currentResolved: ResolvedDirectModelView,
  patch: Partial<DirectModelDraft>,
  machines: Machine[] | null | undefined,
  modelService: ModelService | null | undefined,
  currentUserId?: string | null,
): DirectModelDraft {
  const activeList = activeMachines(machines);
  const desktopList = activeList.filter(
    (item) => item.kind === "desktop" && (!currentUserId || !item.owner_user_id || item.owner_user_id === currentUserId),
  );

  let nextKind: AgentRuntimeKind = patch.runtime_kind ?? currentResolved.runtime_kind;
  let nextMachineId: string = patch.machine_id !== undefined ? patch.machine_id : currentResolved.machine_id;
  let nextTool: AgentTool = patch.tool ?? currentResolved.tool;
  let nextModel: string = patch.model !== undefined ? patch.model : currentResolved.model;
  let nextThinking: string = patch.thinking_level !== undefined ? patch.thinking_level : currentResolved.thinking_level;
  let nextFast: boolean = patch.fast_mode !== undefined ? patch.fast_mode : currentResolved.fast_mode;

  if (patch.runtime_kind && patch.runtime_kind !== currentResolved.runtime_kind) {
    nextKind = patch.runtime_kind;
    if (nextKind === "official") {
      nextMachineId = "";
      nextTool = "pi";
    } else if (nextKind === "local") {
      nextMachineId = desktopList[0]?.id ?? "";
      nextTool = "pi";
    } else {
      const m = activeList.find((item) => item.id === nextMachineId) ?? activeList[0];
      nextMachineId = m?.id ?? "";
      nextTool = usableTools(m)[0]?.tool ?? nextTool;
    }
  }

  if (patch.machine_id !== undefined && nextKind === "machine") {
    const m = activeList.find((item) => item.id === nextMachineId);
    const tools = usableTools(m);
    if (tools.length > 0 && !tools.some((item) => item.tool === nextTool)) {
      nextTool = tools[0]!.tool;
    }
  }

  const nextModels = modelsForRuntime(nextKind, nextMachineId, nextTool, machines, modelService, config);
  const targetChanged =
    Boolean(patch.runtime_kind && patch.runtime_kind !== currentResolved.runtime_kind) ||
    patch.machine_id !== undefined ||
    Boolean(patch.tool && patch.tool !== currentResolved.tool);

  if (targetChanged && !nextModels.some((item) => item.id === nextModel)) {
    nextModel = nextModels[0]?.id ?? "";
  }

  const nextCaps = modelCapabilitiesOf(nextKind, nextMachineId, nextTool, nextModel, machines, modelService, config);
  if (targetChanged || patch.model !== undefined) {
    nextThinking = compatibleThinkingLevel(nextCaps.option, nextThinking);
    if (!nextThinking && nextCaps.defaultThinkingLevel && patch.model !== undefined) {
      nextThinking = nextCaps.defaultThinkingLevel;
    }
    if (nextKind !== "machine" || !nextCaps.fastTier) {
      nextFast = false;
    }
  } else {
    if (nextThinking && nextCaps.thinkingLevels.length > 0 && !nextCaps.thinkingLevels.includes(nextThinking)) {
      nextThinking = "";
    }
    if (nextKind !== "machine" || !nextCaps.fastTier) {
      nextFast = false;
    }
  }

  const out: DirectModelDraft = { ...(currentDraft ?? {}) };
  if (patch.runtime_kind !== undefined) out.runtime_kind = nextKind;
  if (patch.runtime_kind !== undefined || patch.machine_id !== undefined) out.machine_id = nextMachineId;
  if (patch.runtime_kind !== undefined || patch.machine_id !== undefined || patch.tool !== undefined) {
    out.tool = nextTool;
  }
  if (targetChanged || patch.model !== undefined) out.model = nextModel;
  if (targetChanged || patch.model !== undefined || patch.thinking_level !== undefined) {
    out.thinking_level = nextThinking;
  }
  if (targetChanged || patch.model !== undefined || patch.fast_mode !== undefined) {
    out.fast_mode = nextFast;
  }
  return out;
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
  if (!preset && !draft.model && !draft.runtime_kind) return null;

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

  const baseCaps = modelCapabilitiesOf(baseKind, baseMachine, baseTool, baseModel, machines, modelService, config);
  const rawBaseThinking = preset?.thinking_level ?? config?.default_thinking_level ?? "";
  const baseThinking =
    baseCaps.option && rawBaseThinking && !baseCaps.thinkingLevels.includes(rawBaseThinking)
      ? ""
      : rawBaseThinking;
  let thinking_level = draft.thinking_level !== undefined ? draft.thinking_level : baseThinking;

  const rawBaseFast = preset?.fast_mode !== undefined ? preset.fast_mode : Boolean(config?.default_fast_mode);
  const baseFast =
    baseKind !== "machine" || (baseCaps.option && !baseCaps.fastTier)
      ? false
      : rawBaseFast;
  let fast_mode = draft.fast_mode !== undefined ? draft.fast_mode : baseFast;

  const availableModels = modelsForRuntime(runtime_kind, machine_id, tool, machines, modelService, config);
  const caps = modelCapabilitiesOf(runtime_kind, machine_id, tool, model, machines, modelService, config);
  if (caps.option) {
    if (thinking_level && !caps.thinkingLevels.includes(thinking_level)) {
      thinking_level = "";
    }
    if (runtime_kind !== "machine" || !caps.fastTier) {
      fast_mode = false;
    }
  } else if (runtime_kind !== "machine") {
    fast_mode = false;
  }

  const label =
    draft.model && draft.model !== baseModel
      ? (caps.option?.label || draft.model)
      : (preset?.label || caps.option?.label || model);

  const customized = Boolean(
    preset &&
      (runtime_kind !== baseKind ||
        machine_id !== baseMachine ||
        tool !== baseTool ||
        model !== baseModel ||
        thinking_level !== baseThinking ||
        fast_mode !== baseFast),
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
    thinkingLevels: caps.thinkingLevels,
    fastTier: caps.fastTier,
    customized,
  };
}

/** Converts a UI draft into the minimal DirectModelInput expected by POST/PATCH /topics. */
export function toDirectModelInput(draft: DirectModelDraft | null | undefined): DirectModelInput | undefined {
  if (!draft) return undefined;
  if (draft.model !== undefined && !draft.model.trim()) return undefined;
  const input: DirectModelInput = {};
  if (draft.preset_id) input.preset_id = draft.preset_id;
  if (draft.runtime_kind) input.runtime_kind = draft.runtime_kind;
  if (draft.machine_id !== undefined) input.machine_id = draft.machine_id;
  if (draft.tool) input.tool = draft.tool;
  if (draft.model !== undefined) input.model = draft.model.trim();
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
