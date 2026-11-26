import type { AgentDraft } from "./draft";
import type { MachineTool, ModelOption } from "@/lib/catalog";

/**
 * An agent's model options are selectable only when the tool reports a catalog;
 * without one, it falls back to free-form input. This centralizes the selection
 * rules shared by the UI and tests.
 */

type ModelSelectionPatch = Pick<AgentDraft, "model" | "thinking_level" | "fast_mode">;

export function modelOptionsOf(tool?: MachineTool): ModelOption[] {
  return tool?.models ?? [];
}

export function modelOptionOf(models: ModelOption[], id: string): ModelOption | undefined {
  if (!id) return undefined;
  return models.find((model) => model.id === id);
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
