import fs from "node:fs";
import path from "node:path";

import {
  defaultCommand,
  defaultStandaloneDaemonDirs,
  messageOf,
  parseJsonObject,
  samePath,
} from "./helpers";
import type { CommandRunner, LocalRuntimeOptions, StopStandaloneResult } from "./types";

export interface StopStandaloneContext {
  workspaceId: string;
  dataDir: string;
  daemonPath: string;
  platform: NodeJS.Platform;
  opts: LocalRuntimeOptions;
  env: NodeJS.ProcessEnv;
}

/**
 * Discovers, unenrolls, and stops/uninstalls a local standalone Daemon for a workspace
 * when no other workspaces remain registered on that standalone instance.
 */
export async function stopStandaloneDaemonInstance(ctx: StopStandaloneContext): Promise<StopStandaloneResult> {
  const { workspaceId, dataDir, daemonPath, platform, opts, env } = ctx;
  const exec = opts.exec ?? defaultCommand;
  const candidates = new Map<string, number>();

  // Discover running Daemon instances from the host registry via `daemon status`.
  try {
    const { stdout } = await exec(daemonPath, ["daemon", "status", "--data-dir", dataDir], {
      env,
      timeout: 10_000,
    });
    const parsed = parseJsonObject<{
      host_lock?: { instances?: Array<{ pid?: number; data_dir?: string }> };
    }>(stdout);
    for (const instance of parsed?.host_lock?.instances ?? []) {
      const dir = typeof instance.data_dir === "string" ? instance.data_dir.trim() : "";
      if (!dir || samePath(dir, dataDir)) continue;
      candidates.set(path.resolve(dir), typeof instance.pid === "number" ? instance.pid : 0);
    }
  } catch {
    /* Fall back to default standalone data directories below. */
  }

  const exists = opts.fsExists ?? fs.existsSync;
  const defaultDirs = opts.defaultStandaloneDataDirs
    ? opts.defaultStandaloneDataDirs()
    : defaultStandaloneDaemonDirs(platform);
  for (const dir of defaultDirs) {
    const resolved = path.resolve(dir);
    if (!resolved || samePath(resolved, dataDir) || candidates.has(resolved)) continue;
    if (exists(path.join(resolved, "registrations.json"))) {
      candidates.set(resolved, 0);
    }
  }

  for (const [candidateDir, pid] of candidates) {
    const inspected = await inspectStandaloneDataDir(candidateDir, workspaceId, daemonPath, opts, exec, env);
    if (!inspected.matched) continue;

    if (inspected.stillRegistered) {
      try {
        await exec(
          daemonPath,
          ["daemon", "unenroll", "--data-dir", candidateDir, "--workspace", workspaceId],
          { env, timeout: 10_000 },
        );
      } catch {
        /* Best-effort cleanup; the control plane already revoked the old credential. */
      }
    }

    if (inspected.otherWorkspaces > 0) {
      return { outcome: "kept_for_other_workspaces", otherWorkspaces: inspected.otherWorkspaces };
    }

    // No other workspaces rely on this standalone Daemon: uninstall its service if installed and stop the process.
    let serviceInstalled = false;
    let serviceScope = "";
    try {
      const { stdout } = await exec(
        daemonPath,
        ["daemon", "service", "status", "--data-dir", candidateDir],
        { env, timeout: 10_000 },
      );
      const status = parseJsonObject<{ installed?: boolean; active?: boolean; scope?: string }>(stdout);
      serviceInstalled = Boolean(status?.installed || status?.active);
      serviceScope = typeof status?.scope === "string" ? status.scope.trim() : "";
    } catch {
      /* Service status unavailable; proceed to signal the running process directly if present. */
    }

    if (serviceInstalled) {
      const uninstallArgs = ["daemon", "service", "uninstall", "--data-dir", candidateDir];
      if (platform === "linux" && (serviceScope === "user" || serviceScope === "system")) {
        uninstallArgs.push("--scope", serviceScope);
      }
      try {
        await exec(daemonPath, uninstallArgs, { env, timeout: 15_000 });
      } catch (error) {
        const command =
          platform === "linux" && serviceScope === "system"
            ? "sudo podgents daemon service uninstall"
            : "podgents daemon service uninstall";
        return {
          outcome: "manual_required",
          command,
          detail: messageOf(error),
        };
      }
    }

    if (pid > 0 && pid !== process.pid) {
      const sendSignal = opts.killProcess ?? ((targetPid, signal) => process.kill(targetPid, signal));
      try {
        sendSignal(pid, "SIGTERM");
      } catch (error) {
        const code = (error as NodeJS.ErrnoException | null)?.code;
        if (code === "EPERM") {
          return {
            outcome: "manual_required",
            command:
              platform === "linux"
                ? "sudo podgents daemon service uninstall"
                : "podgents daemon service uninstall",
            detail: messageOf(error),
          };
        }
        /* ESRCH means the process already exited when the service unloaded. */
      }
    }

    return { outcome: "stopped" };
  }

  return { outcome: "not_found" };
}

