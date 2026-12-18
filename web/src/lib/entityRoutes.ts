import type { AppTab } from "@/lib/router";

export const ENTITY_KINDS = ["topic", "agent", "app", "project", "group", "automation", "machine", "cluster", "environment"] as const;
export type EntityKind = (typeof ENTITY_KINDS)[number];
export interface EntityRouteOptions { tab?: AppTab; environment?: string }

const PREFIX: Record<EntityKind, string> = {
  topic: "topics", agent: "agents", app: "apps", project: "projects", group: "groups",
  automation: "automations", machine: "infra/machines", cluster: "infra/clusters", environment: "infra/environments",
};
export const isEntityKind = (v: string | null | undefined): v is EntityKind => Boolean(v && Object.prototype.hasOwnProperty.call(PREFIX, v));

export function entityPath(kind: EntityKind, id: string | null | undefined, opts?: EntityRouteOptions): string | null {
  const t = isEntityKind(kind) ? id?.trim() : "";
  if (!t || t === "unassigned") return null;
  const enc = encodeURIComponent(t);
  if (kind !== "app") return `${PREFIX[kind]}/${enc}`;
  const env = opts?.environment ? encodeURIComponent(opts.environment) : "";
  if (env && opts?.tab && opts.tab !== "profile") return `apps/${enc}/${env}/${opts.tab}`;
  return env ? `apps/${enc}/${env}` : opts?.tab ? `apps/${enc}/${opts.tab}` : `apps/${enc}`;
}
export const entityHref = (kind: EntityKind, id: string | null | undefined, opts?: EntityRouteOptions) => { const p = entityPath(kind, id, opts); return p ? `#/${p}` : null; };
export const runHref = (topicId: string | null | undefined, runId: string | null | undefined) => {
  const [tid, rid] = [topicId?.trim(), runId?.trim()];
  return tid && rid ? `#/topics/${encodeURIComponent(tid)}/runs/${encodeURIComponent(rid)}` : null;
};
