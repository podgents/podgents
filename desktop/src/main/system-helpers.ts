import { desktopCapturer, shell } from "electron";
import { execFile } from "node:child_process";
import path from "node:path";
import { promisify } from "node:util";

import type { DesktopPermissionId } from "../permissions";

const execFileAsync = promisify(execFile);

/** Returns the parent directory of the running PodGents.app bundle so upgrades replace it in place. */
export function currentInstallDir(): string {
  const resourcesPath = typeof process.resourcesPath === "string" ? process.resourcesPath : "";
  if (resourcesPath) {
    const appBundle = path.resolve(resourcesPath, "..", "..");
    if (appBundle.endsWith(".app")) return path.dirname(appBundle);
  }
  return "/Applications";
}

export function isWebUrl(url: string): boolean {
  return /^https?:\/\//i.test(url);
}

export function isPermissionId(value: unknown): value is DesktopPermissionId {
  return value === "notifications" || value === "accessibility" || value === "screen_recording";
}

export async function openExternal(url: string): Promise<void> {
  if (!/^(https?|mailto):/i.test(url)) return;
  try {
    await shell.openExternal(url);
  } catch (error) {
    console.error("desktop: cannot open external url", error);
  }
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => {
    const timer = setTimeout(resolve, ms);
    timer.unref?.();
  });
}

/** Triggers a lightweight macOS screen capture query so PodGents appears in Screen Recording settings. */
export async function triggerMacScreenRecordingPrompt(): Promise<void> {
  if (process.platform !== "darwin") return;
  try {
    await Promise.race([
      desktopCapturer
        .getSources({ types: ["screen"], thumbnailSize: { width: 1, height: 1 } })
        .catch(() => []),
      delay(400),
    ]);
  } catch {
    // Ignore probe errors; System Settings opens right after so the user can toggle access.
  }
}

/** Opens native OS Privacy/System Settings URLs, raising macOS System Settings reliably first. */
export async function openSystemSettingsUrl(url: string): Promise<void> {
  if (!/^(x-apple\.systempreferences|ms-settings):/i.test(url)) return;
  if (process.platform === "darwin" && /^x-apple\.systempreferences:/i.test(url)) {
    try {
      await execFileAsync("/usr/bin/open", ["-b", "com.apple.systempreferences"], { timeout: 2_000 }).catch(
        () => undefined,
      );
      await delay(150);
      await execFileAsync("/usr/bin/open", [url], { timeout: 2_000 });
      return;
    } catch (error) {
      console.error("desktop: open failed for system settings url, falling back to shell", error);
    }
  }
  try {
    await shell.openExternal(url, { activate: true });
  } catch (error) {
    console.error("desktop: cannot open system settings url", error);
  }
}
