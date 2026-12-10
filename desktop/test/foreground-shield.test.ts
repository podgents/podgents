import { EventEmitter } from "node:events";
import type { Rectangle } from "electron";
import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  app: { getAppPath: () => "/tmp/podgents-test" },
  BrowserWindow: class {},
  ipcMain: { handle: vi.fn(), removeHandler: vi.fn() },
  screen: {
    getAllDisplays: () => [],
    on: vi.fn(),
    removeListener: vi.fn(),
  },
}));

import {
  computeShieldBarBounds,
  estimateShieldBarWidth,
  ForegroundShieldController,
  SHIELD_BAR_HEIGHT,
  SHIELD_BAR_MAX_WIDTH,
  SHIELD_BAR_SHADOW_PAD_X,
  SHIELD_BAR_TOP_MARGIN,
  shieldRenderStateFromForeground,
  type ShieldDisplay,
  type ShieldScreenLike,
  type ShieldWindowLike,
} from "../src/foreground-shield";
import type { ForegroundStageState } from "../src/foreground-gate";

interface FakeWindowRecord {
  kind: "backdrop" | "bar";
  win: ShieldWindowLike;
  bounds: Rectangle;
  ignoreMouseEvents: boolean | null;
  alwaysOnTopCalls: Array<{ flag: boolean; level?: string; relativeLevel?: number }>;
  contentProtected: boolean;
  workspacePinned: boolean;
  shownInactive: number;
  destroyed: boolean;
  sent: Array<{ channel: string; payload: unknown }>;
  emitClosed: () => void;
  emitDidFinishLoad: () => void;
}

let nextWebContentsId = 1;

function createFakeWindow(
  kind: "backdrop" | "bar",
  initialBounds: Rectangle,
  options?: { mediaSourceId?: string; throwOnIgnoreMouse?: boolean },
): FakeWindowRecord {
  const closedListeners: Array<() => void> = [];
  const loadListeners: Array<() => void> = [];
  const wcId = nextWebContentsId++;
  const mediaSourceId = options?.mediaSourceId ?? `window:${1000 + wcId}:0`;

  const record: FakeWindowRecord = {
    kind,
    bounds: { ...initialBounds },
    ignoreMouseEvents: null,
    alwaysOnTopCalls: [],
    contentProtected: false,
    workspacePinned: false,
    shownInactive: 0,
    destroyed: false,
    sent: [],
    emitClosed: () => {
      record.destroyed = true;
      for (const listener of [...closedListeners]) listener();
    },
    emitDidFinishLoad: () => {
      for (const listener of [...loadListeners]) listener();
    },
    win: {
      get webContentsId() {
        return record.destroyed ? -1 : wcId;
      },
      isDestroyed: () => record.destroyed,
      getMediaSourceId: () => mediaSourceId,
      setBounds: (next) => {
        record.bounds = { ...next };
      },
      setIgnoreMouseEvents: (ignore) => {
        if (options?.throwOnIgnoreMouse) {
          throw new Error("click-through unsupported");
        }
        record.ignoreMouseEvents = ignore;
      },
      setAlwaysOnTop: (flag, level, relativeLevel) => {
        record.alwaysOnTopCalls.push({ flag, level, relativeLevel });
      },
      setVisibleOnAllWorkspaces: (visible) => {
        record.workspacePinned = visible;
      },
      setContentProtection: (enable) => {
        record.contentProtected = enable;
      },
      showInactive: () => {
        record.shownInactive += 1;
      },
      send: (channel, payload) => {
        record.sent.push({ channel, payload });
      },
      onClosed: (listener) => {
        closedListeners.push(listener);
      },
      onDidFinishLoad: (listener) => {
        loadListeners.push(listener);
      },
      destroy: () => {
        if (record.destroyed) return;
        record.destroyed = true;
        for (const listener of [...closedListeners]) listener();
      },
    },
  };
  return record;
}

function createFakeScreen(initial: ShieldDisplay[]) {
  const emitter = new EventEmitter();
  let displays = initial.map((d) => ({ id: d.id, bounds: { ...d.bounds }, workArea: { ...d.workArea } }));
  const screenApi: ShieldScreenLike = {
    getAllDisplays: () => displays.map((d) => ({ id: d.id, bounds: { ...d.bounds }, workArea: { ...d.workArea } })),
    on: (event, listener) => {
      emitter.on(event, listener);
    },
    removeListener: (event, listener) => {
      emitter.removeListener(event, listener);
    },
  };
  return {
    screenApi,
    emitter,
    setDisplays: (next: ShieldDisplay[], event: "display-added" | "display-removed" | "display-metrics-changed") => {
      displays = next.map((d) => ({ id: d.id, bounds: { ...d.bounds }, workArea: { ...d.workArea } }));
      emitter.emit(event);
    },
  };
}

