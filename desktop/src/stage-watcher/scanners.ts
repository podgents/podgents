import fs from "node:fs";
import path from "node:path";

import { formatBrowserTitle, nonEmptyString, readJson, readTrimmed, statMtime } from "./fs-utils";
import {
  matchBrowserRunRecord,
  matchVirtualDesktopRunRecord,
  singleActiveProvenance,
  toProvenance,
} from "./provenance";
import type {
  BrowserStageSession,
  StageRunRecord,
  StageSessionProvenance,
  VirtualDesktopStageSession,
} from "./types";

export interface SessionScanContext {
  browserRunDir: string;
  virtualDesktopStatePath: string | null;
  stageRunsDir: string | null;
  desktopActiveTtlMs: number;
  isPidAlive: (pid: number) => boolean;
  now: () => number;
}

/** Scans agent-browser run directory for active browser stream sessions. */
export function scanBrowserSessions(
  ctx: SessionScanContext,
  runMetas: () => StageRunRecord[],
): BrowserStageSession[] {
  if (!fs.existsSync(ctx.browserRunDir)) return [];
  let entries: string[];
  try {
    entries = fs.readdirSync(ctx.browserRunDir);
  } catch {
    return [];
  }

  const sessions: BrowserStageSession[] = [];
  for (const file of entries) {
    if (!file.endsWith(".stream")) continue;
    const sessionName = file.slice(0, -".stream".length);
    if (!sessionName) continue;

    const streamPath = path.join(ctx.browserRunDir, file);
    const portText = readTrimmed(streamPath);
    const streamPort = Number(portText);
    if (!Number.isInteger(streamPort) || streamPort < 1 || streamPort > 65535) continue;

    const pidPath = path.join(ctx.browserRunDir, `${sessionName}.pid`);
    let pid: number | undefined;
    if (fs.existsSync(pidPath)) {
      const parsedPid = Number(readTrimmed(pidPath));
      if (Number.isInteger(parsedPid) && parsedPid > 0) {
        if (!ctx.isPidAlive(parsedPid)) continue;
        pid = parsedPid;
      }
    }

    const targetPath = path.join(ctx.browserRunDir, `${sessionName}.target`);
    let url = "";
    let updatedAt = statMtime(streamPath);
    if (fs.existsSync(targetPath)) {
      updatedAt = Math.max(updatedAt, statMtime(targetPath));
      const target = readJson(targetPath);
      if (typeof target?.url === "string") url = target.url;
    }

    const enginePath = path.join(ctx.browserRunDir, `${sessionName}.engine`);
    const engine = fs.existsSync(enginePath) ? readTrimmed(enginePath) || undefined : undefined;

    const matched = matchBrowserRunRecord(sessionName, runMetas());
    const provenance = toProvenance(matched);
    const active = isBrowserSessionActive(ctx, matched, updatedAt);

    sessions.push({
      id: `browser:${sessionName}`,
      kind: "browser",
      sessionName,
      title: formatBrowserTitle(url, sessionName),
      url: url || "about:blank",
      streamPort,
      ...(engine ? { engine } : {}),
      ...(pid !== undefined ? { pid } : {}),
      ...provenance,
      updatedAt,
      active,
    });
  }
  return sessions;
}

/** Reads optional isolated Linux virtual desktop state when running. */
export function scanVirtualDesktopSession(
  ctx: SessionScanContext,
  runMetas: () => StageRunRecord[],
): VirtualDesktopStageSession | null {
  if (!ctx.virtualDesktopStatePath) return null;
  try {
    const raw = fs.readFileSync(ctx.virtualDesktopStatePath, "utf8");
    const parsed = JSON.parse(raw) as {
      enabled?: unknown;
      state?: unknown;
      backend?: unknown;
      resolution?: unknown;
      stream_port?: unknown;
      pid?: unknown;
      last_activity_at?: unknown;
      last_topic_id?: unknown;
      last_topic_title?: unknown;
      last_agent_id?: unknown;
      last_agent_name?: unknown;
      updated_at?: unknown;
    };
    if (parsed.enabled !== true || parsed.state !== "running") return null;
    const port = typeof parsed.stream_port === "number" ? parsed.stream_port : 0;
    if (!Number.isInteger(port) || port <= 0 || port > 65535) return null;
    if (typeof parsed.pid === "number" && parsed.pid > 0 && !ctx.isPidAlive(parsed.pid)) {
      return null;
    }
    const tsSource =
      typeof parsed.last_activity_at === "string"
        ? parsed.last_activity_at
        : typeof parsed.updated_at === "string"
          ? parsed.updated_at
          : "";
    const parsedTs = tsSource ? Date.parse(tsSource) : NaN;
    const updatedAt = Number.isFinite(parsedTs) ? parsedTs : statMtime(ctx.virtualDesktopStatePath);
    const stateProvenance: StageSessionProvenance = {
      ...(nonEmptyString(parsed.last_topic_id) ? { topicId: nonEmptyString(parsed.last_topic_id) } : {}),
      ...(nonEmptyString(parsed.last_topic_title) ? { topicTitle: nonEmptyString(parsed.last_topic_title) } : {}),
      ...(nonEmptyString(parsed.last_agent_id) ? { agentId: nonEmptyString(parsed.last_agent_id) } : {}),
      ...(nonEmptyString(parsed.last_agent_name) ? { agentName: nonEmptyString(parsed.last_agent_name) } : {}),
    };
    const records = ctx.stageRunsDir ? runMetas() : [];
    const fallback = stateProvenance.topicId || stateProvenance.agentId ? null : singleActiveProvenance(records);
    const provenance = fallback ?? stateProvenance;
    const active = isVirtualDesktopActive(ctx, provenance, updatedAt, records);
    return {
      id: "virtual:vdesktop",
      kind: "virtual",
      title: "Linux",
      backend: typeof parsed.backend === "string" ? parsed.backend : "",
      resolution: typeof parsed.resolution === "string" ? parsed.resolution : "",
      streamPort: port,
      ...provenance,
      updatedAt,
      active,
    };
  } catch {
    return null;
  }
}

function isBrowserSessionActive(
  ctx: SessionScanContext,
  matched: StageRunRecord | undefined,
  updatedAt: number,
): boolean {
  if (!ctx.stageRunsDir) return true;
  if (matched) return matched.active;
  return ctx.now() - updatedAt <= ctx.desktopActiveTtlMs;
}

function isVirtualDesktopActive(
  ctx: SessionScanContext,
  provenance: StageSessionProvenance,
  updatedAt: number,
  records: StageRunRecord[],
): boolean {
  if (!ctx.stageRunsDir) return true;
  const matched = matchVirtualDesktopRunRecord(provenance, records);
  if (matched?.active) return true;
  if (matched && !matched.active && matched.updatedAt >= updatedAt) return false;
  return ctx.now() - updatedAt <= ctx.desktopActiveTtlMs;
}
