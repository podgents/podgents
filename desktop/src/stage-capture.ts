import { execFile } from "node:child_process";
import fs from "node:fs";
import { promisify } from "node:util";

import type { DesktopPermissionState } from "./permissions";
import { readSnapshotRefmapMeta, type DesktopMetadataHint, type DesktopStageSession } from "./stage-watcher";

const execFileAsync = promisify(execFile);

/**
 * Cross-platform window capture matching, display fallback planning, and focus management for
 * mirroring native desktop apps inside the floating live stage on macOS (ScreenCaptureKit),
 * Windows (WGC), and Linux (X11/Wayland).
 */

export type LinuxDisplayServer = "wayland" | "x11" | "unknown";
export type CaptureSourceScope = "window" | "screen";

export interface CaptureSourceCandidate {
  id: string;
  name: string;
}

export interface DesktopWindowInfo {
  id: string;
  appName: string;
  title: string;
  pid?: number;
  isFocused: boolean;
  visible: boolean;
  accessible: boolean;
  bounds?: { x: number; y: number; width: number; height: number };
}

export interface DesktopWindowTarget {
  appName: string;
  windowId?: string;
  windowTitle?: string;
  pid?: number;
}

export type DesktopCapturePlan =
  | { mode: "live"; sourceId: string; sourceName: string; scope?: CaptureSourceScope }
  | { mode: "permission_required"; permissionId: "screen_recording" }
  | { mode: "wayland_picker" }
  | { mode: "fallback_stage" };

export interface ResolveCapturePlanInput {
  platform: NodeJS.Platform;
  env?: NodeJS.ProcessEnv;
  screenRecordingState?: DesktopPermissionState;
  matchedSource: CaptureSourceCandidate | null;
  sourceScope?: CaptureSourceScope;
}

const INTERNAL_OVERLAY_TITLE_TOKENS = [
  "podgents live stage",
  "podgents foreground shield",
];

/** Reports whether a window title belongs to an internal PodGents floating overlay window. */
export function isInternalOverlayTitle(title: string | undefined): boolean {
  if (!title) return false;
  const normalized = title.toLowerCase();
  return INTERNAL_OVERLAY_TITLE_TOKENS.some((token) => normalized.includes(token));
}

/** Detects whether a Linux desktop session uses Wayland or X11. */
export function detectLinuxDisplayServer(env: NodeJS.ProcessEnv = process.env): LinuxDisplayServer {
  if (env.WAYLAND_DISPLAY && env.WAYLAND_DISPLAY.trim() !== "") return "wayland";
  if ((env.XDG_SESSION_TYPE || "").trim().toLowerCase() === "wayland") return "wayland";
  if (env.DISPLAY && env.DISPLAY.trim() !== "") return "x11";
  if ((env.XDG_SESSION_TYPE || "").trim().toLowerCase() === "x11") return "x11";
  return "unknown";
}

/**
 * Extracts the OS-native numeric window handle shared by agent-desktop (`w-4521`) and Electron
 * desktopCapturer (`window:4521:0`), supporting decimal and hexadecimal identifiers.
 */
export function extractNumericWindowId(raw: string | undefined): string | null {
  if (!raw) return null;
  const trimmed = raw.trim();
  const adMatch = /^w-(?:0x)?([0-9a-f]+)$/i.exec(trimmed);
  if (adMatch?.[1]) {
    const parsed = trimmed.toLowerCase().startsWith("w-0x")
      ? Number.parseInt(adMatch[1], 16)
      : Number.parseInt(adMatch[1], 10);
    return Number.isFinite(parsed) && parsed > 0 ? String(parsed) : null;
  }
  const electronMatch = /^window:(\d+):/i.exec(trimmed);
  if (electronMatch?.[1]) {
    const parsed = Number.parseInt(electronMatch[1], 10);
    return Number.isFinite(parsed) && parsed > 0 ? String(parsed) : null;
  }
  return null;
}

/** Matches an agent-desktop target session against Electron desktopCapturer window sources. */
export function matchDesktopCaptureSource(
  session: Pick<DesktopStageSession, "appName" | "windowId" | "windowTitle">,
  sources: CaptureSourceCandidate[],
  excludeSourceIds: ReadonlySet<string> = new Set(),
): CaptureSourceCandidate | null {
  const candidates = sources.filter(
    (source) =>
      !source.id.toLowerCase().startsWith("screen:") &&
      !excludeSourceIds.has(source.id) &&
      !isInternalOverlayTitle(source.name),
  );
  if (candidates.length === 0) return null;

  const targetNumericId = extractNumericWindowId(session.windowId);
  if (targetNumericId) {
    const exactHandle = candidates.find((source) => extractNumericWindowId(source.id) === targetNumericId);
    if (exactHandle) return exactHandle;
  }

  const normalizedTitle = normalizeLabel(session.windowTitle);
  if (normalizedTitle) {
    const exactTitle = candidates.find((source) => normalizeLabel(source.name) === normalizedTitle);
    if (exactTitle) return exactTitle;
    const partialTitle = candidates
      .filter((source) => {
        const name = normalizeLabel(source.name);
        return name.includes(normalizedTitle) || normalizedTitle.includes(name);
      })
      .sort((a, b) => a.name.length - b.name.length)[0];
    if (partialTitle) return partialTitle;
  }

  const normalizedApp = normalizeLabel(session.appName);
  if (normalizedApp && normalizedApp !== "desktop") {
    const appMatch = candidates
      .filter((source) => normalizeLabel(source.name).includes(normalizedApp))
      .sort((a, b) => a.name.length - b.name.length)[0];
    if (appMatch) return appMatch;
  }

  return null;
}

