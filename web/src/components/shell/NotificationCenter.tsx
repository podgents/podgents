import { useState } from "react";
import { Bell, BellRing, CheckCheck, Inbox, Settings2, X } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Segmented } from "@/components/ui/segmented";
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from "@/components/ui/sheet";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { NOTIFICATION_SEVERITY_STYLE, notificationIcon } from "@/lib/notificationMeta";
import { navigate } from "@/lib/router";
import { cn } from "@/lib/cn";
import { useOptionalSession } from "@/lib/session";
import {
  notificationScope,
  requestSystemNotifications,
  setSystemNotificationsEnabled,
  systemNotificationCapability,
  systemNotificationsGranted,
} from "@/lib/systemNotifications";
import { useOptionalNotifications, type NotificationFilter } from "@/providers/notifications";
import type { NotificationItem } from "@/lib/notifications";

/**
 * Global notification entry: a bell in both headers (the drawer itself is mounted once) and a
 * right-hand sheet. It is deliberately not a sidebar module; reading a notification navigates to
 * the page that owns the fact and marks only that notification read.
 */
export function NotificationBell() {
  const notifications = useOptionalNotifications();
  const { t } = useI18n();
  if (!notifications) return null;
  const { unread, openCenter } = notifications;
  const label = unread > 0 ? t("notifications.openUnread", { count: unread }) : t("notifications.open");
  return (
    <Button
      size="icon"
      variant="ghost"
      className="relative size-8 rounded-[9px] text-ink-3 hover:text-ink"
      aria-label={label}
      title={label}
      onClick={openCenter}
    >
      <Bell className="ic" aria-hidden="true" />
      {unread > 0 ? (
        <span
          aria-hidden="true"
          className="absolute -right-0.5 -top-0.5 grid h-4 min-w-4 place-items-center rounded-pill bg-brand-solid px-1 text-[10px] font-semibold leading-none text-on-brand ring-2 ring-surface"
        >
          {unread > 99 ? "99+" : unread}
        </span>
      ) : null}
    </Button>
  );
}

