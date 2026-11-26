/** One system banner request sent by the web client. */
export interface NotificationInput {
  id: string;
  title: string;
  body: string;
  link: string;
  workspaceId: string;
}

export interface NotificationBanner {
  on(event: "click" | "close" | "failed" | "show", listener: (...args: unknown[]) => void): void;
  show(): void;
}

export interface NotificationShowResult {
  ok: boolean;
  error?: string;
}

const MAX_RETAINED_BANNERS = 10;
const VERIFY_SETTLE_MS = 1_500;

export interface NotificationBackend {
  isSupported(): boolean;
  create(options: { title: string; body: string }): NotificationBanner;
}

function boundedText(value: unknown, max: number): string {
  return typeof value === "string" ? value.trim().slice(0, max) : "";
}

/** Accepts only the fields the shell needs and caps their size. */
export function parseNotificationInput(value: unknown): NotificationInput | null {
  if (typeof value !== "object" || value === null) return null;
  const record = value as Record<string, unknown>;
  const id = boundedText(record.id, 80);
  const title = boundedText(record.title, 200);
  if (!id || !title) return null;
  return {
    id,
    title,
    body: boundedText(record.body, 500),
    link: boundedText(record.link, 500),
    workspaceId: boundedText(record.workspaceId, 64),
  };
}

/**
 * System banners owned by the desktop shell. The renderer only asks for a banner; clicking it
 * brings the window back and is handed to the web client as a navigation target.
 */
export class SystemNotifications {
  private readonly banners = new Set<NotificationBanner>();
  private lastFailure: string | null = null;
  private confirmed = false;

  constructor(
    private readonly backend: NotificationBackend,
    private readonly activate: (input: NotificationInput) => void,
  ) {}

  isSupported(): boolean {
    return this.backend.isSupported();
  }

  lastError(): string | null {
    return this.lastFailure;
  }

  hasShown(): boolean {
    return this.confirmed;
  }

  show(value: unknown): boolean {
    return this.present(value) !== null;
  }

  /** Shows a banner and waits briefly for OS delivery confirmation or failure. */
  async showAndVerify(value: unknown, settleMs = VERIFY_SETTLE_MS): Promise<NotificationShowResult> {
    const input = parseNotificationInput(value);
    if (!input) return { ok: false, error: "invalid_input" };
    if (!this.backend.isSupported()) return { ok: false, error: "unsupported" };

    return new Promise<NotificationShowResult>((resolve) => {
      let finished = false;
      const done = (result: NotificationShowResult) => {
        if (finished) return;
        finished = true;
        clearTimeout(timer);
        resolve(result);
      };
      const timer = setTimeout(() => {
        done({ ok: false, error: "timeout" });
      }, settleMs);
      timer.unref?.();

      const banner = this.createBanner(input, {
        onShow: () => done({ ok: true }),
        onFailed: (error) => done({ ok: false, error: error || "failed" }),
      });
      if (!banner) {
        done({ ok: false, error: "create_failed" });
      }
    });
  }

  private present(value: unknown): NotificationBanner | null {
    const input = parseNotificationInput(value);
    if (!input || !this.backend.isSupported()) return null;
    return this.createBanner(input);
  }

  private createBanner(
    input: NotificationInput,
    callbacks?: { onShow?: () => void; onFailed?: (error: string) => void },
  ): NotificationBanner | null {
    let banner: NotificationBanner;
    try {
      banner = this.backend.create({ title: input.title, body: input.body });
    } catch (error) {
      this.lastFailure = error instanceof Error ? error.message : String(error);
      return null;
    }

    // Keep recent native banners alive so a click still reaches the renderer on every platform.
    this.banners.add(banner);
    banner.on("close", () => this.banners.delete(banner));
    banner.on("show", () => {
      this.confirmed = true;
      this.lastFailure = null;
      callbacks?.onShow?.();
    });
    banner.on("failed", (_event, reason) => {
      this.banners.delete(banner);
      const message = typeof reason === "string" && reason.trim() ? reason.trim() : "notification_failed";
      this.lastFailure = message;
      callbacks?.onFailed?.(message);
    });
    while (this.banners.size > MAX_RETAINED_BANNERS) {
      const oldest = this.banners.values().next().value;
      if (!oldest) break;
      this.banners.delete(oldest);
    }
    banner.on("click", () => this.activate(input));
    try {
      banner.show();
    } catch (error) {
      this.banners.delete(banner);
      const message = error instanceof Error ? error.message : String(error);
      this.lastFailure = message;
      callbacks?.onFailed?.(message);
      return null;
    }
    return banner;
  }
}
