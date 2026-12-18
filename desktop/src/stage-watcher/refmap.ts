import fs from "node:fs";
import path from "node:path";

import { nonRedactedString, readJson, readTrimmed } from "./fs-utils";
import type { DesktopMetadataHint } from "./types";

const MAX_REFMAP_BYTES = 4 * 1024 * 1024;
const MAX_REFMAP_CACHE_ENTRIES = 16;
const SNAPSHOT_ID_PATTERN = /^[a-zA-Z0-9._-]+$/;
const NON_WINDOW_SURFACES = new Set(["dock", "menubar", "menu-bar-extras"]);

const refmapMetaCache = new Map<string, { mtimeMs: number; size: number; meta: DesktopMetadataHint | null }>();

/**
 * Reads target app, window title, and PID from an agent-desktop session snapshot refmap on disk.
 * Falls back to `latest_snapshot_id` when no explicit snapshot identifier is supplied.
 */
export function readSnapshotRefmapMeta(
  agentDesktopHome: string,
  sessionId: string,
  snapshotId?: string,
): DesktopMetadataHint | null {
  if (!agentDesktopHome || !sessionId || !SNAPSHOT_ID_PATTERN.test(sessionId)) return null;
  const sessionDir = path.join(agentDesktopHome, "sessions", sessionId);
  const resolvedId = snapshotId?.trim() || readTrimmed(path.join(sessionDir, "latest_snapshot_id"));
  if (!resolvedId || !SNAPSHOT_ID_PATTERN.test(resolvedId)) return null;

  const refmapPath = path.join(sessionDir, "snapshots", resolvedId, "refmap.json");
  let stat: fs.Stats;
  try {
    stat = fs.statSync(refmapPath);
  } catch {
    return null;
  }
  if (!stat.isFile() || stat.size <= 0 || stat.size > MAX_REFMAP_BYTES) return null;

  const cached = refmapMetaCache.get(refmapPath);
  if (cached && cached.mtimeMs === stat.mtimeMs && cached.size === stat.size) {
    return cached.meta;
  }

  const parsed = readJson(refmapPath);
  const inner = parsed?.inner;
  if (!inner || typeof inner !== "object" || Array.isArray(inner)) {
    cacheRefmapMeta(refmapPath, stat.mtimeMs, stat.size, null);
    return null;
  }

  let appName: string | undefined;
  let windowTitle: string | undefined;
  let pid: number | undefined;
  let fallbackApp: string | undefined;
  let fallbackPid: number | undefined;
  for (const rawEntry of Object.values(inner as Record<string, unknown>)) {
    if (!rawEntry || typeof rawEntry !== "object" || Array.isArray(rawEntry)) continue;
    const entry = rawEntry as Record<string, unknown>;
    const surface = nonRedactedString(entry.source_surface)?.toLowerCase() ?? "";
    const entryApp = nonRedactedString(entry.source_app);
    const entryTitle = nonRedactedString(entry.source_window_title);
    const entryPid =
      typeof entry.pid === "number" && Number.isInteger(entry.pid) && entry.pid > 0 ? entry.pid : undefined;

    if (!NON_WINDOW_SURFACES.has(surface)) {
      const promoteTitled = Boolean(entryTitle && !windowTitle);
      if (entryApp && (!appName || promoteTitled)) appName = entryApp;
      if (promoteTitled) windowTitle = entryTitle;
      if (entryPid && (!pid || promoteTitled)) pid = entryPid;
      if (appName && windowTitle && pid) break;
    } else if (!fallbackApp && entryApp) {
      fallbackApp = entryApp;
      if (entryPid) fallbackPid = entryPid;
    }
  }

  const finalApp = appName ?? fallbackApp;
  const finalPid = pid ?? (appName ? undefined : fallbackPid);
  const result: DesktopMetadataHint | null =
    !finalApp && !windowTitle && !finalPid
      ? null
      : {
          ...(finalApp ? { appName: finalApp } : {}),
          ...(windowTitle ? { windowTitle } : {}),
          ...(finalPid ? { pid: finalPid } : {}),
        };
  cacheRefmapMeta(refmapPath, stat.mtimeMs, stat.size, result);
  return result;
}

function cacheRefmapMeta(
  refmapPath: string,
  mtimeMs: number,
  size: number,
  meta: DesktopMetadataHint | null,
): void {
  if (refmapMetaCache.size >= MAX_REFMAP_CACHE_ENTRIES && !refmapMetaCache.has(refmapPath)) {
    const oldest = refmapMetaCache.keys().next().value;
    if (oldest) refmapMetaCache.delete(oldest);
  }
  refmapMetaCache.set(refmapPath, { mtimeMs, size, meta });
}
