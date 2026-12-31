import fs from "node:fs";
import path from "node:path";

import { nonEmptyString, readJson } from "./fs-utils";
import type { StageRunRecord, StageSessionProvenance } from "./types";

const MAX_RUN_CACHE_ENTRIES = 512;

/** Caches and evaluates stage-runs provenance JSON records on disk. */
export class StageRunScanner {
  private readonly cache = new Map<string, { stamp: string; record: StageRunRecord }>();

  constructor(
    private readonly stageRunsDir: string | null,
    private readonly staleRunTtlMs: number,
    private readonly isPidAlive: (pid: number) => boolean,
    private readonly now: () => number,
  ) {}

  clear(): void {
    this.cache.clear();
  }

  scan(): StageRunRecord[] {
    if (!this.stageRunsDir) return [];
    let entries: Set<string>;
    try {
      entries = new Set(fs.readdirSync(this.stageRunsDir));
    } catch {
      this.cache.clear();
      return [];
    }
    for (const file of this.cache.keys()) {
      if (!entries.has(file)) this.cache.delete(file);
    }
    const records: StageRunRecord[] = [];
    for (const file of entries) {
      if (!file.endsWith(".json")) continue;
      const fullPath = path.join(this.stageRunsDir, file);
      let stat: fs.Stats;
      try {
        stat = fs.statSync(fullPath);
      } catch {
        continue;
      }
      // The daemon replaces files atomically; include identity as well as modification time.
      const stamp = `${stat.ino}:${stat.mtimeMs}:${stat.ctimeMs}:${stat.size}`;
      const cached = this.cache.get(file);
      if (cached?.stamp === stamp) {
        records.push(cached.record);
        continue;
      }
      const parsed = readJson(fullPath);
      if (!parsed) continue;
      const topicId = nonEmptyString(parsed.topic_id);
      const agentId = nonEmptyString(parsed.agent_id);
      if (!topicId && !agentId) continue;
      const updatedRaw = nonEmptyString(parsed.updated_at) ?? nonEmptyString(parsed.started_at);
      const updatedMs = updatedRaw ? Date.parse(updatedRaw) : NaN;
      const rawPid = parsed.daemon_pid;
      const daemonPid =
        typeof rawPid === "number" && Number.isInteger(rawPid) && rawPid > 0 ? rawPid : undefined;
      const record: StageRunRecord = {
        topicId,
        topicTitle: nonEmptyString(parsed.topic_title),
        agentId,
        agentName: nonEmptyString(parsed.agent_name),
        browserSession: nonEmptyString(parsed.browser_session),
        desktopSession: nonEmptyString(parsed.desktop_session),
        ...(daemonPid !== undefined ? { daemonPid } : {}),
        active: parsed.active === true,
        updatedAt: Number.isFinite(updatedMs) ? updatedMs : Math.round(stat.mtimeMs),
      };
      records.push(record);
      if (cached || this.cache.size < MAX_RUN_CACHE_ENTRIES) this.cache.set(file, { stamp, record });
    }
    const evaluated = records.map((item) =>
      item.active && !this.isRunRecordAlive(item) ? { ...item, active: false } : item,
    );
    evaluated.sort((a, b) => Number(b.active) - Number(a.active) || b.updatedAt - a.updatedAt);
    return evaluated;
  }

  private isRunRecordAlive(record: StageRunRecord): boolean {
    if (!record.active) return false;
    if (record.daemonPid !== undefined) {
      return this.isPidAlive(record.daemonPid);
    }
    return this.now() - record.updatedAt <= this.staleRunTtlMs;
  }
}

export function toProvenance(record: StageRunRecord | undefined): StageSessionProvenance {
  if (!record) return {};
  return {
    ...(record.topicId ? { topicId: record.topicId } : {}),
    ...(record.topicTitle ? { topicTitle: record.topicTitle } : {}),
    ...(record.agentId ? { agentId: record.agentId } : {}),
    ...(record.agentName ? { agentName: record.agentName } : {}),
  };
}

function compactIdPrefix(raw: string | undefined, length: number): string {
  if (!raw) return "";
  return raw.toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, length);
}

export function singleActiveProvenance(records: StageRunRecord[]): StageSessionProvenance | null {
  const active = records.filter((item) => item.active);
  if (active.length === 1) return toProvenance(active[0]);
  return null;
}

export function matchBrowserRunRecord(sessionName: string, records: StageRunRecord[]): StageRunRecord | undefined {
  if (records.length === 0) return undefined;
  const exact = records.find((item) => item.browserSession === sessionName);
  if (exact) return exact;

  const topicMatch = /^topic-([a-z0-9]+)-([a-z0-9]+)$/i.exec(sessionName);
  if (topicMatch) {
    const [, topicPrefix, agentPrefix] = topicMatch;
    return records.find(
      (item) =>
        compactIdPrefix(item.topicId, topicPrefix!.length) === topicPrefix!.toLowerCase() &&
        compactIdPrefix(item.agentId, agentPrefix!.length) === agentPrefix!.toLowerCase(),
    );
  }

  const botMatch = /^bot-([a-z0-9]+)$/i.exec(sessionName);
  if (botMatch) {
    const [, agentPrefix] = botMatch;
    return records.find(
      (item) =>
        (!item.browserSession || item.browserSession === sessionName) &&
        compactIdPrefix(item.agentId, agentPrefix!.length) === agentPrefix!.toLowerCase(),
    );
  }

  const active = records.filter((item) => item.active);
  return active.length === 1 ? active[0] : undefined;
}

export function matchVirtualDesktopRunRecord(
  provenance: StageSessionProvenance,
  records: StageRunRecord[],
): StageRunRecord | undefined {
  if (records.length === 0) return undefined;
  if (provenance.topicId || provenance.agentId) {
    return records.find(
      (item) =>
        (!provenance.topicId || item.topicId === provenance.topicId) &&
        (!provenance.agentId || item.agentId === provenance.agentId),
    );
  }
  const active = records.filter((item) => item.active);
  return active.length === 1 ? active[0] : undefined;
}

export function matchDesktopProvenance(sessionId: string, records: StageRunRecord[]): StageSessionProvenance {
  if (records.length === 0) return {};
  const activeMatch = records.find((item) => item.active && (!item.desktopSession || item.desktopSession === sessionId));
  if (activeMatch) return toProvenance(activeMatch);
  const recentMatch = records.find((item) => item.desktopSession === sessionId);
  if (recentMatch) return toProvenance(recentMatch);
  return toProvenance(records[0]);
}
