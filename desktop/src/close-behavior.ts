export interface ClosableMainWindow {
  isDestroyed(): boolean;
  isFullScreen?(): boolean;
  setFullScreen?(flag: boolean): void;
  once?(event: "leave-full-screen", listener: () => void): void;
  hide(): void;
}

export interface CloseBehaviorOptions {
  platform: NodeJS.Platform;
  /** Hide the main window instead of quitting on close; defaults to true. */
  initialCloseToBackground?: boolean;
  onPersist?: (enabled: boolean) => void;
}

/**
 * Coordinates main-window close interception and explicit app quit transitions.
 * Intercepts normal window close to hide in the background when enabled, while allowing
 * explicit quit, updater restarts, and OS shutdowns to close cleanly.
 */
export class CloseBehaviorController {
  private closeToBackground: boolean;
  private trayAvailable = true;
  private quitting = false;

  constructor(private readonly opts: CloseBehaviorOptions) {
    this.closeToBackground = opts.initialCloseToBackground !== false;
  }

  isCloseToBackground(): boolean {
    return this.closeToBackground;
  }

  setCloseToBackground(enabled: boolean): boolean {
    this.closeToBackground = enabled;
    this.opts.onPersist?.(enabled);
    return this.closeToBackground;
  }

  /** Records whether a system tray icon is available during this session without changing the saved setting. */
  setTrayAvailable(available: boolean): void {
    this.trayAvailable = available;
  }

  markQuitting(): void {
    this.quitting = true;
  }

  isQuitting(): boolean {
    return this.quitting;
  }

  /** Hides the main window on user-initiated close when close-to-background is enabled and a tray is available. */
  handleMainWindowClose(event: { preventDefault(): void }, window: ClosableMainWindow): "hidden" | "close" {
    if (this.quitting || !this.effectiveCloseToBackground()) return "close";
    event.preventDefault();
    if (window.isDestroyed()) return "hidden";
    // Hiding a macOS fullscreen window directly leaves an empty black Space; exit fullscreen first.
    if (
      this.opts.platform === "darwin" &&
      window.isFullScreen?.() &&
      typeof window.setFullScreen === "function" &&
      typeof window.once === "function"
    ) {
      window.once("leave-full-screen", () => {
        if (!this.quitting && !window.isDestroyed()) {
          window.hide();
        }
      });
      window.setFullScreen(false);
      return "hidden";
    }
    window.hide();
    return "hidden";
  }

  /** Returns true when closing the main window should terminate the app instead of staying alive. */
  shouldQuitOnMainWindowClosed(): boolean {
    return !this.quitting && !this.effectiveCloseToBackground();
  }

  /** Returns true when the app should exit after all BrowserWindows are closed. */
  shouldQuitOnAllWindowsClosed(): boolean {
    if (this.quitting || !this.effectiveCloseToBackground()) return true;
    return this.opts.platform !== "darwin";
  }

  private effectiveCloseToBackground(): boolean {
    return this.closeToBackground && this.trayAvailable;
  }
}
