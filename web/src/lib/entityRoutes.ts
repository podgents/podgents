import type { AppTab, InfraTab } from "@/lib/router";

/**
 * First-class workspace entities that own a dedicated detail route.
 */
export const ENTITY_KINDS = [
  "topic",
  "agent",
  "app",
  "project",
  "group",
  "automation",
  "machine",
  "cluster",
  "environment",
] as const;

export type EntityKind = (typeof ENTITY_KINDS)[number];

const ENTITY_KIND_SET: ReadonlySet<string> = new Set(ENTITY_KINDS);

/** Type guard confirming a runtime string is a navigable first-class entity kind. */
export function isEntityKind(value: string | null | undefined): value is EntityKind {
  return Boolean(value && ENTITY_KIND_SET.has(value));
}

export interface EntityRouteOptions {
  /** Optional app detail tab (e.g. "deploy", "logs", "config"). */
  tab?: AppTab;
  /** Optional environment id scoped under an app route. */
  environment?: string;
}

const INFRA_TAB_BY_KIND: Partial<Record<EntityKind, InfraTab>> = {
  machine: "machines",
  cluster: "clusters",
  environment: "environments",
};

/**
 * Returns the relative route path (without leading `#/`) for a workspace entity,
 * or null when `id` is empty.
 */
export function entityPath(
  kind: EntityKind,
  id: string | null | undefined,
  options?: EntityRouteOptions,
): string | null {
  if (!isEntityKind(kind)) return null;
  const trimmed = id?.trim();
  if (!trimmed || trimmed === "unassigned") return null;
  const encoded = encodeURIComponent(trimmed);

  switch (kind) {
    case "topic":
      return `topics/${encoded}`;
    case "agent":
      return `agents/${encoded}`;
    case "app": {
      if (options?.environment && options?.tab && options.tab !== "profile") {
        return `apps/${encoded}/${encodeURIComponent(options.environment)}/${options.tab}`;
      }
      if (options?.environment) {
        return `apps/${encoded}/${encodeURIComponent(options.environment)}`;
      }
      if (options?.tab) {
        return `apps/${encoded}/${options.tab}`;
      }
      return `apps/${encoded}`;
    }
    case "project":
      return `projects/${encoded}`;
    case "group":
      return `groups/${encoded}`;
    case "automation":
      return `automations/${encoded}`;
    case "machine":
    case "cluster":
    case "environment": {
      const tab = INFRA_TAB_BY_KIND[kind]!;
      return `infra/${tab}/${encoded}`;
    }
  }
}

/**
 * Returns the hash URL (`#/...`) for a workspace entity, or null when `id` is empty.
 */
export function entityHref(
  kind: EntityKind,
  id: string | null | undefined,
  options?: EntityRouteOptions,
): string | null {
  const path = entityPath(kind, id, options);
  return path ? `#/${path}` : null;
}

/**
 * Returns the hash URL for a specific topic run detail dialog.
 */
export function runHref(topicId: string | null | undefined, runId: string | null | undefined): string | null {
  const tid = topicId?.trim();
  const rid = runId?.trim();
  if (!tid || !rid) return null;
  return `#/topics/${encodeURIComponent(tid)}/runs/${encodeURIComponent(rid)}`;
}
