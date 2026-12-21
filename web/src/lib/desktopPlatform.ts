export type DesktopOS = "macos" | "windows" | "linux" | "unknown";
export type DesktopArch = "arm64" | "x64" | "universal";
export interface DetectedSystem { os: DesktopOS; arch: "arm64" | "x64" | null }
export interface NavigatorHints {
  userAgent?: string; platform?: string; maxTouchPoints?: number;
  userAgentData?: { platform?: string; mobile?: boolean; getHighEntropyValues?: (hints: string[]) => Promise<{ architecture?: string; bitness?: string; platform?: string }> };
}

const getNav = (nav?: NavigatorHints) => nav ?? (typeof navigator !== "undefined" ? (navigator as unknown as NavigatorHints) : undefined);
const normArch = (raw?: string): "arm64" | "x64" | null => !raw ? null : /arm|aarch64/i.test(raw) ? "arm64" : /x86|x64|amd64|win64|wow64/i.test(raw) ? "x64" : null;

export function detectSystemSync(nav?: NavigatorHints): DetectedSystem {
  const s = getNav(nav);
  if (!s) return { os: "unknown", arch: null };
  const [ua, plat, uad] = [s.userAgent ?? "", s.platform ?? "", s.userAgentData?.platform ?? ""];
  if (s.userAgentData?.mobile || /android|iphone|ipad|ipod/i.test(ua) || (/macintel/i.test(plat) && (s.maxTouchPoints ?? 0) > 1)) return { os: "unknown", arch: null };
  const all = `${uad} ${plat} ${ua}`;
  const os: DesktopOS = /mac\s*os|macos|darwin|macintosh|macintel|macppc|mac68k/i.test(all) ? "macos"
    : /win|windows/i.test(all) ? "windows" : /linux|x11/i.test(all) && !/android/i.test(all) ? "linux" : "unknown";
  const arch: "arm64" | "x64" | null = /aarch64|arm64/i.test(ua) || /aarch64|arm64/i.test(plat) ? "arm64"
    : /x86_64|x64|amd64|win64|wow64/i.test(ua) || /x86_64|amd64|win64/i.test(plat) ? "x64" : null;
  return { os, arch };
}

export async function detectSystemAsync(nav?: NavigatorHints): Promise<DetectedSystem> {
  const base = detectSystemSync(nav);
  const fn = getNav(nav)?.userAgentData?.getHighEntropyValues;
  if (!fn) return base;
  try {
    const h = await fn(["architecture", "platform"]);
    return { os: base.os === "unknown" && h.platform ? detectSystemSync({ userAgentData: { platform: h.platform } }).os : base.os, arch: normArch(h.architecture) ?? base.arch };
  } catch { return base; }
}

export function pickRecommendedPackage<T extends { platform: string; arch: string }>(packages: readonly T[], sys: DetectedSystem): T | null {
  if (sys.os === "unknown") return null;
  const list = packages.filter((p) => p.platform === sys.os);
  if (!list.length) return null;
  return (sys.arch ? list.find((p) => p.arch === sys.arch) : undefined) ?? list.find((p) => p.arch === "universal") ?? list.find((p) => p.arch === (sys.os === "macos" ? "arm64" : "x64")) ?? list[0] ?? null;
}