/** Picks a display capture source when no individual application window matches yet. */
export function matchDesktopScreenSource(
  sources: CaptureSourceCandidate[],
  excludeSourceIds: ReadonlySet<string> = new Set(),
): CaptureSourceCandidate | null {
  return (
    sources.find(
      (source) => source.id.toLowerCase().startsWith("screen:") && !excludeSourceIds.has(source.id),
    ) ?? null
  );
}

/** Computes the capture strategy for the current platform and OS permission state. */
export function resolveDesktopCapturePlan(input: ResolveCapturePlanInput): DesktopCapturePlan {
  const livePlan = (source: CaptureSourceCandidate): DesktopCapturePlan => ({
    mode: "live",
    sourceId: source.id,
    sourceName: source.name,
    ...(input.sourceScope ? { scope: input.sourceScope } : {}),
  });

  if (input.platform === "darwin") {
    if (input.screenRecordingState === "denied" || input.screenRecordingState === "prompt") {
      return { mode: "permission_required", permissionId: "screen_recording" };
    }
    if (input.matchedSource) return livePlan(input.matchedSource);
    return { mode: "fallback_stage" };
  }

  if (input.platform === "win32") {
    if (input.matchedSource) return livePlan(input.matchedSource);
    return { mode: "fallback_stage" };
  }

  if (input.platform === "linux") {
    const displayServer = detectLinuxDisplayServer(input.env);
    if (displayServer === "wayland") {
      return { mode: "wayland_picker" };
    }
    if (input.matchedSource) return livePlan(input.matchedSource);
    return { mode: "fallback_stage" };
  }

  return { mode: "fallback_stage" };
}

/** Parses `agent-desktop list-windows` JSON output across array and wrapped envelope shapes. */
export function parseAgentDesktopWindows(stdout: string): DesktopWindowInfo[] {
  let parsed: { ok?: unknown; data?: unknown };
  try {
    parsed = JSON.parse(stdout) as { ok?: unknown; data?: unknown };
  } catch {
    return [];
  }
  if (!parsed || parsed.ok === false || !parsed.data) return [];
  const list = Array.isArray(parsed.data)
    ? parsed.data
    : typeof parsed.data === "object" && Array.isArray((parsed.data as { windows?: unknown }).windows)
      ? (parsed.data as { windows: unknown[] }).windows
      : [];

  const result: DesktopWindowInfo[] = [];
  for (const item of list) {
    if (!item || typeof item !== "object" || Array.isArray(item)) continue;
    const raw = item as Record<string, unknown>;
    const id = typeof raw.id === "string" ? raw.id.trim() : "";
    const appName = typeof raw.app_name === "string" ? raw.app_name.trim() : "";
    const title = typeof raw.title === "string" ? raw.title.trim() : "";
    if (!id && !appName && !title) continue;
    const pid = typeof raw.pid === "number" && Number.isInteger(raw.pid) && raw.pid > 0 ? raw.pid : undefined;
    const rawBounds = raw.bounds as Record<string, unknown> | undefined;
    const bounds =
      rawBounds &&
      typeof rawBounds.x === "number" &&
      typeof rawBounds.y === "number" &&
      typeof rawBounds.width === "number" &&
      typeof rawBounds.height === "number" &&
      [rawBounds.x, rawBounds.y, rawBounds.width, rawBounds.height].every(Number.isFinite) &&
      rawBounds.width > 0 &&
      rawBounds.height > 0
        ? { x: rawBounds.x, y: rawBounds.y, width: rawBounds.width, height: rawBounds.height }
        : undefined;
    result.push({
      id,
      appName,
      title,
      ...(pid ? { pid } : {}),
      isFocused: raw.is_focused === true,
      visible: raw.visible !== false,
      accessible: raw.accessible !== false,
      ...(bounds ? { bounds } : {}),
    });
  }
  return result;
}

