import { Activity, MessageSquare, Rocket, Server, Shield, type LucideIcon } from "lucide-react";

import permissionsCatalog from "@contracts-json/permissions/v1/permissions.json";

/**
 * Permission catalog.
 *
 * Categories, points and label keys come from `contracts/permissions/v1/permissions.json`,
 * shared with authorisation decisions; the UI keeps no second list.
 * High-risk flags only affect hints, never server decisions.
 */

export type PermissionCategoryKey = "collab" | "app_delivery" | "app_ops" | "infrastructure" | "workspace_admin";

interface PermissionCategory {
  key: PermissionCategoryKey;
  labelKey: string;
  descriptionKey: string;
  icon: LucideIcon;
}

export const PERMISSION_CATEGORIES: PermissionCategory[] = [
  { key: "collab", labelKey: "perm.category.collab", descriptionKey: "perm.category.collab.desc", icon: MessageSquare },
  {
    key: "app_delivery",
    labelKey: "perm.category.app_delivery",
    descriptionKey: "perm.category.app_delivery.desc",
    icon: Rocket,
  },
  { key: "app_ops", labelKey: "perm.category.app_ops", descriptionKey: "perm.category.app_ops.desc", icon: Activity },
  {
    key: "infrastructure",
    labelKey: "perm.category.infrastructure",
    descriptionKey: "perm.category.infrastructure.desc",
    icon: Server,
  },
  {
    key: "workspace_admin",
    labelKey: "perm.category.workspace_admin",
    descriptionKey: "perm.category.workspace_admin.desc",
    icon: Shield,
  },
];

export interface PermissionItem {
  point: string;
  category: PermissionCategoryKey;
  labelKey: string;
  descriptionKey: string;
  minUserRole: "member" | "admin" | "superadmin";
  elevatable: boolean;
  appScoped: boolean;
  risky: boolean;
}

/** High-risk points, matching the entries flagged in the catalog. */
const RISKY_POINTS = new Set([
  "app.release.deploy",
  "app.release.rollback",
  "app.instance.restart",
  "app.instance.scale",
  "infra.machine.revoke",
  "infra.cluster.adopt",
  "infra.cluster.create",
  "infra.cluster.detach",
  "infra.cluster.destroy",
  "infra.node.manage",
  "infra.ingress.manage",
  "infra.cert.manage",
  "infra.alert.manage",
  "workspace.settings.update",
  "workspace.member.remove",
  "workspace.role.transfer",
  "workspace.delete",
  "workspace.connection.manage",
]);
interface CatalogEntry {
  point: string;
  category: string;
  label_key: string;
  min_user_role?: "member" | "admin" | "superadmin";
  elevatable?: boolean;
  app_scoped?: boolean;
}

const CATALOG = permissionsCatalog as { permissions: CatalogEntry[] };

export const PERMISSION_ITEMS: PermissionItem[] = CATALOG.permissions.map((entry) => ({
  point: entry.point,
  category: entry.category as PermissionCategoryKey,
  labelKey: entry.label_key,
  descriptionKey: `perm.desc.${entry.point.replace(/\./g, "_")}`,
  minUserRole: entry.min_user_role ?? "member",
  elevatable: Boolean(entry.elevatable),
  appScoped: Boolean(entry.app_scoped),
  risky: RISKY_POINTS.has(entry.point),
}));

export const PERMISSION_TOTAL = PERMISSION_ITEMS.length;

const PERMISSION_BY_POINT = new Map<string, PermissionItem>(
  PERMISSION_ITEMS.map((item) => [item.point, item]),
);

/** Look up a permission catalog entry by its stable point identifier. */
export function permissionItemByPoint(point: string): PermissionItem | undefined {
  return PERMISSION_BY_POINT.get(point);
}

/** Resolve a permission point identifier to its localized user-facing label. */
export function permissionLabel(
  t: (key: string) => string,
  point: string,
  fallback?: string,
): string {
  const item = PERMISSION_BY_POINT.get(point);
  if (item) {
    const label = t(item.labelKey);
    if (label && label !== item.labelKey) return label;
  }
  return fallback || point;
}

export function permissionsByCategory(category: PermissionCategoryKey): PermissionItem[] {
  return PERMISSION_ITEMS.filter((item) => item.category === category);
}

/** Points belonging to a built-in preset, mirroring the server contract. */
export function presetPermissionPoints(role: "member" | "admin" | "superadmin"): string[] {
  const rank = { member: 1, admin: 2, superadmin: 3 };
  return PERMISSION_ITEMS.filter((item) => rank[item.minUserRole] <= rank[role]).map((item) => item.point);
}

/** Owner-only points stay reserved to the superadmin and cannot be delegated to a custom role. */
export function customRoleAllowed(point: string): boolean {
  const item = PERMISSION_ITEMS.find((candidate) => candidate.point === point);
  return item ? item.minUserRole !== "superadmin" : false;
}
/** Tri-state: all, some, none. */
export function selectionState(selected: Iterable<string>, points: readonly string[]): boolean | "mixed" {
  const set = selected instanceof Set ? selected : new Set(selected);
  let count = 0;
  for (const point of points) if (set.has(point)) count += 1;
  if (count === 0) return false;
  return count === points.length ? true : "mixed";
}

export function toggleCategory(selected: Set<string>, points: readonly string[], next: boolean): Set<string> {
  const out = new Set(selected);
  for (const point of points) {
    if (next) out.add(point);
    else out.delete(point);
  }
  return out;
}
