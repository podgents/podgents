import fs from "node:fs";
import path from "node:path";

import { nested, nonRedactedString, readBounds, readRange } from "./fs-utils";
import { matchDesktopProvenance } from "./provenance";
import { readSnapshotRefmapMeta } from "./refmap";
import { applyTargetUpdates, buildVirtualCursor, pushAction, updateOrPushAction } from "./trace-helpers";
import type {
  DesktopMetadataHint,
  DesktopStageSession,
  DesktopTraceState,
  StageRunRecord,
} from "./types";

const MAX_TRACE_LINE_BYTES = 256 * 1024;
const META_PROBE_MIN_INTERVAL_MS = 2_000;

/** Commands that represent passive shell/health probes rather than active agent automation. */
const PASSIVE_DESKTOP_COMMANDS = new Set([
  "status",
  "permissions",
  "version",
  "skills",
  "session",
  "cursor-overlay",
  "trace",
  "help",
]);

export interface DesktopTraceTrackerOptions {
  agentDesktopHome: string | null;
  desktopActiveTtlMs: number;
  now: () => number;
  resolveDesktopMeta?: (sessionId: string, hint?: DesktopMetadataHint) => Promise<DesktopMetadataHint | null>;
  onMetadataUpdated: () => void;
}

/** Tails agent-desktop JSONL trace files and maintains current desktop session state. */
export class DesktopTraceTracker {
  private readonly traceOffsets = new Map<string, number>();
  private state: DesktopTraceState | null = null;
  private lastMetaProbeAt = 0;
  private metaProbeInFlight = false;

  constructor(private readonly opts: DesktopTraceTrackerOptions) {}

  reset(): void {
    this.traceOffsets.clear();
    this.state = null;
  }

  scan(sessionId: string | null): void {
    if (!this.opts.agentDesktopHome || !sessionId) return;
    const traceDir = path.join(this.opts.agentDesktopHome, "sessions", sessionId, "trace");
    if (!fs.existsSync(traceDir)) return;

    let files: string[];
    try {
      files = fs.readdirSync(traceDir).filter((file) => file.endsWith(".jsonl")).sort();
    } catch {
      return;
    }

    const activePaths = new Set<string>();
    let observedAutomation = false;
    let forceMetaProbe = false;
    for (const file of files) {
      const fullPath = path.join(traceDir, file);
      activePaths.add(fullPath);
      let stat: fs.Stats;
      try {
        stat = fs.statSync(fullPath);
      } catch {
        continue;
      }
      if (!stat.isFile()) continue;

      const previousOffset = this.traceOffsets.get(fullPath) ?? 0;
      if (stat.size <= previousOffset) continue;

      const chunk = readRange(fullPath, previousOffset, stat.size);
      if (!chunk) continue;
      this.traceOffsets.set(fullPath, previousOffset + chunk.bytesRead);

      for (const line of chunk.text.split(/\r?\n/)) {
        if (!line.trim() || Buffer.byteLength(line, "utf8") > MAX_TRACE_LINE_BYTES) continue;
        const result = this.ingestTraceLine(line, sessionId);
        if (result.observed) observedAutomation = true;
        if (result.targetChanged) forceMetaProbe = true;
      }
    }

    for (const tracked of this.traceOffsets.keys()) {
      if (!activePaths.has(tracked)) {
        this.traceOffsets.delete(tracked);
      }
    }

    if (observedAutomation) {
      this.maybeProbeDesktopMeta(sessionId, forceMetaProbe);
    }
  }

