import { describe, expect, it, vi } from "vitest";

import {
  parseNotificationInput,
  SystemNotifications,
  type NotificationBanner,
} from "../src/system-notifications";

function makeBackend(supported = true) {
  const listeners = new Map<string, Array<(...args: unknown[]) => void>>();
  const banner: NotificationBanner & { emit: (event: string, ...args: unknown[]) => void; click: () => void } = {
    emit: (event, ...args) => {
      for (const listener of listeners.get(event) ?? []) listener(...args);
    },
    click: () => {
      for (const listener of listeners.get("click") ?? []) listener();
    },
    on: vi.fn((event, listener) => {
      const list = listeners.get(event) ?? [];
      list.push(listener);
      listeners.set(event, list);
    }),
    show: vi.fn(),
  };
  return {
    banner,
    backend: {
      isSupported: vi.fn(() => supported),
      create: vi.fn(() => banner),
    },
  };
}

const input = {
  id: "n-1",
  title: "Run finished",
  body: "Topic is ready",
  link: "topics/t-1",
  workspaceId: "ws-1",
};

describe("系统通知输入", () => {
  it("只保留需要的字段并设置上限", () => {
    expect(parseNotificationInput(input)).toEqual(input);
    expect(parseNotificationInput({ ...input, title: `  ${"x".repeat(300)}  ` })?.title).toHaveLength(200);
    expect(parseNotificationInput({ ...input, extra: "ignored" })).toEqual(input);
  });

  it("拒绝缺少 id 或标题的请求", () => {
    expect(parseNotificationInput(null)).toBeNull();
    expect(parseNotificationInput("notice")).toBeNull();
    expect(parseNotificationInput({ ...input, id: " " })).toBeNull();
    expect(parseNotificationInput({ ...input, title: "" })).toBeNull();
  });
});

describe("系统通知展示", () => {
  it("显示通知并在点击时回到目标", () => {
    const { banner, backend } = makeBackend();
    const activate = vi.fn();
    const notifications = new SystemNotifications(backend, activate);

    expect(notifications.show(input)).toBe(true);
    expect(backend.create).toHaveBeenCalledWith({ title: "Run finished", body: "Topic is ready" });
    expect(banner.show).toHaveBeenCalled();

    banner.click();
    expect(activate).toHaveBeenCalledWith(input);
  });

  it("不支持通知或输入无效时不创建横幅", () => {
    const unsupported = makeBackend(false);
    expect(new SystemNotifications(unsupported.backend, vi.fn()).show(input)).toBe(false);
    expect(unsupported.backend.create).not.toHaveBeenCalled();

    const invalid = makeBackend();
    expect(new SystemNotifications(invalid.backend, vi.fn()).show({ id: "n-1" })).toBe(false);
    expect(invalid.backend.create).not.toHaveBeenCalled();
  });

  it("验证通知发送结果并记录失败状态", async () => {
    const okCase = makeBackend();
    const okService = new SystemNotifications(okCase.backend, vi.fn());
    const okPromise = okService.showAndVerify(input, 50);
    okCase.banner.emit("show");
    await expect(okPromise).resolves.toEqual({ ok: true });
    expect(okService.hasShown()).toBe(true);
    expect(okService.lastError()).toBeNull();

    const failCase = makeBackend();
    const failService = new SystemNotifications(failCase.backend, vi.fn());
    const failPromise = failService.showAndVerify(input, 50);
    failCase.banner.emit("failed", {}, "notifications disabled");
    await expect(failPromise).resolves.toEqual({ ok: false, error: "notifications disabled" });
    expect(failService.lastError()).toBe("notifications disabled");

    const timeoutCase = makeBackend();
    const timeoutService = new SystemNotifications(timeoutCase.backend, vi.fn());
    await expect(timeoutService.showAndVerify(input, 20)).resolves.toEqual({ ok: false, error: "timeout" });
  });
});
