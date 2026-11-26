import {
  desktopNotificationBridge,
  desktopPermissionsBridge,
  type DesktopNotificationPayload,
} from "./desktop";

/**
 * System notifications for the in-app notification stream.
 *
 * The web client uses the browser Notification API; inside the desktop shell the request is
 * handed to the Electron main process so the operating system owns the banner and its click.
 * The switch is stored per workspace and account because it is a device-level permission.
 */

export type SystemNotificationCapability =
  | { kind: "unsupported" }
  | { kind: "insecure" }
  | { kind: "browser"; permission: NotificationPermission }
  | { kind: "desktop" };

export type TestSystemNotificationReason =
  | "unsupported"
  | "insecure"
  | "denied"
  | "prompt_dismissed"
  | "failed";

export interface TestSystemNotificationResult {
  ok: boolean;
  reason?: TestSystemNotificationReason;
  error?: string;
}

const PREFERENCE_PREFIX = "podgents.systemNotifications.";
const FOREGROUND_PREFIX = "podgents.systemNotificationsForeground.";
const DEFAULT_SCOPE = "default";

function preferenceKey(scope: string): string {
  return `${PREFERENCE_PREFIX}${scope || DEFAULT_SCOPE}`;
}

function foregroundKey(scope: string): string {
  return `${FOREGROUND_PREFIX}${scope || DEFAULT_SCOPE}`;
}

/** Stable storage key prefix for the signed-in workspace and account. */
export function notificationScope(workspaceId: string | undefined, userId: string | undefined): string {
  return `${workspaceId ?? ""}|${userId ?? ""}`;
}

function readPreference(scope: string): boolean | null {
  try {
    const value = window.localStorage.getItem(preferenceKey(scope));
    if (value === "on") return true;
    if (value === "off") return false;
  } catch {
    /* Storage can be unavailable in private modes; fall back to the permission default. */
  }
  return null;
}

export function systemNotificationCapability(): SystemNotificationCapability {
  if (desktopNotificationBridge()) return { kind: "desktop" };
  if (typeof window === "undefined") return { kind: "unsupported" };
  if (window.isSecureContext === false) return { kind: "insecure" };
  if (!("Notification" in window)) return { kind: "unsupported" };
  return { kind: "browser", permission: Notification.permission };
}

export function systemNotificationsGranted(capability: SystemNotificationCapability): boolean {
  return capability.kind === "desktop" || (capability.kind === "browser" && capability.permission === "granted");
}

export function systemNotificationsEnabled(scope: string): boolean {
  const stored = readPreference(scope);
  if (stored !== null) return stored;
  // A desktop window needs no browser prompt, so it starts enabled. A browser follows its permission.
  return systemNotificationsGranted(systemNotificationCapability());
}

export function setSystemNotificationsEnabled(scope: string, enabled: boolean): void {
  try {
    window.localStorage.setItem(preferenceKey(scope), enabled ? "on" : "off");
  } catch {
    /* The session still uses the in-memory choice for this page. */
  }
}

export function systemNotificationsForegroundEnabled(scope: string): boolean {
  try {
    return window.localStorage.getItem(foregroundKey(scope)) === "on";
  } catch {
    return false;
  }
}

export function setSystemNotificationsForegroundEnabled(scope: string, enabled: boolean): void {
  try {
    window.localStorage.setItem(foregroundKey(scope), enabled ? "on" : "off");
  } catch {
    /* The session still uses the in-memory choice for this page. */
  }
}

/** Asks for the browser permission or triggers desktop verification when enabling system notifications. */
export async function requestSystemNotifications(): Promise<SystemNotificationCapability> {
  const capability = systemNotificationCapability();
  if (capability.kind === "desktop") {
    const permissions = desktopPermissionsBridge();
    if (permissions) {
      await permissions.request("notifications").catch(() => undefined);
    }
    return capability;
  }
  if (capability.kind !== "browser" || capability.permission !== "default") return capability;
  try {
    const permission = await Notification.requestPermission();
    return permission === "granted" || permission === "denied"
      ? { kind: "browser", permission }
      : { kind: "browser", permission: "default" };
  } catch {
    return capability;
  }
}

