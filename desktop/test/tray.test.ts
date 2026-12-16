import type { MenuItemConstructorOptions, NativeImage } from "electron";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import { messagesForLocale } from "../src/messages";
import { AppTrayController, resolveTrayIcon, type TrayLike } from "../src/tray";

function createFakeImage(tag: string) {
  const image = {
    tag,
    template: false,
    resized: null as { width: number; height: number } | null,
    setTemplateImage(value: boolean) {
      image.template = value;
    },
    resize(options: { width?: number; height?: number }) {
      image.resized = { width: options.width ?? 0, height: options.height ?? 0 };
      return image as unknown as NativeImage;
    },
  };
  return image;
}

function createFakeTray() {
  let clickHandler: (() => void) | null = null;
  let destroyed = false;
  const setToolTip = vi.fn();
  const setContextMenu = vi.fn();
  const destroy = vi.fn(() => {
    destroyed = true;
  });
  const on = vi.fn((event: "click", listener: () => void) => {
    if (event === "click") clickHandler = listener;
  });

  const tray: TrayLike = {
    setToolTip,
    setContextMenu,
    on,
    isDestroyed: () => destroyed,
    destroy,
  };

  return {
    tray,
    setToolTip,
    setContextMenu,
    destroy,
    on,
    click: () => clickHandler?.(),
  };
}

describe("AppTrayController", () => {
  it("loads the monochrome template icon on macOS and resized color icon on Windows", () => {
    const loaded: string[] = [];
    const loadImage = (iconPath: string) => {
      loaded.push(iconPath);
      return createFakeImage(iconPath) as unknown as NativeImage;
    };

    const macIcon = resolveTrayIcon("/app", "darwin", loadImage, () => true) as unknown as ReturnType<
      typeof createFakeImage
    >;
    expect(loaded[0]).toBe(path.join("/app", "build", "trayTemplate.png"));
    expect(macIcon.template).toBe(true);

    const winIcon = resolveTrayIcon("/app", "win32", loadImage, () => true) as unknown as ReturnType<
      typeof createFakeImage
    >;
    expect(loaded[1]).toBe(path.join("/app", "build", "icon.png"));
    expect(winIcon.template).toBe(false);
    expect(winIcon.resized).toEqual({ width: 32, height: 32 });
  });

  it("binds single-click to show the window on Windows/Linux and wires menu actions", () => {
    const fakeTray = createFakeTray();
    let capturedMenu: MenuItemConstructorOptions[] = [];
    const onShowWindow = vi.fn();
    const onOpenSettings = vi.fn();
    const onCheckForUpdates = vi.fn();
    const onQuit = vi.fn();

    const controller = new AppTrayController({
      platform: "win32",
      appPath: "/app",
      messages: messagesForLocale("zh-CN"),
      onShowWindow,
      onOpenSettings,
      onCheckForUpdates,
      onQuit,
      createTray: () => fakeTray.tray,
      buildMenu: (template) => {
        capturedMenu = template;
        return {} as Electron.Menu;
      },
      loadImage: (iconPath) => createFakeImage(iconPath) as unknown as NativeImage,
      existsSync: () => true,
    });

    expect(controller.start()).toBe(true);
    expect(fakeTray.setToolTip).toHaveBeenCalledWith("PodGents");
    expect(fakeTray.setContextMenu).toHaveBeenCalledTimes(1);

    fakeTray.click();
    expect(onShowWindow).toHaveBeenCalledTimes(1);

    const byLabel = (label: string) => capturedMenu.find((item) => item.label === label);
    byLabel("显示 PodGents")?.click?.({} as never, undefined, {} as never);
    byLabel("设置…")?.click?.({} as never, undefined, {} as never);
    byLabel("检查更新…")?.click?.({} as never, undefined, {} as never);
    byLabel("退出 PodGents")?.click?.({} as never, undefined, {} as never);

    expect(onShowWindow).toHaveBeenCalledTimes(2);
    expect(onOpenSettings).toHaveBeenCalledTimes(1);
    expect(onCheckForUpdates).toHaveBeenCalledTimes(1);
    expect(onQuit).toHaveBeenCalledTimes(1);

    controller.dispose();
    expect(fakeTray.destroy).toHaveBeenCalledTimes(1);
  });

  it("leaves macOS tray clicks to the native menu bar context menu", () => {
    const fakeTray = createFakeTray();
    const controller = new AppTrayController({
      platform: "darwin",
      appPath: "/app",
      messages: messagesForLocale("en-US"),
      onShowWindow: vi.fn(),
      onOpenSettings: vi.fn(),
      onCheckForUpdates: vi.fn(),
      onQuit: vi.fn(),
      createTray: () => fakeTray.tray,
      buildMenu: () => ({}) as Electron.Menu,
      loadImage: (iconPath) => createFakeImage(iconPath) as unknown as NativeImage,
      existsSync: () => true,
    });

    expect(controller.start()).toBe(true);
    expect(fakeTray.on).not.toHaveBeenCalled();
  });

  it("handles tray creation errors without crashing startup", () => {
    const errorSpy = vi.spyOn(console, "error").mockImplementation(() => undefined);
    try {
      const controller = new AppTrayController({
        platform: "linux",
        appPath: "/app",
        messages: messagesForLocale("en-US"),
        onShowWindow: vi.fn(),
        onOpenSettings: vi.fn(),
        onCheckForUpdates: vi.fn(),
        onQuit: vi.fn(),
        createTray: () => {
          throw new Error("no status notifier host");
        },
        buildMenu: () => ({}) as Electron.Menu,
        loadImage: (iconPath) => createFakeImage(iconPath) as unknown as NativeImage,
        existsSync: () => true,
      });

      expect(controller.start()).toBe(false);
      expect(() => controller.dispose()).not.toThrow();
    } finally {
      errorSpy.mockRestore();
    }
  });
});