  buildSession(runMetas: () => StageRunRecord[]): DesktopStageSession | null {
    const state = this.state;
    if (!state) return null;
    const age = this.opts.now() - state.updatedAt;
    if (age > this.opts.desktopActiveTtlMs && state.status !== "running") return null;
    const title = state.windowTitle || state.appName || "Desktop";
    const provenance = matchDesktopProvenance(state.sessionId, runMetas());
    return {
      id: `desktop:${state.sessionId}`,
      kind: "desktop",
      sessionId: state.sessionId,
      title,
      appName: state.appName,
      ...(state.windowId ? { windowId: state.windowId } : {}),
      ...(state.windowTitle ? { windowTitle: state.windowTitle } : {}),
      lastCommand: state.lastCommand,
      status: state.status,
      ...(state.cursor ? { cursor: state.cursor } : {}),
      recentActions: [...state.recentActions],
      ...provenance,
      updatedAt: state.updatedAt,
      active: state.status === "running" || age <= this.opts.desktopActiveTtlMs,
    };
  }

  private ingestTraceLine(line: string, sessionId: string): { observed: boolean; targetChanged: boolean } {
    let record: Record<string, unknown>;
    try {
      const parsed = JSON.parse(line) as unknown;
      if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
        return { observed: false, targetChanged: false };
      }
      record = parsed as Record<string, unknown>;
    } catch {
      return { observed: false, targetChanged: false };
    }

    const event = typeof record.event === "string" ? record.event : "";
    if (event !== "command.start" && event !== "command.end" && event !== "snapshot.saved") {
      return { observed: false, targetChanged: false };
    }

    const ts = typeof record.ts_ms === "number" && Number.isFinite(record.ts_ms) ? record.ts_ms : this.opts.now();

    if (event === "snapshot.saved") {
      return this.ingestSnapshotSaved(record, sessionId, ts);
    }

    const command = typeof record.command === "string" ? record.command.trim() : "";
    if (!command || PASSIVE_DESKTOP_COMMANDS.has(command)) {
      return { observed: false, targetChanged: false };
    }

    const appName = nonRedactedString(record.app) ?? nonRedactedString(nested(record, "target", "app"));
    const windowId = nonRedactedString(record.window_id) ?? nonRedactedString(nested(record, "window", "id"));
    const windowTitle =
      nonRedactedString(record.window_title) ??
      nonRedactedString(nested(record, "window", "title"));
    const bounds = readBounds(record.bounds) ?? readBounds(nested(record, "target", "bounds"));

    let targetChanged = false;
    if (!this.state || this.state.sessionId !== sessionId) {
      this.state = {
        sessionId,
        appName: appName || "Desktop",
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
        lastCommand: command,
        status: "running",
        recentActions: [],
        updatedAt: ts,
      };
      targetChanged = true;
    }

    const state = this.state;
    targetChanged = applyTargetUpdates(state, { appName, windowId, windowTitle }) || targetChanged;
    if (this.opts.agentDesktopHome && state.appName === "Desktop" && !state.windowTitle) {
      const refMeta = readSnapshotRefmapMeta(this.opts.agentDesktopHome, sessionId);
      if (refMeta?.appName) {
        state.appName = refMeta.appName;
        targetChanged = true;
      }
      if (refMeta?.windowTitle) {
        state.windowTitle = refMeta.windowTitle;
        targetChanged = true;
      }
      if (refMeta?.pid) state.pid = refMeta.pid;
    }
    state.lastCommand = command;
    state.updatedAt = Math.max(state.updatedAt, ts);

    if (event === "command.start") {
      state.status = "running";
      state.recentActions = pushAction(state.recentActions, {
        command,
        ts,
        ...(appName ? { appName } : {}),
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
      });
    } else if (event === "command.end") {
      const ok = record.ok !== false;
      const durationMs = typeof record.duration_ms === "number" ? record.duration_ms : undefined;
      state.status = ok ? "idle" : "error";
      state.recentActions = updateOrPushAction(state.recentActions, {
        command,
        ts,
        ok,
        ...(durationMs !== undefined ? { durationMs } : {}),
        ...(appName ? { appName } : {}),
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
      });
    }

    const cursor = buildVirtualCursor(command, ts, bounds, state.windowBounds);
    if (cursor) state.cursor = cursor;