/** True when the page is hidden or another window has focus. */
export function isWindowInBackground(): boolean {
  if (typeof document === "undefined") return false;
  return document.visibilityState !== "visible" || !document.hasFocus();
}

/**
 * Shows one live notification outside the page. Repeat calls while the page is in front are ignored
 * unless `force` is set (used by explicit test notifications).
 */
export function showSystemNotification(
  scope: string,
  notification: DesktopNotificationPayload,
  onActivate: () => void,
  options?: { force?: boolean },
): void {
  const allowForeground = Boolean(options?.force) || systemNotificationsForegroundEnabled(scope);
  if ((!allowForeground && !isWindowInBackground()) || !systemNotificationsEnabled(scope)) return;

  const desktop = desktopNotificationBridge();
  if (desktop) {
    void desktop.show(notification).catch(() => undefined);
    return;
  }

  const capability = systemNotificationCapability();
  if (capability.kind !== "browser" || capability.permission !== "granted") return;

  let banner: Notification;
  try {
    banner = new Notification(notification.title, {
      body: notification.body,
      tag: notification.id,
      icon: "/apple-touch-icon.png",
    });
  } catch {
    // Some mobile browsers expose the API but not the constructor; the notification stream keeps running.
    return;
  }
  banner.onclick = () => {
    window.focus();
    onActivate();
    banner.close();
  };
}

/** Sends a foreground verification banner and reports whether the OS or browser accepted it. */
export async function testSystemNotification(input: {
  title: string;
  body: string;
}): Promise<TestSystemNotificationResult> {
  const desktop = desktopNotificationBridge();
  if (desktop) {
    if (desktop.test) {
      try {
        const result = await desktop.test({ title: input.title, body: input.body });
        return result.ok ? { ok: true } : { ok: false, reason: "failed", error: result.error };
      } catch {
        return { ok: false, reason: "failed" };
      }
    }
    const ok = await desktop
      .show({
        id: `test-${Date.now()}`,
        title: input.title,
        body: input.body,
        link: "settings/notifications",
        workspaceId: "",
      })
      .catch(() => false);
    return ok ? { ok: true } : { ok: false, reason: "failed" };
  }

  const initial = systemNotificationCapability();
  if (initial.kind === "insecure") return { ok: false, reason: "insecure" };
  if (initial.kind !== "browser") return { ok: false, reason: "unsupported" };

  const current = initial.permission === "default" ? await requestSystemNotifications() : initial;
  if (current.kind !== "browser") return { ok: false, reason: "unsupported" };
  if (current.permission === "denied") return { ok: false, reason: "denied" };
  if (current.permission !== "granted") return { ok: false, reason: "prompt_dismissed" };

  try {
    new Notification(input.title, {
      body: input.body,
      tag: `podgents-test-${Date.now()}`,
      icon: "/apple-touch-icon.png",
    });
    return { ok: true };
  } catch {
    return { ok: false, reason: "failed" };
  }
}

/** Desktop click events arrive from the main process; the browser handles its own banner click. */
export function onSystemNotificationActivated(
  handler: (notification: DesktopNotificationPayload) => void,
): () => void {
  const desktop = desktopNotificationBridge();
  if (!desktop) return () => undefined;
  return desktop.onOpen((payload) => {
    if (typeof payload?.id !== "string" || typeof payload?.title !== "string") return;
    handler({
      id: payload.id,
      title: payload.title,
      body: typeof payload.body === "string" ? payload.body : "",
      link: typeof payload.link === "string" ? payload.link : "",
      workspaceId: typeof payload.workspaceId === "string" ? payload.workspaceId : "",
    });
  });
}
