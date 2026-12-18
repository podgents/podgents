import type { GentWho } from "@/components/gent/geometry";
import type { MessageKey } from "@/lib/messages";
import type { Route } from "@/lib/router";
import { readJson, writeJson } from "./storage";

export type GuidePageId = "console" | "topics" | "topic-plaza" | "agents" | "groups" | "automations" | "projects" | "apps" | "infra" | "monitoring" | "stats" | "settings";
export type GuidePlacement = "auto" | "top" | "bottom" | "left" | "right";
export interface GuideStep { id: string; target?: string; titleKey: MessageKey; bodyKey: MessageKey; who?: GentWho; placement?: GuidePlacement; optional?: boolean }
export interface PageGuideDefinition { id: GuidePageId; routePath: string; titleKey: MessageKey; permission?: string; steps: GuideStep[] }
export interface OnboardingState { enabled: boolean; seenPages: GuidePageId[] }

type StepSpec = readonly [string, string, GentWho, GuidePlacement?, boolean?];
type PageSpec = readonly [GuidePageId, string, string | undefined, readonly StepSpec[]];
const S = "[data-page-scroll]", A = "[data-page-toolbar-actions]";
const SPECS: readonly PageSpec[] = [
  ["console", "console", undefined, [["console-canvas", '[data-guide="console-canvas"]', "gent"], ["console-dock", '[data-guide="console-dock"]', "atlas", "top", true], ["console-gallery", '[data-guide="console-gallery"]', "pixel", "top", true]]],
  ["topics", "topics", "collab.topic.message", [["topics-new", '[data-guide="topbar-new-topic"], [data-guide="topics-new"]', "gent", "bottom"], ["topics-layout", '[data-guide="topics-layout"]', "pixel", "bottom", true], ["topics-plaza", '[data-guide="topics-plaza"]', "atlas", "bottom", true], ["topics-search", '[data-guide="topbar-search"]', "beacon", "bottom", true]]],
  ["topic-plaza", "topics/plaza", "collab.topic.message", [["plaza-board", '[data-guide="plaza-board"]', "atlas"], ["plaza-filters", '[data-guide="plaza-filters"]', "pixel", "bottom", true]]],
  ["agents", "agents", undefined, [["agents-list", S, "gent"], ["agents-create", A, "forge", "bottom", true]]],
  ["groups", "groups", "collab.work_group.manage", [["groups-list", S, "atlas"], ["groups-create", A, "quill", "bottom", true]]],
  ["automations", "automations", "collab.automation.manage", [["automations-list", S, "forge"], ["automations-create", A, "beacon", "bottom", true]]],
  ["projects", "projects", "collab.project.read", [["projects-list", S, "quill"], ["projects-create", A, "gent", "bottom", true]]],
  ["apps", "apps", "app.read", [["apps-list", S, "forge"], ["apps-create", A, "pixel", "bottom", true]]],
  ["infra", "infra", "infra.read", [["infra-tabs", '[data-guide="infra-tabs"]', "beacon", "bottom"], ["infra-actions", A, "forge", "bottom", true]]],
  ["monitoring", "monitoring", "infra.read", [["monitoring-tabs", '[data-guide="monitoring-tabs"]', "beacon", "bottom"], ["monitoring-content", S, "atlas"]]],
  ["stats", "stats", "collab.stats.read", [["stats-toolbar", "[data-page-toolbar]", "pixel", "bottom"], ["stats-content", S, "quill"]]],
  ["settings", "settings/preferences", undefined, [["settings-nav", '[data-guide="settings-nav"]', "gent", "right"], ["settings-guides-nav", '[data-guide="settings-guides-nav"]', "atlas", "right", true]]],
];

export const PAGE_GUIDES: readonly PageGuideDefinition[] = SPECS.map(([id, routePath, permission, steps]) => ({
  id, routePath, titleKey: `guide.page.${id}.name` as MessageKey, ...(permission ? { permission } : {}),
  steps: steps.map(([stepId, target, who, placement, optional], i) => ({ id: stepId, target, titleKey: `guide.page.${id}.s${i + 1}.title` as MessageKey, bodyKey: `guide.page.${id}.s${i + 1}.body` as MessageKey, who, ...(placement ? { placement } : {}), ...(optional ? { optional } : {}) })),
}));
const GUIDE_MAP = new Map(PAGE_GUIDES.map((g) => [g.id, g])), keyOf = (uid: string | null) => `podgents.onboarding.v1:${uid || "anon"}`;
export const DEFAULT_ONBOARDING_STATE: OnboardingState = { enabled: true, seenPages: [] };
export const getPageGuide = (id: GuidePageId) => GUIDE_MAP.get(id);
export const visiblePageGuides = (can: (point: string) => boolean) => PAGE_GUIDES.filter((g) => !g.permission || can(g.permission));
export function guideIdForRoute(route: Route): GuidePageId | null {
  if (route.name === "topics") return route.creating ? null : "topics";
  if (route.name === "automations" || route.name === "infra") return route.id ? null : route.name;
  if (route.name === "settings") return route.section === "guides" ? null : "settings";
  return GUIDE_MAP.has(route.name as GuidePageId) ? (route.name as GuidePageId) : null;
}
export function loadOnboardingState(userId: string | null): OnboardingState {
  const p = readJson<Partial<OnboardingState>>(keyOf(userId));
  if (!p) return DEFAULT_ONBOARDING_STATE;
  const seen = Array.isArray(p.seenPages) ? p.seenPages.filter((x): x is GuidePageId => typeof x === "string" && GUIDE_MAP.has(x as GuidePageId)) : [];
  return { enabled: typeof p.enabled === "boolean" ? p.enabled : true, seenPages: [...new Set(seen)] };
}
export const saveOnboardingState = (userId: string | null, state: OnboardingState) => writeJson(keyOf(userId), state);
