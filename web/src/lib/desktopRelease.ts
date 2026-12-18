import { baseUrl } from "./api";
import type { DesktopArch } from "./desktopPlatform";

export type DesktopPlatform = "macos" | "windows" | "linux";
export interface DesktopPackage { platform: DesktopPlatform; arch: DesktopArch; format: string; filename: string; size: number; download_url: string }
export interface DesktopRelease { version?: string; tag?: string; published_at?: string; source: "github" | "custom"; repo?: string; custom_url?: string; packages: DesktopPackage[]; macos_command?: string }
export const DEFAULT_GITHUB_REPO = "podgents/podgents";
export const DEFAULT_MACOS_INSTALL_COMMAND = "git clone https://github.com/podgents/podgents.git\ncd podgents\n./scripts/update-desktop.sh --no-pull";
const CACHE_TTL_MS = 120_000, VERSION_RE = /^podgents-(\d+\.\d+\.\d+(?:-\d+)?)-/i;
const IGNORED = [".blockmap", ".yml", ".yaml", ".json", ".txt", ".sig", ".asc", ".sha256", ".tar.gz", ".sh"];
const ORDER: Record<DesktopPlatform, number> = { macos: 0, windows: 1, linux: 2 };
const RULES: readonly [(s: string) => boolean, DesktopPlatform, string, number][] = [
  [(s) => s.endsWith(".dmg"), "macos", "dmg", 2], [(s) => s.endsWith(".zip") && (s.includes("-mac-") || s.includes("-darwin-")), "macos", "zip", 1],
  [(s) => s.endsWith(".exe"), "windows", "exe", 2], [(s) => s.endsWith(".msi"), "windows", "msi", 1],
  [(s) => s.endsWith(".appimage"), "linux", "AppImage", 3], [(s) => s.endsWith(".deb"), "linux", "deb", 2], [(s) => s.endsWith(".rpm"), "linux", "rpm", 1],
];

let cached: { key: string; at: number; value: DesktopRelease } | null = null;
export const clearDesktopReleaseCache = () => { cached = null; };
export function parseGitHubReleasesRepo(rawUrl?: string | null): string | null {
  if (!rawUrl) return null;
  try {
    const u = new URL(rawUrl.trim()), [owner, repo, sec] = u.pathname.replace(/^\/+|\/+$/g, "").split("/");
    return u.hostname.toLowerCase() === "github.com" && owner && repo && sec?.toLowerCase() === "releases" && !owner.includes("..") && !repo.includes("..") ? `${owner}/${repo}` : null;
  } catch { return null; }
}
export function buildMacOSSourceCommand(repo: string = DEFAULT_GITHUB_REPO): string {
  const clean = repo.trim() || DEFAULT_GITHUB_REPO, parts = clean.split("/");
  return `git clone https://github.com/${clean}.git\ncd ${parts.length === 2 && parts[1] ? parts[1] : "podgents"}\n./scripts/update-desktop.sh --no-pull`;
}
function parseGitHubPayload(repo: string, payload: Record<string, unknown>): DesktopRelease {
  const best = new Map<string, { pkg: DesktopPackage; prio: number }>();
  let version = "";
  for (const raw of Array.isArray(payload.assets) ? payload.assets : []) {
    if (!raw || typeof raw !== "object") continue;
    const a = raw as Record<string, unknown>, name = typeof a.name === "string" ? a.name.trim() : "", url = typeof a.browser_download_url === "string" ? a.browser_download_url.trim() : "", lower = name.toLowerCase();
    const rule = name && url.startsWith("https://") && !IGNORED.some((s) => lower.endsWith(s)) ? RULES.find(([fn]) => fn(lower)) : undefined;
    if (!rule) continue;
    const [, platform, format, prio] = rule;
    const arch: DesktopArch = lower.includes("universal") ? "universal" : /arm64|aarch64/.test(lower) ? "arm64" : /x86_64|amd64|x64/.test(lower) ? "x64" : platform === "macos" ? "arm64" : "x64";
    if (!version) version = VERSION_RE.exec(name)?.[1] ?? "";
    const k = `${platform}/${arch}`;
    if (!best.has(k) || prio > best.get(k)!.prio) best.set(k, { prio, pkg: { platform, arch, format, filename: name, size: typeof a.size === "number" ? a.size : 0, download_url: url } });
  }
  const packages = [...best.values()].map((e) => e.pkg).sort((a, b) => (ORDER[a.platform] - ORDER[b.platform]) || (a.arch !== b.arch ? (a.platform === "macos" ? (a.arch === "arm64" ? -1 : 1) : a.arch === "x64" ? -1 : 1) : 0) || a.filename.localeCompare(b.filename));
  const tag = typeof payload.tag_name === "string" ? payload.tag_name.trim() : "";
  return { version: version || tag.replace(/^v/i, ""), tag, published_at: typeof payload.published_at === "string" ? payload.published_at : "", source: "github", repo, packages, ...(packages.some((p) => p.platform === "macos") ? {} : { macos_command: buildMacOSSourceCommand(repo) }) };
}
export function formatPackageSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "";
  const units = ["B", "KB", "MB", "GB"], i = Math.min(3, Math.floor(Math.log(bytes) / Math.log(1024))), size = bytes / 1024 ** i;
  return `${size >= 10 || i === 0 ? Math.round(size) : size.toFixed(1)} ${units[i]}`;
}
export async function fetchDesktopRelease(opts: { baseUrl?: string; downloadUrl?: string | null; signal?: AbortSignal; force?: boolean }): Promise<DesktopRelease> {
  const apiBase = baseUrl({ baseUrl: opts.baseUrl ?? "" }), key = `${apiBase}|${opts.downloadUrl ?? ""}`;
  if (!opts.force && cached?.key === key && Date.now() - cached.at < CACHE_TTL_MS) return cached.value;
  const save = (value: DesktopRelease) => { cached = { key, at: Date.now(), value }; return value; };
  try {
    const res = await fetch(`${apiBase}/api/v1/desktop/release`, { headers: { Accept: "application/json" }, signal: opts.signal ?? null });
    if (res.ok) {
      const d = (await res.json()) as Partial<DesktopRelease> | null;
      if (d && typeof d === "object" && !Array.isArray(d) && (d.source === "github" || d.source === "custom") && Array.isArray(d.packages)) return save(d as DesktopRelease);
    } else if (res.status === 404) {
      const err = (await res.json().catch(() => null)) as { error?: { details?: { reason?: string } } } | null;
      if (err?.error?.details?.reason === "desktop_download_disabled") throw new Error("desktop_download_disabled");
    }
  } catch (e) { if (opts.signal?.aborted || (e instanceof Error && e.message === "desktop_download_disabled")) throw e; }
  const trimmed = opts.downloadUrl?.trim() ?? "", repoFromUrl = parseGitHubReleasesRepo(trimmed);
  if (trimmed && !repoFromUrl) return save({ source: "custom", custom_url: trimmed, packages: [] });
  const repo = repoFromUrl ?? DEFAULT_GITHUB_REPO;
  const res = await fetch(`https://api.github.com/repos/${repo}/releases/latest`, { headers: { Accept: "application/vnd.github+json" }, signal: opts.signal ?? null });
  if (!res.ok) throw new Error("desktop_release_unavailable");
  return save(parseGitHubPayload(repo, (await res.json()) as Record<string, unknown>));
}
