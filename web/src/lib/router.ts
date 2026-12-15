import { useEffect, useRef, useState } from "react";

/** Hash routing (`#/page`), also accepting plain paths redirected by the control plane. */

export const SETTINGS_SECTIONS = [
  "desktop",
  "preferences",
  "guides",
  "notifications",
  "credentials",
  "members",
  "apps",
  "roles",
  "connections",
  "skills",
  "fields",
  "repositories",
  "modelService",
  "modelUsage",
  "audit",
  "workspace",
] as const;
export type SettingsSection = (typeof SETTINGS_SECTIONS)[number];

export const INFRA_TABS = ["machines", "clusters", "environments"] as const;
export type InfraTab = (typeof INFRA_TABS)[number];

export const MONITORING_TABS = ["overview", "alerts", "ops", "dashboards", "configs", "explorer"] as const;
export type MonitoringTab = (typeof MONITORING_TABS)[number];

/** The app modules: profile (all environments), deploy, deployment, config, logs, ingress, monitoring, alerts. */
export const APP_TABS = ["profile", "config", "deploy", "deployment", "logs", "ingress", "monitoring", "alerts"] as const;
export type AppTab = (typeof APP_TABS)[number];

export type Route =
  | { name: "home" }
  | { name: "docs"; slug: string | null }
  | { name: "login" }
  | { name: "register" }
  | { name: "reset-password"; token: string | null }
  | { name: "oauth"; provider: string; code: string | null; state: string | null }
  | { name: "invite"; token: string | null }
  /** External integration account bind confirmation (`#/integrations/feishu/bind?token=…`). */
  | { name: "integration-bind"; provider: string; token: string | null }
  /** CLI browser pairing (`#/cli-login?state=…`), not a navigation route. */
  | { name: "cli-login"; state: string | null; redirectUri: string | null; challenge: string | null }
  | { name: "new-workspace" }
  | { name: "welcome" }
  | { name: "console" }
  | { name: "topics"; id: string | null; creating?: boolean; layout?: "split" }
  /** Workspace-wide topic Kanban board (`#/topics/plaza`). */
  | { name: "topic-plaza" }
  /** Single run detail (`#/topics/{topicId}/runs/{runId}`), opened as a dialog above the conversation. */
  | { name: "run"; topicId: string; runId: string; layout?: "split" }
  | { name: "agents" }
  | { name: "agent"; id: string }
  | { name: "bot"; id: string }
  | { name: "groups" }
  | { name: "group"; id: string }
  | { name: "automations"; id: string | null; groupId?: string }
  | { name: "projects" }
  | { name: "project"; id: string }
  | { name: "apps" }
  | { name: "app"; id: string; tab: AppTab; originRun?: string; environment?: string; conflictDeployId?: string }
  | { name: "infra"; tab: InfraTab; id?: string }
  | {
      name: "monitoring";
      tab: MonitoringTab;
      eventId?: string;
      incidentId?: string;
      metric?: string;
      targetKind?: string;
      targetId?: string;
      from?: string;
      to?: string;
    }
  | { name: "stats" }
  | { name: "settings"; section: SettingsSection }
  | { name: "baseline" }
  | { name: "not-found"; path: string };

interface LocationParts {
  path: string;
  query: URLSearchParams;
}

function isSettingsSection(value: string): value is SettingsSection {
  return (SETTINGS_SECTIONS as readonly string[]).includes(value);
}

function isInfraTab(value: string): value is InfraTab {
  return (INFRA_TABS as readonly string[]).includes(value);
}

function isMonitoringTab(value: string): value is MonitoringTab {
  return (MONITORING_TABS as readonly string[]).includes(value);
}

function isAppTab(value: string): value is AppTab {
  return (APP_TABS as readonly string[]).includes(value);
}

function normalizeAppTab(value: string | undefined): AppTab | null {
  if (!value) return null;
  return isAppTab(value) ? value : null;
}

