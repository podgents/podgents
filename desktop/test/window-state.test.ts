import type { BrowserWindow } from "electron";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  screen: {
    getAllDisplays: () => [{ workArea: { x: 0, y: 0, width: 1920, height: 1080 } }],
  },
}));

import { trackWindowBounds } from "../src/window-state";

function createFakeBrowserWindow(initial: {
  bounds: { x: number; y: number; width: number; height: number };
  normalBounds?: { x: number; y: number; width: number; height: number };
  maximized?: boolean;
  minimized?: boolean;
  fullScreen?: boolean;
}) {
  const listeners = new Map<string, Array<() => void>>();
  let state = {
    destroyed: false,
    bounds: initial.bounds,
    normalBounds: initial.normalBounds ?? initial.bounds,
    maximized: initial.maximized === true,
    minimized: initial.minimized === true,
    fullScreen: initial.fullScreen === true,
  };

  const win = {
    isDestroyed: () => state.destroyed,
    isMaximized: () => state.maximized,
    isMinimized: () => state.minimized,
    isFullScreen: () => state.fullScreen,
    getBounds: () => state.bounds,
    getNormalBounds: () => state.normalBounds,
    on: (event: string, listener: () => void) => {
      const list = listeners.get(event) ?? [];
      list.push(listener);
      listeners.set(event, list);
      return win;
    },
  };

  return {
    window: win as unknown as BrowserWindow,
    setState(patch: Partial<typeof state>) {
      state = { ...state, ...patch };
    },
    emit(event: string) {
      for (const listener of listeners.get(event) ?? []) listener();
    },
  };
}

describe("trackWindowBounds", () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it("skips minimized Windows coordinates and fullscreen geometry while saving normal and maximized bounds", () => {
    vi.useFakeTimers();
    const saved: Array<{ x?: number; y?: number; width: number; height: number; maximized?: boolean }> = [];
    const fake = createFakeBrowserWindow({
      bounds: { x: 120, y: 80, width: 1280, height: 860 },
    });

    trackWindowBounds(fake.window, (next) => saved.push(next));

    // Normal move persists after debounce.
    fake.setState({ bounds: { x: 200, y: 140, width: 1280, height: 860 } });
    fake.emit("move");
    vi.advanceTimersByTime(400);
    expect(saved).toEqual([{ x: 200, y: 140, width: 1280, height: 860, maximized: false }]);

    // Minimizing on Windows reports (-32000, -32000); both debounced events and close must ignore it.
    fake.setState({
      minimized: true,
      bounds: { x: -32000, y: -32000, width: 160, height: 28 },
    });
    fake.emit("move");
    fake.emit("resize");
    vi.advanceTimersByTime(400);
    fake.emit("close");
    expect(saved).toHaveLength(1);

    // Fullscreen geometry must not overwrite normal bounds.
    fake.setState({
      minimized: false,
      fullScreen: true,
      bounds: { x: 0, y: 0, width: 1920, height: 1080 },
    });
    fake.emit("resize");
    vi.advanceTimersByTime(400);
    fake.emit("close");
    expect(saved).toHaveLength(1);

    // Maximized window saves normalBounds with maximized: true.
    fake.setState({
      fullScreen: false,
      maximized: true,
      bounds: { x: 0, y: 0, width: 1920, height: 1040 },
      normalBounds: { x: 220, y: 150, width: 1200, height: 800 },
    });
    fake.emit("maximize");
    vi.advanceTimersByTime(400);
    expect(saved).toEqual([
      { x: 200, y: 140, width: 1280, height: 860, maximized: false },
      { x: 220, y: 150, width: 1200, height: 800, maximized: true },
    ]);
  });
});
