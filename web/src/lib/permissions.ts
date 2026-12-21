import { Activity, MessageSquare, Rocket, Server, Shield, type LucideIcon } from "lucide-react";
import permissionsCatalog from "@contracts-json/permissions/v1/permissions.json";

export type PermissionCategoryKey = "collab" | "app_delivery" | "app_ops" | "infrastructure" | "workspace_admin";
export interface PermissionItem { point: string; category: PermissionCategoryKey; labelKey: string; descriptionKey: string; minUserRole: "member" | "admin" | "superadmin"; elevatable: boolean; appScoped: boolean; risky: boolean }

export const PERMISSION_CATEGORIES = ([
  ["collab", MessageSquare], ["app_delivery", Rocket], ["app_ops", Activity], ["infrastructure", Server], ["workspace_admin", Shield],
] as const).map(([key, icon]) => ({ key, labelKey: `perm.category.${key}`, descriptionKey: `perm.category.${key}.desc`, icon: icon as LucideIcon }));

const RISKY = new Set([
  "app.release.deploy", "app.release.rollback", "app.instance.restart", "app.instance.scale", "infra.machine.revoke",
  "infra.cluster.adopt", "infra.cluster.create", "infra.cluster.detach", "infra.cluster.destroy", "infra.node.manage",
  "infra.ingress.manage", "infra.cert.manage", "infra.alert.manage", "workspace.settings.update", "workspace.member.remove",
  "workspace.role.transfer", "workspace.delete", "workspace.connection.manage",
]);

interface CatalogEntry { point: string; category: string; label_key: string; min_user_role?: "member" | "admin" | "superadmin"; elevatable?: boolean; app_scoped?: boolean }
export const PERMISSION_ITEMS: PermissionItem[] = (permissionsCatalog as { permissions: CatalogEntry[] }).permissions.map((e) => ({
  point: e.point, category: e.category as PermissionCategoryKey, labelKey: e.label_key, descriptionKey: `perm.desc.${e.point.replace(/\./g, "_")}`,
  minUserRole: e.min_user_role ?? "member", elevatable: Boolean(e.elevatable), appScoped: Boolean(e.app_scoped), risky: RISKY.has(e.point),
}));
export const PERMISSION_TOTAL = PERMISSION_ITEMS.length;
const BY_POINT = new Map(PERMISSION_ITEMS.map((item) => [item.point, item]));
const ROLE_RANK = { member: 1, admin: 2, superadmin: 3 } as const;

export const permissionItemByPoint = (point: string) => BY_POINT.get(point);
export function permissionLabel(t: (key: string) => string, point: string, fallback?: string): string {
  const item = BY_POINT.get(point);
  const label = item ? t(item.labelKey) : "";
  return label && label !== item?.labelKey ? label : (fallback || point);
}
export const permissionsByCategory = (c: PermissionCategoryKey) => PERMISSION_ITEMS.filter((i) => i.category === c);
export const presetPermissionPoints = (role: "member" | "admin" | "superadmin") => PERMISSION_ITEMS.filter((i) => ROLE_RANK[i.minUserRole] <= ROLE_RANK[role]).map((i) => i.point);
export const customRoleAllowed = (point: string) => { const i = BY_POINT.get(point); return Boolean(i && i.minUserRole !== "superadmin"); };
export function selectionState(selected: Iterable<string>, points: readonly string[]): boolean | "mixed" {
  const set = selected instanceof Set ? selected : new Set(selected);
  let n = 0;
  for (const p of points) if (set.has(p)) n++;
  return n === 0 ? false : n === points.length ? true : "mixed";
}
export function toggleCategory(selected: Set<string>, points: readonly string[], next: boolean): Set<string> {
  const out = new Set(selected);
  for (const p of points) next ? out.add(p) : out.delete(p);
  return out;
}