function parseAppRoute(appId: string, rest: string[], query: URLSearchParams): Route {
  const [seg0, seg1, seg2, seg3] = rest;
  // `#/apps/:id/profile` or legacy `#/apps/:id/:tab?env=...`
  const directTab = normalizeAppTab(seg0);
  if (directTab) {
    const conflictDeployId = directTab === "deploy" && seg1 === "conflict" && seg2 ? seg2 : undefined;
    return {
      name: "app",
      id: appId,
      tab: directTab,
      environment: directTab === "profile" ? undefined : query.get("env") ?? undefined,
      originRun: query.get("origin_run") ?? undefined,
      conflictDeployId,
    };
  }
  // `#/apps/:id/:env/:module` and `#/apps/:id/:env/deploy/conflict/:deployId`
  if (seg0) {
    const envTab = normalizeAppTab(seg1) ?? "deploy";
    const conflictDeployId = envTab === "deploy" && seg2 === "conflict" && seg3 ? seg3 : undefined;
    return {
      name: "app",
      id: appId,
      tab: envTab,
      environment: envTab === "profile" ? undefined : seg0,
      originRun: query.get("origin_run") ?? undefined,
      conflictDeployId,
    };
  }
  return {
    name: "app",
    id: appId,
    tab: "deploy",
    environment: query.get("env") ?? undefined,
    originRun: query.get("origin_run") ?? undefined,
  };
}

/**
 * Reads both plain paths and the hash:
 * - control-plane emails use `/reset-password?token=…` and OAuth returns to `/login/oauth/github?code=…`;
 * - in-product navigation uses `#/page?query`.
 * Hash query parameters win over location.search so a page can replace them.
 */