/**
 * Checks whether a standalone Daemon data directory owns (or just dropped via credential
 * revocation) the target workspace, and counts any other workspaces still registered there.
 */
async function inspectStandaloneDataDir(
  candidateDir: string,
  workspaceId: string,
  daemonPath: string,
  opts: LocalRuntimeOptions,
  exec: CommandRunner,
  env: NodeJS.ProcessEnv,
): Promise<{ matched: boolean; stillRegistered: boolean; otherWorkspaces: number }> {
  const readFile = opts.readFile ?? fs.readFileSync;
  const exists = opts.fsExists ?? fs.existsSync;
  const regFile = path.join(candidateDir, "registrations.json");

  let registrations: Array<{ workspace_id?: string }> | null = null;
  if (exists(regFile)) {
    try {
      const parsed = JSON.parse(readFile(regFile, "utf8")) as { registrations?: Array<{ workspace_id?: string }> };
      if (Array.isArray(parsed.registrations)) registrations = parsed.registrations;
    } catch {
      registrations = null;
    }
  }

  let recentRegistrations: Array<{ workspace_id?: string; kind?: string; at?: string }> = [];
  if (registrations === null || !registrations.some((item) => item.workspace_id === workspaceId)) {
    try {
      const { stdout } = await exec(daemonPath, ["daemon", "status", "--data-dir", candidateDir], {
        env,
        timeout: 10_000,
      });
      const parsed = parseJsonObject<{
        registrations?: Array<{ workspace_id?: string }>;
        recent_registrations?: Array<{ workspace_id?: string; kind?: string; at?: string }>;
      }>(stdout);
      if (Array.isArray(parsed?.registrations)) registrations = parsed.registrations;
      if (Array.isArray(parsed?.recent_registrations)) recentRegistrations = parsed.recent_registrations;
    } catch {
      /* Ignore unreadable or inaccessible standalone data directories. */
    }
  }

  const items = (registrations ?? []).filter(
    (item): item is { workspace_id: string } => typeof item.workspace_id === "string" && item.workspace_id.trim() !== "",
  );
  const stillRegistered = items.some((item) => item.workspace_id === workspaceId);
  const otherWorkspaces = items.filter((item) => item.workspace_id !== workspaceId).length;
  if (stillRegistered) {
    return { matched: true, stillRegistered: true, otherWorkspaces };
  }

  // If the standalone Daemon beat us with a heartbeat during desktop enrollment and already pruned
  // the revoked workspace locally, recent_registrations still proves it belonged to this workspace.
  const cutoff = Date.now() - 2 * 60_000;
  const recentlyRevoked = recentRegistrations.some((entry) => {
    if (entry.workspace_id !== workspaceId) return false;
    if (entry.kind !== "registration.revoked" && entry.kind !== "registration.unenrolled") return false;
    if (!entry.at) return true;
    const ts = Date.parse(entry.at);
    return Number.isNaN(ts) || ts >= cutoff;
  });
  if (recentlyRevoked) {
    return { matched: true, stillRegistered: false, otherWorkspaces };
  }
  return { matched: false, stillRegistered: false, otherWorkspaces: 0 };
}
