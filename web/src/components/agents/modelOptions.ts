import type { AgentDraft } from "./draft";
import type { MachineTool, ModelOption, WorkspaceModel } from "@/lib/catalog";

/**
 * An agent's model options are selectable only when the tool reports a catalog;
 * without one, it falls back to free-form input. This centralizes the selection
 * rules shared by the UI and tests.
 */

type ModelSelectionPatch = Pick<AgentDraft, "model" | "thinking_level" | "fast_mode">;

/** Thinking levels the bundled Pi accepts for a reasoning model without an explicit list. */
export const BUNDLED_THINKING_LEVELS = ["off", "minimal", "low", "medium", "high"];

export function modelOptionsOf(tool?: MachineTool): ModelOption[] {
  return tool?.models ?? [];
}

export function modelOptionOf(models: ModelOption[], id: string): ModelOption | undefined {
  if (!id) return undefined;
  return models.find((model) => model.id === id);
}

/** Thinking levels offered for a workspace model service entry; empty when reasoning is unsupported. */
export function bundledThinkingLevelsOf(model?: WorkspaceModel): string[] {
  if (!model?.reasoning) return [];
  if (!model.thinking_levels?.length) return BUNDLED_THINKING_LEVELS;
  return Array.from(new Set(["off", ...model.thinking_levels]));
}

/**
 * Keeps the current thinking level only if the target model supports it;
 * preserves an explicit tool-default ("") choice and otherwise falls back
 * to the target model's default or clears it.
 */
export function compatibleThinkingLevel(model: ModelOption | undefined, current: string): string {
  if (!current) return "";
  if (!model?.thinking_levels?.length) return "";
  if (model.thinking_levels.includes(current)) return current;
  return model.default_thinking_level ?? "";
}

/**
 * Draft patch after selecting a model: thinking level resets to that model's default
 * and fast mode turns off. Options from the previous model are not carried over.
 */
export function modelSelectionPatch(option?: ModelOption): ModelSelectionPatch {
  return {
    model: option?.id ?? "",
    thinking_level: option?.default_thinking_level ?? "",
    fast_mode: false,
  };
}
