import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  isWindowInBackground,
  notificationScope,
  onSystemNotificationActivated,
  requestSystemNotifications,
  setSystemNotificationsEnabled,
  setSystemNotificationsForegroundEnabled,
  showSystemNotification,
  systemNotificationCapability,
  systemNotificationsEnabled,
  systemNotificationsForegroundEnabled,
  testSystemNotification,
  type SystemNotificationCapability,
} from "@/lib/systemNotifications";
import type { DesktopNotificationPayload } from "@/lib/desktop";

type NotificationPermission = "default" | "denied" | "granted";

class FakeNotification {
  static permission: NotificationPermission = "granted";
  static requestPermission = vi.fn(async () => FakeNotification.permission);
  static instances: FakeNotification[] = [];
  static throwOnConstruct = false;

  onclick: (() => void) | null = null;
  close = vi.fn();

  constructor(
    readonly title: string,
    readonly options?: NotificationOptions,
  ) {
    if (FakeNotification.throwOnConstruct) throw new TypeError("Illegal constructor");
    FakeNotification.instances.push(this);
  }
}

const payload: DesktopNotificationPayload = {
  id: "n-1",
  title: "Run finished",
  body: "Topic is ready",
  link: "topics/t-1",
  workspaceId: "ws-1",
};

function stubBrowser(permission: NotificationPermission) {
  FakeNotification.permission = permission;
  FakeNotification.instances = [];
  FakeNotification.throwOnConstruct = false;
  FakeNotification.requestPermission.mockImplementation(async () => FakeNotification.permission);
  vi.stubGlobal("Notification", FakeNotification);
}

