import type { Topic } from "@/lib/conversation";

export type TopicGroupKey = "pinned" | "active" | "earlier";
export interface TopicRailOrder { pinned: string[]; active: string[]; earlier: string[]; savedAt: number }
export type TopicGrouping = "time" | "project" | "app" | "group";
export interface TopicDimensionGroup { key: string; label: string; items: Topic[] }
export interface TopicDimensionSource { projectName: (id: string) => string | undefined; projectApps: (projectId: string) => readonly { id: string; name: string }[] }
export interface TopicAppOption { id: string; name: string; projectIds: readonly string[] }
export const EMPTY_TOPIC_ORDER: TopicRailOrder = { pinned: [], active: [], earlier: [], savedAt: 0 };

export const previewText = (body?: string) => !body ? "" : body.replace(/```[^\n]*\n?/g, " ").replace(/!\[[^\]]*\]\([^)]*\)/g, " ").replace(/\[([^\]]*)\]\([^)]*\)/g, "$1").replace(/`+|\*\*\*|\*\*|\*|~~/g, "").replace(/^\s{0,3}(?:#{1,6}\s+|>\s?|[-*+]\s+|\d+\.\s+)/gm, "").replace(/\|/g, " ").replace(/\s+/g, " ").trim();
export const topicGroupOf = (t: Topic, now: number): TopicGroupKey => t.pinned_at ? "pinned" : Date.parse(t.updated_at) >= now - 86_400_000 ? "active" : "earlier";

export function sortTopicGroup(items: readonly Topic[], order: TopicRailOrder, group: TopicGroupKey): Topic[] {
  const rank = new Map(order[group].map((id, i) => [id, i])), latest = (a: Topic, b: Topic) => Date.parse(b.updated_at) - Date.parse(a.updated_at), fresh = (t: Topic) => Date.parse(t.updated_at) > order.savedAt;
  return [...items].sort((a, b) => {
    const active = Number(fresh(b)) - Number(fresh(a));
    if (active !== 0) return active;
    if (fresh(a)) return latest(a, b);
    const [ra, rb] = [rank.get(a.id), rank.get(b.id)];
    return ra === undefined && rb === undefined ? latest(a, b) : ra === undefined ? 1 : rb === undefined ? -1 : ra - rb;
  });
}
export function groupTopicsByDimension(topics: readonly Topic[], grouping: Exclude<TopicGrouping, "time">, source: TopicDimensionSource, unassigned: string, locale: string): TopicDimensionGroup[] {
  const groups = new Map<string, { label: string; items: Topic[] }>(), add = (k: string, label: string, t: Topic) => { (groups.get(k) ?? groups.set(k, { label, items: [] }).get(k)!).items.push(t); };
  for (const t of topics) {
    if (grouping === "project") { const id = t.project_id ?? ""; add(id || "none", (id ? source.projectName(id) : undefined) || unassigned, t); }
    else if (grouping === "group") { const id = t.group?.group_id ?? ""; add(id || "none", t.group?.name?.trim() || unassigned, t); }
    else {
      const apps = t.project_id ? source.projectApps(t.project_id) : [];
      if (!apps.length) { add("none", unassigned, t); continue; }
      const seen = new Set<string>();
      for (const app of apps) if (!seen.has(app.id)) { seen.add(app.id); add(`app:${app.id}`, app.name || unassigned, t); }
    }
  }
  const within = (a: Topic, b: Topic) => (Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at))) || (Date.parse(b.updated_at) - Date.parse(a.updated_at));
  return [...groups.entries()].map(([key, g]) => ({ key, label: g.label, items: g.items.sort(within) }))
    .sort((a, b) => a.key === "none" || b.key === "none" ? Number(a.key === "none") - Number(b.key === "none") : a.label.localeCompare(b.label, locale));
}
export function reorderTopicIds(ids: readonly string[], id: string, targetId: string, place: "before" | "after"): string[] {
  if (id === targetId) return [...ids];
  const rest = ids.filter((x) => x !== id), idx = rest.indexOf(targetId);
  if (idx < 0) return [...ids];
  rest.splice(place === "before" ? idx : idx + 1, 0, id);
  return rest;
}