/** Selects the closest visible application window matching a target hint, skipping the stage window. */
export function selectBestDesktopWindow(
  windows: DesktopWindowInfo[],
  hint?: DesktopMetadataHint | null,
): DesktopWindowInfo | null {
  const candidates = windows.filter(
    (win) =>
      win.visible &&
      !isInternalOverlayTitle(win.title) &&
      (!win.bounds || (win.bounds.width >= 32 && win.bounds.height >= 32)),
  );
  if (candidates.length === 0) return null;

  const targetNumericId = extractNumericWindowId(hint?.windowId);
  if (targetNumericId) {
    const byHandle = candidates.find((win) => extractNumericWindowId(win.id) === targetNumericId);
    if (byHandle) return byHandle;
  }

  const normalizedApp = normalizeLabel(hint?.appName);
  const normalizedTitle = normalizeLabel(hint?.windowTitle);
  const targetPid = hint?.pid;

  const areaOf = (win: DesktopWindowInfo): number =>
    win.bounds ? win.bounds.width * win.bounds.height : 0;
  const rankPool = (pool: DesktopWindowInfo[]): DesktopWindowInfo | null => {
    if (pool.length === 0) return null;
    return [...pool].sort((a, b) => {
      if (a.isFocused !== b.isFocused) return a.isFocused ? -1 : 1;
      if (Boolean(a.title) !== Boolean(b.title)) return a.title ? -1 : 1;
      if (a.accessible !== b.accessible) return a.accessible ? -1 : 1;
      return areaOf(b) - areaOf(a);
    })[0] ?? null;
  };

  const appPool =
    normalizedApp && normalizedApp !== "desktop"
      ? candidates.filter((win) => normalizeLabel(win.appName) === normalizedApp)
      : targetPid
        ? candidates.filter((win) => win.pid === targetPid)
        : [];
  const fuzzyAppPool =
    appPool.length > 0 || !normalizedApp || normalizedApp === "desktop"
      ? appPool
      : candidates.filter((win) => {
          const name = normalizeLabel(win.appName);
          return name.includes(normalizedApp) || normalizedApp.includes(name);
        });

  if (normalizedTitle) {
    const scope = fuzzyAppPool.length > 0 ? fuzzyAppPool : candidates;
    const exactTitle = scope.filter((win) => normalizeLabel(win.title) === normalizedTitle);
    if (exactTitle.length > 0) return rankPool(exactTitle);
    const partialTitle = scope.filter((win) => {
      const title = normalizeLabel(win.title);
      return Boolean(title) && (title.includes(normalizedTitle) || normalizedTitle.includes(title));
    });
    if (partialTitle.length > 0) return rankPool(partialTitle);
  }

  if (fuzzyAppPool.length > 0) return rankPool(fuzzyAppPool);
  return null;
}

/**
 * Lists visible OS windows through the bundled agent-desktop CLI without attaching to the active
 * agent session so internal probes never write entries into the watched automation trace.
 */
export async function listAgentDesktopWindows(options: {
  binary: string;
  home: string;
  appName?: string;
  timeoutMs?: number;
}): Promise<DesktopWindowInfo[]> {
  if (!fs.existsSync(options.binary)) return [];
  const args = ["list-windows"];
  if (options.appName && normalizeLabel(options.appName) !== "desktop") {
    args.push("--app", options.appName.trim());
  }
  const env: NodeJS.ProcessEnv = { ...process.env, AGENT_DESKTOP_HOME: options.home };
  delete env.AGENT_DESKTOP_SESSION;
  try {
    const { stdout } = await execFileAsync(options.binary, args, {
      env,
      timeout: options.timeoutMs ?? 2_500,
      maxBuffer: 2 * 1024 * 1024,
    });
    return parseAgentDesktopWindows(stdout);
  } catch {
    return [];
  }
}

/**
 * Resolves the active snapshot target window using the on-disk refmap and `list-windows` so the
 * floating live stage locks onto the exact OS window handle across agent-desktop 1.4+ traces.
 */
