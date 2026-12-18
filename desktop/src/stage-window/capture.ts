import { desktopCapturer, type Session } from "electron";

import type { ForegroundStageState } from "../foreground-gate";
import {
  isInternalOverlayTitle,
  matchDesktopCaptureSource,
  matchDesktopScreenSource,
  resolveDesktopCapturePlan,
  type CaptureSourceScope,
  type DesktopCapturePlan,
} from "../stage-capture";
import type { StageSession } from "../stage-watcher";
import type { StageWindowControllerOptions } from "./types";

const CAPTURE_REFRESH_INTERVAL_MS = 3_000;

export interface StageCaptureCoordinatorDeps {
  platform: NodeJS.Platform;
  opts: StageWindowControllerOptions;
  selectedSession: () => StageSession | null;
  getForeground: () => ForegroundStageState | null;
  getOwnMediaSourceId: () => string;
  getFloatingWebContentsId: () => number;
  shouldPollCapture: () => boolean;
  onCapturePlanChanged: () => void;
}

/** Coordinates desktop capture source discovery, session display-media handlers, and WS auth headers. */
export class StageCaptureCoordinator {
  private capturePlan: DesktopCapturePlan | null = null;
  private captureTimer: ReturnType<typeof setInterval> | null = null;
  private captureRefreshInFlight: Promise<boolean> | null = null;
  private displayMediaConfigured = false;
  private webRequestConfigured = false;

  constructor(private readonly deps: StageCaptureCoordinatorDeps) {}

  currentPlan(): DesktopCapturePlan | null {
    return this.capturePlan;
  }

  startLoop(): void {
    if (this.captureTimer) return;
    this.captureTimer = setInterval(() => {
      if (!this.deps.shouldPollCapture()) return;
      const selected = this.deps.selectedSession();
      const fg = this.deps.getForeground();
      const hasForegroundTarget = fg?.kind === "pending" || fg?.kind === "active";
      if (selected?.kind !== "desktop" && !hasForegroundTarget) return;
      void this.refreshPlan().then((changed) => {
        if (changed) this.deps.onCapturePlanChanged();
      });
    }, CAPTURE_REFRESH_INTERVAL_MS);
    this.captureTimer.unref?.();
  }

  stopLoop(): void {
    if (!this.captureTimer) return;
    clearInterval(this.captureTimer);
    this.captureTimer = null;
  }

  refreshPlan(): Promise<boolean> {
    if (this.captureRefreshInFlight) {
      return this.captureRefreshInFlight;
    }
    const pending = this.computePlan().finally(() => {
      if (this.captureRefreshInFlight === pending) {
        this.captureRefreshInFlight = null;
      }
    });
    this.captureRefreshInFlight = pending;
    return pending;
  }

  configureDisplayMedia(targetSession: Session): void {
    if (this.displayMediaConfigured) return;
    this.displayMediaConfigured = true;
    try {
      if (typeof targetSession.setDisplayMediaRequestHandler !== "function") return;
      targetSession.setDisplayMediaRequestHandler(
        async (request, callback) => {
          const originUrl = request.frame?.url ?? "";
          if (!originUrl.startsWith("file://")) {
            callback({});
            return;
          }
          try {
            const sources = await desktopCapturer.getSources({
              types: ["window", "screen"],
              thumbnailSize: { width: 0, height: 0 },
              fetchWindowIcons: false,
            });
            const selected = this.deps.selectedSession();
            const exclude = this.excludedMediaSourceIds();
            const matched =
              selected && selected.kind === "desktop"
                ? matchDesktopCaptureSource(selected, sources, exclude)
                : null;
            const fallback =
              matched ?? sources.find((item) => !exclude.has(item.id) && !isInternalOverlayTitle(item.name));
            if (fallback) {
              callback({ video: fallback });
              return;
            }
          } catch {
            /* Fall through and cancel the request cleanly. */
          }
          callback({});
        },
        this.deps.platform === "linux" ? { useSystemPicker: true } : undefined,
      );
    } catch {
      /* Older Electron builds without system picker support fall back to getUserMedia sources. */
    }
  }

