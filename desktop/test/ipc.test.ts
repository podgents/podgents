import { beforeEach, describe, expect, it, vi } from "vitest";

const ipcMock = vi.hoisted(() => {
  const handles = new Map<string, (event: { sender: unknown }, ...args: unknown[]) => unknown>();
  return {
    handles,
    app: { getVersion: () => "0.1.0" },
    ipcMain: {
      on: vi.fn(),
      handle: vi.fn((channel: string, handler: (event: { sender: unknown }, ...args: unknown[]) => unknown) => {
        handles.set(channel, handler);
      }),
    },
    saveState: vi.fn(),
  };
});

vi.mock("electron", () => ({
  app: ipcMock.app,
  ipcMain: ipcMock.ipcMain,
}));

vi.mock("../src/lib/store", () => ({
  saveState: ipcMock.saveState,
}));

import { registerMainIpcHandlers } from "../src/main/ipc";

describe("registerMainIpcHandlers sender guards", () => {
  const mainSender = { id: 1 };
  const foreignSender = { id: 2 };

  const updater = {
    state: vi.fn(() => ({ phase: "idle", currentVersion: "0.1.0", requestId: 0, manual: false })),
    check: vi.fn(async () => ({ phase: "not-available", currentVersion: "0.1.0", requestId: 1, manual: true })),
    download: vi.fn(async () => ({ phase: "downloading", currentVersion: "0.1.0", requestId: 1, manual: true })),
    install: vi.fn(),
    apply: vi.fn(async () => ({ phase: "applying", currentVersion: "0.1.0", requestId: 1, manual: true })),
    cancel: vi.fn(() => ({ phase: "available", currentVersion: "0.1.0", requestId: 1, manual: true })),
    applyAutoUpdate: vi.fn(),
  };

  const localRuntime = {
    statusWithDeviceId: vi.fn(async () => ({ state: "idle" })),
    settings: vi.fn(() => ({ capacity: 1, runTimeoutMinutes: 0, idleTimeoutMinutes: 120 })),
    saveSettings: vi.fn(() => ({ capacity: 2, runTimeoutMinutes: 0, idleTimeoutMinutes: 120 })),
    enable: vi.fn(async () => ({ state: "enrolled" })),
    disable: vi.fn(async () => ({ state: "idle" })),
    keepStandalone: vi.fn(async () => ({ state: "idle" })),
    stopStandaloneDaemon: vi.fn(async () => ({ outcome: "stopped" })),
  };

  beforeEach(() => {
    ipcMock.handles.clear();
    ipcMock.saveState.mockReset();
    for (const fn of Object.values(updater)) fn.mockClear();
    for (const fn of Object.values(localRuntime)) fn.mockClear();

    registerMainIpcHandlers({
      state: { autoUpdate: true },
      closeBehavior: {
        isCloseToBackground: () => true,
        setCloseToBackground: (enabled: boolean) => enabled,
      } as never,
      windowHost: {
        current: () => null,
        isMainSender: (sender: unknown) => sender === mainSender,
        send: vi.fn(),
      } as never,
      services: {
        updater,
        localRuntime,
      } as never,
    });
  });

  it("blocks non-main senders from invoking podgents:update:* channels", async () => {
    expect(ipcMock.handles.get("podgents:update:state")!({ sender: foreignSender })).toBeNull();
    expect(ipcMock.handles.get("podgents:update:auto:get")!({ sender: foreignSender })).toBe(false);
    for (const channel of [
      "podgents:update:check",
      "podgents:update:download",
      "podgents:update:install",
      "podgents:update:apply",
      "podgents:update:cancel",
    ]) {
      expect(() => ipcMock.handles.get(channel)!({ sender: foreignSender })).toThrow("Unauthorized");
    }
    expect(() => ipcMock.handles.get("podgents:update:auto:set")!({ sender: foreignSender }, false)).toThrow(
      "Unauthorized",
    );

    for (const fn of Object.values(updater)) {
      expect(fn).not.toHaveBeenCalled();
    }
    expect(ipcMock.saveState).not.toHaveBeenCalled();

    // Main sender continues to succeed.
    expect(ipcMock.handles.get("podgents:update:state")!({ sender: mainSender })).toMatchObject({ phase: "idle" });
    await ipcMock.handles.get("podgents:update:check")!({ sender: mainSender });
    expect(updater.check).toHaveBeenCalledWith(true);
    expect(ipcMock.handles.get("podgents:update:auto:set")!({ sender: mainSender }, false)).toBe(false);
    expect(ipcMock.saveState).toHaveBeenCalledWith({ autoUpdate: false });
  });

  it("blocks non-main senders from invoking podgents:local-runtime:* channels", async () => {
    expect(ipcMock.handles.get("podgents:local-runtime:status")!({ sender: foreignSender })).toBeNull();
    expect(ipcMock.handles.get("podgents:local-runtime:settings:get")!({ sender: foreignSender })).toBeNull();
    expect(() =>
      ipcMock.handles.get("podgents:local-runtime:settings:set")!({ sender: foreignSender }, { capacity: 2 }),
    ).toThrow("Unauthorized");
    await expect(
      ipcMock.handles.get("podgents:local-runtime:enable")!(
        { sender: foreignSender },
        { serverUrl: "https://podgents.example.com", token: "tok", workspaceId: "ws-1", userId: "u-1" },
      ),
    ).rejects.toThrow("Unauthorized");
    expect(() => ipcMock.handles.get("podgents:local-runtime:disable")!({ sender: foreignSender }, "ws-1")).toThrow(
      "Unauthorized",
    );

    for (const fn of Object.values(localRuntime)) {
      expect(fn).not.toHaveBeenCalled();
    }

    // Main sender continues to succeed.
    await ipcMock.handles.get("podgents:local-runtime:status")!({ sender: mainSender });
    expect(localRuntime.statusWithDeviceId).toHaveBeenCalledTimes(1);
    await ipcMock.handles.get("podgents:local-runtime:enable")!(
      { sender: mainSender },
      { serverUrl: "https://podgents.example.com", token: "tok", workspaceId: "ws-1", userId: "u-1" },
    );
    expect(localRuntime.enable).toHaveBeenCalledTimes(1);
  });
});
