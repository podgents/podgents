import { extractNumericWindowId, type DesktopWindowTarget } from "../stage-capture";
import type { ForegroundAcquireInput } from "./types";

export function bounded(value: string | undefined, max: number): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed ? trimmed.slice(0, max) : undefined;
}

export function pushBoundedUnique(list: string[], value: string, max: number): void {
  const existing = list.indexOf(value);
  if (existing >= 0) {
    list.splice(existing, 1);
  }
  list.push(value);
  while (list.length > max) {
    list.shift();
  }
}

export function clampMs(value: number | undefined, fallback: number, min: number, max: number): number {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) return fallback;
  return Math.round(Math.min(max, Math.max(min, value)));
}

export function normalizeLabel(value: string | undefined): string {
  return (value ?? "").trim().toLowerCase();
}

export function isGenericDesktop(value: string | undefined): boolean {
  const normalized = normalizeLabel(value);
  return !normalized || normalized === "desktop";
}

export function sameOrMissingApp(requested: string | undefined, fallback: string | undefined): boolean {
  if (isGenericDesktop(requested)) return true;
  if (isGenericDesktop(fallback)) return false;
  return normalizeLabel(requested) === normalizeLabel(fallback);
}

/** Normalizes an incoming acquire target against the optional fallback window metadata. */
export function normalizeForegroundTarget(
  input: ForegroundAcquireInput,
  fallback: DesktopWindowTarget | null,
): DesktopWindowTarget {
  const app = bounded(input.app, 120);
  const windowId = bounded(input.windowId, 64);
  const windowTitle = bounded(input.windowTitle, 200);
  const appName =
    app && !isGenericDesktop(app)
      ? app
      : fallback?.appName && !isGenericDesktop(fallback.appName)
        ? fallback.appName
        : app || "Desktop";
  const resolvedWindowId = windowId || (sameOrMissingApp(app, fallback?.appName) ? fallback?.windowId : undefined);
  const resolvedTitle = windowTitle || (sameOrMissingApp(app, fallback?.appName) ? fallback?.windowTitle : undefined);
  return {
    appName,
    ...(resolvedWindowId ? { windowId: resolvedWindowId } : {}),
    ...(resolvedTitle ? { windowTitle: resolvedTitle } : {}),
  };
}

export function isSameTargetApp(a: DesktopWindowTarget, b: DesktopWindowTarget): boolean {
  const idA = extractNumericWindowId(a.windowId);
  const idB = extractNumericWindowId(b.windowId);
  if (idA && idB) return idA === idB;
  if (a.windowId && b.windowId && normalizeLabel(a.windowId) !== normalizeLabel(b.windowId)) {
    return false;
  }
  if (isGenericDesktop(b.appName)) {
    if (b.windowId && !a.windowId) return false;
    if (b.windowTitle && a.windowTitle && normalizeLabel(b.windowTitle) !== normalizeLabel(a.windowTitle)) {
      return false;
    }
    return true;
  }
  return normalizeLabel(a.appName) === normalizeLabel(b.appName);
}

export function isSameWindow(a: DesktopWindowTarget, b: DesktopWindowTarget): boolean {
  const idA = extractNumericWindowId(a.windowId);
  const idB = extractNumericWindowId(b.windowId);
  if (idA && idB) return idA === idB;
  if (isGenericDesktop(a.appName) || isGenericDesktop(b.appName)) return false;
  if (normalizeLabel(a.appName) !== normalizeLabel(b.appName)) return false;
  if (a.windowTitle && b.windowTitle) {
    return normalizeLabel(a.windowTitle) === normalizeLabel(b.windowTitle);
  }
  return true;
}

/** Validates whether an active lease target satisfies an incoming check request's window/app constraints. */
export function matchesCheckedTarget(
  currentTarget: DesktopWindowTarget,
  requested: { app?: string; windowId?: string; windowTitle?: string },
): boolean {
  const { app, windowId, windowTitle } = requested;
  if (windowId) {
    if (currentTarget.windowId) {
      const reqNum = extractNumericWindowId(windowId);
      const curNum = extractNumericWindowId(currentTarget.windowId);
      const sameWindow =
        reqNum && curNum ? reqNum === curNum : normalizeLabel(windowId) === normalizeLabel(currentTarget.windowId);
      if (!sameWindow) return false;
    } else if (isGenericDesktop(currentTarget.appName)) {
      return false;
    }
  }
  if (app && !isGenericDesktop(app)) {
    if (isGenericDesktop(currentTarget.appName) || normalizeLabel(app) !== normalizeLabel(currentTarget.appName)) {
      return false;
    }
  } else if ((!app || isGenericDesktop(app)) && windowTitle && currentTarget.windowTitle) {
    if (normalizeLabel(windowTitle) !== normalizeLabel(currentTarget.windowTitle)) {
      return false;
    }
  }
  return true;
}
