import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

import {
  applyWindowChrome,
  CHROME_PALETTE,
  COMPACT_OVERLAY_HEIGHT,
  HEADER_OVERLAY_HEIGHT,
  mainWindowChromeOptions,
  parseWindowChromeUpdate,
  resolveTitleBarOverlay,
  setupWindowChromeOptions,
  usesWindowControlsOverlay,
} from "../src/window-chrome";

describe("window chrome configuration", () => {
  it("enables hidden title bar, overlay controls, and hidden menu bar on Windows and Linux", () => {
    for (const platform of ["win32", "linux"] as const) {
      const light = mainWindowChromeOptions(platform, false);
      expect(light).toEqual({
        backgroundColor: CHROME_PALETTE.light.bg,
        autoHideMenuBar: true,
        titleBarStyle: "hidden",
        titleBarOverlay: {
          color: CHROME_PALETTE.light.bg,
          symbolColor: CHROME_PALETTE.light.symbol,
          height: COMPACT_OVERLAY_HEIGHT,
        },
      });

      const dark = mainWindowChromeOptions(platform, true);
      expect(dark).toEqual({
        backgroundColor: CHROME_PALETTE.dark.bg,
        autoHideMenuBar: true,
        titleBarStyle: "hidden",
        titleBarOverlay: {
          color: CHROME_PALETTE.dark.bg,
          symbolColor: CHROME_PALETTE.dark.symbol,
          height: COMPACT_OVERLAY_HEIGHT,
        },
      });
    }
  });

  it("preserves hiddenInset traffic lights on macOS for main and setup windows", () => {
    expect(mainWindowChromeOptions("darwin", false)).toEqual({
      backgroundColor: CHROME_PALETTE.light.bg,
      titleBarStyle: "hiddenInset",
      trafficLightPosition: { x: 8, y: 10 },
    });
    expect(setupWindowChromeOptions("darwin", true)).toEqual({
      backgroundColor: CHROME_PALETTE.dark.bg,
      titleBarStyle: "hiddenInset",
      trafficLightPosition: { x: 14, y: 10 },
    });
  });

  it("applies hidden title bar overlay to the setup window on Windows and Linux", () => {
    expect(setupWindowChromeOptions("win32", false)).toEqual({
      backgroundColor: CHROME_PALETTE.light.bg,
      autoHideMenuBar: true,
      titleBarStyle: "hidden",
      titleBarOverlay: {
        color: CHROME_PALETTE.light.bg,
        symbolColor: CHROME_PALETTE.light.symbol,
        height: COMPACT_OVERLAY_HEIGHT,
      },
    });
    expect(setupWindowChromeOptions("linux", true)).toEqual({
      backgroundColor: CHROME_PALETTE.dark.bg,
      autoHideMenuBar: true,
      titleBarStyle: "hidden",
      titleBarOverlay: {
        color: CHROME_PALETTE.dark.bg,
        symbolColor: CHROME_PALETTE.dark.symbol,
        height: COMPACT_OVERLAY_HEIGHT,
      },
    });
  });

  it("resolves header and canvas overlay surfaces with clamped heights", () => {
    expect(resolveTitleBarOverlay({ dark: false, surface: "header" })).toEqual({
      color: CHROME_PALETTE.light.surface,
      symbolColor: CHROME_PALETTE.light.symbol,
      height: HEADER_OVERLAY_HEIGHT,
    });
    expect(resolveTitleBarOverlay({ dark: true, surface: "header", height: 200 })).toEqual({
      color: CHROME_PALETTE.dark.surface,
      symbolColor: CHROME_PALETTE.dark.symbol,
      height: 64,
    });
    expect(resolveTitleBarOverlay({ dark: false, surface: "canvas", height: 10 })).toEqual({
      color: CHROME_PALETTE.light.bg,
      symbolColor: CHROME_PALETTE.light.symbol,
      height: 28,
    });
  });

  it("reports Window Controls Overlay support only on Windows and Linux", () => {
    expect(usesWindowControlsOverlay("win32")).toBe(true);
    expect(usesWindowControlsOverlay("linux")).toBe(true);
    expect(usesWindowControlsOverlay("darwin")).toBe(false);
  });
});

