import fs from "node:fs";
import path from "node:path";

/**
 * The desktop app ships a single pinned Pi client inside its resources directory (from the
 * repository root versions.env) and never downloads or overlays another copy at runtime.
 */

export function piScript(dir: string): string {
  return path.join(dir, "dist", "bundle", "cli.js");
}

export function readPiVersion(dir: string): string | undefined {
  try {
    const parsed = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8")) as { version?: unknown };
    return typeof parsed.version === "string" ? parsed.version : undefined;
  } catch {
    return undefined;
  }
}

export function bundledPiDir(resourcesPath: string): string {
  return path.join(resourcesPath, "runtime", "pi");
}
