import { execFile } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { promisify } from "node:util";

import type { LocalRuntimeError } from "./types";

const execFileAsync = promisify(execFile);

/** Reads the Daemon's own JSON failure report; it prints one indented object. */
export function daemonError(output: string): LocalRuntimeError | null {
  const text = firstJsonObject(output);
  if (!text) return null;
  try {
    const parsed = JSON.parse(text) as {
      error?: string;
      holder?: { pid?: number; version?: string; data_dir?: string };
    };
    if (!parsed.error) return null;
    const error: LocalRuntimeError = { reason: parsed.error };
    if (parsed.holder) {
      error.holder = {
        pid: parsed.holder.pid,
        version: parsed.holder.version,
        dataDir: parsed.holder.data_dir,
      };
    }
    return error;
  } catch {
    return null;
  }
}

/** Slices the first balanced JSON object out of mixed output, ignoring braces inside strings. */
export function firstJsonObject(output: string): string | null {
  const start = output.indexOf("{");
  if (start < 0) return null;
  let depth = 0;
  let inString = false;
  let escaped = false;
  for (let index = start; index < output.length; index += 1) {
    const char = output[index];
    if (inString) {
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === '"') inString = false;
      continue;
    }
    if (char === '"') inString = true;
    else if (char === "{") depth += 1;
    else if (char === "}") {
      depth -= 1;
      if (depth === 0) return output.slice(start, index + 1);
    }
  }
  return null;
}

export function lastLine(output: string): string | undefined {
  const lines = output
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  return lines.at(-1);
}

export function messageOf(failure: unknown): string | undefined {
  return failure instanceof Error ? failure.message : undefined;
}

/**
 * Resolves the Electron helper executable used as the Node runtime on macOS so spawned tools
 * run under the same helper bundle identity without adding a second Dock icon.
 */
export function resolveDesktopNodePath(
  execPath: string,
  platform: NodeJS.Platform = process.platform,
  fsExists: (target: string) => boolean = fs.existsSync,
): string {
  if (platform !== "darwin") return execPath;
  const name = path.basename(execPath);
  const helper = path.join(
    path.dirname(execPath),
    "..",
    "Frameworks",
    `${name} Helper.app`,
    "Contents",
    "MacOS",
    `${name} Helper`,
  );
  return fsExists(helper) ? helper : execPath;
}

export function clampInteger(value: unknown, min: number, max: number, fallback: number): number {
  if (typeof value !== "number" || !Number.isFinite(value)) return fallback;
  return Math.min(max, Math.max(min, Math.round(value)));
}

/** Reads a Daemon duration (`0s`, `30m`, `1h30m`) as whole minutes. */
export function durationMinutes(value: unknown): number | undefined {
  if (typeof value !== "string") return undefined;
  const text = value.trim();
  if (text === "") return undefined;
  const segment = /(\d+(?:\.\d+)?)(h|ms|m|s)/g;
  let total = 0;
  let consumed = 0;
  for (let match = segment.exec(text); match; match = segment.exec(text)) {
    if (match.index !== consumed) return undefined;
    const amount = Number(match[1]);
    const unit = match[2];
    total += unit === "h" ? amount * 60 : unit === "m" ? amount : unit === "s" ? amount / 60 : amount / 60_000;
    consumed = match.index + match[0].length;
  }
  return consumed === text.length ? Math.round(total) : undefined;
}

export function formatDuration(minutes: number): string {
  if (minutes <= 0) return "0s";
  return minutes % 60 === 0 ? `${minutes / 60}h` : `${minutes}m`;
}

/** Reads the computer's hardware identity hash from the bundled Daemon; fails silently when unavailable. */
export async function readDaemonDeviceId(command: string, env: NodeJS.ProcessEnv): Promise<string | undefined> {
  try {
    const { stdout } = await execFileAsync(command, ["daemon", "device-id"], { env, timeout: 5_000 });
    const parsed = JSON.parse(stdout) as { device_id?: unknown };
    return typeof parsed.device_id === "string" && parsed.device_id.trim() ? parsed.device_id.trim() : undefined;
  } catch {
    return undefined;
  }
}

/** Runs the Daemon's own enrollment command; failures surface the command's diagnostic text. */
export async function defaultEnroll(
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
): Promise<void> {
  try {
    await execFileAsync(command, args, options);
  } catch (error) {
    const failure = error as { stderr?: string; stdout?: string; message?: string };
    const detail = `${failure.stderr ?? ""}`.trim() || `${failure.stdout ?? ""}`.trim();
    throw new Error(detail || failure.message || "Enrollment failed");
  }
}

/** Runs a bundled Daemon subcommand and returns its stdout/stderr; failures surface diagnostic text. */
export async function defaultCommand(
  command: string,
  args: string[],
  options: { env: NodeJS.ProcessEnv; timeout: number },
): Promise<{ stdout: string; stderr: string }> {
  try {
    const result = await execFileAsync(command, args, options);
    return { stdout: String(result.stdout ?? ""), stderr: String(result.stderr ?? "") };
  } catch (error) {
    const failure = error as { stderr?: string; stdout?: string; message?: string };
    const detail = `${failure.stderr ?? ""}`.trim() || `${failure.stdout ?? ""}`.trim();
    throw new Error(detail || failure.message || "Daemon command failed");
  }
}

export function parseJsonObject<T>(output: string): T | null {
  const text = firstJsonObject(output);
  if (!text) return null;
  try {
    return JSON.parse(text) as T;
  } catch {
    return null;
  }
}

export function samePath(left: string, right: string): boolean {
  const a = path.resolve(left);
  const b = path.resolve(right);
  if (a === b) return true;
  try {
    return fs.realpathSync(a) === fs.realpathSync(b);
  } catch {
    return false;
  }
}

export function defaultStandaloneDaemonDirs(platform: NodeJS.Platform): string[] {
  const dirs: string[] = [];
  if (platform === "win32") {
    const localAppData =
      process.env.LOCALAPPDATA || (process.env.USERPROFILE ? path.join(process.env.USERPROFILE, "AppData", "Local") : "");
    if (localAppData) dirs.push(path.join(localAppData, "PodGents"));
    if (process.env.ProgramData) dirs.push(path.join(process.env.ProgramData, "PodGents"));
    return dirs;
  }
  const xdg = process.env.XDG_DATA_HOME?.trim();
  if (xdg) dirs.push(path.join(xdg, "podgents"));
  const home = os.homedir();
  if (home) dirs.push(path.join(home, ".local", "share", "podgents"));
  if (platform === "linux") dirs.push("/var/lib/podgents");
  return dirs;
}

/** Base address without trailing slashes; a sub-path deployment must keep its path. */
export function normalizeUrl(value: string | undefined): string | undefined {
  if (!value) return undefined;
  try {
    const url = new URL(value);
    if (url.protocol !== "http:" && url.protocol !== "https:") return undefined;
    return `${url.origin}${url.pathname.replace(/\/+$/, "")}`;
  } catch {
    return undefined;
  }
}
