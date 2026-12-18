import type { WorkspaceModel } from "@/lib/catalog";

export const MAX_MODELS = 64;
export function mergeDiscoveredModels(current: WorkspaceModel[], discovered: WorkspaceModel[]): { models: WorkspaceModel[]; added: number } {
  const models = current.filter((m) => m.id.trim() !== "");
  const index = new Map(models.map((m, i) => [m.id.trim(), i]));
  let added = 0;
  for (const item of discovered) {
    const id = item.id.trim();
    if (!id) continue;
    const pos = index.get(id);
    if (pos === undefined) {
      if (models.length < MAX_MODELS) { index.set(id, models.length); models.push({ ...item, id }); added++; }
      continue;
    }
    const row = models[pos]!, reasoning = row.reasoning ?? item.reasoning;
    models[pos] = {
      ...row, name: row.name || item.name, reasoning, vision: row.vision ?? item.vision,
      context_window: row.context_window || item.context_window, max_tokens: row.max_tokens || item.max_tokens,
      thinking_levels: reasoning === false ? row.thinking_levels : (row.thinking_levels?.length ? row.thinking_levels : item.thinking_levels),
    };
  }
  return { models, added };
}