describe("parseWindowChromeUpdate", () => {
  it("normalizes valid payloads and clamps overlay height", () => {
    expect(
      parseWindowChromeUpdate({
        color: " #FFFFFF ",
        symbolColor: "#4A5650",
        backgroundColor: "#F6F8F5",
        height: 55.4,
      }),
    ).toEqual({
      color: "#ffffff",
      symbolColor: "#4a5650",
      backgroundColor: "#f6f8f5",
      height: 55,
    });

    expect(
      parseWindowChromeUpdate({
        color: "#121f1b",
        symbolColor: "#b4c2bb",
        backgroundColor: "#0c1714",
        height: 120,
      }),
    ).toEqual({
      color: "#121f1b",
      symbolColor: "#b4c2bb",
      backgroundColor: "#0c1714",
      height: 64,
    });
  });

  it("rejects malformed colors and invalid payloads", () => {
    expect(parseWindowChromeUpdate(null)).toBeNull();
    expect(parseWindowChromeUpdate("dark")).toBeNull();
    expect(
      parseWindowChromeUpdate({
        color: "transparent",
        symbolColor: "#4a5650",
        backgroundColor: "#f6f8f5",
        height: 36,
      }),
    ).toBeNull();
    expect(
      parseWindowChromeUpdate({
        color: "#ffffff",
        symbolColor: "#4a5650",
        backgroundColor: "rgb(0,0,0)",
        height: 36,
      }),
    ).toBeNull();
  });
});

describe("applyWindowChrome", () => {
  const sample = {
    color: "#121f1b",
    symbolColor: "#b4c2bb",
    backgroundColor: "#0c1714",
    height: 55,
  };

  it("updates background color and title bar overlay on Windows and Linux", () => {
    for (const platform of ["win32", "linux"] as const) {
      const setBackgroundColor = vi.fn();
      const setTitleBarOverlay = vi.fn();
      applyWindowChrome(
        { isDestroyed: () => false, setBackgroundColor, setTitleBarOverlay },
        sample,
        platform,
      );
      expect(setBackgroundColor).toHaveBeenCalledWith("#0c1714");
      expect(setTitleBarOverlay).toHaveBeenCalledWith({
        color: "#121f1b",
        symbolColor: "#b4c2bb",
        height: 55,
      });
    }
  });

  it("updates only background color on macOS and ignores destroyed windows", () => {
    const setBackgroundColor = vi.fn();
    const setTitleBarOverlay = vi.fn();
    applyWindowChrome(
      { isDestroyed: () => false, setBackgroundColor, setTitleBarOverlay },
      sample,
      "darwin",
    );
    expect(setBackgroundColor).toHaveBeenCalledWith("#0c1714");
    expect(setTitleBarOverlay).not.toHaveBeenCalled();

    setBackgroundColor.mockClear();
    applyWindowChrome(
      { isDestroyed: () => true, setBackgroundColor, setTitleBarOverlay },
      sample,
      "win32",
    );
    expect(setBackgroundColor).not.toHaveBeenCalled();
    expect(setTitleBarOverlay).not.toHaveBeenCalled();
  });

  it("swallows runtime overlay update failures on unsupported window managers", () => {
    const setBackgroundColor = vi.fn();
    const setTitleBarOverlay = vi.fn(() => {
      throw new Error("overlay unavailable");
    });
    expect(() =>
      applyWindowChrome(
        { isDestroyed: () => false, setBackgroundColor, setTitleBarOverlay },
        sample,
        "linux",
      ),
    ).not.toThrow();
    expect(setBackgroundColor).toHaveBeenCalledWith("#0c1714");
  });
});

describe("sandboxed preload compatibility", () => {
  it("keeps preload.ts free of relative module imports so Electron sandbox mode can execute it", () => {
    const source = readFileSync(path.resolve(__dirname, "../src/preload.ts"), "utf8");
    const imports = [...source.matchAll(/^\s*import\s+[\s\S]*?\s+from\s+["']([^"']+)["']/gm)].map((m) => m[1]);
    expect(imports).toEqual(["electron"]);
  });
});