export async function probeAgentDesktopTargetMeta(options: {
  binary: string;
  home: string;
  sessionId: string;
  hint?: DesktopMetadataHint;
  timeoutMs?: number;
}): Promise<DesktopMetadataHint | null> {
  const refMeta = readSnapshotRefmapMeta(options.home, options.sessionId);
  const mergedHint: DesktopMetadataHint = {
    ...(refMeta ?? {}),
    ...(options.hint?.appName ? { appName: options.hint.appName } : {}),
    ...(options.hint?.windowId ? { windowId: options.hint.windowId } : {}),
    ...(options.hint?.windowTitle ? { windowTitle: options.hint.windowTitle } : {}),
    ...(options.hint?.pid ? { pid: options.hint.pid } : {}),
  };
  const hasApp = Boolean(mergedHint.appName && normalizeLabel(mergedHint.appName) !== "desktop");
  const hasTarget = hasApp || Boolean(mergedHint.windowId || mergedHint.windowTitle || mergedHint.pid);
  if (!hasTarget) return null;

  let windows = await listAgentDesktopWindows({
    binary: options.binary,
    home: options.home,
    ...(hasApp ? { appName: mergedHint.appName } : {}),
    timeoutMs: options.timeoutMs,
  });
  let matched = selectBestDesktopWindow(windows, mergedHint);
  if (!matched && hasApp && (mergedHint.windowId || mergedHint.windowTitle || mergedHint.pid)) {
    windows = await listAgentDesktopWindows({
      binary: options.binary,
      home: options.home,
      timeoutMs: options.timeoutMs,
    });
    matched = selectBestDesktopWindow(windows, mergedHint);
  }

  if (!matched) {
    return mergedHint.appName || mergedHint.windowTitle || mergedHint.windowId ? mergedHint : null;
  }
  return {
    ...(matched.appName || mergedHint.appName ? { appName: matched.appName || mergedHint.appName } : {}),
    ...(matched.id ? { windowId: matched.id } : {}),
    ...(matched.title || mergedHint.windowTitle ? { windowTitle: matched.title || mergedHint.windowTitle } : {}),
    ...(matched.pid || mergedHint.pid ? { pid: matched.pid || mergedHint.pid } : {}),
    ...(matched.bounds ? { windowBounds: matched.bounds } : {}),
  };
}

/** Captures the currently focused user window while excluding the floating live stage window. */
export async function captureFocusedDesktopWindow(options: {
  binary: string;
  home: string;
  excludeWindowIds?: ReadonlySet<string>;
  excludePids?: ReadonlySet<number>;
  timeoutMs?: number;
}): Promise<DesktopWindowTarget | null> {
  const windows = await listAgentDesktopWindows({
    binary: options.binary,
    home: options.home,
    timeoutMs: options.timeoutMs,
  });
  const excludedNumeric = new Set<string>();
  for (const raw of options.excludeWindowIds ?? []) {
    const id = extractNumericWindowId(raw) ?? raw.trim();
    if (id) excludedNumeric.add(id);
  }
  const focused = windows.find((win) => {
    if (!win.isFocused || !win.visible) return false;
    if (isInternalOverlayTitle(win.title)) return false;
    const numeric = extractNumericWindowId(win.id);
    if (numeric && excludedNumeric.has(numeric)) return false;
    if (win.pid && options.excludePids?.has(win.pid)) return false;
    return Boolean(win.appName || win.id);
  });
  if (!focused) return null;
  return {
    appName: focused.appName || focused.title || "App",
    ...(focused.id ? { windowId: focused.id } : {}),
    ...(focused.title ? { windowTitle: focused.title } : {}),
    ...(focused.pid ? { pid: focused.pid } : {}),
  };
}

/**
 * Brings a native app window forward without polluting the agent trace session.
 * Retries by application name when an exact window handle no longer exists.
 */
export async function focusDesktopTargetWindow(options: {
  binary: string;
  home: string;
  sessionId?: string | null;
  windowId?: string;
  appName?: string;
  windowTitle?: string;
  timeoutMs?: number;
}): Promise<boolean> {
  if (!fs.existsSync(options.binary)) return false;
  const runFocus = async (targetArgs: string[]): Promise<boolean> => {
    const args: string[] = ["--headed"];
    if (options.sessionId) args.push("--session", options.sessionId);
    args.push("focus-window", ...targetArgs);
    const env: NodeJS.ProcessEnv = { ...process.env, AGENT_DESKTOP_HOME: options.home };
    if (!options.sessionId) delete env.AGENT_DESKTOP_SESSION;
    try {
      const { stdout } = await execFileAsync(options.binary, args, {
        env,
        timeout: options.timeoutMs ?? 5_000,
        maxBuffer: 256 * 1024,
      });
      if (stdout.trim()) {
        const parsed = JSON.parse(stdout) as { ok?: unknown };
        if (parsed.ok === false) return false;
      }
      return true;
    } catch {
      return false;
    }
  };

  const hasApp = Boolean(options.appName && normalizeLabel(options.appName) !== "desktop");
  if (options.windowId) {
    if (await runFocus(["--window-id", options.windowId])) return true;
    if (hasApp) return runFocus(["--app", options.appName!.trim()]);
    return false;
  }
  if (hasApp) {
    if (options.windowTitle) {
      if (await runFocus(["--app", options.appName!.trim(), "--title", options.windowTitle.trim()])) {
        return true;
      }
    }
    return runFocus(["--app", options.appName!.trim()]);
  }
  if (options.windowTitle) {
    return runFocus(["--title", options.windowTitle.trim()]);
  }
  return false;
}

function normalizeLabel(value: string | undefined): string {
  return (value ?? "").trim().toLowerCase();
}
