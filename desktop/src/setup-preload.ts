import { contextBridge, ipcRenderer } from "electron";

interface SetupConnectResult {
  ok: boolean;
  error?: "invalid" | "not_podgents" | "unreachable";
}

let version = "";
let platform = "";
try {
  const info = ipcRenderer.sendSync("podgents:info") as { version?: unknown; platform?: unknown } | undefined;
  if (info && typeof info.version === "string") version = info.version;
  if (info && typeof info.platform === "string") platform = info.platform;
} catch {
  /* The footer omits the version when it cannot be read. */
}

contextBridge.exposeInMainWorld("podgentsSetup", {
  version,
  platform,
  connect: (url: string) => ipcRenderer.invoke("podgents:setup:connect", url) as Promise<SetupConnectResult>,
  close: () => ipcRenderer.invoke("podgents:setup:close") as Promise<void>,
});
