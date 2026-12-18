import { useEffect, useMemo, useRef, useState } from "react";
import { Bell, BellRing, CheckCheck, Inbox, RefreshCw, Settings2, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { useCommands, type CommandItem } from "@/components/shell/commandRegistry";
import { TriageFeed, TriageFilterBar } from "@/components/triage/TriageFeed";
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
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { NOTIFICATION_SEVERITY_STYLE, notificationIcon } from "@/lib/notificationMeta";
import type { NotificationItem } from "@/lib/notifications";
import { navigate } from "@/lib/router";
import { useOptionalSession } from "@/lib/session";
import {
  notificationScope,
  requestSystemNotifications,
  setSystemNotificationsEnabled,
  systemNotificationCapability,
  systemNotificationsGranted,
} from "@/lib/systemNotifications";
import type { TriageFilter } from "@/lib/triage";
import { useFormat } from "@/lib/useFormat";
import { useOptionalNotifications, type NotificationFilter } from "@/providers/notifications";
import { useOptionalTriage, useTriageCategoryView } from "@/providers/triage";

type InboxTab = "triage" | NotificationFilter;

/**
 * Global inbox trigger: a single bell in the header showing pending Needs You blockers (amber)
 * or unread notifications (brand), opening the unified right-hand inbox drawer.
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

/** The single inbox drawer instance, uniting Needs You triage actions and notifications. */
export function NotificationDrawer() {
  const notifications = useOptionalNotifications();
  const triage = useOptionalTriage();
  const { t } = useI18n();
  const format = useFormat();
  const session = useOptionalSession();
  const [promptDismissed, setPromptDismissed] = useState(false);
  const [capability, setCapability] = useState(() => systemNotificationCapability());
  const [tab, setTab] = useState<InboxTab>(() => ((triage?.total ?? 0) > 0 ? "triage" : "all"));
  const [triageFilter, setTriageFilter] = useState<TriageFilter>("all");

  const prevOpenRef = useRef(false);
  const prevScopeRef = useRef(triage?.scope ?? "");
  const triageRefreshRef = useRef<(() => Promise<void>) | null>(null);
  const triageTotal = triage?.total ?? 0;
  const triageRefresh = triage?.refresh;
  const openCenterFn = notifications?.openCenter;
  const open = notifications?.open ?? false;
  const filter = notifications?.filter ?? "all";

  // Reset category filter when switching workspaces.
  useEffect(() => {
    const nextScope = triage?.scope ?? "";
    if (prevScopeRef.current !== nextScope) {
      prevScopeRef.current = nextScope;
      setTriageFilter("all");
    }
  }, [triage?.scope]);

  // Default to Needs You when opening the inbox with pending blockers, and refresh live data.
  useEffect(() => {
    const wasOpen = prevOpenRef.current;
    prevOpenRef.current = open;
    if (!open || wasOpen) return;
    if (triage) {
      setTab(triageTotal > 0 ? "triage" : filter);
      void triageRefresh?.();
    } else {
      setTab(filter);
    }
  }, [open, triage, triageTotal, triageRefresh, filter]);

  const commands = useMemo<CommandItem[]>(
    () =>
      openCenterFn
        ? [
            {
              id: "open-inbox",
              group: "pages",
              label: t("notifications.title"),
              keywords: ["inbox", "notifications", "needs you", "triage", "approval", "takeover", "收件箱", "通知", "待处理", "审批"],
              icon: <Inbox className="ic" aria-hidden="true" />,
              hint: triageTotal > 0 ? String(triageTotal) : undefined,
              run: () => openCenterFn(),
            },
          ]
        : [],
    [openCenterFn, t, triageTotal],
  );
  useCommands(commands);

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
    openCenter,
    closeCenter,
    setFilter,
    refresh,
    loadMore,
    markRead,
    markAllRead,
  } = notifications;

  const activeTab: InboxTab = triage ? tab : filter;
  const tabOptions: { value: InboxTab; label: string }[] = triage
    ? [
        {
          value: "triage",
          label: triageTotal > 0 ? `${t("triage.title")} ${triageTotal > 99 ? "99+" : triageTotal}` : t("triage.title"),
        },
        { value: "all", label: t("notifications.all") },
        { value: "unread", label: t("notifications.unread") },
      ]
    : [
        { value: "all", label: t("notifications.all") },
        { value: "unread", label: t("notifications.unread") },
      ];

  const handleTabChange = (value: string) => {
    const next = value as InboxTab;
    setTab(next);
    if (next === "all" || next === "unread") {
      setFilter(next);
    }
  };

  return (
    <Sheet open={open} onOpenChange={(next) => (next ? openCenter() : closeCenter())}>
      <SheetContent side="right" showClose={false} className="w-full gap-0 p-0 desk:w-[min(94vw,460px)]">
        <div className="flex h-full min-h-0 flex-col">
          <header className="flex flex-none items-start gap-1.5 px-4 pb-3 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:pt-5">
            <div className="min-w-0 flex-1">
              <SheetTitle className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                <span>{t("notifications.title")}</span>
                {activeTab !== "triage" && unread > 0 ? (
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
              value={activeTab}
              options={tabOptions}
              onValueChange={handleTabChange}
              label={t("notifications.filter")}
            />
            {activeTab === "triage" && triage ? (
              <Button
                size="icon-sm"
                variant="ghost"
                className="ml-auto"
                aria-label={t("common.refresh")}
                title={t("common.refresh")}
                onClick={() => void (triageRefreshRef.current ? triageRefreshRef.current() : triage.refresh())}
              >
                <RefreshCw
                  className={cn("h-3.5 w-3.5", triage.refreshing && "animate-spin motion-reduce:animate-none")}
                  aria-hidden="true"
                />
              </Button>
            ) : (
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
            )}
          </div>

          {activeTab === "triage" && triage ? (
            <InboxTriagePane
              filter={triageFilter}
              onFilterChange={setTriageFilter}
              onNavigate={closeCenter}
              refreshRef={triageRefreshRef}
            />
          ) : (
            <>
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
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}

function InboxTriagePane({
  filter,
  onFilterChange,
  onNavigate,
  refreshRef,
}: {
  filter: TriageFilter;
  onFilterChange: (next: TriageFilter) => void;
  onNavigate: () => void;
  refreshRef: { current: (() => Promise<void>) | null };
}) {
  const {
    items,
    counts,
    total,
    hasMore,
    unavailableKinds,
    loading,
    loadingMore,
    failure,
    refresh,
    loadMore,
    dismissLocal,
  } = useTriageCategoryView(filter);

  refreshRef.current = refresh;
  useEffect(() => {
    return () => {
      refreshRef.current = null;
    };
  }, [refreshRef]);

  return (
    <>
      <div className="flex-none px-4 pb-3 desk:px-5">
        <TriageFilterBar value={filter} total={total} counts={counts} onChange={onFilterChange} />
      </div>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
        <TriageFeed
          items={items}
          filter={filter}
          loading={loading}
          failure={failure}
          unavailableKinds={unavailableKinds}
          hasMore={hasMore}
          loadingMore={loadingMore}
          onResolved={dismissLocal}
          onRefresh={refresh}
          onLoadMore={loadMore}
          onNavigate={onNavigate}
        />
      </div>
    </>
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
