/**
 * Resolves latest desktop installer assets and macOS CLI fallback instructions.
 */

import { baseUrl } from "./api";
import type { DesktopArch } from "./desktopPlatform";

export type DesktopPlatform = "macos" | "windows" | "linux";

export interface DesktopPackage {
  platform: DesktopPlatform;
  arch: DesktopArch;
  format: string;
  filename: string;
  size: number;
  download_url: string;
}

export interface DesktopRelease {
  version?: string;
  tag?: string;
  published_at?: string;
  source: "github" | "custom";
  repo?: string;
  custom_url?: string;
  packages: DesktopPackage[];
  macos_command?: string;
}

export const DEFAULT_GITHUB_REPO = "podgents/podgents";
export const DEFAULT_MACOS_INSTALL_COMMAND =
  "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull";

const CACHE_TTL_MS = 2 * 60 * 1000;
const DESKTOP_VERSION_RE = /^podgents-(\d+\.\d+\.\d+(?:-\d+)?)-/i;
const IGNORED_SUFFIXES = [".blockmap", ".yml", ".yaml", ".json", ".txt", ".sig", ".asc", ".sha256", ".tar.gz", ".sh"];

interface CacheEntry {
  key: string;
  fetchedAt: number;
  value: DesktopRelease;
}

let cachedEntry: CacheEntry | null = null;

/** Clears the in-memory desktop release cache (used in tests and explicit retries). */
export function clearDesktopReleaseCache() {
  cachedEntry = null;
}

/** Extracts "owner/repo" when a download URL points to a GitHub Releases page. */
export function parseGitHubReleasesRepo(rawUrl?: string | null): string | null {
  if (!rawUrl) return null;
  try {
    const parsed = new URL(rawUrl.trim());
    if (parsed.hostname.toLowerCase() !== "github.com") return null;
    const parts = parsed.pathname.replace(/^\/+|\/+$/g, "").split("/");
    const [owner, repo, section] = parts;
    if (!owner || !repo || section?.toLowerCase() !== "releases") return null;
    if (owner.includes("..") || repo.includes("..")) return null;
    return `${owner}/${repo}`;
  } catch {
    return null;
  }
}

export function buildMacOSSourceCommand(repo: string = DEFAULT_GITHUB_REPO): string {
  const clean = repo.trim() || DEFAULT_GITHUB_REPO;
  const parts = clean.split("/");
  const dir = parts.length === 2 && parts[1] ? parts[1] : "podgents";
  return `git clone https://github.com/${clean}.git\ncd ${dir}\n./scripts/update-desktop.sh --no-pull`;
}

function classifyGitHubAsset(asset: { name?: unknown; size?: unknown; browser_download_url?: unknown }): {
  pkg: DesktopPackage;
  priority: number;
} | null {
  const name = typeof asset.name === "string" ? asset.name.trim() : "";
  const downloadUrl = typeof asset.browser_download_url === "string" ? asset.browser_download_url.trim() : "";
  if (!name || !downloadUrl.startsWith("https://")) return null;

  const lower = name.toLowerCase();
  if (IGNORED_SUFFIXES.some((suffix) => lower.endsWith(suffix))) return null;

  let platform: DesktopPlatform;
  let format: string;
  let priority: number;

  if (lower.endsWith(".dmg")) {
    platform = "macos";
    format = "dmg";
    priority = 2;
  } else if (lower.endsWith(".zip") && (lower.includes("-mac-") || lower.includes("-darwin-"))) {
    platform = "macos";
    format = "zip";
    priority = 1;
  } else if (lower.endsWith(".exe")) {
    platform = "windows";
    format = "exe";
    priority = 2;
  } else if (lower.endsWith(".msi")) {
    platform = "windows";
    format = "msi";
    priority = 1;
  } else if (lower.endsWith(".appimage")) {
    platform = "linux";
    format = "AppImage";
    priority = 3;
  } else if (lower.endsWith(".deb")) {
    platform = "linux";
    format = "deb";
    priority = 2;
  } else if (lower.endsWith(".rpm")) {
    platform = "linux";
    format = "rpm";
    priority = 1;
  } else {
    return null;
  }

  let arch: DesktopArch = platform === "macos" ? "arm64" : "x64";
  if (lower.includes("universal")) arch = "universal";
  else if (lower.includes("arm64") || lower.includes("aarch64")) arch = "arm64";
  else if (lower.includes("x86_64") || lower.includes("amd64") || lower.includes("x64")) arch = "x64";

  return {
    priority,
    pkg: {
      platform,
      arch,
      format,
      filename: name,
      size: typeof asset.size === "number" ? asset.size : 0,
      download_url: downloadUrl,
    },
  };
}

