import { app } from "electron";
import fs from "node:fs";
import path from "node:path";

import { normalizeServerUrl } from "./lib/url";

interface PackageMetadata {
  podgents?: {
    serverUrl?: string;
    repoPath?: string;
  };
}

/**
 * Instance address baked into a server-specific build.
 * Repository builds leave it empty and ask for the address on first launch.
 */
export function bakedServerUrl(): string | null {
  const value = packageMetadata()?.podgents?.serverUrl?.trim();
  return value ? normalizeServerUrl(value) : null;
}

/**
 * Checkout this app was packaged from. An unsigned build rebuilt from that tree reinstalls
 * itself; a build installed without the tree keeps the manual command.
 */
export function bakedRepoPath(): string | null {
  const value = packageMetadata()?.podgents?.repoPath?.trim();
  if (!value || !path.isAbsolute(value)) return null;
  try {
    if (!fs.statSync(value).isDirectory()) return null;
  } catch {
    return null;
  }
  return value;
}

function packageMetadata(): PackageMetadata | null {
  try {
    const raw = fs.readFileSync(path.join(app.getAppPath(), "package.json"), "utf8");
    return JSON.parse(raw) as PackageMetadata;
  } catch {
    return null;
  }
}
