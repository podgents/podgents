import { describe, expect, it } from "vitest";

import {
  detectLinuxDisplayServer,
  extractNumericWindowId,
  matchDesktopCaptureSource,
  matchDesktopScreenSource,
  parseAgentDesktopWindows,
  resolveDesktopCapturePlan,
  selectBestDesktopWindow,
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

  it("ignores screen sources during window matching and selects display fallback separately", () => {
    const sources = [
      { id: "screen:0:0", name: "Built-in Retina Display" },
      { id: "window:100:0", name: "PodGents Live Stage" },
    ];
    expect(matchDesktopCaptureSource({ appName: "Built-in" }, sources)).toBeNull();
    expect(matchDesktopScreenSource(sources)).toEqual({ id: "screen:0:0", name: "Built-in Retina Display" });
    expect(
      resolveDesktopCapturePlan({
        platform: "darwin",
        screenRecordingState: "granted",
        matchedSource: sources[0]!,
        sourceScope: "screen",
      }),
    ).toEqual({
      mode: "live",
      sourceId: "screen:0:0",
      sourceName: "Built-in Retina Display",
      scope: "screen",
    });
  });

  it("parses agent-desktop 1.4 list-windows arrays and picks the best non-stage visible window", () => {
    const raw = JSON.stringify({
      ok: true,
      command: "list-windows",
      data: [
        {
          id: "w-10",
          app_name: "PodGents",
          title: "PodGents Live Stage",
          pid: 100,
          is_focused: true,
          visible: true,
          accessible: true,
          bounds: { x: 0, y: 0, width: 344, height: 228 },
        },
        {
          id: "w-20",
          app_name: "Notes",
          title: "",
          pid: 200,
          is_focused: false,
          visible: true,
          accessible: true,
          bounds: { x: 0, y: 0, width: 400, height: 300 },
        },
        {
          id: "w-21",
          app_name: "Notes",
          title: "Weekly Plan",
          pid: 200,
          is_focused: false,
          visible: true,
          accessible: true,
          bounds: { x: 100, y: 100, width: 900, height: 700 },
        },
      ],
    });
    const parsed = parseAgentDesktopWindows(raw);
    expect(parsed).toHaveLength(3);
    expect(selectBestDesktopWindow(parsed, { appName: "Notes" })?.id).toBe("w-21");
    expect(selectBestDesktopWindow(parsed, { windowId: "w-20" })?.id).toBe("w-20");
    expect(selectBestDesktopWindow(parsed, { appName: "PodGents", windowTitle: "PodGents Live Stage" })).toBeNull();
  });

  it("excludes foreground shield backdrop and bar windows from capture matching and window selection", () => {
    const sources = [
      { id: "window:101:0", name: "PodGents Foreground Shield" },
      { id: "window:102:0", name: "PodGents Foreground Shield Bar" },
      { id: "window:303:0", name: "Notes" },
    ];
    expect(matchDesktopCaptureSource({ appName: "PodGents Foreground Shield" }, sources)).toBeNull();
    expect(matchDesktopCaptureSource({ appName: "Notes" }, sources)).toEqual({
      id: "window:303:0",
      name: "Notes",
    });

    const windows = parseAgentDesktopWindows(
      JSON.stringify({
        ok: true,
        data: [
          {
            id: "w-101",
            app_name: "PodGents",
            title: "PodGents Foreground Shield",
            is_focused: true,
            visible: true,
            accessible: true,
            bounds: { x: 0, y: 0, width: 1440, height: 900 },
          },
          {
            id: "w-102",
            app_name: "PodGents",
            title: "PodGents Foreground Shield Bar",
            is_focused: true,
            visible: true,
            accessible: true,
            bounds: { x: 600, y: 36, width: 240, height: 56 },
          },
        ],
      }),
    );
    expect(selectBestDesktopWindow(windows, { appName: "PodGents" })).toBeNull();
  });
});
