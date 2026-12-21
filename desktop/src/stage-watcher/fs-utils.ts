import fs from "node:fs";
import os from "node:os";
import path from "node:path";

/** Resolves the default agent-browser run directory for a namespace across macOS, Windows, and Linux. */
export function resolveAgentBrowserRunDir(namespace: string, homeDir: string = os.homedir()): string {
  return path.join(homeDir, ".agent-browser", "namespaces", namespace, "run");
}

/** Derives a compact user-facing title from a browser URL or session identifier. */
export function formatBrowserTitle(url: string, sessionName: string): string {
  const trimmed = url.trim();
  if (trimmed && trimmed !== "about:blank") {
    try {
      const parsed = new URL(trimmed);
      if (parsed.hostname) return parsed.hostname.replace(/^www\./i, "");
    } catch {
      /* Fall back to session name below. */
    }
  }
  return sessionName;
}

/** Checks whether an OS process is currently running without terminating it. */
export function defaultIsPidAlive(pid: number): boolean {
  if (!Number.isInteger(pid) || pid <= 0) return false;
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    const code = (error as NodeJS.ErrnoException | null)?.code;
    return code === "EPERM";
  }
}

export function readTrimmed(filePath: string): string {
  try {
    return fs.readFileSync(filePath, "utf8").trim();
  } catch {
    return "";
  }
}

export function statMtime(filePath: string): number {
  try {
    return Math.round(fs.statSync(filePath).mtimeMs);
  } catch {
    return 0;
  }
}

export function readJson(filePath: string): Record<string, unknown> | null {
  try {
    const parsed = JSON.parse(fs.readFileSync(filePath, "utf8")) as unknown;
    return parsed && typeof parsed === "object" && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : null;
  } catch {
    return null;
  }
}

export function readRange(filePath: string, offset: number, end: number): { text: string; bytesRead: number } | null {
  const length = Math.min(end - offset, 1024 * 1024);
  if (length <= 0) return null;
  let fd: number | null = null;
  try {
    fd = fs.openSync(filePath, "r");
    const buffer = Buffer.alloc(length);
    const bytesRead = fs.readSync(fd, buffer, 0, length, offset);
    if (bytesRead <= 0) return null;
    const raw = buffer.subarray(0, bytesRead);
    const lastNewline = raw.lastIndexOf(0x0a);
    // Avoid parsing a half-written JSON line while a CLI process is still flushing.
    const completeBytes = lastNewline >= 0 ? lastNewline + 1 : bytesRead;
    return { text: raw.subarray(0, completeBytes).toString("utf8"), bytesRead: completeBytes };
  } catch {
    return null;
  } finally {
    if (fd !== null) {
      try {
        fs.closeSync(fd);
      } catch {
        /* Ignore close failures. */
      }
    }
  }
}

export function nonRedactedString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed ? trimmed : undefined;
}

export function nonEmptyString(value: unknown): string | undefined {
  if (typeof value !== "string") return undefined;
  const trimmed = value.trim();
  return trimmed || undefined;
}

export function nested(record: Record<string, unknown>, key: string, child: string): unknown {
  const branch = record[key];
  if (!branch || typeof branch !== "object" || Array.isArray(branch)) return undefined;
  return (branch as Record<string, unknown>)[child];
}

export function readBounds(value: unknown): { x: number; y: number; width: number; height: number } | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  const raw = value as Record<string, unknown>;
  const x = raw.x;
  const y = raw.y;
  const width = raw.width;
  const height = raw.height;
  if (
    typeof x === "number" &&
    typeof y === "number" &&
    typeof width === "number" &&
    typeof height === "number" &&
    [x, y, width, height].every(Number.isFinite) &&
    width > 0 &&
    height > 0
  ) {
    return { x, y, width, height };
  }
  return null;
}
