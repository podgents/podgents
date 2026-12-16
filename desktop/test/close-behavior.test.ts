import { describe, expect, it, vi } from "vitest";

import { CloseBehaviorController, type ClosableMainWindow } from "../src/close-behavior";

function createFakeWindow(opts: { destroyed?: boolean; fullScreen?: boolean } = {}) {
  let fullScreen = opts.fullScreen === true;
  let leaveFullScreenListener: (() => void) | null = null;
  const hide = vi.fn();
  const setFullScreen = vi.fn((flag: boolean) => {
    fullScreen = flag;
  });
  const once = vi.fn((_event: "leave-full-screen", listener: () => void) => {
    leaveFullScreenListener = listener;
  });

  const window: ClosableMainWindow = {
    isDestroyed: () => opts.destroyed === true,
    isFullScreen: () => fullScreen,
    setFullScreen,
    once,
    hide,
  };

  return {
    window,
    hide,
    setFullScreen,
    once,
    emitLeaveFullScreen: () => leaveFullScreenListener?.(),
  };
}

describe("CloseBehaviorController", () => {
  it("hides the main window by default on Windows, Linux, and macOS instead of closing it", () => {
    for (const platform of ["win32", "linux", "darwin"] as const) {
      const controller = new CloseBehaviorController({ platform });
      expect(controller.isCloseToBackground()).toBe(true);

      const event = { preventDefault: vi.fn() };
      const fake = createFakeWindow();
      expect(controller.handleMainWindowClose(event, fake.window)).toBe("hidden");
      expect(event.preventDefault).toHaveBeenCalledTimes(1);
      expect(fake.hide).toHaveBeenCalledTimes(1);
      expect(controller.shouldQuitOnMainWindowClosed()).toBe(false);
    }
  });

  it("exits macOS fullscreen before hiding the window to avoid leaving an empty black Space", () => {
    const controller = new CloseBehaviorController({ platform: "darwin" });
    const event = { preventDefault: vi.fn() };
    const fake = createFakeWindow({ fullScreen: true });

    expect(controller.handleMainWindowClose(event, fake.window)).toBe("hidden");
    expect(event.preventDefault).toHaveBeenCalledTimes(1);
    expect(fake.setFullScreen).toHaveBeenCalledWith(false);
    expect(fake.hide).not.toHaveBeenCalled();

    fake.emitLeaveFullScreen();
    expect(fake.hide).toHaveBeenCalledTimes(1);
  });

  it("allows closing normally once explicit quit has been requested", () => {
    const controller = new CloseBehaviorController({ platform: "win32" });
    controller.markQuitting();

    const event = { preventDefault: vi.fn() };
    const fake = createFakeWindow();
    expect(controller.handleMainWindowClose(event, fake.window)).toBe("close");
    expect(event.preventDefault).not.toHaveBeenCalled();
    expect(fake.hide).not.toHaveBeenCalled();
    expect(controller.shouldQuitOnAllWindowsClosed()).toBe(true);
  });

  it("persists preference changes and allows closing to quit when disabled", () => {
    const onPersist = vi.fn();
    const controller = new CloseBehaviorController({ platform: "darwin", onPersist });

    expect(controller.setCloseToBackground(false)).toBe(false);
    expect(onPersist).toHaveBeenCalledWith(false);

    const event = { preventDefault: vi.fn() };
    const fake = createFakeWindow();
    expect(controller.handleMainWindowClose(event, fake.window)).toBe("close");
    expect(event.preventDefault).not.toHaveBeenCalled();
    expect(fake.hide).not.toHaveBeenCalled();
    expect(controller.shouldQuitOnMainWindowClosed()).toBe(true);
    expect(controller.shouldQuitOnAllWindowsClosed()).toBe(true);
  });
});
