import type { WorkspaceModel } from "@/lib/catalog";

/** Matches the control-plane catalog cap: one save may not carry more models than this. */
export const MAX_MODELS = 64;

/**
 * Merge freshly discovered models into the catalog being edited.
 *
 * Existing rows win: discovery never overwrites a value the operator entered or toggled, it only
 * fills fields that are still empty. New ids are appended and blank placeholders are dropped. The
 * number of added rows is returned so the UI can report what the endpoint offered.
 */
export function mergeDiscoveredModels(
  current: WorkspaceModel[],
  discovered: WorkspaceModel[],
): { models: WorkspaceModel[]; added: number } {
  const models = current.filter((item) => item.id.trim() !== "");
  const index = new Map<string, number>();
  models.forEach((item, position) => index.set(item.id.trim(), position));

  let added = 0;
  for (const item of discovered) {
    const id = item.id.trim();
    if (!id) continue;
    const position = index.get(id);
    if (position === undefined) {
      if (models.length >= MAX_MODELS) continue;
      models.push({ ...item, id });
      index.set(id, models.length - 1);
      added += 1;
      continue;
    }
    const row = models[position];
    if (!row) continue;
    const reasoning = row.reasoning ?? item.reasoning;
    const vision = row.vision ?? item.vision;
    models[position] = {
      ...row,
      name: row.name || item.name,
      // `reasoning` and `vision` are switches: an explicit false stays false so rediscovery never
      // re-enables a capability the operator turned off.
      reasoning,
      vision,
      context_window: row.context_window || item.context_window,
      max_tokens: row.max_tokens || item.max_tokens,
      thinking_levels:
        reasoning === false ? row.thinking_levels : (row.thinking_levels?.length ? row.thinking_levels : item.thinking_levels),
    };
  }
  return { models, added };
}