/** The single drawer instance, mounted once by the app frame. */
export function NotificationDrawer() {
  const notifications = useOptionalNotifications();
  const { t } = useI18n();
  const format = useFormat();
  const session = useOptionalSession();
  const [promptDismissed, setPromptDismissed] = useState(false);
  const [capability, setCapability] = useState(() => systemNotificationCapability());
  if (!notifications) return null;

  const showPrompt =
    !promptDismissed && capability.kind === "browser" && capability.permission === "default";

  const enableBrowserNotifications = async () => {
    const next = await requestSystemNotifications();
    setCapability(next);
    if (systemNotificationsGranted(next)) {
      const scope = notificationScope(session?.workspace?.id, session?.user?.id);
      setSystemNotificationsEnabled(scope, true);
    } else if (next.kind === "browser" && next.permission === "default") {
      setPromptDismissed(true);
    }
  };

  const {
    items,
    unread,
    loading,
    failure,
    hasMore,
    open,
    openCenter,
    closeCenter,
    filter,
    setFilter,
    refresh,
    loadMore,
    markRead,
    markAllRead,
  } = notifications;

  const filters: { value: NotificationFilter; label: string }[] = [
    { value: "all", label: t("notifications.all") },
    { value: "unread", label: t("notifications.unread") },
  ];

  return (
    <Sheet open={open} onOpenChange={(next) => (next ? openCenter() : closeCenter())}>
      <SheetContent side="right" showClose={false} className="w-full gap-0 p-0 desk:w-[min(94vw,420px)]">
        <div className="flex h-full min-h-0 flex-col">
          <header className="flex flex-none items-start gap-1.5 px-4 pb-3 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:pt-5">
            <div className="min-w-0 flex-1">
              <SheetTitle className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <span>{t("notifications.title")}</span>
                {unread > 0 ? (
                  <span className="text-small font-normal text-ink-3">
                    {t("notifications.unreadCount", { count: unread })}
                  </span>
                ) : null}
              </SheetTitle>
              <SheetDescription className="sr-only">{t("notifications.description")}</SheetDescription>
            </div>
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={t("notifications.settings")}
              title={t("notifications.settings")}
              onClick={() => {
                closeCenter();
                navigate("settings/notifications");
              }}
            >
              <Settings2 className="ic" aria-hidden="true" />
            </Button>
            <SheetClose asChild>
              <Button size="icon-sm" variant="ghost" aria-label={t("common.close")}>
                <X className="ic" aria-hidden="true" />
              </Button>
            </SheetClose>
          </header>

          <div className="flex flex-none flex-wrap items-center gap-2 px-4 pb-3 desk:px-5">
            <Segmented
              size="sm"
              value={filter}
              options={filters}
              onValueChange={(value) => setFilter(value as NotificationFilter)}
              label={t("notifications.filter")}
            />
            <Button
              size="sm"
              variant="ghost"
              className="ml-auto gap-1.5 text-ink-2 hover:text-ink"
              disabled={unread === 0}
              onClick={() => void markAllRead()}
            >
              <CheckCheck className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("notifications.markAllRead")}
            </Button>
          </div>

          {showPrompt ? (
            <div className="mx-3 mb-2 flex flex-wrap items-center gap-2 rounded-[10px] border border-line bg-surface-2 px-3 py-2">
              <BellRing className="ic h-4 w-4 flex-none text-brand-500" aria-hidden="true" />
              <span className="min-w-0 flex-1 text-small text-ink-2">
                {t("notifications.system.promptBanner")}
              </span>
              <div className="ml-auto flex flex-none items-center gap-1.5">
                <Button size="sm" variant="primary" onClick={() => void enableBrowserNotifications()}>
                  {t("notifications.system.enableAction")}
                </Button>
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("common.close")}
                  onClick={() => setPromptDismissed(true)}
                >
                  <X className="ic h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </div>
            </div>
          ) : null}

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 pb-[calc(1rem+var(--safe-bottom))]">
            {loading ? (
              <div className="flex items-center justify-center gap-2 py-14 text-small text-ink-3">
                <MosaicSpinner size={14} />
                {t("common.loading")}
              </div>
            ) : failure ? (
              <div className="px-2 py-4">
                <ErrorNotice failure={failure} onRetry={() => void refresh()} />
              </div>
            ) : items.length === 0 ? (
              <EmptyHint
                className="py-14"
                title={filter === "unread" ? t("notifications.emptyUnread") : t("notifications.empty")}
                action={
                  <span className="grid size-10 place-items-center rounded-[12px] bg-surface-3 text-ink-3">
                    <Inbox className="ic" aria-hidden="true" />
                  </span>
                }
              />
            ) : (
              <ul className="m-0 flex list-none flex-col gap-0.5 p-0">
                {items.map((item) => (
                  <li key={item.id}>
                    <NotificationRow
                      item={item}
                      time={format.relative(item.created_at)}
                      onOpen={() => {
                        void markRead(item.id);
                        if (item.link) {
                          closeCenter();
                          navigate(item.link);
                        }
                      }}
                    />
                  </li>
                ))}
              </ul>
            )}

            {!loading && !failure && hasMore ? (
              <div className="flex justify-center px-2 pt-2">
                <Button size="sm" variant="ghost" className="text-ink-3" onClick={() => void loadMore()}>
                  {t("notifications.loadMore")}
                </Button>
              </div>
            ) : null}
          </div>
        </div>
      </SheetContent>
  </Sheet>
  );
}

function NotificationRow({ item, time, onOpen }: { item: NotificationItem; time: string; onOpen: () => void }) {
  const Icon = notificationIcon(item);
  const unread = !item.read_at;
  return (
    <button
      type="button"
      onClick={onOpen}
      className={cn(
        "group flex w-full items-start gap-3 rounded-[10px] px-3 py-2.5 text-left",
        "transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
        unread ? "bg-surface hover:bg-surface-3" : "hover:bg-surface-3",
      )}
    >
      <span
        className={cn(
          "relative mt-0.5 grid size-8 shrink-0 place-items-center rounded-[10px] transition-colors duration-150",
          NOTIFICATION_SEVERITY_STYLE[item.severity] ?? NOTIFICATION_SEVERITY_STYLE.info,
          !unread && "opacity-70",
        )}
        aria-hidden="true"
      >
        <Icon className="ic" />
        {unread ? (
          <span className="absolute -right-0.5 -top-0.5 size-1.5 rounded-full bg-brand-500 ring-2 ring-surface" />
        ) : null}
      </span>
      <span className="min-w-0 flex-1">
        <span className="flex items-baseline gap-2">
          <b
            className={cn(
              "min-w-0 flex-1 line-clamp-2 text-body leading-snug",
              unread ? "font-semibold text-ink" : "font-medium text-ink-2",
            )}
          >
            {item.title}
          </b>
          <time className="flex-none text-tiny text-ink-4" dateTime={item.created_at}>
            {time}
          </time>
        </span>
        {item.body ? (
          <span className={cn("mt-0.5 block line-clamp-2 text-small leading-snug", unread ? "text-ink-2" : "text-ink-3")}>
            {item.body}
          </span>
        ) : null}
      </span>
    </button>
  );
}
