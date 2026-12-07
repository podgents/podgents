import { describe, expect, it } from "vitest";

import {
  detectLinuxDisplayServer,
  extractNumericWindowId,
  matchDesktopCaptureSource,
  resolveDesktopCapturePlan,
} from "../src/stage-capture";

describe("stage-capture", () => {
  it("detects Linux display servers with Wayland taking precedence over X11", () => {
    expect(detectLinuxDisplayServer({ WAYLAND_DISPLAY: "wayland-0", DISPLAY: ":0" })).toBe("wayland");
    expect(detectLinuxDisplayServer({ XDG_SESSION_TYPE: "wayland" })).toBe("wayland");
    expect(detectLinuxDisplayServer({ DISPLAY: ":0" })).toBe("x11");
    expect(detectLinuxDisplayServer({})).toBe("unknown");
  });

  it("extracts matching OS window handles across agent-desktop and Electron formats", () => {
    expect(extractNumericWindowId("w-4521")).toBe("4521");
    expect(extractNumericWindowId("w-0x11a9")).toBe("4521");
    expect(extractNumericWindowId("window:4521:0")).toBe("4521");
    expect(extractNumericWindowId("screen:1:0")).toBeNull();
  });

  it("matches capture sources by window handle first and never picks the stage window itself", () => {
    const sources = [
      { id: "window:100:0", name: "PodGents Live Stage" },
      { id: "window:4521:0", name: "Downloads" },
      { id: "window:9000:0", name: "Finder - Other" },
    ];

    expect(
      matchDesktopCaptureSource(
        { appName: "Finder", windowId: "w-4521", windowTitle: "Something Else" },
        sources,
      ),
    ).toEqual({ id: "window:4521:0", name: "Downloads" });

    expect(
      matchDesktopCaptureSource(
        { appName: "PodGents Live Stage", windowTitle: "PodGents Live Stage" },
        sources,
      ),
    ).toBeNull();

    expect(
      matchDesktopCaptureSource(
        { appName: "Finder", windowTitle: "Downloads" },
        sources,
        new Set(["window:4521:0"]),
      ),
    ).toEqual({ id: "window:9000:0", name: "Finder - Other" });
  });

  it("selects platform-appropriate capture plans for macOS, Windows, and Linux", () => {
    const matched = { id: "window:4521:0", name: "Notes" };

    expect(
      resolveDesktopCapturePlan({
        platform: "darwin",
        screenRecordingState: "denied",
        matchedSource: matched,
      }),
    ).toEqual({ mode: "permission_required", permissionId: "screen_recording" });

    expect(
      resolveDesktopCapturePlan({
        platform: "darwin",
        screenRecordingState: "granted",
        matchedSource: matched,
      }),
    ).toEqual({ mode: "live", sourceId: "window:4521:0", sourceName: "Notes" });

    expect(
      resolveDesktopCapturePlan({
        platform: "win32",
        matchedSource: matched,
      }),
    ).toEqual({ mode: "live", sourceId: "window:4521:0", sourceName: "Notes" });

    expect(
      resolveDesktopCapturePlan({
        platform: "linux",
        env: { DISPLAY: ":0" },
        matchedSource: matched,
      }),
    ).toEqual({ mode: "live", sourceId: "window:4521:0", sourceName: "Notes" });

    expect(
      resolveDesktopCapturePlan({
        platform: "linux",
        env: { WAYLAND_DISPLAY: "wayland-0", DISPLAY: ":0" },
        matchedSource: matched,
      }),
    ).toEqual({ mode: "wayland_picker" });

    expect(
      resolveDesktopCapturePlan({
        platform: "win32",
        matchedSource: null,
      }),
    ).toEqual({ mode: "fallback_stage" });
  });
});