  /**
   * Strips the opaque `Origin: null` header sent by `file://` pages on loopback WebSocket upgrades
   * so agent-browser and virtual desktop loopback streams accept connections from the isolated stage.
   */
  configureLoopbackStreamHeaders(targetSession: Session): void {
    if (this.webRequestConfigured) return;
    this.webRequestConfigured = true;
    try {
      if (typeof targetSession.webRequest?.onBeforeSendHeaders !== "function") return;
      targetSession.webRequest.onBeforeSendHeaders(
        { urls: ["ws://127.0.0.1/*", "ws://localhost/*"] },
        (details, callback) => {
          const floatingId = this.deps.getFloatingWebContentsId();
          if (details.webContentsId !== floatingId) {
            callback({ requestHeaders: details.requestHeaders });
            return;
          }
          const headers = { ...details.requestHeaders };
          for (const key of Object.keys(headers)) {
            if (key.toLowerCase() === "origin") {
              delete headers[key];
            }
          }
          const auth = this.deps.opts.getVirtualDesktopStreamAuth?.();
          if (auth && details.url.startsWith(`ws://127.0.0.1:${auth.port}/`)) {
            headers.Authorization = `Bearer ${auth.token}`;
          }
          callback({ requestHeaders: headers });
        },
      );
    } catch {
      /* Ignore if webRequest interception is unavailable in the Electron runtime. */
    }
  }

  private async computePlan(): Promise<boolean> {
    const prevKey = this.capturePlan ? JSON.stringify(this.capturePlan) : "";
    const selected = this.deps.selectedSession();
    const fg = this.deps.getForeground();
    const fgTarget =
      fg && (fg.kind === "pending" || fg.kind === "active")
        ? { appName: fg.appName, windowId: fg.windowId, windowTitle: fg.windowTitle }
        : null;
    const desktopTarget =
      selected?.kind === "desktop"
        ? selected
        : fgTarget && !selected
          ? fgTarget
          : fgTarget && (fgTarget.windowId || (fgTarget.appName && fgTarget.appName.toLowerCase() !== "desktop"))
            ? fgTarget
            : null;
    if (!desktopTarget) {
      this.capturePlan = null;
      return prevKey !== "";
    }

    const screenRecordingState =
      this.deps.platform === "darwin"
        ? await this.deps.opts.getScreenRecordingState().catch(() => "prompt" as const)
        : "granted";

    let matchedSource = null;
    let sourceScope: CaptureSourceScope | undefined;
    if (this.deps.platform !== "darwin" || screenRecordingState === "granted") {
      try {
        const sources = await desktopCapturer.getSources({
          types: ["window", "screen"],
          thumbnailSize: { width: 0, height: 0 },
          fetchWindowIcons: false,
        });
        const exclude = this.excludedMediaSourceIds();
        const windowMatch = matchDesktopCaptureSource(desktopTarget, sources, exclude);
        if (windowMatch) {
          matchedSource = windowMatch;
          sourceScope = "window";
        } else {
          const screenMatch = matchDesktopScreenSource(sources, exclude);
          if (screenMatch) {
            matchedSource = screenMatch;
            sourceScope = "screen";
          }
        }
      } catch {
        matchedSource = null;
      }
    }

    this.capturePlan = resolveDesktopCapturePlan({
      platform: this.deps.platform,
      env: process.env,
      screenRecordingState,
      matchedSource,
      sourceScope,
    });
    const nextKey = this.capturePlan ? JSON.stringify(this.capturePlan) : "";
    return nextKey !== prevKey;
  }

  private excludedMediaSourceIds(): Set<string> {
    const exclude = new Set<string>();
    const ownId = this.deps.getOwnMediaSourceId();
    if (ownId) exclude.add(ownId);
    for (const id of this.deps.opts.extraExcludedMediaSourceIds?.() ?? []) {
      if (id) exclude.add(id);
    }
    return exclude;
  }
}
