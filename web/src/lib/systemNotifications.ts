import { desktopNotificationBridge, desktopPermissionsBridge, type DesktopNotificationPayload } from "./desktop";
import { readStorage, writeStorage } from "./storage";

export type SystemNotificationCapability = { kind: "unsupported" } | { kind: "insecure" } | { kind: "browser"; permission: NotificationPermission } | { kind: "desktop" };
export type TestSystemNotificationReason = "unsupported" | "insecure" | "denied" | "prompt_dismissed" | "failed";
export interface TestSystemNotificationResult { ok: boolean; reason?: TestSystemNotificationReason; error?: string }

const prefKey = (s: string) => `podgents.systemNotifications.${s || "default"}`;
const fgKey = (s: string) => `podgents.systemNotificationsForeground.${s || "default"}`;
export const notificationScope = (ws?: string, uid?: string) => `${ws ?? ""}|${uid ?? ""}`;
export const systemNotificationCapability = (): SystemNotificationCapability =>
  desktopNotificationBridge() ? { kind: "desktop" } : typeof window === "undefined" ? { kind: "unsupported" }
    : window.isSecureContext === false ? { kind: "insecure" } : "Notification" in window ? { kind: "browser", permission: Notification.permission } : { kind: "unsupported" };
export const systemNotificationsGranted = (c: SystemNotificationCapability) => c.kind === "desktop" || (c.kind === "browser" && c.permission === "granted");
export const systemNotificationsEnabled = (scope: string) => { const v = readStorage(prefKey(scope)); return v === "on" ? true : v === "off" ? false : systemNotificationsGranted(systemNotificationCapability()); };
export const setSystemNotificationsEnabled = (scope: string, enabled: boolean) => writeStorage(prefKey(scope), enabled ? "on" : "off");
export const systemNotificationsForegroundEnabled = (scope: string) => readStorage(fgKey(scope)) === "on";
export const setSystemNotificationsForegroundEnabled = (scope: string, enabled: boolean) => writeStorage(fgKey(scope), enabled ? "on" : "off");
export const isWindowInBackground = () => typeof document !== "undefined" && (document.visibilityState !== "visible" || !document.hasFocus());

export async function requestSystemNotifications(): Promise<SystemNotificationCapability> {
  const cap = systemNotificationCapability();
  if (cap.kind === "desktop") { await desktopPermissionsBridge()?.request("notifications").catch(() => undefined); return cap; }
  if (cap.kind !== "browser" || cap.permission !== "default") return cap;
  try { const p = await Notification.requestPermission(); return { kind: "browser", permission: p === "granted" || p === "denied" ? p : "default" }; } catch { return cap; }
}
export function showSystemNotification(scope: string, n: DesktopNotificationPayload, onActivate: () => void, opts?: { force?: boolean }): void {
  if ((!opts?.force && !systemNotificationsForegroundEnabled(scope) && !isWindowInBackground()) || !systemNotificationsEnabled(scope)) return;
  const desktop = desktopNotificationBridge();
  if (desktop) { void desktop.show(n).catch(() => undefined); return; }
  const cap = systemNotificationCapability();
  if (cap.kind !== "browser" || cap.permission !== "granted") return;
  try {
    const b = new Notification(n.title, { body: n.body, tag: n.id, icon: "/apple-touch-icon.png" });
    b.onclick = () => { window.focus(); onActivate(); b.close(); };
  } catch { /* ignore */ }
}
export async function testSystemNotification(input: { title: string; body: string }): Promise<TestSystemNotificationResult> {
  const desktop = desktopNotificationBridge();
  if (desktop) {
    if (desktop.test) { try { const r = await desktop.test(input); return r.ok ? { ok: true } : { ok: false, reason: "failed", error: r.error }; } catch { return { ok: false, reason: "failed" }; } }
    return (await desktop.show({ id: `test-${Date.now()}`, ...input, link: "settings/notifications", workspaceId: "" }).catch(() => false)) ? { ok: true } : { ok: false, reason: "failed" };
  }
  const init = systemNotificationCapability();
  if (init.kind === "insecure") return { ok: false, reason: "insecure" };
  if (init.kind !== "browser") return { ok: false, reason: "unsupported" };
  const cur = init.permission === "default" ? await requestSystemNotifications() : init;
  if (cur.kind !== "browser") return { ok: false, reason: "unsupported" };
  if (cur.permission !== "granted") return { ok: false, reason: cur.permission === "denied" ? "denied" : "prompt_dismissed" };
  try { new Notification(input.title, { body: input.body, tag: `podgents-test-${Date.now()}`, icon: "/apple-touch-icon.png" }); return { ok: true }; }
  catch { return { ok: false, reason: "failed" }; }
}
export function onSystemNotificationActivated(handler: (n: DesktopNotificationPayload) => void): () => void {
  const desktop = desktopNotificationBridge();
  if (!desktop) return () => undefined;
  return desktop.onOpen((p) => {
    if (typeof p?.id === "string" && typeof p?.title === "string") {
      handler({ id: p.id, title: p.title, body: typeof p.body === "string" ? p.body : "", link: typeof p.link === "string" ? p.link : "", workspaceId: typeof p.workspaceId === "string" ? p.workspaceId : "" });
    }
  });
}
