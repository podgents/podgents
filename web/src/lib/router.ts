import { useEffect, useRef, useState } from "react";

export const SETTINGS_SECTIONS = ["desktop", "preferences", "guides", "notifications", "credentials", "members", "apps", "roles", "connections", "skills", "fields", "repositories", "modelService", "directModels", "modelUsage", "audit", "workspace"] as const;
export type SettingsSection = (typeof SETTINGS_SECTIONS)[number];
export const INFRA_TABS = ["machines", "clusters", "environments"] as const;
export type InfraTab = (typeof INFRA_TABS)[number];
export const MONITORING_TABS = ["overview", "alerts", "ops", "dashboards", "configs", "explorer"] as const;
export type MonitoringTab = (typeof MONITORING_TABS)[number];
export const APP_TABS = ["profile", "config", "deploy", "deployment", "logs", "ingress", "monitoring", "alerts"] as const;
export type AppTab = (typeof APP_TABS)[number];

export type Route =
  | { name: "home" | "login" | "register" | "new-workspace" | "welcome" | "console" | "topic-plaza" | "agents" | "groups" | "projects" | "apps" | "stats" | "baseline" }
  | { name: "docs"; slug: string | null } | { name: "reset-password" | "invite"; token: string | null }
  | { name: "oauth"; provider: string; code: string | null; state: string | null }
  | { name: "integration-bind"; provider: string; token: string | null }
  | { name: "cli-login"; state: string | null; redirectUri: string | null; challenge: string | null }
  | { name: "topics"; id: string | null; creating?: boolean; layout?: "split" }
  | { name: "run"; topicId: string; runId: string; layout?: "split" } | { name: "agent" | "bot" | "group" | "project"; id: string }
  | { name: "automations"; id: string | null; groupId?: string }
  | { name: "app"; id: string; tab: AppTab; originRun?: string; environment?: string; conflictDeployId?: string }
  | { name: "infra"; tab: InfraTab; id?: string }
  | { name: "monitoring"; tab: MonitoringTab; eventId?: string; incidentId?: string; metric?: string; targetKind?: string; targetId?: string; from?: string; to?: string }
  | { name: "settings"; section: SettingsSection } | { name: "not-found"; path: string };

const inList = <T extends string>(list: readonly T[], v?: string): v is T => Boolean(v && (list as readonly string[]).includes(v));
const SIMPLE = new Set(["login", "register", "new-workspace", "welcome", "console", "stats"]);

function parseAppRoute(id: string, [s0, s1, s2, s3]: string[], query: URLSearchParams): Route {
  const isDirect = inList(APP_TABS, s0);
  const tab: AppTab = isDirect ? s0 : s0 && inList(APP_TABS, s1) ? s1 : "deploy";
  const conflictDeployId = tab === "deploy" ? (isDirect ? (s1 === "conflict" && s2 ? s2 : undefined) : (s2 === "conflict" && s3 ? s3 : undefined)) : undefined;
  return { name: "app", id, tab, originRun: query.get("origin_run") ?? undefined, environment: tab === "profile" ? undefined : isDirect || !s0 ? (query.get("env") ?? undefined) : s0, ...(conflictDeployId ? { conflictDeployId } : {}) };
}