function parseGitHubReleasePayload(repo: string, payload: Record<string, unknown>): DesktopRelease {
  const best = new Map<string, { pkg: DesktopPackage; priority: number }>();
  let detectedVersion = "";
  const rawAssets = Array.isArray(payload.assets) ? payload.assets : [];

  for (const item of rawAssets) {
    if (!item || typeof item !== "object") continue;
    const classified = classifyGitHubAsset(item as Record<string, unknown>);
    if (!classified) continue;
    if (!detectedVersion) {
      const match = DESKTOP_VERSION_RE.exec(classified.pkg.filename);
      if (match?.[1]) detectedVersion = match[1];
    }
    const key = `${classified.pkg.platform}/${classified.pkg.arch}`;
    const prev = best.get(key);
    if (!prev || classified.priority > prev.priority) {
      best.set(key, classified);
    }
  }

  const platformOrder: Record<DesktopPlatform, number> = { macos: 0, windows: 1, linux: 2 };
  const packages = [...best.values()]
    .map((entry) => entry.pkg)
    .sort((a, b) => {
      const pd = platformOrder[a.platform] - platformOrder[b.platform];
      if (pd !== 0) return pd;
      if (a.arch !== b.arch) {
        return a.platform === "macos" ? (a.arch === "arm64" ? -1 : 1) : a.arch === "x64" ? -1 : 1;
      }
      return a.filename.localeCompare(b.filename);
    });

  const tag = typeof payload.tag_name === "string" ? payload.tag_name.trim() : "";
  const hasMacOS = packages.some((pkg) => pkg.platform === "macos");

  return {
    version: detectedVersion || tag.replace(/^v/i, ""),
    tag,
    published_at: typeof payload.published_at === "string" ? payload.published_at : "",
    source: "github",
    repo,
    packages,
    ...(hasMacOS ? {} : { macos_command: buildMacOSSourceCommand(repo) }),
  };
}

function isDesktopRelease(value: unknown): value is DesktopRelease {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const candidate = value as Partial<DesktopRelease>;
  return (candidate.source === "github" || candidate.source === "custom") && Array.isArray(candidate.packages);
}

/** Formats package file size in MB/GB for compact display. */
export function formatPackageSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "";
  const units = ["B", "KB", "MB", "GB"];
  const index = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
  const size = bytes / 1024 ** index;
  return `${size >= 10 || index === 0 ? Math.round(size) : size.toFixed(1)} ${units[index]}`;
}

/**
 * Fetches latest desktop installer metadata from the control plane or static site worker,
 * falling back to the public GitHub Releases API when no backend route is available.
 */
export async function fetchDesktopRelease(options: {
  baseUrl?: string;
  downloadUrl?: string | null;
  signal?: AbortSignal;
  force?: boolean;
}): Promise<DesktopRelease> {
  const apiBase = baseUrl({ baseUrl: options.baseUrl ?? "" });
  const cacheKey = `${apiBase}|${options.downloadUrl ?? ""}`;

  if (!options.force && cachedEntry && cachedEntry.key === cacheKey && Date.now() - cachedEntry.fetchedAt < CACHE_TTL_MS) {
    return cachedEntry.value;
  }

  try {
    const response = await fetch(`${apiBase}/api/v1/desktop/release`, {
      headers: { Accept: "application/json" },
      signal: options.signal ?? null,
    });
    if (response.ok) {
      const data: unknown = await response.json();
      if (isDesktopRelease(data)) {
        cachedEntry = { key: cacheKey, fetchedAt: Date.now(), value: data };
        return data;
      }
    } else if (response.status === 404) {
      const errBody = (await response.json().catch(() => null)) as { error?: { details?: { reason?: string } } } | null;
      if (errBody?.error?.details?.reason === "desktop_download_disabled") {
        throw new Error("desktop_download_disabled");
      }
    }
  } catch (error) {
    if (options.signal?.aborted) throw error;
    if (error instanceof Error && error.message === "desktop_download_disabled") throw error;
  }

  const trimmedDownloadUrl = options.downloadUrl?.trim() ?? "";
  const repoFromUrl = parseGitHubReleasesRepo(trimmedDownloadUrl);
  if (trimmedDownloadUrl && !repoFromUrl) {
    const custom: DesktopRelease = {
      source: "custom",
      custom_url: trimmedDownloadUrl,
      packages: [],
    };
    cachedEntry = { key: cacheKey, fetchedAt: Date.now(), value: custom };
    return custom;
  }

  const repo = repoFromUrl ?? DEFAULT_GITHUB_REPO;
  const response = await fetch(`https://api.github.com/repos/${repo}/releases/latest`, {
    headers: { Accept: "application/vnd.github+json" },
    signal: options.signal ?? null,
  });
  if (!response.ok) {
    throw new Error("desktop_release_unavailable");
  }
  const payload = (await response.json()) as Record<string, unknown>;
  const parsed = parseGitHubReleasePayload(repo, payload);
  cachedEntry = { key: cacheKey, fetchedAt: Date.now(), value: parsed };
  return parsed;
}