function stubDesktop(bridge: { show: ReturnType<typeof vi.fn>; onOpen: ReturnType<typeof vi.fn> }) {
  (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = {
    version: "0.1.2",
    platform: "darwin",
    checkForUpdates: async () => undefined,
    notifications: bridge,
  };
}

function setBackground(background: boolean) {
  Object.defineProperty(document, "visibilityState", {
    configurable: true,
    get: () => (background ? "hidden" : "visible"),
  });
  vi.spyOn(document, "hasFocus").mockReturnValue(!background);
}

const scope = notificationScope("ws-1", "u-1");

beforeEach(() => {
  window.localStorage.clear();
  setBackground(true);
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(document, "visibilityState");
  delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
});

describe("系统通知能力", () => {
  it("浏览器权限决定默认开关", () => {
    stubBrowser("granted");
    expect(systemNotificationCapability()).toEqual({ kind: "browser", permission: "granted" });
    expect(systemNotificationsEnabled(scope)).toBe(true);

    stubBrowser("default");
    expect(systemNotificationsEnabled(scope)).toBe(false);

    setSystemNotificationsEnabled(scope, true);
    expect(systemNotificationsEnabled(scope)).toBe(true);
    setSystemNotificationsEnabled(scope, false);
    expect(systemNotificationsEnabled(scope)).toBe(false);
  });

  it("桌面端默认开启，不申请浏览器权限", async () => {
    stubDesktop({ show: vi.fn(async () => true), onOpen: vi.fn(() => () => undefined) });
    const capability = systemNotificationCapability();
    expect(capability).toEqual({ kind: "desktop" });
    expect(systemNotificationsEnabled(scope)).toBe(true);
    await expect(requestSystemNotifications()).resolves.toEqual({ kind: "desktop" });
  });

  it("只在窗口不在前台时提醒", () => {
    setBackground(true);
    expect(isWindowInBackground()).toBe(true);
    setBackground(false);
    expect(isWindowInBackground()).toBe(false);
  });
});

describe("显示系统通知", () => {
  it("用标题、正文和通知 id 生成浏览器通知，点击后打开目标", () => {
    stubBrowser("granted");
    const onActivate = vi.fn();
    const focus = vi.spyOn(window, "focus").mockImplementation(() => undefined);

    showSystemNotification(scope, payload, onActivate);

    expect(FakeNotification.instances).toHaveLength(1);
    const banner = FakeNotification.instances[0]!;
    expect(banner.title).toBe("Run finished");
    expect(banner.options?.body).toBe("Topic is ready");
    expect(banner.options?.tag).toBe("n-1");

    banner.onclick?.();
    expect(focus).toHaveBeenCalled();
    expect(onActivate).toHaveBeenCalledTimes(1);
    expect(banner.close).toHaveBeenCalled();
  });

  it("浏览器不支持构造函数时静默跳过", () => {
    stubBrowser("granted");
    FakeNotification.throwOnConstruct = true;
    expect(() => showSystemNotification(scope, payload, vi.fn())).not.toThrow();
    expect(FakeNotification.instances).toHaveLength(0);
  });

  it("窗口在前台、开关关闭或权限被拒绝时不显示", () => {
    stubBrowser("granted");
    showSystemNotification(scope, payload, () => undefined);
    setBackground(false);
    showSystemNotification(scope, payload, () => undefined);
    expect(FakeNotification.instances).toHaveLength(1);

    setBackground(true);
    setSystemNotificationsEnabled(scope, false);
    showSystemNotification(scope, payload, () => undefined);
    expect(FakeNotification.instances).toHaveLength(1);

    setSystemNotificationsEnabled(scope, true);
    stubBrowser("denied");
    showSystemNotification(scope, payload, () => undefined);
    expect(FakeNotification.instances).toHaveLength(0);
  });

  it("桌面端把通知交给主进程并接收点击", () => {
    const show = vi.fn(async () => true);
    const opens: Array<(next: DesktopNotificationPayload) => void> = [];
    const onOpen = vi.fn((handler: (next: DesktopNotificationPayload) => void) => {
      opens.push(handler);
      return () => {
        opens.length = 0;
      };
    });
    stubDesktop({ show, onOpen });

    const onActivate = vi.fn();
    showSystemNotification(scope, payload, onActivate);
    expect(show).toHaveBeenCalledWith(payload);

    const activated = vi.fn();
    const unsubscribe = onSystemNotificationActivated(activated);
    opens[0]!(payload);
    expect(activated).toHaveBeenCalledWith(payload);

    unsubscribe();
    expect(opens).toHaveLength(0);
  });
});

describe("通知设置文案", () => {
  it("提供系统通知标题和浏览器阻止说明", async () => {
    const { translate } = await import("@/lib/i18n");
    expect(translate("zh-CN", "notifications.system.title")).toBe("系统通知");
    expect(translate("en", "notifications.system.title")).toBe("System notifications");
    expect(translate("zh-CN", "notifications.system.blocked")).toContain("浏览器");
    expect(translate("en", "notifications.system.blocked")).toContain("blocked");
  });

  it("能力类型覆盖所有展示分支", () => {
    const values: SystemNotificationCapability[] = [
      { kind: "unsupported" },
      { kind: "insecure" },
      { kind: "browser", permission: "default" },
      { kind: "desktop" },
    ];
    expect(values.map((value) => value.kind)).toEqual(["unsupported", "insecure", "browser", "desktop"]);
  });

  it("非安全 HTTP 上下文返回 insecure，测试通知可强制发送并报告结果", async () => {
    vi.stubGlobal("isSecureContext", false);
    expect(systemNotificationCapability()).toEqual({ kind: "insecure" });
    await expect(testSystemNotification({ title: "Test", body: "Body" })).resolves.toEqual({
      ok: false,
      reason: "insecure",
    });

    vi.stubGlobal("isSecureContext", true);
    stubBrowser("granted");
    setBackground(false);
    showSystemNotification(scope, payload, () => undefined, { force: true });
    expect(FakeNotification.instances).toHaveLength(1);

    await expect(testSystemNotification({ title: "Hello", body: "World" })).resolves.toEqual({ ok: true });
    expect(FakeNotification.instances).toHaveLength(2);

    expect(systemNotificationsForegroundEnabled(scope)).toBe(false);
    setSystemNotificationsForegroundEnabled(scope, true);
    expect(systemNotificationsForegroundEnabled(scope)).toBe(true);
    showSystemNotification(scope, payload, () => undefined);
    expect(FakeNotification.instances).toHaveLength(3);
  });
});