export function parseRoute(location: string): Route {
  const url = new URL(location, "http://localhost"), query = new URLSearchParams(url.search);
  const rawHash = url.hash.replace(/^#\/?/, ""), qIdx = rawHash.indexOf("?");
  const hashPath = (qIdx >= 0 ? rawHash.slice(0, qIdx) : rawHash).replace(/^\/+|\/+$/g, "");
  if (qIdx >= 0) new URLSearchParams(rawHash.slice(qIdx + 1)).forEach((v, k) => query.set(k, v));
  const path = url.hash.startsWith("#/") ? hashPath : hashPath || url.pathname.replace(/^\/+|\/+$/g, "");
  const [head = "", tail, ...rest] = path.split("/"), rem = [tail, ...rest].filter(Boolean).join("/"), q = (k: string) => query.get(k) ?? undefined;

  if (head === "login" && rem.startsWith("oauth/")) return { name: "oauth", provider: rem.slice(6), code: query.get("code"), state: query.get("state") };
  if (!head) return { name: "home" };
  if (SIMPLE.has(head)) return { name: head } as Route;
  if (head === "docs") return { name: "docs", slug: rem || null };
  if (head === "reset-password" || head === "invite") return { name: head, token: query.get("token") };
  if (head === "cli-login") return { name: "cli-login", state: query.get("state"), redirectUri: query.get("redirect_uri"), challenge: query.get("challenge") };
  if (head === "invitations") return tail === "accept" ? { name: "invite", token: query.get("token") } : { name: "not-found", path };
  if (head === "integrations") return tail && rest[0] === "bind" ? { name: "integration-bind", provider: tail, token: query.get("token") } : { name: "not-found", path };
  if (head === "topics" || head === "topic") {
    if (tail === "new") return { name: "topics", id: null, creating: true };
    if (tail === "plaza") return { name: "topic-plaza" };
    const layout = query.get("view") === "split" ? { layout: "split" as const } : {};
    return tail && rest[0] === "runs" && rest[1] ? { name: "run", topicId: tail, runId: rest[1], ...layout } : { name: "topics", id: tail || null, ...layout };
  }
  if (head === "agents" || head === "agent") return !tail ? { name: "agents" } : { name: rest[0] === "bot" ? "bot" : "agent", id: tail };
  if (head === "groups") return tail ? { name: "group", id: tail } : { name: "groups" };
  if (head === "automations") return { name: "automations", id: tail || null, groupId: q("group") };
  if (head === "projects") return tail ? { name: "project", id: tail } : { name: "projects" };
  if (head === "apps" || head === "app") return tail ? parseAppRoute(tail, rest, query) : { name: "apps" };
  if (head === "infra") { const v = inList(INFRA_TABS, tail), tab: InfraTab = v ? tail : "machines"; return v && rest[0] ? { name: "infra", tab, id: rest[0] } : { name: "infra", tab }; }
  if (head === "monitoring") return { name: "monitoring", tab: inList(MONITORING_TABS, tail) ? tail : "overview", eventId: q("event"), incidentId: q("incident"), metric: q("metric"), targetKind: q("target_kind"), targetId: q("target_id"), from: q("from"), to: q("to") };
  if (head === "settings") return { name: "settings", section: inList(SETTINGS_SECTIONS, tail) ? tail : "preferences" };
  return head === "__baseline" && import.meta.env.DEV ? { name: "baseline" } : { name: "not-found", path };
}

const routeListeners = new Set<() => void>();
const notifyRoute = () => { for (const fn of routeListeners) fn(); };
const fmtHash = (p: string, q?: Record<string, string>) => `#/${p.replace(/^\/+/, "")}${q && Object.keys(q).length ? `?${new URLSearchParams(q)}` : ""}`;
export const navigate = (p: string, q?: Record<string, string>) => { const n = fmtHash(p, q); if (window.location.hash === n) notifyRoute(); else window.location.hash = n; };
export const replaceHash = (p: string, q?: Record<string, string>) => { window.history.replaceState(null, "", fmtHash(p, q)); notifyRoute(); };
export function replaceRoute(p: string) {
  const n = `/#/${p.replace(/^\/+/, "")}`;
  if (!(window.location.pathname === "/" && !window.location.search && window.location.hash === n.slice(1))) window.history.replaceState(null, "", n);
  notifyRoute();
}

const LIST_PATH: Partial<Record<Route["name"], string>> = { run: "topics", agent: "agents", bot: "agents", group: "groups", project: "projects", app: "apps" };
export const sectionListPath = (r: Route): string | null =>
  r.name === "topics" ? (r.id || r.creating ? "topics" : null) : r.name === "automations" ? (r.id || r.groupId ? "automations" : null)
    : r.name === "infra" ? (r.id ? `infra/${r.tab}` : null) : (LIST_PATH[r.name] ?? null);

export function useWorkspaceSwitchReset(workspaceId: string | null, route: Route) {
  const prev = useRef<string | null>(null);
  useEffect(() => {
    const last = prev.current; prev.current = workspaceId;
    if (workspaceId && last && last !== workspaceId) { const p = sectionListPath(route); if (p) replaceHash(p); }
  }, [workspaceId, route]);
}

export function useRoute(): Route {
  const [route, setRoute] = useState<Route>(() => parseRoute(window.location.href));
  useEffect(() => {
    const onChange = () => setRoute((c) => { const n = parseRoute(window.location.href); return JSON.stringify(c) === JSON.stringify(n) ? c : n; });
    window.addEventListener("hashchange", onChange); window.addEventListener("popstate", onChange); routeListeners.add(onChange);
    return () => { window.removeEventListener("hashchange", onChange); window.removeEventListener("popstate", onChange); routeListeners.delete(onChange); };
  }, []);
  return route;
}