function activeState(overrides?: Partial<Extract<ForegroundStageState, { kind: "active" }>>): ForegroundStageState {
  return {
    kind: "active",
    leaseId: "fgl-1",
    appName: "Notes",
    previousApp: "Visual Studio Code",
    approvedAt: 1000,
    expiresAt: 91000,
    queuedCount: 0,
    ...overrides,
  };
}

describe("foreground-shield", () => {
  it("projects only active foreground leases into shield state", () => {
    expect(shieldRenderStateFromForeground(null, "zh-CN")).toBeNull();
    expect(
      shieldRenderStateFromForeground(
        {
          kind: "pending",
          id: "fg-1",
          appName: "Notes",
          requestedAt: 1,
          expiresAt: 2,
          queuedCount: 0,
        },
        "zh-CN",
      ),
    ).toBeNull();
    expect(
      shieldRenderStateFromForeground(
        { kind: "notice", outcome: "restored", appName: "Notes", previousApp: "VS Code", at: 3 },
        "zh-CN",
      ),
    ).toBeNull();
    expect(shieldRenderStateFromForeground(activeState(), "zh-CN")).toEqual({
      leaseId: "fgl-1",
      appName: "Notes",
      previousApp: "Visual Studio Code",
      locale: "zh-CN",
    });
  });

  it("centers the floating stop bar inside each display work area and clamps widths", () => {
    const primary = { x: 0, y: 28, width: 1440, height: 872 };
    const centered = computeShieldBarBounds(primary, 240);
    expect(centered).toEqual({
      x: 600,
      y: 28 + SHIELD_BAR_TOP_MARGIN,
      width: 240,
      height: SHIELD_BAR_HEIGHT,
    });

    const leftMonitor = { x: -1920, y: 0, width: 1920, height: 1080 };
    const clampedWide = computeShieldBarBounds(leftMonitor, 999);
    expect(clampedWide.width).toBe(SHIELD_BAR_MAX_WIDTH);
    expect(clampedWide.x).toBe(-1920 + Math.round((1920 - SHIELD_BAR_MAX_WIDTH) / 2));

    const narrow = { x: 0, y: 0, width: 220, height: 400 };
    const clampedNarrow = computeShieldBarBounds(narrow, 300);
    expect(clampedNarrow.width).toBe(196);

    expect(estimateShieldBarWidth("Notes", "en-US")).toBeLessThan(
      estimateShieldBarWidth("一个非常非常长的桌面应用名称示例", "zh-CN"),
    );
  });

  it("shows click-through backdrops and layered stop bars across displays and updates cleanly", () => {
    const fakeScreen = createFakeScreen([
      {
        id: 1,
        bounds: { x: 0, y: 0, width: 1440, height: 900 },
        workArea: { x: 0, y: 28, width: 1440, height: 872 },
      },
      {
        id: 2,
        bounds: { x: 1440, y: 0, width: 1920, height: 1080 },
        workArea: { x: 1440, y: 0, width: 1920, height: 1040 },
      },
    ]);
    const created: FakeWindowRecord[] = [];
    const showOrder: string[] = [];

    const controller = new ForegroundShieldController({
      platform: "darwin",
      locale: () => "zh-CN",
      onStop: vi.fn(async () => true),
      screenApi: fakeScreen.screenApi,
      registerIpcHandlers: false,
      createBackdropWindow: (bounds) => {
        const rec = createFakeWindow("backdrop", bounds);
        const origShow = rec.win.showInactive;
        rec.win.showInactive = () => {
          showOrder.push(`backdrop:${bounds.x}`);
          origShow();
        };
        created.push(rec);
        return rec.win;
      },
      createBarWindow: (bounds) => {
        const rec = createFakeWindow("bar", bounds);
        const origShow = rec.win.showInactive;
        rec.win.showInactive = () => {
          showOrder.push(`bar:${bounds.x}`);
          origShow();
        };
        created.push(rec);
        return rec.win;
      },
    });

    controller.updateForegroundState(activeState());
    expect(controller.isActive()).toBe(true);
    expect(created).toHaveLength(4);
    expect(controller.mediaSourceIds()).toHaveLength(4);
    expect(showOrder).toEqual(["backdrop:0", "bar:0", "backdrop:1440", "bar:1440"].map((entry, idx) => {
      if (entry.startsWith("bar:")) {
        return `bar:${created[idx]!.bounds.x}`;
      }
      return entry;
    }));

    const backdrops = created.filter((r) => r.kind === "backdrop");
    const bars = created.filter((r) => r.kind === "bar");
    for (const b of backdrops) {
      expect(b.ignoreMouseEvents).toBe(true);
      expect(b.alwaysOnTopCalls[0]).toEqual({ flag: true, level: "screen-saver", relativeLevel: 1 });
      expect(b.contentProtected).toBe(true);
      expect(b.workspacePinned).toBe(true);
    }
    for (const bar of bars) {
      expect(bar.ignoreMouseEvents).toBeNull();
      expect(bar.alwaysOnTopCalls[0]).toEqual({ flag: true, level: "screen-saver", relativeLevel: 2 });
      expect(bar.contentProtected).toBe(true);
    }

    // Heartbeat updates reuse existing windows instead of recreating them.
    controller.updateForegroundState(activeState({ expiresAt: 120_000 }));
    expect(created).toHaveLength(4);
    expect(bars[0]!.sent.at(-1)?.channel).toBe("podgents:shield:state");

    // Measured width resize re-centers only that display's stop bar.
    controller.resizeBarForSender(bars[0]!.win.webContentsId, 200);
    expect(bars[0]!.bounds.width).toBe(200 + SHIELD_BAR_SHADOW_PAD_X * 2);
    expect(bars[0]!.bounds.x).toBe(Math.round((1440 - bars[0]!.bounds.width) / 2));

    // Removing the secondary monitor destroys only its pair.
    fakeScreen.setDisplays(
      [
        {
          id: 1,
          bounds: { x: 0, y: 0, width: 1440, height: 900 },
          workArea: { x: 0, y: 28, width: 1440, height: 872 },
        },
      ],
      "display-removed",
    );
    expect(backdrops[1]!.destroyed).toBe(true);
    expect(bars[1]!.destroyed).toBe(true);
    expect(backdrops[0]!.destroyed).toBe(false);
    expect(bars[0]!.destroyed).toBe(false);

    // Transitioning to pending or notice hides all shields and detaches screen listeners.
    controller.updateForegroundState({
      kind: "notice",
      outcome: "restored",
      appName: "Notes",
      previousApp: "Visual Studio Code",
      at: 2000,
    });
    expect(controller.isActive()).toBe(false);
    expect(backdrops[0]!.destroyed).toBe(true);
    expect(bars[0]!.destroyed).toBe(true);
    expect(fakeScreen.emitter.listenerCount("display-added")).toBe(0);
    expect(fakeScreen.emitter.listenerCount("display-removed")).toBe(0);
    expect(fakeScreen.emitter.listenerCount("display-metrics-changed")).toBe(0);
  });

  it("refuses to show a full-screen backdrop if click-through activation fails", () => {
    const fakeScreen = createFakeScreen([
      {
        id: 1,
        bounds: { x: 0, y: 0, width: 1280, height: 800 },
        workArea: { x: 0, y: 0, width: 1280, height: 760 },
      },
    ]);
    let backdropRec: FakeWindowRecord | null = null;
    let barRec: FakeWindowRecord | null = null;

    const controller = new ForegroundShieldController({
      platform: "linux",
      locale: () => "en-US",
      onStop: vi.fn(async () => true),
      screenApi: fakeScreen.screenApi,
      registerIpcHandlers: false,
      createBackdropWindow: (bounds) => {
        backdropRec = createFakeWindow("backdrop", bounds, { throwOnIgnoreMouse: true });
        return backdropRec.win;
      },
      createBarWindow: (bounds) => {
        barRec = createFakeWindow("bar", bounds);
        return barRec.win;
      },
    });

    controller.updateForegroundState(activeState());
    expect(backdropRec!.destroyed).toBe(true);
    expect(backdropRec!.shownInactive).toBe(0);
    expect(barRec!.destroyed).toBe(false);
    expect(barRec!.shownInactive).toBe(1);
    expect(controller.mediaSourceIds()).toHaveLength(1);
    controller.dispose();
  });

  it("hides immediately when stopped before awaiting reclaim completion", async () => {
    const fakeScreen = createFakeScreen([
      {
        id: 1,
        bounds: { x: 0, y: 0, width: 1440, height: 900 },
        workArea: { x: 0, y: 28, width: 1440, height: 872 },
      },
    ]);
    let resolveStop!: (value: boolean) => void;
    const onStop = vi.fn(
      () =>
        new Promise<boolean>((resolve) => {
          resolveStop = resolve;
        }),
    );

    const controller = new ForegroundShieldController({
      platform: "darwin",
      locale: () => "zh-CN",
      onStop,
      screenApi: fakeScreen.screenApi,
      registerIpcHandlers: false,
      createBackdropWindow: (bounds) => createFakeWindow("backdrop", bounds).win,
      createBarWindow: (bounds) => createFakeWindow("bar", bounds).win,
    });

    controller.updateForegroundState(activeState());
    expect(controller.isActive()).toBe(true);

    const stopPromise = controller.handleStop();
    // Shield tears down synchronously before slow OS focus restoration resolves.
    expect(controller.isActive()).toBe(false);
    expect(onStop).toHaveBeenCalledTimes(1);

    // Second concurrent stop is ignored while the first is in flight.
    await expect(controller.handleStop()).resolves.toBe(false);

    resolveStop(true);
    await expect(stopPromise).resolves.toBe(true);
    controller.dispose();
  });

  it("streams real-time desktop command telemetry to both shield bar and backdrop windows", () => {
    const fakeScreen = createFakeScreen([
      {
        id: 1,
        bounds: { x: 0, y: 0, width: 1440, height: 900 },
        workArea: { x: 0, y: 28, width: 1440, height: 872 },
      },
    ]);
    let backdropRec: FakeWindowRecord | null = null;
    let barRec: FakeWindowRecord | null = null;

    const controller = new ForegroundShieldController({
      platform: "darwin",
      locale: () => "zh-CN",
      onStop: vi.fn(async () => true),
      screenApi: fakeScreen.screenApi,
      registerIpcHandlers: false,
      createBackdropWindow: (bounds) => {
        backdropRec = createFakeWindow("backdrop", bounds);
        return backdropRec.win;
      },
      createBarWindow: (bounds) => {
        barRec = createFakeWindow("bar", bounds);
        return barRec.win;
      },
    });

    controller.updateForegroundState(
      activeState({ agentId: "agent-1", agentName: "OpsBot", command: "focus-window", actionAt: 1000 }),
    );
    controller.updateDesktopActivity({
      sessions: [
        {
          id: "desktop:s1",
          kind: "desktop",
          sessionId: "s1",
          title: "Notes",
          appName: "Notes",
          windowTitle: "Sprint Plan",
          lastCommand: "click",
          status: "running",
          recentActions: [],
          agentId: "agent-1",
          updatedAt: 2500,
          active: true,
        },
      ],
      hasActiveSessions: true,
      lastActivityAt: 2500,
    });

    expect(barRec!.sent.at(-1)).toEqual({
      channel: "podgents:shield:state",
      payload: expect.objectContaining({
        appName: "Notes",
        windowTitle: "Sprint Plan",
        agentId: "agent-1",
        agentName: "OpsBot",
        command: "click",
        actionAt: 2500,
      }),
    });
    expect(backdropRec!.sent.at(-1)).toEqual({
      channel: "podgents:shield:state",
      payload: expect.objectContaining({
        command: "click",
        actionAt: 2500,
      }),
    });

    // Inactive sessions and older timestamps must not overwrite fresher command telemetry.
    const sentBeforeStale = barRec!.sent.length;
    controller.updateDesktopActivity({
      sessions: [
        {
          id: "desktop:old",
          kind: "desktop",
          sessionId: "old",
          title: "Finder",
          appName: "Finder",
          windowTitle: "Downloads",
          lastCommand: "snapshot",
          status: "idle",
          recentActions: [],
          updatedAt: 5000,
          active: false,
        },
      ],
      hasActiveSessions: false,
      lastActivityAt: 5000,
    });
    expect(barRec!.sent.length).toBe(sentBeforeStale);

    controller.updateDesktopActivity({
      sessions: [
        {
          id: "desktop:s1",
          kind: "desktop",
          sessionId: "s1",
          title: "Notes",
          appName: "Notes",
          windowTitle: "Old Draft",
          lastCommand: "hover",
          status: "running",
          recentActions: [],
          agentId: "agent-1",
          updatedAt: 2000,
          active: true,
        },
      ],
      hasActiveSessions: true,
      lastActivityAt: 2000,
    });
    expect(barRec!.sent.length).toBe(sentBeforeStale);

    controller.dispose();
  });
});
