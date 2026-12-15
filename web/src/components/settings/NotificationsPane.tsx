import { useCallback, useEffect, useState } from "react";
import { Bell, BellRing, ChevronRight, ExternalLink } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { FeishuPushCard } from "@/components/settings/FeishuPushCard";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Pill, type PillTone } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { desktopPermissionsBridge, type DesktopPermissionState } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import {
  getNotificationPreferences,
  saveNotificationPreferences,
  type NotificationCategoryPreference,
  type NotificationPreferenceUpdate,
} from "@/lib/notifications";
import {
  NOTIFICATION_CATEGORY_ICON,
  NOTIFICATION_SEVERITY_DOT,
} from "@/lib/notificationMeta";
import {
  notificationScope,
  requestSystemNotifications,
  setSystemNotificationsEnabled,
  setSystemNotificationsForegroundEnabled,
  systemNotificationCapability,
  systemNotificationsEnabled,
  systemNotificationsForegroundEnabled,
  systemNotificationsGranted,
  testSystemNotification,
  type SystemNotificationCapability,
} from "@/lib/systemNotifications";

/**
 * Personal notification switches, grouped by category like the permission matrix: a category
 * checkbox handles the whole group and each type keeps its own switch. Nothing here is shared
 * with other members.
 */
export function NotificationsPane() {
  const { t, locale } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [categories, setCategories] = useState<NotificationCategoryPreference[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [reloadKey, setReloadKey] = useState(0);
  const scope = notificationScope(session.workspace?.id, session.user?.id);
  const [capability, setCapability] = useState<SystemNotificationCapability>(() => systemNotificationCapability());
  const [systemEnabled, setSystemEnabled] = useState(() => systemNotificationsEnabled(scope));
  const [foregroundEnabled, setForegroundEnabled] = useState(() => systemNotificationsForegroundEnabled(scope));
  const [togglingSystem, setTogglingSystem] = useState(false);
  const [testingSystem, setTestingSystem] = useState(false);
  const [promptDismissed, setPromptDismissed] = useState(false);
  const [desktopPermState, setDesktopPermState] = useState<DesktopPermissionState | null>(null);
  const desktopPermissions = desktopPermissionsBridge();

  const refreshDesktopNotificationState = useCallback(() => {
    if (!desktopPermissions) return;
    void desktopPermissions
      .status()
      .then((snap) => {
        const entry = snap.items.find((item) => item.id === "notifications");
        if (entry) setDesktopPermState(entry.state);
      })
      .catch(() => undefined);
  }, [desktopPermissions]);

  // The stored switch follows the signed-in account; the permission itself belongs to the browser.
  useEffect(() => {
    setSystemEnabled(systemNotificationsEnabled(scope));
    setForegroundEnabled(systemNotificationsForegroundEnabled(scope));
    setPromptDismissed(false);
  }, [scope]);

  // A permission changed in browser or OS settings should be reflected without a reload.
  useEffect(() => {
    setCapability(systemNotificationCapability());
    refreshDesktopNotificationState();
    const unsubscribe = desktopPermissions?.onStatus?.((snap) => {
      const entry = snap.items.find((item) => item.id === "notifications");
      if (entry) setDesktopPermState(entry.state);
    });
    const onFocus = () => {
      setCapability(systemNotificationCapability());
      refreshDesktopNotificationState();
    };
    window.addEventListener("focus", onFocus);

    const permissions = typeof navigator === "undefined" ? undefined : navigator.permissions;
    let active = true;
    let status: PermissionStatus | null = null;
    if (permissions?.query) {
      void permissions
        .query({ name: "notifications" })
        .then((next) => {
          if (!active) return;
          status = next;
          next.onchange = () => {
            setCapability(systemNotificationCapability());
            setSystemEnabled(systemNotificationsEnabled(scope));
          };
        })
        .catch(() => undefined);
    }
    return () => {
      active = false;
      unsubscribe?.();
      window.removeEventListener("focus", onFocus);
      if (status) status.onchange = null;
    };
  }, [scope, desktopPermissions, refreshDesktopNotificationState]);

  const sendTestBanner = async () => {
    if (testingSystem) return;
    setTestingSystem(true);
    try {
      const res = await testSystemNotification({
        title: t("notifications.system.testTitle"),
        body: t("notifications.system.testBody"),
      });
      setCapability(systemNotificationCapability());
      refreshDesktopNotificationState();
      if (res.ok) {
        toast({ message: t("notifications.system.testSent") });
      } else if (res.reason === "insecure") {
        toast({ message: t("notifications.system.insecure"), tone: "error" });
      } else if (res.reason === "prompt_dismissed") {
        setPromptDismissed(true);
        toast({ message: t("notifications.system.promptDismissed"), tone: "error" });
      } else {
        toast({ message: t("notifications.system.testFailed"), tone: "error" });
      }
    } finally {
      setTestingSystem(false);
    }
  };

  const toggleSystemNotifications = async (next: boolean) => {
    if (togglingSystem) return;
    if (!next) {
      setSystemEnabled(false);
      setSystemNotificationsEnabled(scope, false);
      setPromptDismissed(false);
      return;
    }
    setTogglingSystem(true);
    setPromptDismissed(false);
    try {
      if (capability.kind === "insecure") {
        toast({ message: t("notifications.system.insecure"), tone: "error" });
        return;
      }
      if (capability.kind === "unsupported") {
        toast({ message: t("notifications.system.unsupported"), tone: "error" });
        return;
      }
      const result = await requestSystemNotifications();
      setCapability(result);
      refreshDesktopNotificationState();
      const granted = systemNotificationsGranted(result);
      setSystemEnabled(granted);
      setSystemNotificationsEnabled(scope, granted);
      if (result.kind === "browser") {
        if (result.permission === "granted") {
          await sendTestBanner();
        } else if (result.permission === "default") {
          setPromptDismissed(true);
          toast({ message: t("notifications.system.promptDismissed"), tone: "error" });
        } else {
          toast({ message: t("notifications.system.blocked"), tone: "error" });
        }
      }
    } finally {
      setTogglingSystem(false);
    }
  };

  const systemBlocked =
    (capability.kind === "browser" && capability.permission === "denied") ||
    (capability.kind === "desktop" && desktopPermState === "denied");
  const systemUnavailable = capability.kind === "insecure" || capability.kind === "unsupported";
  const statusPill = systemStatusMeta(capability, desktopPermState, t);
  const guideSteps = systemGuideSteps(capability, desktopPermState, promptDismissed, t);

  useEffect(() => {
    if (!session.config.workspaceId || !session.config.token) return;
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    getNotificationPreferences(session.config, locale, controller.signal)
      .then((result) => {
        setCategories(result.categories);
        setExpanded(new Set(result.categories.map((category) => category.key)));
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(
          error instanceof ApiFailure
            ? error
            : new ApiFailure({
                code: "unavailable",
                message_key: "error.unavailable",
                retryable: true,
                schema_version: "v1",
                details: {},
              }),
        );
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [session.config.workspaceId, session.config.token, locale, reloadKey]);

  const apply = (updates: NotificationPreferenceUpdate[]) => {
    if (!categories || updates.length === 0) return;
    const previous = categories;
    const enabled = new Map(updates.map((item) => [item.type, item.enabled]));
    setCategories(
      categories.map((category) => ({
        ...category,
        types: category.types.map((item) =>
          enabled.has(item.type) ? { ...item, enabled: enabled.get(item.type) ?? item.enabled } : item,
        ),
      })),
    );
    setSaving(true);
    saveNotificationPreferences(session.config, updates, locale)
      .then((result) => setCategories(result.categories))
      .catch((error: unknown) => {
        setCategories(previous);
        toast({
          message: error instanceof ApiFailure ? t(error.messageKey) : t("settings.notifications.saveFailed"),
          tone: "error",
        });
      })
      .finally(() => setSaving(false));
  };

  const toggleOpen = (key: string) => {
    setExpanded((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("settings.notifications.title")}</CardTitle>
        {saving ? (
          <span className="ml-auto flex items-center gap-1.5 text-tiny text-ink-4" aria-live="polite">
            <MosaicSpinner size={12} />
            {t("common.loading")}
          </span>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="overflow-hidden rounded-[10px] border border-line bg-surface">
          <div className="flex flex-wrap items-center gap-3 px-4 py-3">
            <span className="grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-sage-100 text-brand-500">
              <BellRing className="ic" aria-hidden="true" />
            </span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <b className="text-base font-semibold text-ink">{t("notifications.system.title")}</b>
                <Pill tone={statusPill.tone} size="sm">
                  {statusPill.label}
                </Pill>
              </div>
              {capability.kind === "insecure" ? (
                <small className="mt-0.5 block text-small text-ink-3">{t("notifications.system.insecure")}</small>
              ) : capability.kind === "unsupported" ? (
                <small className="mt-0.5 block text-small text-ink-3">{t("notifications.system.unsupported")}</small>
              ) : systemBlocked && capability.kind === "browser" ? (
                <small className="mt-0.5 block text-small text-ink-3">{t("notifications.system.blocked")}</small>
              ) : null}
            </div>
            <div className="flex flex-none items-center gap-2">
              {!systemUnavailable && (systemEnabled || capability.kind === "desktop") ? (
                <Button
                  size="sm"
                  onClick={() => void sendTestBanner()}
                  disabled={testingSystem}
                  aria-busy={testingSystem}
                >
                  {testingSystem ? <MosaicSpinner size={12} /> : null}
                  {t("notifications.system.test")}
                </Button>
              ) : null}
              {capability.kind === "desktop" && desktopPermissions && systemBlocked ? (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => void desktopPermissions.openSettings("notifications")}
                >
                  <ExternalLink className="ic h-3.5 w-3.5" aria-hidden="true" />
                  {t("notifications.system.openSettings")}
                </Button>
              ) : null}
              <Switch
                checked={systemEnabled && !systemBlocked && !systemUnavailable}
                onCheckedChange={(next) => void toggleSystemNotifications(next)}
                disabled={systemBlocked || systemUnavailable || togglingSystem}
                aria-label={t("notifications.system.title")}
              />
            </div>
          </div>

          {!systemUnavailable && !systemBlocked && systemEnabled ? (
            <div className="flex items-center gap-3 border-t border-line-soft px-4 py-2.5">
              <span className="min-w-0 flex-1 text-body text-ink-2">
                {t("notifications.system.foreground")}
              </span>
              <Switch
                checked={foregroundEnabled}
                onCheckedChange={(next) => {
                  setForegroundEnabled(next);
                  setSystemNotificationsForegroundEnabled(scope, next);
                }}
                aria-label={t("notifications.system.foreground")}
              />
            </div>
          ) : null}

          {guideSteps.length > 0 ? (
            <ol className="m-0 flex animate-rise list-none flex-col gap-1.5 border-t border-line-soft bg-surface-2 px-4 py-2.5">
              {guideSteps.map((step, index) => (
                <li key={step} className="flex items-center gap-2.5 text-small text-ink-2">
                  <span className="grid size-5 flex-none place-items-center rounded-full bg-surface-3 font-mono text-micro font-semibold text-ink-2">
                    {index + 1}
                  </span>
                  <span className="min-w-0 flex-1">{step}</span>
                </li>
              ))}
            </ol>
          ) : null}
        </div>

        <FeishuPushCard />

        {loading ? (
          <div className="flex items-center justify-center gap-2 py-10 text-small text-ink-3">
            <MosaicSpinner size={14} />
            {t("common.loading")}
          </div>
        ) : failure ? (
          <ErrorNotice failure={failure} onRetry={() => setReloadKey((value) => value + 1)} />
        ) : categories ? (
          <div className="flex flex-col gap-2.5">
            {categories.map((category) => {
              const Icon = NOTIFICATION_CATEGORY_ICON[category.key] ?? Bell;
              const total = category.types.length;
              const count = category.types.filter((item) => item.enabled).length;
              const state = count === 0 ? false : count === total ? true : "indeterminate";
              const open = expanded.has(category.key);
              return (
                <div key={category.key} className="overflow-hidden rounded-[10px] border border-line bg-surface">
                  <div className="flex items-center gap-3 px-4 py-3">
                    <Checkbox
                      checked={state}
                      aria-label={t("settings.notifications.toggleCategory", { name: category.label })}
                      onCheckedChange={() => apply(category.types.map((item) => ({ type: item.type, enabled: state !== true })))}
                      disabled={saving || total === 0}
                    />
                    <span className="grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-sage-100 text-brand-500">
                      <Icon className="ic" aria-hidden="true" />
                    </span>
                    <button
                      type="button"
                      onClick={() => toggleOpen(category.key)}
                      aria-expanded={open}
                      className="min-w-0 flex-1 text-left focus-visible:outline-none focus-visible:shadow-ring"
                    >
                      <b className="block text-base font-semibold text-ink">{category.label}</b>
                      <small className="block text-small text-ink-3">{category.description}</small>
                    </button>
                    <button
                      type="button"
                      onClick={() => toggleOpen(category.key)}
                      aria-label={t(open ? "common.collapse" : "common.expand")}
                      className="flex items-center gap-2 rounded-xs px-1 py-0.5 text-small text-ink-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                    >
                      <span className="font-mono text-mini">
                        {count} / {total}
                      </span>
                      <ChevronRight
                        className={cn("ic transition-transform duration-250 ease-ease", open && "rotate-90")}
                        aria-hidden="true"
                      />
                    </button>
                  </div>

                  {open ? (
                    <div className="divide-y divide-line-soft border-t border-line-soft">
                      {category.types.map((item) => (
                        <div key={item.type} className="flex items-center gap-3 px-4 py-2.5">
                          <span
                            className={cn(
                              "size-1.5 flex-none rounded-full",
                              NOTIFICATION_SEVERITY_DOT[item.severity] ?? NOTIFICATION_SEVERITY_DOT.info,
                            )}
                            aria-hidden="true"
                          />
                          <div className="min-w-0 flex-1">
                            <b className="block text-body font-medium text-ink">{item.label}</b>
                            {item.description ? (
                              <small className="block text-small text-ink-3">{item.description}</small>
                            ) : null}
                          </div>
                          <Switch
                            checked={item.enabled}
                            onCheckedChange={(next) => apply([{ type: item.type, enabled: next }])}
                            disabled={saving}
                            aria-label={item.label}
                          />
                        </div>
                      ))}
                    </div>
                  ) : null}
                </div>
              );
            })}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function systemStatusMeta(
  capability: SystemNotificationCapability,
  desktopState: DesktopPermissionState | null,
  t: (key: string) => string,
): { tone: PillTone; label: string } {
  if (capability.kind === "insecure") {
    return { tone: "warn", label: t("notifications.system.status.insecure") };
  }
  if (capability.kind === "unsupported") {
    return { tone: "neutral", label: t("notifications.system.status.unsupported") };
  }
  if (capability.kind === "desktop") {
    if (desktopState === "denied") return { tone: "warn", label: t("notifications.system.status.denied") };
    if (desktopState === "prompt") return { tone: "warn", label: t("notifications.system.status.prompt") };
    return { tone: "ok", label: t("notifications.system.status.granted") };
  }
  if (capability.permission === "granted") {
    return { tone: "ok", label: t("notifications.system.status.granted") };
  }
  if (capability.permission === "denied") {
    return { tone: "warn", label: t("notifications.system.status.denied") };
  }
  return { tone: "warn", label: t("notifications.system.status.prompt") };
}

function systemGuideSteps(
  capability: SystemNotificationCapability,
  desktopState: DesktopPermissionState | null,
  promptDismissed: boolean,
  t: (key: string) => string,
): string[] {
  if (capability.kind === "browser" && (capability.permission === "denied" || promptDismissed)) {
    return [
      t("notifications.system.guide.browserStep1"),
      t("notifications.system.guide.browserStep2"),
      t("notifications.system.guide.browserStep3"),
    ];
  }
  if (capability.kind === "desktop" && desktopState === "denied") {
    return [
      t("desktop.permissions.notifications.macStep2"),
      t("desktop.permissions.notifications.macStep3"),
    ];
  }
  return [];
}
