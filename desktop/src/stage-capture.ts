import { execFile } from "node:child_process";
import fs from "node:fs";
import { promisify } from "node:util";

import type { DesktopPermissionState } from "./permissions";
import type { DesktopMetadataHint, DesktopStageSession } from "./stage-watcher";

const execFileAsync = promisify(execFile);

/**
 * Cross-platform window capture matching and fallback planning for mirroring native desktop apps
 * inside the floating live stage on macOS (ScreenCaptureKit), Windows (WGC), and Linux (X11/Wayland).
 */

export type LinuxDisplayServer = "wayland" | "x11" | "unknown";

export interface CaptureSourceCandidate {
  id: string;
  name: string;
}

export type DesktopCapturePlan =
  | { mode: "live"; sourceId: string; sourceName: string }
  | { mode: "permission_required"; permissionId: "screen_recording" }
  | { mode: "wayland_picker" }
  | { mode: "fallback_stage" };

export interface ResolveCapturePlanInput {
  platform: NodeJS.Platform;
  env?: NodeJS.ProcessEnv;
  screenRecordingState?: DesktopPermissionState;
  matchedSource: CaptureSourceCandidate | null;
}

const STAGE_WINDOW_TITLE_TOKEN = "podgents live stage";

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
      !excludeSourceIds.has(source.id) &&
      !source.name.toLowerCase().includes(STAGE_WINDOW_TITLE_TOKEN),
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

/** Computes the capture strategy for the current platform and OS permission state. */
export function resolveDesktopCapturePlan(input: ResolveCapturePlanInput): DesktopCapturePlan {
  if (input.platform === "darwin") {
    if (input.screenRecordingState === "denied" || input.screenRecordingState === "prompt") {
      return { mode: "permission_required", permissionId: "screen_recording" };
    }
    if (input.matchedSource) {
      return {
        mode: "live",
        sourceId: input.matchedSource.id,
        sourceName: input.matchedSource.name,
      };
    }
    return { mode: "fallback_stage" };
  }

  if (input.platform === "win32") {
    if (input.matchedSource) {
      return {
        mode: "live",
        sourceId: input.matchedSource.id,
        sourceName: input.matchedSource.name,
      };
    }
    return { mode: "fallback_stage" };
  }

  if (input.platform === "linux") {
    const displayServer = detectLinuxDisplayServer(input.env);
    if (displayServer === "wayland") {
      return { mode: "wayland_picker" };
    }
    if (input.matchedSource) {
      return {
        mode: "live",
        sourceId: input.matchedSource.id,
        sourceName: input.matchedSource.name,
      };
    }
    return { mode: "fallback_stage" };
  }

  return { mode: "fallback_stage" };
}

/**
 * Queries the bundled agent-desktop CLI for the latest observed snapshot target window when trace
 * events redact window titles or omit geometry.
 */
export async function probeAgentDesktopTargetMeta(options: {
  binary: string;
  home: string;
  sessionId: string;
  timeoutMs?: number;
}): Promise<DesktopMetadataHint | null> {
  if (!fs.existsSync(options.binary)) return null;
  try {
    const { stdout } = await execFileAsync(
      options.binary,
      ["--session", options.sessionId, "status"],
      {
        env: { ...process.env, AGENT_DESKTOP_HOME: options.home },
        timeout: options.timeoutMs ?? 2_500,
        maxBuffer: 512 * 1024,
      },
    );
    const parsed = JSON.parse(stdout) as {
      ok?: boolean;
      data?: {
        latest_snapshot?: {
          app?: unknown;
          window?: { id?: unknown; title?: unknown; bounds?: unknown };
          window_id?: unknown;
          window_title?: unknown;
        };
      };
    };
    if (!parsed.ok || !parsed.data?.latest_snapshot) return null;
    const snap = parsed.data.latest_snapshot;
    const appName = typeof snap.app === "string" && snap.app.trim() ? snap.app.trim() : undefined;
    const windowId =
      typeof snap.window?.id === "string" && snap.window.id.trim()
        ? snap.window.id.trim()
        : typeof snap.window_id === "string" && snap.window_id.trim()
          ? snap.window_id.trim()
          : undefined;
    const windowTitle =
      typeof snap.window?.title === "string" && snap.window.title.trim()
        ? snap.window.title.trim()
        : typeof snap.window_title === "string" && snap.window_title.trim()
          ? snap.window_title.trim()
          : undefined;
    const rawBounds = snap.window?.bounds as Record<string, unknown> | undefined;
    const windowBounds =
      rawBounds &&
      typeof rawBounds.x === "number" &&
      typeof rawBounds.y === "number" &&
      typeof rawBounds.width === "number" &&
      typeof rawBounds.height === "number"
        ? { x: rawBounds.x, y: rawBounds.y, width: rawBounds.width, height: rawBounds.height }
        : undefined;
    if (!appName && !windowId && !windowTitle) return null;
    return {
      ...(appName ? { appName } : {}),
      ...(windowId ? { windowId } : {}),
      ...(windowTitle ? { windowTitle } : {}),
      ...(windowBounds ? { windowBounds } : {}),
    };
  } catch {
    return null;
  }
}

/** Brings the real native app window forward when the user explicitly requests takeover. */
export async function focusDesktopTargetWindow(options: {
  binary: string;
  home: string;
  sessionId?: string | null;
  windowId?: string;
  appName?: string;
}): Promise<boolean> {
  if (!fs.existsSync(options.binary)) return false;
  const args: string[] = ["--headed"];
  if (options.sessionId) args.push("--session", options.sessionId);
  args.push("focus-window");
  if (options.windowId) {
    args.push("--window-id", options.windowId);
  } else if (options.appName && options.appName !== "Desktop") {
    args.push("--app", options.appName);
  } else {
    return false;
  }
  try {
    await execFileAsync(options.binary, args, {
      env: { ...process.env, AGENT_DESKTOP_HOME: options.home },
      timeout: 5_000,
      maxBuffer: 256 * 1024,
    });
    return true;
  } catch {
    return false;
  }
}

function normalizeLabel(value: string | undefined): string {
  return (value ?? "").trim().toLowerCase();
}
