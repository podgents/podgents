import { contextBridge, ipcRenderer, type IpcRendererEvent } from "electron";

import type { ShieldRenderState } from "./foreground-shield";

/** Exposes only read state, resize reporting, and stop control to the floating shield bar. */
contextBridge.exposeInMainWorld("podgentsShield", {
  getState: () => ipcRenderer.invoke("podgents:shield:get-state") as Promise<ShieldRenderState | null>,
  onState: (listener: (state: ShieldRenderState) => void) => {
    const handler = (_event: IpcRendererEvent, state: ShieldRenderState) => listener(state);
    ipcRenderer.on("podgents:shield:state", handler);
    return () => {
      ipcRenderer.removeListener("podgents:shield:state", handler);
    };
  },
  stop: () => ipcRenderer.invoke("podgents:shield:stop") as Promise<boolean>,
  resize: (pillWidth: number) =>
    ipcRenderer.invoke("podgents:shield:resize", pillWidth) as Promise<void>,
});
