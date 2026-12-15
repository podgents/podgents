import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron";

import type { StagePresentation } from "./lib/store";
import type { DesktopCapturePlan } from "./stage-capture";
import type { StageMode, StageRenderState } from "./stage-window";

/** Exposes only the live stage controls to the embedded or floating stage renderer. */
contextBridge.exposeInMainWorld("podgentsStage", {
  getState: () => ipcRenderer.invoke("podgents:stage:get-state") as Promise<StageRenderState | null>,
  onState: (listener: (state: StageRenderState) => void) => {
    const handler = (_event: IpcRendererEvent, state: StageRenderState) => listener(state);
    ipcRenderer.on("podgents:stage:state", handler);
    return () => {
      ipcRenderer.removeListener("podgents:stage:state", handler);
    };
  },
  setMode: (mode: StageMode) =>
    ipcRenderer.invoke("podgents:stage:set-mode", mode) as Promise<StageRenderState | null>,
  setPresentation: (presentation: StagePresentation) =>
    ipcRenderer.invoke("podgents:stage:set-presentation", presentation) as Promise<StageRenderState | null>,
  selectSession: (sessionId: string) =>
    ipcRenderer.invoke("podgents:stage:select-session", sessionId) as Promise<StageRenderState | null>,
  hide: () => ipcRenderer.invoke("podgents:stage:hide") as Promise<boolean>,
  setInteracting: (active: boolean) =>
    ipcRenderer.invoke("podgents:stage:interacting", active) as Promise<boolean>,
  refreshCapture: () =>
    ipcRenderer.invoke("podgents:stage:refresh-capture") as Promise<DesktopCapturePlan | null>,
  requestScreenRecording: () =>
    ipcRenderer.invoke("podgents:stage:request-screen-recording") as Promise<boolean>,
  focusDesktopApp: () => ipcRenderer.invoke("podgents:stage:focus-desktop-app") as Promise<boolean>,
  approveForeground: (id?: string) =>
    ipcRenderer.invoke("podgents:stage:approve-foreground", id) as Promise<boolean>,
  denyForeground: (id?: string) =>
    ipcRenderer.invoke("podgents:stage:deny-foreground", id) as Promise<boolean>,
  reclaimForeground: () => ipcRenderer.invoke("podgents:stage:reclaim-foreground") as Promise<boolean>,
  openExternal: (url: string) =>
    ipcRenderer.invoke("podgents:stage:open-external", url) as Promise<boolean>,
  openTopic: (topicId: string) =>
    ipcRenderer.invoke("podgents:stage:open-topic", topicId) as Promise<boolean>,
});
