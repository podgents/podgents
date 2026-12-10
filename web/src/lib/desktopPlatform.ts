/**
 * Client OS and CPU architecture detection for recommending the right desktop package.
 */

export type DesktopOS = "macos" | "windows" | "linux" | "unknown";
export type DesktopArch = "arm64" | "x64" | "universal";

export interface DetectedSystem {
  os: DesktopOS;
  arch: "arm64" | "x64" | null;
}

export interface NavigatorHints {
  userAgent?: string;
  platform?: string;
  maxTouchPoints?: number;
  userAgentData?: {
    platform?: string;
    mobile?: boolean;
    getHighEntropyValues?: (hints: string[]) => Promise<{
      architecture?: string;
      bitness?: string;
      platform?: string;
    }>;
  };
}

function normalizeArch(raw: string | undefined): "arm64" | "x64" | null {
  if (!raw) return null;
  const value = raw.toLowerCase();
  if (value.includes("arm") || value.includes("aarch64")) return "arm64";
  if (value.includes("x86") || value.includes("x64") || value.includes("amd64") || value.includes("win64") || value.includes("wow64")) {
    return "x64";
  }
  return null;
}

/** Synchronously detects the host desktop OS and best-effort architecture from navigator hints. */
export function detectSystemSync(nav?: NavigatorHints): DetectedSystem {
  const source: NavigatorHints | undefined =
    nav ?? (typeof navigator !== "undefined" ? (navigator as unknown as NavigatorHints) : undefined);
  if (!source) return { os: "unknown", arch: null };

  const ua = source.userAgent ?? "";
  const platform = source.platform ?? "";
  const uadPlatform = source.userAgentData?.platform ?? "";

  if (source.userAgentData?.mobile || /android|iphone|ipad|ipod/i.test(ua)) {
    return { os: "unknown", arch: null };
  }
  // iPadOS Safari reports MacIntel with multi-touch support.
  if (/macintel/i.test(platform) && (source.maxTouchPoints ?? 0) > 1) {
    return { os: "unknown", arch: null };
  }

  const combinedPlatform = `${uadPlatform} ${platform} ${ua}`;
  let os: DesktopOS = "unknown";
  if (/mac\s*os|macos|darwin|macintosh|macintel|macppc|mac68k/i.test(combinedPlatform)) {
    os = "macos";
  } else if (/win|windows/i.test(combinedPlatform)) {
    os = "windows";
  } else if (/linux|x11/i.test(combinedPlatform) && !/android/i.test(combinedPlatform)) {
    os = "linux";
  }

  let arch: "arm64" | "x64" | null = null;
  if (/aarch64|arm64/i.test(ua) || /aarch64|arm64/i.test(platform)) {
    arch = "arm64";
  } else if (/x86_64|x64|amd64|win64|wow64/i.test(ua) || /x86_64|amd64|win64/i.test(platform)) {
    arch = "x64";
  }

  return { os, arch };
}

/** Refines architecture detection using Client Hints when available in Chromium browsers. */
export async function detectSystemAsync(nav?: NavigatorHints): Promise<DetectedSystem> {
  const base = detectSystemSync(nav);
  const source: NavigatorHints | undefined =
    nav ?? (typeof navigator !== "undefined" ? (navigator as unknown as NavigatorHints) : undefined);
  const getHighEntropyValues = source?.userAgentData?.getHighEntropyValues;
  if (!getHighEntropyValues) return base;

  try {
    const hints = await getHighEntropyValues(["architecture", "platform"]);
    const arch = normalizeArch(hints.architecture) ?? base.arch;
    let os = base.os;
    if (os === "unknown" && hints.platform) {
      os = detectSystemSync({ userAgentData: { platform: hints.platform } }).os;
    }
    return { os, arch };
  } catch {
    return base;
  }
}

/** Selects the best matching installer package for the detected OS and architecture. */
export function pickRecommendedPackage<T extends { platform: string; arch: string }>(
  packages: readonly T[],
  system: DetectedSystem,
): T | null {
  if (system.os === "unknown") return null;
  const candidates = packages.filter((pkg) => pkg.platform === system.os);
  if (candidates.length === 0) return null;

  if (system.arch) {
    const exact = candidates.find((pkg) => pkg.arch === system.arch);
    if (exact) return exact;
  }
  const universal = candidates.find((pkg) => pkg.arch === "universal");
  if (universal) return universal;

  const preferredArch = system.os === "macos" ? "arm64" : "x64";
  return candidates.find((pkg) => pkg.arch === preferredArch) ?? candidates[0] ?? null;
}
