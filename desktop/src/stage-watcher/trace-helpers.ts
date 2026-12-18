import type { DesktopTraceState, StageActionEntry, StageVirtualCursor } from "./types";

const MAX_RECENT_ACTIONS = 8;

/** Updates desktop target identity on trace events and reports whether the target changed. */
export function applyTargetUpdates(
  state: DesktopTraceState,
  update: { appName?: string; windowId?: string; windowTitle?: string; pid?: number },
): boolean {
  let targetChanged = false;
  if (update.appName && update.appName.toLowerCase() !== state.appName.toLowerCase()) {
    state.appName = update.appName;
    state.windowId = undefined;
    state.windowTitle = undefined;
    state.windowBounds = undefined;
    state.pid = undefined;
    targetChanged = true;
  } else if (update.appName) {
    state.appName = update.appName;
  }
  if (update.windowId && update.windowId !== state.windowId) {
    state.windowId = update.windowId;
    state.windowBounds = undefined;
    targetChanged = true;
  }
  if (update.windowTitle && update.windowTitle !== state.windowTitle) {
    state.windowTitle = update.windowTitle;
    targetChanged = true;
  }
  if (update.pid && update.pid !== state.pid) {
    state.pid = update.pid;
    targetChanged = true;
  }
  return targetChanged;
}

/** Projects trace target bounds (or deterministic fallback coordinates) into normalized cursor coordinates. */
export function buildVirtualCursor(
  command: string,
  ts: number,
  bounds: { x: number; y: number; width: number; height: number } | null,
  windowBounds?: { x: number; y: number; width: number; height: number },
): StageVirtualCursor | undefined {
  if (bounds && windowBounds && windowBounds.width > 0 && windowBounds.height > 0) {
    const cx = bounds.x + bounds.width / 2;
    const cy = bounds.y + bounds.height / 2;
    const nx = clampUnit((cx - windowBounds.x) / windowBounds.width);
    const ny = clampUnit((cy - windowBounds.y) / windowBounds.height);
    return { x: nx, y: ny, action: command, ts };
  }
  if (isInteractiveCommand(command)) {
    const hash = Math.abs(Math.imul(ts ^ command.length, 2654435761)) >>> 0;
    const x = 0.22 + (hash % 560) / 1000;
    const y = 0.24 + ((hash >>> 10) % 520) / 1000;
    return { x, y, action: command, ts };
  }
  return undefined;
}

function isInteractiveCommand(command: string): boolean {
  return (
    command === "click" ||
    command === "double-click" ||
    command === "triple-click" ||
    command === "right-click" ||
    command === "type" ||
    command === "set-value" ||
    command === "select" ||
    command === "toggle" ||
    command === "check" ||
    command === "uncheck" ||
    command === "hover" ||
    command === "drag" ||
    command === "mouse-click" ||
    command === "scroll"
  );
}

function clampUnit(value: number): number {
  return Math.min(0.95, Math.max(0.05, value));
}

export function pushAction(list: StageActionEntry[], entry: StageActionEntry): StageActionEntry[] {
  return [...list, entry].slice(-MAX_RECENT_ACTIONS);
}

export function updateOrPushAction(list: StageActionEntry[], entry: StageActionEntry): StageActionEntry[] {
  const next = [...list];
  const last = next.at(-1);
  if (last && last.command === entry.command && last.ok === undefined) {
    next[next.length - 1] = { ...last, ...entry };
    return next;
  }
  return [...next, entry].slice(-MAX_RECENT_ACTIONS);
}
