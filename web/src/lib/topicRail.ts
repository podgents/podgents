/** Topic rail helpers: one-line message previews, group sorting and manual ordering. */

import type { Topic } from "@/lib/conversation";

/**
 * Flattens markdown into a single line for list previews.
 *
 * Only the syntax that would show up as noise at 12px is stripped: fences, emphasis,
 * links, list markers and table pipes. Anything unexpected survives as plain text,
 * so a preview never claims more than the message says.
 */
export function previewText(body: string | undefined): string {
  if (!body) return "";
  return body
    .replace(/```[^\n]*\n?/g, " ")
    .replace(/!\[[^\]]*\]\([^)]*\)/g, " ")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/`+/g, "")
    .replace(/^\s{0,3}#{1,6}\s+/gm, "")
    .replace(/^\s{0,3}>\s?/gm, "")
    .replace(/^\s{0,3}[-*+]\s+/gm, "")
    .replace(/^\s{0,3}\d+\.\s+/gm, "")
    .replace(/\*\*\*|\*\*|\*|~~/g, "")
    .replace(/\|/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

/** Group a row belongs to; pinned rows never interleave with the time buckets. */
export type TopicGroupKey = "pinned" | "active" | "earlier";

/** Manual order per group; `savedAt` separates activity that happened after the ordering from older rows. */
export interface TopicRailOrder {
  pinned: string[];
  active: string[];
  earlier: string[];
  savedAt: number;
}

export const EMPTY_TOPIC_ORDER: TopicRailOrder = { pinned: [], active: [], earlier: [], savedAt: 0 };

/** Pinned first, then topics touched in the last day, then everything else by creation time. */
export function topicGroupOf(topic: Topic, now: number): TopicGroupKey {
  if (topic.pinned_at) return "pinned";
  return Date.parse(topic.updated_at) >= now - 24 * 60 * 60 * 1000 ? "active" : "earlier";
}

/**
 * Orders one group for display.
 *
 * Latest activity comes first, so a new reply lifts its topic to the top of the group; untouched
 * topics fall back to creation time because the server never separates the two. A manual order
 * replaces that for rows that have been quiet since it was saved, and rows it never saw stay below.
 */
export function sortTopicGroup(items: readonly Topic[], order: TopicRailOrder, group: TopicGroupKey): Topic[] {
  const rank = new Map(order[group].map((id, index) => [id, index]));
  const latestFirst = (a: Topic, b: Topic) => Date.parse(b.updated_at) - Date.parse(a.updated_at);
  const activeSinceOrder = (topic: Topic) => Date.parse(topic.updated_at) > order.savedAt;
  return [...items].sort((a, b) => {
    const active = Number(activeSinceOrder(b)) - Number(activeSinceOrder(a));
    if (active !== 0) return active;
    if (activeSinceOrder(a)) return latestFirst(a, b);
    const rankA = rank.get(a.id);
    const rankB = rank.get(b.id);
    if (rankA === undefined && rankB === undefined) return latestFirst(a, b);
    if (rankA === undefined) return 1;
    if (rankB === undefined) return -1;
    return rankA - rankB;
  });
}

/** Dimension the rail groups rows by; `time` is the default pinned/active/earlier view. */
export type TopicGrouping = "time" | "project" | "app" | "group";

/** One rendered group: the dimension value plus the rows under it. */
export interface TopicDimensionGroup {
  key: string;
  label: string;
  items: Topic[];
}

/** Catalogue lookups the rail already holds; grouping only reads them, never fetches more. */
export interface TopicDimensionSource {
  projectName: (id: string) => string | undefined;
  /** Apps linked to a project; a topic joins every app its project references. */
  projectApps: (projectId: string) => readonly { id: string; name: string }[];
}

/** One app the rail can group by, with the projects whose topics reach it. */
export interface TopicAppOption {
  id: string;
  name: string;
  /** Projects this app is linked to; topics reach the app through their project. */
  projectIds: readonly string[];
}

/**
 * Groups rows by a catalogue dimension.
 *
 * Project and work group are single-valued: every topic lands in exactly one group, and topics
 * without a value go to the unassigned bucket. Apps are reached through the project's links, so
 * a topic can appear under each app its project references — the same many-to-many reading the
 * project overview uses. Pinned rows stay first inside their group; otherwise latest activity
 * leads, and the unassigned bucket always sits last.
 */
export function groupTopicsByDimension(
  topics: readonly Topic[],
  grouping: Exclude<TopicGrouping, "time">,
  source: TopicDimensionSource,
  unassigned: string,
  locale: string,
): TopicDimensionGroup[] {
  const groups = new Map<string, { label: string; items: Topic[] }>();
  const add = (key: string, label: string, topic: Topic) => {
    const group = groups.get(key);
    if (group) group.items.push(topic);
    else groups.set(key, { label, items: [topic] });
  };

  for (const topic of topics) {
    if (grouping === "project") {
      const id = topic.project_id ?? "";
      add(id || "none", (id ? source.projectName(id) : undefined) || unassigned, topic);
      continue;
    }
    if (grouping === "group") {
      const id = topic.group?.group_id ?? "";
      add(id || "none", topic.group?.name?.trim() || unassigned, topic);
      continue;
    }
    const apps = topic.project_id ? source.projectApps(topic.project_id) : [];
    if (apps.length === 0) {
      add("none", unassigned, topic);
      continue;
    }
    // An app linked twice to the same project still gets one row; a topic can still sit under several apps.
    const seen = new Set<string>();
    for (const app of apps) {
      if (seen.has(app.id)) continue;
      seen.add(app.id);
      add(`app:${app.id}`, app.name || unassigned, topic);
    }
  }

  const withinGroup = (a: Topic, b: Topic) =>
    Number(Boolean(b.pinned_at)) - Number(Boolean(a.pinned_at)) ||
    Date.parse(b.updated_at) - Date.parse(a.updated_at);

  return [...groups.entries()]
    .map(([key, group]) => ({ key, label: group.label, items: group.items.sort(withinGroup) }))
    .sort((a, b) => {
      if (a.key === "none" || b.key === "none") return Number(a.key === "none") - Number(b.key === "none");
      return a.label.localeCompare(b.label, locale);
    });
}

/** Moves one id next to another, returning a new array; ids missing from the list are ignored. */
export function reorderTopicIds(
  ids: readonly string[],
  id: string,
  targetId: string,
  place: "before" | "after",
): string[] {
  if (id === targetId) return [...ids];
  const rest = ids.filter((item) => item !== id);
  const target = rest.indexOf(targetId);
  if (target < 0) return [...ids];
  rest.splice(place === "before" ? target : target + 1, 0, id);
  return rest;
}
