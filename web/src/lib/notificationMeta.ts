import {
  Activity,
  AlertTriangle,
  Ban,
  Bell,
  BellRing,
  Bot,
  CircleCheck,
  CircleHelp,
  CircleX,
  Clock,
  Hammer,
  Rocket,
  Server,
  ServerOff,
  ShieldCheck,
  ShieldQuestion,
  ShieldX,
  Sparkles,
  Unplug,
  Zap,
  type LucideIcon,
} from "lucide-react";

import type { NotificationItem, NotificationSeverity } from "@/lib/notifications";

/** Category icon used by personal settings, where the unit is the whole group. */
export const NOTIFICATION_CATEGORY_ICON: Record<string, LucideIcon> = {
  ops: Bot,
  alert: BellRing,
  agent: Sparkles,
  run: Activity,
  machine: Server,
  delivery: Rocket,
};

/** Per-type icons keep the drawer readable without adding category or status labels. */
const NOTIFICATION_TYPE_ICON: Record<string, LucideIcon> = {
  "ops.action_completed": Zap,
  "ops.incident_completed": ShieldCheck,
  "ops.incident_failed": CircleX,
  "alert.firing": AlertTriangle,
  "alert.resolved": CircleCheck,
  "agent.operation_requested": ShieldQuestion,
  "agent.operation_decided": ShieldCheck,
  "agent.operation_expired": Clock,
  "agent.run_succeeded": CircleCheck,
  "agent.run_failed": CircleX,
  "agent.run_result_unknown": CircleHelp,
  "machine.connected": Server,
  "machine.connect_failed": ServerOff,
  "machine.disconnected": Unplug,
  "delivery.build_finished": Hammer,
  "delivery.release_finished": Rocket,
};

/** Returns the type icon, with the decision-aware exception for approval outcomes. */
export function notificationIcon(
  item: Pick<NotificationItem, "type" | "category" | "metadata">,
): LucideIcon {
  if (item.type === "agent.operation_decided" && item.metadata?.decision === "rejected") {
    return ShieldX;
  }
  if (item.type === "ops.incident_completed" && item.metadata?.state === "cancelled") {
    return Ban;
  }
  return NOTIFICATION_TYPE_ICON[item.type] ?? NOTIFICATION_CATEGORY_ICON[item.category] ?? Bell;
}

export const NOTIFICATION_SEVERITY_STYLE: Record<NotificationSeverity, string> = {
  success: "bg-ok-bg text-ok",
  error: "bg-err-bg text-err",
  warning: "bg-warn-bg text-warn",
  info: "bg-surface-3 text-ink-2",
};

export const NOTIFICATION_SEVERITY_DOT: Record<NotificationSeverity, string> = {
  success: "bg-ok",
  error: "bg-err",
  warning: "bg-warn",
  info: "bg-ink-3",
};
