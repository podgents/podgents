import { Menu, nativeImage, Tray, type MenuItemConstructorOptions, type NativeImage } from "electron";
import fs from "node:fs";
import path from "node:path";

import type { DesktopMessages } from "./messages";

export interface TrayLike {
  setToolTip(toolTip: string): void;
  setContextMenu(menu: Electron.Menu | null): void;
  on(event: "click", listener: () => void): unknown;
  isDestroyed?(): boolean;
  destroy(): void;
}

export interface AppTrayOptions {
  platform: NodeJS.Platform;
  appPath: string;
  messages: DesktopMessages;
  onShowWindow: () => void;
  onOpenSettings: () => void;
  onCheckForUpdates: () => void;
  onQuit: () => void;
  /** Overrides tray creation in unit tests. */
  createTray?: (icon: NativeImage) => TrayLike;
  /** Overrides menu building in unit tests. */
  buildMenu?: (template: MenuItemConstructorOptions[]) => Electron.Menu;
  /** Overrides image loading in unit tests. */
  loadImage?: (iconPath: string) => NativeImage;
  /** Overrides file existence checks in unit tests. */
  existsSync?: (filePath: string) => boolean;
}

/** Loads the platform-appropriate tray icon (monochrome template on macOS, full color elsewhere). */
export function resolveTrayIcon(
  appPath: string,
  platform: NodeJS.Platform,
  loadImage: (iconPath: string) => NativeImage = (iconPath) => nativeImage.createFromPath(iconPath),
  existsSync: (filePath: string) => boolean = fs.existsSync,
): NativeImage {
  const buildDir = path.join(appPath, "build");
  if (platform === "darwin") {
    const templatePath = path.join(buildDir, "trayTemplate.png");
    if (existsSync(templatePath)) {
      const image = loadImage(templatePath);
      image.setTemplateImage(true);
      return image;
    }
    const fallback = loadImage(path.join(buildDir, "icon.png")).resize({ width: 18, height: 18, quality: "best" });
    fallback.setTemplateImage(true);
    return fallback;
  }
  return loadImage(path.join(buildDir, "icon.png")).resize({ width: 32, height: 32, quality: "best" });
}

/**
 * Manages the OS system tray / menu bar icon so users can reopen a hidden window or quit cleanly
 * while the desktop shell and local runtime stay running in the background.
 */
export class AppTrayController {
  private tray: TrayLike | null = null;

  constructor(private readonly opts: AppTrayOptions) {}

  start(): boolean {
    if (this.tray) return true;
    const buildMenu = this.opts.buildMenu ?? ((template) => Menu.buildFromTemplate(template));
    const createTray = this.opts.createTray ?? ((icon) => new Tray(icon));

    try {
      const icon = resolveTrayIcon(this.opts.appPath, this.opts.platform, this.opts.loadImage, this.opts.existsSync);
      const tray = createTray(icon);
      tray.setToolTip("PodGents");
      tray.setContextMenu(buildMenu(this.menuTemplate()));
      // On Windows and Linux, single-clicking the tray icon restores the main window immediately.
      if (this.opts.platform !== "darwin") {
        tray.on("click", () => this.opts.onShowWindow());
      }
      this.tray = tray;
      return true;
    } catch (error) {
      console.error("desktop: failed to initialize system tray", error);
      return false;
    }
  }

  dispose(): void {
    const tray = this.tray;
    this.tray = null;
    if (!tray) return;
    try {
      if (!tray.isDestroyed?.()) tray.destroy();
    } catch {
      /* Ignore tray teardown errors during app shutdown. */
    }
  }

  private menuTemplate(): MenuItemConstructorOptions[] {
    const { messages } = this.opts;
    return [
      { label: messages.showWindow, click: () => this.opts.onShowWindow() },
      { label: messages.settings, click: () => this.opts.onOpenSettings() },
      { label: messages.checkUpdates, click: () => this.opts.onCheckForUpdates() },
      { type: "separator" },
      { label: messages.quitApp, click: () => this.opts.onQuit() },
    ];
  }
}
