import type { GentWho } from "@/components/gent/geometry";
import type { MessageKey } from "@/lib/messages";
import type { Route } from "@/lib/router";

export type GuidePageId =
  | "console"
  | "topics"
  | "topic-plaza"
  | "agents"
  | "groups"
  | "automations"
  | "projects"
  | "apps"
  | "infra"
  | "monitoring"
  | "stats"
  | "settings";

export type GuidePlacement = "auto" | "top" | "bottom" | "left" | "right";

export interface GuideStep {
  id: string;
  /** CSS selector for the spotlight target; omit for a centered step card. */
  target?: string;
  titleKey: MessageKey;
  bodyKey: MessageKey;
  who?: GentWho;
  placement?: GuidePlacement;
  /** Skip this step automatically when its target is not mounted or visible. */
  optional?: boolean;
}

export interface PageGuideDefinition {
  id: GuidePageId;
  routePath: string;
  titleKey: MessageKey;
  /** Permission point matching product nav visibility; omitted means open to all members. */
  permission?: string;
  steps: GuideStep[];
}

export interface OnboardingState {
  /** Automatically launch the page guide on the first visit to an unseen page. */
  enabled: boolean;
  /** Page guides already completed or dismissed by this user. */
  seenPages: GuidePageId[];
  /** Workspaces where the user has finished or skipped the welcome launchpad. */
  welcomedWorkspaces: string[];
}

