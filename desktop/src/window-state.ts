import { screen, type BrowserWindow } from "electron";

import type { WindowBounds } from "./lib/store";

const DEFAULT_WIDTH = 1280;
const DEFAULT_HEIGHT = 860;

/** Restores the last window size only when part of it is still on a connected display. */
export function restoreBounds(saved?: WindowBounds): WindowBounds {
  if (!saved) return { width: DEFAULT_WIDTH, height: DEFAULT_HEIGHT, maximized: false };
  const visible = screen.getAllDisplays().some((display) => {
    const area = display.workArea;
    if (saved.x === undefined || saved.y === undefined) return false;
    return (
      saved.x < area.x + area.width &&
      saved.x + saved.width > area.x &&
      saved.y < area.y + area.height &&
      saved.y + saved.height > area.y
    );
  });
  if (!visible) return { width: DEFAULT_WIDTH, height: DEFAULT_HEIGHT, maximized: saved.maximized };
  return saved;
}

/** Reports window geometry after moves settle and once more on close. */
export function trackWindowBounds(window: BrowserWindow, onChange: (bounds: WindowBounds) => void): void {
  let timer: NodeJS.Timeout | null = null;

  const capture = () => {
    if (window.isDestroyed() || window.isMinimized() || window.isFullScreen()) return;
    const maximized = window.isMaximized();
    const bounds = maximized ? window.getNormalBounds() : window.getBounds();
    onChange({ ...bounds, maximized });
  };
  const schedule = () => {
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => {
      timer = null;
      capture();
    }, 400);
  };

  window.on("resize", schedule);
  window.on("move", schedule);
  window.on("maximize", schedule);
  window.on("unmaximize", schedule);
  window.on("close", () => {
    if (timer) {
      clearTimeout(timer);
      timer = null;
    }
    capture();
  });
}