function parseLocation(href: string): LocationParts {
  const url = new URL(href, "http://localhost");
  const query = new URLSearchParams(url.search);
  const rawHash = url.hash.replace(/^#\/?/, "");
  const hashIndex = rawHash.indexOf("?");
  const hashPath = (hashIndex >= 0 ? rawHash.slice(0, hashIndex) : rawHash).replace(/^\/+|\/+$/g, "");
  if (hashIndex >= 0) {
    new URLSearchParams(rawHash.slice(hashIndex + 1)).forEach((value, key) => query.set(key, value));
  }
  const hasHashRoute = url.hash.startsWith("#/");
  const path = hasHashRoute ? hashPath : hashPath || url.pathname.replace(/^\/+|\/+$/g, "");
  return { path, query };
}

export function parseRoute(location: string): Route {
  const { path, query } = parseLocation(location);
  const [head = "", tail, ...rest] = path.split("/");
  const remainder = [tail, ...rest].filter(Boolean).join("/");

  if (head === "login" && remainder.startsWith("oauth/")) {
    return {
      name: "oauth",
      provider: remainder.slice("oauth/".length),
      code: query.get("code"),
      state: query.get("state"),
    };
  }

  switch (head) {
    case "":
      return { name: "home" };
    case "docs":
      return { name: "docs", slug: remainder || null };
    case "login":
      return { name: "login" };
    case "register":
      return { name: "register" };
    case "reset-password":
      return { name: "reset-password", token: query.get("token") };
    case "invite":
      return { name: "invite", token: query.get("token") };
    case "cli-login":
      return {
        name: "cli-login",
        state: query.get("state"),
        redirectUri: query.get("redirect_uri"),
        challenge: query.get("challenge"),
      };
    case "invitations":
      if (tail === "accept") return { name: "invite", token: query.get("token") };
      return { name: "not-found", path };
    case "integrations":
      if (tail && rest[0] === "bind") return { name: "integration-bind", provider: tail, token: query.get("token") };
      return { name: "not-found", path };
    case "new-workspace":
      return { name: "new-workspace" };
    case "welcome":
      return { name: "welcome" };
    case "console":
      return { name: "console" };
    case "topics":
    case "topic":
      if (tail === "new") return { name: "topics", id: null, creating: true };
      if (tail === "plaza") return { name: "topic-plaza" };
      if (tail && rest[0] === "runs" && rest[1]) {
        return {
          name: "run",
          topicId: tail,
          runId: rest[1],
          ...(query.get("view") === "split" ? { layout: "split" as const } : {}),
        };
      }
      return {
        name: "topics",
        id: tail || null,
        ...(query.get("view") === "split" ? { layout: "split" as const } : {}),
      };
    case "agents":
    case "agent":
      if (!tail) return { name: "agents" };
      if (rest[0] === "bot") return { name: "bot", id: tail };
      return { name: "agent", id: tail };
    case "groups":
      return tail ? { name: "group", id: tail } : { name: "groups" };
    case "automations":
      return { name: "automations", id: tail || null, groupId: query.get("group") ?? undefined };
    case "projects":
      return tail ? { name: "project", id: tail } : { name: "projects" };
    case "apps":
    case "app":
      if (!tail) return { name: "apps" };
      return parseAppRoute(tail, rest, query);
    case "infra": {
      const tab = tail && isInfraTab(tail) ? tail : "machines";
      const id = tail && isInfraTab(tail) ? rest[0] || undefined : undefined;
      return id ? { name: "infra", tab, id } : { name: "infra", tab };
    }
    case "monitoring": {
      const tab = tail && isMonitoringTab(tail) ? tail : "overview";
      return {
        name: "monitoring",
        tab,
        eventId: query.get("event") ?? undefined,
        incidentId: query.get("incident") ?? undefined,
        metric: query.get("metric") ?? undefined,
        targetKind: query.get("target_kind") ?? undefined,
        targetId: query.get("target_id") ?? undefined,
        from: query.get("from") ?? undefined,
        to: query.get("to") ?? undefined,
      };
    }
    case "stats":
      return { name: "stats" };
    case "settings":
      return { name: "settings", section: tail && isSettingsSection(tail) ? tail : "preferences" };
    case "__baseline":
      // Diagnostics page for local development; production builds do not expose it.
      return import.meta.env.DEV ? { name: "baseline" } : { name: "not-found", path };
    default:
      return { name: "not-found", path };
  }
}

const routeListeners = new Set<() => void>();

/** An unchanged address fires no `hashchange`, so notify once to keep the in-memory route in sync. */
function notifyRoute() {
  for (const listener of routeListeners) listener();
}

export function navigate(path: string, query?: Record<string, string>) {
  const search = query ? new URLSearchParams(query).toString() : "";
  const next = `#/${path.replace(/^\/+/, "")}${search ? `?${search}` : ""}`;
  if (window.location.hash === next) {
    notifyRoute();
    return;
  }
  window.location.hash = next;
}

/**
 * Replaces the address without a history entry and syncs the in-memory route.
 * `history.replaceState` alone fires no `hashchange`, which would leave the page on the old route.
 */
export function replaceHash(path: string, query?: Record<string, string>) {
  const search = query ? new URLSearchParams(query).toString() : "";
  const next = `#/${path.replace(/^\/+/, "")}${search ? `?${search}` : ""}`;
  window.history.replaceState(null, "", next);
  notifyRoute();
}

/**
 * Replaces the address (path and query) without a history entry and syncs the route.
 * Used after an OAuth return to strip the one-time `code` and `state` from the address bar.
 */
export function replaceRoute(path: string) {
  const next = `/#/${path.replace(/^\/+/, "")}`;
  if (window.location.pathname === "/" && window.location.search === "" && `${window.location.hash}` === next.slice(1)) {
    notifyRoute();
    return;
  }
  window.history.replaceState(null, "", next);
  notifyRoute();
}

function sameRoute(left: Route, right: Route) {
  return JSON.stringify(left) === JSON.stringify(right);
}

/**
 * The list page that owns the current workspace-scoped id, or null for routes that
 * already address a page rather than a record.
 */
export function sectionListPath(route: Route): string | null {
  switch (route.name) {
    case "topics":
      return route.id || route.creating ? "topics" : null;
    case "run":
      return "topics";
    case "agent":
    case "bot":
      return "agents";
    case "group":
      return "groups";
    case "automations":
      return route.id || route.groupId ? "automations" : null;
    case "project":
      return "projects";
    case "app":
      return "apps";
    case "infra":
      return route.id ? `infra/${route.tab}` : null;
    default:
      return null;
  }
}

/**
 * Records belong to one workspace, so a switch keeps the current section and drops its id.
 * The address is replaced rather than pushed: the old id cannot resolve in the new workspace.
 * The first resolved workspace is not a switch, which keeps deep links intact after a reload.
 */
export function useWorkspaceSwitchReset(workspaceId: string | null, route: Route) {
  const previous = useRef<string | null>(null);
  useEffect(() => {
    const last = previous.current;
    previous.current = workspaceId;
    if (!workspaceId || !last || last === workspaceId) return;
    const path = sectionListPath(route);
    if (path) replaceHash(path);
  }, [workspaceId, route]);
}

export function useRoute(): Route {
  const [route, setRoute] = useState<Route>(() => parseRoute(window.location.href));

  useEffect(() => {
    const onChange = () =>
      setRoute((current) => {
        const next = parseRoute(window.location.href);
        return sameRoute(current, next) ? current : next;
      });
    window.addEventListener("hashchange", onChange);
    window.addEventListener("popstate", onChange);
    routeListeners.add(onChange);
    return () => {
      window.removeEventListener("hashchange", onChange);
      window.removeEventListener("popstate", onChange);
      routeListeners.delete(onChange);
    };
  }, []);

  return route;
}