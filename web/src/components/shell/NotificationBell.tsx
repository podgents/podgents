import { Bell } from "lucide-react";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useOptionalNotifications } from "@/providers/notifications";
import { useOptionalTriage } from "@/providers/triage";

/**
 * Global inbox trigger: a single bell in the header showing pending Needs You blockers (amber)
 * or unread notifications (brand), opening the unified right-hand inbox drawer on demand.
 */
export function NotificationBell() {
  const notifications = useOptionalNotifications();
  const triage = useOptionalTriage();
  const { t } = useI18n();
  if (!notifications) return null;

  const { unread, openCenter } = notifications;
  const triageTotal = triage?.total ?? 0;
  const badgeCount = triageTotal > 0 ? triageTotal : unread;
  const label =
    triageTotal > 0
      ? t("triage.openCount", { count: triageTotal })
      : unread > 0
        ? t("notifications.openUnread", { count: unread })
        : t("notifications.open");

  return (
    <Button
      size="icon"
      variant="ghost"
      data-inbox-trigger=""
      className="relative size-8 rounded-[9px] text-ink-3 hover:text-ink"
      aria-label={label}
      title={label}
      onClick={openCenter}
    >
      <Bell className="ic" aria-hidden="true" />
      {badgeCount > 0 ? (
        <span
          aria-hidden="true"
          className={cn(
            "absolute -right-0.5 -top-0.5 grid h-4 min-w-4 place-items-center rounded-pill px-1 text-[10px] font-semibold leading-none ring-2 ring-surface",
            triageTotal > 0 ? "bg-warn text-white" : "bg-brand-solid text-on-brand",
          )}
        >
          {badgeCount > 99 ? "99+" : badgeCount}
        </span>
      ) : null}
    </Button>
  );
}
