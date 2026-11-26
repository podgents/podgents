import type { Skill } from "@/lib/catalog";

/** A skill package and the skills discovered under it. Empty key means ungrouped. */
export interface SkillGroup<T> {
  key: string;
  items: T[];
}

function pathSegments(path: string): string[] {
  return path
    .replace(/\\/g, "/")
    .replace(/\/+$/, "")
    .split("/")
    .filter(Boolean);
}

/**
 * The package directory of a skill path: the directory directly above the skill folder.
 *
 * Runtime skills can be nested under a package (for example
 * `skills/feishu-cli/documents`); skills directly under the `skills` root have no package.
 */
export function skillPackageOf(path: string): string {
  const segments = pathSegments(path);
  const root = segments.map((segment) => segment.toLowerCase()).lastIndexOf("skills");
  if (root < 0) return "";
  const children = segments.slice(root + 1);
  if (/\.md$/i.test(children[children.length - 1] ?? "")) children.pop();
  return children.length > 1 ? (children[children.length - 2] ?? "") : "";
}

/**
 * Catalog skills keep their import origin; a package is derived from the imported path.
 *
 * A repo import can point anywhere, so its skill file falls back to the folder above the
 * skill directory instead of requiring a path segment named `skills`.
 */
export function catalogSkillGroup(skill: Skill): string {
  const path = skill.origin?.path;
  if (!path) return "";
  if (skill.source === "runtime" || pathSegments(path).some((segment) => segment.toLowerCase() === "skills")) {
    return skillPackageOf(path);
  }
  const segments = pathSegments(path);
  if (/\.md$/i.test(segments[segments.length - 1] ?? "")) segments.pop();
  return segments.length > 1 ? (segments[segments.length - 2] ?? "") : "";
}

/** Group items in first-seen order, with ungrouped items first and package names afterwards. */
export function groupSkills<T>(items: readonly T[], groupOf: (item: T) => string): SkillGroup<T>[] {
  const groups = new Map<string, SkillGroup<T>>();
  for (const item of items) {
    const key = groupOf(item);
    const group = groups.get(key);
    if (group) group.items.push(item);
    else groups.set(key, { key, items: [item] });
  }
  const ungrouped = groups.get("");
  const result = ungrouped ? [ungrouped] : [];
  for (const group of groups.values()) {
    if (group.key) result.push(group);
  }
  return result;
}
