import { encodeSegment, withQuery, workspacePath, type QueryParamValue } from "../api";
import {
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  type BotDotTone,
  type BotState,
  type BotWakeupStatus,
} from "./types";

/** Pure Bot display, desktop-session, URL, and request-path helpers. */

const textEncoder = typeof TextEncoder !== "undefined" ? new TextEncoder() : null;

/** Reports whether a stage session name targets the local virtual desktop or a remote pool instance. */
export function isVirtualDesktopStageSession(sessionName?: string | null): boolean {
  const s = (sessionName ?? "").trim();
  return s === VIRTUAL_DESKTOP_STAGE_SESSION || s.startsWith("vdesktop-");
}

/** Reports whether a stage session name targets the machine's host OS desktop. */
export function isHostDesktopStageSession(sessionName?: string | null): boolean {
  return (sessionName ?? "").trim() === HOST_DESKTOP_STAGE_SESSION;
}

/** Reports whether a machine exposes a host OS desktop surface alongside browser and virtual surfaces. */
export function supportsHostDesktopSurface(
  machine?: { kind?: string; os?: string; owner_user_id?: string } | null,
  options?: {
    isOfficial?: boolean;
    isOtherUsersDesktop?: boolean;
    hasLocalDesktopSession?: boolean;
  },
): boolean {
  if (options?.isOfficial || options?.isOtherUsersDesktop) return false;
  if (options?.hasLocalDesktopSession) return true;
  if (!machine) return false;
  if (machine.kind === "desktop") return true;
  const os = (machine.os ?? "").toLowerCase();
  return os === "darwin" || os === "windows";
}

/** Computes the exact UTF-8 byte length matching the server's memory byte budget. */
export function utf8ByteLength(text: string): number {
  if (textEncoder) return textEncoder.encode(text).length;
  return unescape(encodeURIComponent(text)).length;
}

/** Formats a byte count compactly for the memory capacity bar. */
export function formatBytesCompact(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  const kb = bytes / 1024;
  return `${kb >= 10 || Number.isInteger(kb) ? Math.round(kb) : kb.toFixed(1)} KB`;
}

/** Maps a derived Bot state to its semantic status-dot tone. */
export function botStateTone(state: BotState): BotDotTone {
  switch (state) {
    case "working":
    case "queued":
      return "run";
    case "needs_you":
    case "budget_reached":
      return "warn";
    case "paused":
      return "idle";
    case "sleeping":
      return "ok";
    case "offline":
    case "disabled":
    default:
      return "off";
  }
}

/** Reports whether a wakeup ended by skipping autonomous execution. */
export function isSkippedWakeup(status: BotWakeupStatus): boolean {
  return (
    status === "skipped_quiet_hours" ||
    status === "skipped_budget" ||
    status === "skipped_done" ||
    status === "skipped_unchanged" ||
    status === "skipped_filtered"
  );
}

/** Formats a watcher interval in minutes compactly (e.g. 15m, 1h, 24h). */
export function formatWatcherInterval(minutes: number): string {
  if (minutes >= 60 && minutes % 60 === 0) return `${minutes / 60}h`;
  return `${minutes}m`;
}

/** Safely returns true only for http/https URLs suitable for opening in a new tab. */
export function isSafeHttpUrl(raw: string | undefined): boolean {
  if (!raw) return false;
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

/** Formats a URL down to a compact host + short path for inline chips and address pills. */
export function compactUrlLabel(raw: string | undefined): string {
  const trimmed = (raw ?? "").trim();
  if (!trimmed) return "";
  try {
    const parsed = new URL(trimmed);
    const host = parsed.hostname.replace(/^www\./i, "");
    const path = parsed.pathname && parsed.pathname !== "/" ? parsed.pathname : "";
    const combined = host + path;
    return combined.length > 48 ? `${combined.slice(0, 47)}…` : combined;
  } catch {
    return trimmed.replace(/^https?:\/\//i, "").slice(0, 48);
  }
}

/** Sends `If-Match` only when the resource already has a persisted version (>= 1). */
export function ifMatchOf(version?: number): number | undefined {
  return typeof version === "number" && Number.isInteger(version) && version >= 1 ? version : undefined;
}

/** Builds a Bot API path scoped to one workspace agent. */
export function botPath(
  workspaceId: string,
  agentId: string,
  suffix = "",
  query?: Record<string, QueryParamValue>,
): string {
  return workspacePath(workspaceId, withQuery(`/agents/${encodeSegment(agentId)}/bot${suffix}`, query));
}