export const PAGE_GUIDES: readonly PageGuideDefinition[] = [
  {
    id: "console",
    routePath: "console",
    titleKey: "guide.page.console.name",
    steps: [
      {
        id: "console-canvas",
        target: '[data-guide="console-canvas"]',
        titleKey: "guide.page.console.s1.title",
        bodyKey: "guide.page.console.s1.body",
        who: "gent",
      },
      {
        id: "console-dock",
        target: '[data-guide="console-dock"]',
        titleKey: "guide.page.console.s2.title",
        bodyKey: "guide.page.console.s2.body",
        who: "atlas",
        placement: "top",
        optional: true,
      },
      {
        id: "console-gallery",
        target: '[data-guide="console-gallery"]',
        titleKey: "guide.page.console.s3.title",
        bodyKey: "guide.page.console.s3.body",
        who: "pixel",
        placement: "top",
        optional: true,
      },
    ],
  },
  {
    id: "topics",
    routePath: "topics",
    titleKey: "guide.page.topics.name",
    permission: "collab.topic.message",
    steps: [
      {
        id: "topics-new",
        target: '[data-guide="topbar-new-topic"]',
        titleKey: "guide.page.topics.s1.title",
        bodyKey: "guide.page.topics.s1.body",
        who: "gent",
        placement: "bottom",
      },
      {
        id: "topics-layout",
        target: '[data-guide="topics-layout"]',
        titleKey: "guide.page.topics.s2.title",
        bodyKey: "guide.page.topics.s2.body",
        who: "pixel",
        placement: "bottom",
        optional: true,
      },
      {
        id: "topics-plaza",
        target: '[data-guide="topics-plaza"]',
        titleKey: "guide.page.topics.s3.title",
        bodyKey: "guide.page.topics.s3.body",
        who: "atlas",
        placement: "bottom",
        optional: true,
      },
      {
        id: "topics-search",
        target: '[data-guide="topbar-search"]',
        titleKey: "guide.page.topics.s4.title",
        bodyKey: "guide.page.topics.s4.body",
        who: "beacon",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "topic-plaza",
    routePath: "topics/plaza",
    titleKey: "guide.page.topic-plaza.name",
    permission: "collab.topic.message",
    steps: [
      {
        id: "plaza-board",
        target: '[data-guide="plaza-board"]',
        titleKey: "guide.page.topic-plaza.s1.title",
        bodyKey: "guide.page.topic-plaza.s1.body",
        who: "atlas",
      },
      {
        id: "plaza-filters",
        target: '[data-guide="plaza-filters"]',
        titleKey: "guide.page.topic-plaza.s2.title",
        bodyKey: "guide.page.topic-plaza.s2.body",
        who: "pixel",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "agents",
    routePath: "agents",
    titleKey: "guide.page.agents.name",
    steps: [
      {
        id: "agents-list",
        target: '[data-page-scroll]',
        titleKey: "guide.page.agents.s1.title",
        bodyKey: "guide.page.agents.s1.body",
        who: "gent",
      },
      {
        id: "agents-create",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.agents.s2.title",
        bodyKey: "guide.page.agents.s2.body",
        who: "forge",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "groups",
    routePath: "groups",
    titleKey: "guide.page.groups.name",
    permission: "collab.work_group.manage",
    steps: [
      {
        id: "groups-list",
        target: '[data-page-scroll]',
        titleKey: "guide.page.groups.s1.title",
        bodyKey: "guide.page.groups.s1.body",
        who: "atlas",
      },
      {
        id: "groups-create",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.groups.s2.title",
        bodyKey: "guide.page.groups.s2.body",
        who: "quill",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "automations",
    routePath: "automations",
    titleKey: "guide.page.automations.name",
    permission: "collab.automation.manage",
    steps: [
      {
        id: "automations-list",
        target: '[data-page-scroll]',
        titleKey: "guide.page.automations.s1.title",
        bodyKey: "guide.page.automations.s1.body",
        who: "forge",
      },
      {
        id: "automations-create",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.automations.s2.title",
        bodyKey: "guide.page.automations.s2.body",
        who: "beacon",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "projects",
    routePath: "projects",
    titleKey: "guide.page.projects.name",
    permission: "collab.project.read",
    steps: [
      {
        id: "projects-list",
        target: '[data-page-scroll]',
        titleKey: "guide.page.projects.s1.title",
        bodyKey: "guide.page.projects.s1.body",
        who: "quill",
      },
      {
        id: "projects-create",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.projects.s2.title",
        bodyKey: "guide.page.projects.s2.body",
        who: "gent",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "apps",
    routePath: "apps",
    titleKey: "guide.page.apps.name",
    permission: "app.read",
    steps: [
      {
        id: "apps-list",
        target: '[data-page-scroll]',
        titleKey: "guide.page.apps.s1.title",
        bodyKey: "guide.page.apps.s1.body",
        who: "forge",
      },
      {
        id: "apps-create",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.apps.s2.title",
        bodyKey: "guide.page.apps.s2.body",
        who: "pixel",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "infra",
    routePath: "infra",
    titleKey: "guide.page.infra.name",
    permission: "infra.read",
    steps: [
      {
        id: "infra-tabs",
        target: '[data-guide="infra-tabs"]',
        titleKey: "guide.page.infra.s1.title",
        bodyKey: "guide.page.infra.s1.body",
        who: "beacon",
        placement: "bottom",
      },
      {
        id: "infra-actions",
        target: '[data-page-toolbar-actions]',
        titleKey: "guide.page.infra.s2.title",
        bodyKey: "guide.page.infra.s2.body",
        who: "forge",
        placement: "bottom",
        optional: true,
      },
    ],
  },
  {
    id: "monitoring",
    routePath: "monitoring",
    titleKey: "guide.page.monitoring.name",
    permission: "infra.read",
    steps: [
      {
        id: "monitoring-tabs",
        target: '[data-guide="monitoring-tabs"]',
        titleKey: "guide.page.monitoring.s1.title",
        bodyKey: "guide.page.monitoring.s1.body",
        who: "beacon",
        placement: "bottom",
      },
      {
        id: "monitoring-content",
        target: '[data-page-scroll]',
        titleKey: "guide.page.monitoring.s2.title",
        bodyKey: "guide.page.monitoring.s2.body",
        who: "atlas",
      },
    ],
  },
  {
    id: "stats",
    routePath: "stats",
    titleKey: "guide.page.stats.name",
    permission: "collab.stats.read",
    steps: [
      {
        id: "stats-toolbar",
        target: '[data-page-toolbar]',
        titleKey: "guide.page.stats.s1.title",
        bodyKey: "guide.page.stats.s1.body",
        who: "pixel",
        placement: "bottom",
      },
      {
        id: "stats-content",
        target: '[data-page-scroll]',
        titleKey: "guide.page.stats.s2.title",
        bodyKey: "guide.page.stats.s2.body",
        who: "quill",
      },
    ],
  },
  {
    id: "settings",
    routePath: "settings/preferences",
    titleKey: "guide.page.settings.name",
    steps: [
      {
        id: "settings-nav",
        target: '[data-guide="settings-nav"]',
        titleKey: "guide.page.settings.s1.title",
        bodyKey: "guide.page.settings.s1.body",
        who: "gent",
        placement: "right",
      },
      {
        id: "settings-guides-nav",
        target: '[data-guide="settings-guides-nav"]',
        titleKey: "guide.page.settings.s2.title",
        bodyKey: "guide.page.settings.s2.body",
        who: "atlas",
        placement: "right",
        optional: true,
      },
    ],
  },
];

const GUIDE_MAP = new Map<GuidePageId, PageGuideDefinition>(PAGE_GUIDES.map((guide) => [guide.id, guide]));

const VALID_GUIDE_IDS = new Set<string>(PAGE_GUIDES.map((guide) => guide.id));

const STORAGE_PREFIX = "podgents.onboarding.v1";

export const DEFAULT_ONBOARDING_STATE: OnboardingState = {
  enabled: true,
  seenPages: [],
  welcomedWorkspaces: [],
};

/** Looks up the guide definition for a page ID. */
export function getPageGuide(id: GuidePageId): PageGuideDefinition | undefined {
  return GUIDE_MAP.get(id);
}

/** Filters page guides to those the current user's permissions allow opening. */
export function visiblePageGuides(can: (point: string) => boolean): PageGuideDefinition[] {
  return PAGE_GUIDES.filter((guide) => !guide.permission || can(guide.permission));
}

/** Maps a route to its first-visit page guide, or null when no guide applies. */
export function guideIdForRoute(route: Route): GuidePageId | null {
  switch (route.name) {
    case "console":
      return "console";
    case "topics":
      return route.creating ? null : "topics";
    case "topic-plaza":
      return "topic-plaza";
    case "agents":
      return "agents";
    case "groups":
      return "groups";
    case "automations":
      return route.id ? null : "automations";
    case "projects":
      return "projects";
    case "apps":
      return "apps";
    case "infra":
      return route.id ? null : "infra";
    case "monitoring":
      return "monitoring";
    case "stats":
      return "stats";
    case "settings":
      // Avoid launching the settings guide when the user navigates directly to manage guides.
      return route.section === "guides" ? null : "settings";
    default:
      return null;
  }
}

function storageKey(userId: string | null): string {
  return `${STORAGE_PREFIX}:${userId || "anon"}`;
}

/** Reads persisted onboarding preferences and seen pages for the given user. */
export function loadOnboardingState(userId: string | null): OnboardingState {
  try {
    const raw = window.localStorage.getItem(storageKey(userId));
    if (!raw) return DEFAULT_ONBOARDING_STATE;
    const parsed = JSON.parse(raw) as Partial<OnboardingState>;
    const seenPages = Array.isArray(parsed.seenPages)
      ? parsed.seenPages.filter((item): item is GuidePageId => typeof item === "string" && VALID_GUIDE_IDS.has(item))
      : [];
    const welcomedWorkspaces = Array.isArray(parsed.welcomedWorkspaces)
      ? parsed.welcomedWorkspaces.filter((item): item is string => typeof item === "string" && item.length > 0)
      : [];
    return {
      enabled: typeof parsed.enabled === "boolean" ? parsed.enabled : true,
      seenPages: Array.from(new Set(seenPages)),
      welcomedWorkspaces: Array.from(new Set(welcomedWorkspaces)),
    };
  } catch {
    return DEFAULT_ONBOARDING_STATE;
  }
}

/** Persists onboarding preferences and seen pages for the given user. */
export function saveOnboardingState(userId: string | null, state: OnboardingState): void {
  try {
    window.localStorage.setItem(storageKey(userId), JSON.stringify(state));
  } catch {
    /* Ignored in private browsing mode */
  }
}
