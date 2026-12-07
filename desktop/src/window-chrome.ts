import type { BrowserWindow, BrowserWindowConstructorOptions, TitleBarOverlay } from "electron";

export type WindowChromeSurface = "canvas" | "header";

export interface WindowChromeUpdate {
  color: string;
  symbolColor: string;
  height: number;
  backgroundColor: string;
}

/** Palette matching the web client's light and dark surface tokens. */
export const CHROME_PALETTE = {
  light: {
    bg: "#f6f8f5",
    surface: "#ffffff",
    symbol: "#4a5650",
  },
  dark: {
    bg: "#0c1714",
    surface: "#121f1b",
    symbol: "#b4c2bb",
  },
} as const;

/** Matches the 56px workspace header minus its 1px bottom border. */
export const HEADER_OVERLAY_HEIGHT = 55;
/** Compact overlay height for setup, auth, and full-canvas views without a workspace header. */
export const COMPACT_OVERLAY_HEIGHT = 36;

const MIN_OVERLAY_HEIGHT = 28;
const MAX_OVERLAY_HEIGHT = 64;
const HEX_COLOR_RE = /^#[0-9a-f]{6}$/i;

export function usesWindowControlsOverlay(platform: NodeJS.Platform = process.platform): boolean {
  return platform === "win32" || platform === "linux";
}

export function windowBackgroundColor(dark: boolean): string {
  return dark ? CHROME_PALETTE.dark.bg : CHROME_PALETTE.light.bg;
}

export function normalizeOverlayHeight(height: unknown, fallback: number): number {
  if (typeof height !== "number" || !Number.isFinite(height)) return fallback;
  return Math.min(MAX_OVERLAY_HEIGHT, Math.max(MIN_OVERLAY_HEIGHT, Math.round(height)));
}

export function resolveTitleBarOverlay(options: {
  dark: boolean;
  surface: WindowChromeSurface;
  height?: number;
}): Required<TitleBarOverlay> {
  const palette = options.dark ? CHROME_PALETTE.dark : CHROME_PALETTE.light;
  const fallbackHeight = options.surface === "header" ? HEADER_OVERLAY_HEIGHT : COMPACT_OVERLAY_HEIGHT;
  return {
    color: options.surface === "header" ? palette.surface : palette.bg,
    symbolColor: palette.symbol,
    height: normalizeOverlayHeight(options.height, fallbackHeight),
  };
}

/** Platform-specific window chrome options for the main workspace window. */
export function mainWindowChromeOptions(
  platform: NodeJS.Platform,
  dark: boolean,
): Pick<
  BrowserWindowConstructorOptions,
  "autoHideMenuBar" | "backgroundColor" | "titleBarOverlay" | "titleBarStyle" | "trafficLightPosition"
> {
  const backgroundColor = windowBackgroundColor(dark);
  if (platform === "darwin") {
    return {
      backgroundColor,
      titleBarStyle: "hiddenInset",
      trafficLightPosition: { x: 8, y: 10 },
    };
  }
  if (usesWindowControlsOverlay(platform)) {
    return {
      backgroundColor,
      autoHideMenuBar: true,
      titleBarStyle: "hidden",
      titleBarOverlay: resolveTitleBarOverlay({ dark, surface: "canvas" }),
    };
  }
  return {
    backgroundColor,
    autoHideMenuBar: true,
  };
}

/** Platform-specific window chrome options for the instance connection dialog. */
export function setupWindowChromeOptions(
  platform: NodeJS.Platform,
  dark: boolean,
): Pick<
  BrowserWindowConstructorOptions,
  "autoHideMenuBar" | "backgroundColor" | "titleBarOverlay" | "titleBarStyle" | "trafficLightPosition"
> {
  const backgroundColor = windowBackgroundColor(dark);
  if (platform === "darwin") {
    return {
      backgroundColor,
      titleBarStyle: "hiddenInset",
      trafficLightPosition: { x: 14, y: 10 },
    };
  }
  if (usesWindowControlsOverlay(platform)) {
    return {
      backgroundColor,
      autoHideMenuBar: true,
      titleBarStyle: "hidden",
      titleBarOverlay: resolveTitleBarOverlay({ dark, surface: "canvas" }),
    };
  }
  return {
    backgroundColor,
    autoHideMenuBar: true,
  };
}

function normalizeHexColor(value: unknown): string | null {
  if (typeof value !== "string") return null;
  const trimmed = value.trim();
  return HEX_COLOR_RE.test(trimmed) ? trimmed.toLowerCase() : null;
}

/** Validates renderer-reported chrome colors and overlay height before applying them natively. */
export function parseWindowChromeUpdate(input: unknown): WindowChromeUpdate | null {
  if (!input || typeof input !== "object") return null;
  const raw = input as Record<string, unknown>;
  const color = normalizeHexColor(raw.color);
  const symbolColor = normalizeHexColor(raw.symbolColor);
  const backgroundColor = normalizeHexColor(raw.backgroundColor);
  if (!color || !symbolColor || !backgroundColor) return null;
  return {
    color,
    symbolColor,
    backgroundColor,
    height: normalizeOverlayHeight(raw.height, COMPACT_OVERLAY_HEIGHT),
  };
}

type ChromeWindow = Pick<BrowserWindow, "isDestroyed" | "setBackgroundColor"> & {
  setTitleBarOverlay?: (options: TitleBarOverlay) => void;
};

/** Applies background color and Windows/Linux title bar overlay styling safely. */
export function applyWindowChrome(
  window: ChromeWindow,
  update: WindowChromeUpdate,
  platform: NodeJS.Platform = process.platform,
): void {
  if (window.isDestroyed()) return;
  window.setBackgroundColor(update.backgroundColor);
  if (!usesWindowControlsOverlay(platform) || typeof window.setTitleBarOverlay !== "function") return;
  try {
    window.setTitleBarOverlay({
      color: update.color,
      symbolColor: update.symbolColor,
      height: update.height,
    });
  } catch {
    // Ignore on window managers where the title bar overlay cannot be updated at runtime.
  }
}
