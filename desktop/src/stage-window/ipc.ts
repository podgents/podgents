import { ipcMain, shell } from "electron";

import type { ForegroundStageState } from "../foreground-gate";
import type { StagePresentation } from "../lib/store";
import { focusDesktopTargetWindow, type DesktopCapturePlan } from "../stage-capture";
import type { StageSession } from "../stage-watcher";
import type { StageMode, StageRenderState, StageWindowControllerOptions } from "./types";

export interface StageIpcDelegate {
  isStageSender: (sender: Electron.WebContents) => boolean;
  renderStateForSender: (sender: Electron.WebContents) => StageRenderState;
  refreshCapturePlan: () => Promise<boolean>;
  getCapturePlan: () => DesktopCapturePlan | null;
  pushRenderState: () => void;
  applyMode: (mode: Exclude<StageMode, "hidden">, activate: boolean) => void;
  hide: (userInitiated: boolean) => void;
  setPresentation: (presentation: StagePresentation, userInitiated: boolean) => void;
  selectSessionIfPresent: (sessionId: string) => Promise<void>;
  getForeground: () => ForegroundStageState | null;
  setInteracting: (active: boolean) => boolean;
  selectedSession: () => StageSession | null;
  opts: StageWindowControllerOptions;
}

/** Registers stage-local IPC handlers for the isolated floating stage window. */
export function registerStageIpcHandlers(delegate: StageIpcDelegate): void {
  const { isStageSender, opts } = delegate;

  ipcMain.handle("podgents:stage:get-state", async (event) => {
    if (!isStageSender(event.sender)) return null;
    await delegate.refreshCapturePlan();
    return delegate.renderStateForSender(event.sender);
  });

  ipcMain.handle("podgents:stage:set-mode", (event, nextMode: unknown) => {
    if (!isStageSender(event.sender)) return null;
    if (nextMode === "mini" || nextMode === "expanded" || nextMode === "collapsed") {
      delegate.applyMode(nextMode, true);
    } else if (nextMode === "hidden") {
      delegate.hide(true);
    }
    return delegate.renderStateForSender(event.sender);
  });

  ipcMain.handle("podgents:stage:set-presentation", (event, nextPresentation: unknown) => {
    if (!isStageSender(event.sender)) return null;
    if (nextPresentation === "embedded" || nextPresentation === "floating") {
      delegate.setPresentation(nextPresentation, true);
    }
    return delegate.renderStateForSender(event.sender);
  });

  ipcMain.handle("podgents:stage:select-session", async (event, sessionId: unknown) => {
    if (!isStageSender(event.sender) || typeof sessionId !== "string") return null;
    await delegate.selectSessionIfPresent(sessionId);
    return delegate.renderStateForSender(event.sender);
  });

  ipcMain.handle("podgents:stage:hide", (event) => {
    if (!isStageSender(event.sender)) return false;
    const fg = delegate.getForeground();
    if (fg?.kind === "pending") {
      opts.onDenyForeground?.(fg.id);
    }
    delegate.hide(true);
    return true;
  });

  ipcMain.handle("podgents:stage:interacting", (event, active: unknown) => {
    if (!isStageSender(event.sender)) return false;
    return delegate.setInteracting(active === true);
  });

  ipcMain.handle("podgents:stage:approve-foreground", async (event, id: unknown) => {
    if (!isStageSender(event.sender)) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return (await opts.onApproveForeground?.(requestId)) ?? false;
  });

  ipcMain.handle("podgents:stage:deny-foreground", (event, id: unknown) => {
    if (!isStageSender(event.sender)) return false;
    const requestId = typeof id === "string" && id.trim() ? id.trim() : undefined;
    return opts.onDenyForeground?.(requestId) ?? false;
  });

  ipcMain.handle("podgents:stage:reclaim-foreground", async (event) => {
    if (!isStageSender(event.sender)) return false;
    return (await opts.onReclaimForeground?.()) ?? false;
  });

  ipcMain.handle("podgents:stage:refresh-capture", async (event) => {
    if (!isStageSender(event.sender)) return null;
    await delegate.refreshCapturePlan();
    delegate.pushRenderState();
    return delegate.getCapturePlan();
  });

  ipcMain.handle("podgents:stage:request-screen-recording", async (event) => {
    if (!isStageSender(event.sender)) return false;
    await opts.requestScreenRecordingPermission();
    await delegate.refreshCapturePlan();
    delegate.pushRenderState();
    return true;
  });

  ipcMain.handle("podgents:stage:focus-desktop-app", async (event) => {
    if (!isStageSender(event.sender)) return false;
    const selected = delegate.selectedSession();
    if (!selected || selected.kind !== "desktop") return false;
    return focusDesktopTargetWindow({
      binary: opts.agentDesktopBinary,
      home: opts.agentDesktopHome,
      windowId: selected.windowId,
      appName: selected.appName,
      windowTitle: selected.windowTitle,
    });
  });

  ipcMain.handle("podgents:stage:open-external", async (event, url: unknown) => {
    if (!isStageSender(event.sender) || typeof url !== "string") return false;
    if (!/^https?:\/\//i.test(url)) return false;
    try {
      await shell.openExternal(url);
      return true;
    } catch {
      return false;
    }
  });

  ipcMain.handle("podgents:stage:open-topic", (event, topicId: unknown) => {
    if (!isStageSender(event.sender) || typeof topicId !== "string") return false;
    const trimmed = topicId.trim();
    if (!trimmed) return false;
    opts.onOpenTopic?.(trimmed);
    return true;
  });
}
