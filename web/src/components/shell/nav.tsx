import type { ReactNode } from "react";
import { Activity, BarChart3, Bot, Boxes, Folder, LayoutDashboard, MessageSquare, Package, Server, Settings, Sparkles } from "lucide-react";

interface NavItem {
  key: string;
  labelKey: string;
  icon: ReactNode;
  /** Point required to read the page; entries without one are available to every member. */
  permission?: string;
}

/**
 * Product navigation (from the prototype sidebar): every authenticated business page uses this config.
 *
 * Entries follow the role's permissions: a page the role cannot read is left out instead of shown
 * locked. The server still authorises every request, so `can()` only decides what is rendered.
 */
const PRODUCT_NAV: NavItem[] = [
  { key: "console", labelKey: "nav.console", icon: <LayoutDashboard className="ic" /> },
  { key: "topics", labelKey: "nav.topics", icon: <MessageSquare className="ic" />, permission: "collab.topic.message" },
  { key: "agents", labelKey: "nav.agents", icon: <Bot className="ic" /> },
  { key: "groups", labelKey: "nav.groups", icon: <Boxes className="ic" />, permission: "collab.work_group.manage" },
  { key: "automations", labelKey: "nav.automations", icon: <Sparkles className="ic" />, permission: "collab.automation.manage" },
  { key: "projects", labelKey: "nav.projects", icon: <Folder className="ic" />, permission: "collab.project.read" },
  { key: "apps", labelKey: "nav.apps", icon: <Package className="ic" />, permission: "app.read" },
  { key: "infra", labelKey: "nav.infra", icon: <Server className="ic" />, permission: "infra.read" },
  { key: "monitoring", labelKey: "nav.monitoring", icon: <Activity className="ic" />, permission: "infra.read" },
  { key: "stats", labelKey: "nav.stats", icon: <BarChart3 className="ic" />, permission: "collab.stats.read" },
  { key: "settings", labelKey: "nav.settings", icon: <Settings className="ic" /> },
];

/** The sidebar reads this same menu config. */
export const DEFAULT_NAV = PRODUCT_NAV;

/** Menu entries the current role can open. */
export function visibleNav(can: (point: string) => boolean): NavItem[] {
  return PRODUCT_NAV.filter((item) => !item.permission || can(item.permission));
}

/** Point required to read the page behind a menu key. */
export function navPermission(key: string): string | undefined {
  return PRODUCT_NAV.find((item) => item.key === key)?.permission;
}