    return { observed: true, targetChanged };
  }

  private ingestSnapshotSaved(
    record: Record<string, unknown>,
    sessionId: string,
    ts: number,
  ): { observed: boolean; targetChanged: boolean } {
    const snapshotId = nonRedactedString(record.snapshot_id);
    const traceApp = nonRedactedString(record.app) ?? nonRedactedString(nested(record, "target", "app"));
    const refMeta = this.opts.agentDesktopHome
      ? readSnapshotRefmapMeta(this.opts.agentDesktopHome, sessionId, snapshotId)
      : null;
    const appName = refMeta?.appName ?? traceApp;
    const windowId = nonRedactedString(record.window_id) ?? nonRedactedString(nested(record, "window", "id"));
    const windowTitle =
      refMeta?.windowTitle ??
      nonRedactedString(record.window_title) ??
      nonRedactedString(nested(record, "window", "title"));
    const pid = refMeta?.pid;
    if (!appName && !windowId && !windowTitle && !snapshotId) {
      return { observed: false, targetChanged: false };
    }

    let targetChanged = false;
    if (!this.state || this.state.sessionId !== sessionId) {
      this.state = {
        sessionId,
        ...(snapshotId ? { snapshotId } : {}),
        appName: appName || "Desktop",
        ...(windowId ? { windowId } : {}),
        ...(windowTitle ? { windowTitle } : {}),
        ...(pid ? { pid } : {}),
        lastCommand: "snapshot",
        status: "running",
        recentActions: [],
        updatedAt: ts,
      };
      targetChanged = true;
    } else {
      const state = this.state;
      if (snapshotId && snapshotId !== state.snapshotId) {
        state.snapshotId = snapshotId;
        targetChanged = true;
      }
      targetChanged = applyTargetUpdates(state, { appName, windowId, windowTitle, pid }) || targetChanged;
      state.updatedAt = Math.max(state.updatedAt, ts);
    }

    return { observed: true, targetChanged };
  }

  private maybeProbeDesktopMeta(sessionId: string, force = false): void {
    if (!this.opts.resolveDesktopMeta || this.metaProbeInFlight) return;
    const now = this.opts.now();
    if (!force && now - this.lastMetaProbeAt < META_PROBE_MIN_INTERVAL_MS) return;
    this.lastMetaProbeAt = now;
    this.metaProbeInFlight = true;
    const current = this.state && this.state.sessionId === sessionId ? this.state : null;
    const probeHint: DesktopMetadataHint | undefined = current
      ? {
          ...(current.appName && current.appName !== "Desktop" ? { appName: current.appName } : {}),
          ...(current.windowId ? { windowId: current.windowId } : {}),
          ...(current.windowTitle ? { windowTitle: current.windowTitle } : {}),
          ...(current.pid ? { pid: current.pid } : {}),
        }
      : undefined;
    void this.opts
      .resolveDesktopMeta(sessionId, probeHint)
      .then((hint) => {
        if (!hint || !this.state || this.state.sessionId !== sessionId) return;
        let changed = false;
        if (hint.appName && hint.appName !== this.state.appName) {
          this.state.appName = hint.appName;
          changed = true;
        }
        if (hint.windowId && hint.windowId !== this.state.windowId) {
          this.state.windowId = hint.windowId;
          this.state.windowBounds = undefined;
          changed = true;
        }
        if (hint.windowTitle && hint.windowTitle !== this.state.windowTitle) {
          this.state.windowTitle = hint.windowTitle;
          changed = true;
        }
        if (hint.pid && hint.pid !== this.state.pid) {
          this.state.pid = hint.pid;
        }
        if (hint.windowBounds) {
          this.state.windowBounds = hint.windowBounds;
        }
        if (changed) this.opts.onMetadataUpdated();
      })
      .catch(() => undefined)
      .finally(() => {
        this.metaProbeInFlight = false;
      });
  }
}
