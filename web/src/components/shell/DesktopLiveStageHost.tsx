import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type PointerEvent as ReactPointerEvent,
  type ReactNode,
} from "react";
import { ArrowRight, Check, ExternalLink } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { foregroundCommandLabel } from "@/components/topics/ForegroundRequestCard";
import { Button } from "@/components/ui/button";
import { useNow } from "@/hooks/useNow";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import {
  desktopLiveStageBridge,
  type DesktopLiveStageEmbeddedBounds,
  type DesktopLiveStagePresentation,
  type DesktopLiveStageSessionKind,
  type DesktopLiveStageStatus,
} from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

const EMBEDDED_WIDTH_KEY = "podgents.liveStage.embeddedWidth";
const DEFAULT_EMBEDDED_WIDTH = 448;
const MIN_EMBEDDED_WIDTH = 340;
const MAX_EMBEDDED_WIDTH = 640;
const EMBEDDED_HEADER_HEIGHT = 42;
const EMBEDDED_ASPECT_RATIO = 10 / 16;

const OCCLUSION_SELECTOR = [
  '[data-slot="dialog-overlay"]',
  '[data-slot="sheet-overlay"]',
  '[data-slot="alert-dialog-overlay"]',
  '[data-radix-popper-content-wrapper]',
  '[role="dialog"][aria-modal="true"]',
].join(",");

interface DesktopLiveStageContextValue {
  supported: boolean;
  status: DesktopLiveStageStatus | null;
  busy: boolean;
  open: (mode?: "mini" | "expanded") => Promise<void>;
  hide: () => Promise<void>;
  toggle: () => Promise<void>;
  setPresentation: (presentation: DesktopLiveStagePresentation) => Promise<void>;
  approveForeground: (id?: string) => Promise<boolean>;
  denyForeground: (id?: string) => Promise<boolean>;
  reclaimForeground: () => Promise<boolean>;
  registerInlineForegroundPrompt: (id: string) => () => void;
  hasInlineForegroundPrompt: (id: string) => boolean;
  reportEmbeddedBounds: (bounds: DesktopLiveStageEmbeddedBounds | null) => void;
}

const DesktopLiveStageContext = createContext<DesktopLiveStageContextValue | null>(null);

function readStoredEmbeddedWidth(): number {
  if (typeof window === "undefined") return DEFAULT_EMBEDDED_WIDTH;
  try {
    const raw = Number(window.localStorage.getItem(EMBEDDED_WIDTH_KEY));
    if (Number.isFinite(raw) && raw >= MIN_EMBEDDED_WIDTH && raw <= MAX_EMBEDDED_WIDTH) {
      return Math.round(raw);
    }
  } catch {
    /* Ignore storage access errors. */
  }
  return DEFAULT_EMBEDDED_WIDTH;
}

function saveEmbeddedWidth(width: number): void {
  if (typeof window === "undefined") return;
  try {
    window.localStorage.setItem(EMBEDDED_WIDTH_KEY, String(Math.round(width)));
  } catch {
    /* Ignore storage access errors. */
  }
}

function hasBlockingOverlay(): boolean {
  if (typeof document === "undefined") return false;
  const nodes = document.querySelectorAll<HTMLElement>(OCCLUSION_SELECTOR);
  for (const node of nodes) {
    if (node.dataset.liveStageBackdrop === "true") continue;
    if (
      node.matches("[data-radix-popper-content-wrapper]") &&
      node.querySelector('[data-slot="tooltip-content"], [role="tooltip"]')
    ) {
      continue;
    }
    const style = window.getComputedStyle(node);
    if (style.display === "none" || style.visibility === "hidden") continue;
    const rect = node.getBoundingClientRect();
    if (rect.width > 0 && rect.height > 0) return true;
  }
  return false;
}

function accentColorForKind(kind?: DesktopLiveStageSessionKind, attention = false): string {
  if (attention) return "#f2b84b";
  if (kind === "virtual") return "#9584ff";
  if (kind === "desktop") return "#55b5ff";
  return "#24d1a0";
}

/**
 * Provides desktop Live Stage status and embedded WebContentsView coordinate syncing across the shell.
 */
export function DesktopLiveStageProvider({ children }: { children: ReactNode }) {
  const bridge = useMemo(() => desktopLiveStageBridge(), []);
  const [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const lastSentKeyRef = useRef<string>("");
  const inlinePromptCountsRef = useRef<Map<string, number>>(new Map());
  const [inlinePromptVersion, setInlinePromptVersion] = useState(0);

  useEffect(() => {
    if (!bridge) {
      setStatus(null);
      return;
    }
    let active = true;
    void bridge
      .status()
      .then((next) => {
        if (active && next) setStatus(next);
      })
      .catch(() => undefined);
    const unsubscribe = bridge.onStatus?.((next) => {
      if (active && next) setStatus(next);
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [bridge]);

  const reportEmbeddedBounds = useCallback(
    (bounds: DesktopLiveStageEmbeddedBounds | null) => {
      if (!bridge?.setEmbeddedBounds) return;
      const key = bounds
        ? `${bounds.visible ? 1 : 0}:${bounds.x}:${bounds.y}:${bounds.width}:${bounds.height}`
        : "null";
      if (key === lastSentKeyRef.current) return;
      lastSentKeyRef.current = key;
      void bridge.setEmbeddedBounds(bounds).catch(() => undefined);
    },
    [bridge],
  );

  // Clear native embedded bounds whenever the stage leaves embedded presentation or hides.
  useEffect(() => {
    if (!bridge?.setEmbeddedBounds) return;
    const embeddedActive =
      status &&
      (status.presentation ?? "embedded") === "embedded" &&
      status.visible &&
      (status.mode === "mini" || status.mode === "expanded");
    if (!embeddedActive) {
      reportEmbeddedBounds(null);
    }
  }, [bridge, status, reportEmbeddedBounds]);

  useEffect(() => {
    return () => {
      if (bridge?.setEmbeddedBounds) {
        void bridge.setEmbeddedBounds(null).catch(() => undefined);
      }
    };
  }, [bridge]);

  const run = useCallback(
    async (task: () => Promise<DesktopLiveStageStatus | null>) => {
      if (!bridge) return;
      setBusy(true);
      try {
        const next = await task();
        if (next) setStatus(next);
      } finally {
        setBusy(false);
      }
    },
    [bridge],
  );

  const open = useCallback(
    (mode: "mini" | "expanded" = "mini") => run(() => bridge!.open(mode)),
    [bridge, run],
  );
  const hide = useCallback(() => run(() => bridge!.hide()), [bridge, run]);
  const toggle = useCallback(async () => {
    if (!bridge) return;
    if (status?.visible && status.mode !== "collapsed") {
      await hide();
    } else {
      await open("mini");
    }
  }, [bridge, status?.visible, status?.mode, hide, open]);
  const setPresentation = useCallback(
    (presentation: DesktopLiveStagePresentation) =>
      run(() => (bridge?.setPresentation ? bridge.setPresentation(presentation) : Promise.resolve(null))),
    [bridge, run],
  );

  const approveForeground = useCallback(
    async (id?: string) => {
      if (!bridge?.approveForeground) return false;
      try {
        return await bridge.approveForeground(id);
      } catch {
        return false;
      }
    },
    [bridge],
  );

  const denyForeground = useCallback(
    async (id?: string) => {
      if (!bridge?.denyForeground) return false;
      try {
        return await bridge.denyForeground(id);
      } catch {
        return false;
      }
    },
    [bridge],
  );

  const reclaimForeground = useCallback(async () => {
    if (!bridge?.reclaimForeground) return false;
    try {
      return await bridge.reclaimForeground();
    } catch {
      return false;
    }
  }, [bridge]);

  const registerInlineForegroundPrompt = useCallback((id: string) => {
    if (!id) return () => undefined;
    const counts = inlinePromptCountsRef.current;
    counts.set(id, (counts.get(id) ?? 0) + 1);
    setInlinePromptVersion((v) => v + 1);
    return () => {
      const prev = counts.get(id) ?? 0;
      if (prev <= 1) counts.delete(id);
      else counts.set(id, prev - 1);
      setInlinePromptVersion((v) => v + 1);
    };
  }, []);

  const hasInlineForegroundPrompt = useCallback(
    (id: string) => {
      void inlinePromptVersion;
      return (inlinePromptCountsRef.current.get(id) ?? 0) > 0;
    },
    [inlinePromptVersion],
  );

  const value = useMemo<DesktopLiveStageContextValue>(
    () => ({
      supported: Boolean(bridge),
      status,
      busy,
      open,
      hide,
      toggle,
      setPresentation,
      approveForeground,
      denyForeground,
      reclaimForeground,
      registerInlineForegroundPrompt,
      hasInlineForegroundPrompt,
      reportEmbeddedBounds,
    }),
    [
      bridge,
      status,
      busy,
      open,
      hide,
      toggle,
      setPresentation,
      approveForeground,
      denyForeground,
      reclaimForeground,
      registerInlineForegroundPrompt,
      hasInlineForegroundPrompt,
      reportEmbeddedBounds,
    ],
  );

  return <DesktopLiveStageContext.Provider value={value}>{children}</DesktopLiveStageContext.Provider>;
}

export function useDesktopLiveStage(): DesktopLiveStageContextValue | null {
  return useContext(DesktopLiveStageContext);
}

/**
 * Kinetic topbar status pill for active desktop Live Stage sessions.
 * Appears only when the desktop shell has active sessions, a pending foreground request, or an open stage.
 */
export function TopbarLiveStagePill({
  compact = false,
  className,
}: {
  compact?: boolean;
  className?: string;
}) {
  const stage = useDesktopLiveStage();
  const { t } = useI18n();

  if (!stage?.supported || !stage.status) return null;
  const { status } = stage;
  const hasActivity = Boolean(
    status.sessionCount > 0 || status.visible || status.foregroundPending || status.foregroundActive,
  );
  if (!hasActivity) return null;

  const isLive = Boolean(status.sessionCount > 0 || status.foregroundActive);
  const isAttention = Boolean(status.foregroundPending);
  const accent = accentColorForKind(status.activeSessionKind, isAttention);
  const provenanceLabel = [status.activeSessionAgentName, status.activeSessionTopicTitle].filter(Boolean).join(" · ");
  const label = provenanceLabel || status.activeSessionTitle || t("bot.desktop.stageTitle");
  const isOpen = status.visible && status.mode !== "collapsed";

  return (
    <button
      type="button"
      data-live-stage-pill=""
      data-open={isOpen ? "true" : "false"}
      data-attention={isAttention ? "true" : "false"}
      aria-label={label}
      aria-pressed={isOpen}
      title={label}
      onClick={() => void stage.toggle()}
      className={cn(
        "group relative inline-flex h-[30px] flex-none items-center gap-2 rounded-pill border px-2.5 text-tiny font-medium transition-all duration-150 focus-visible:outline-none focus-visible:shadow-ring",
        isOpen
          ? "border-[#24d1a0]/45 bg-[#081310] text-[#ebf6f1] shadow-xs"
          : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2 hover:text-ink",
        isAttention && "border-[#f2b84b]/55 bg-[#1a1408] text-[#f9d98c]",
        compact && "h-7 px-2",
        className,
      )}
    >
      <span className="relative flex size-2 flex-none items-center justify-center" aria-hidden="true">
        {isLive || isAttention ? (
          <span
            className="absolute inset-0 animate-ping rounded-full opacity-55 motion-reduce:animate-none"
            style={{ backgroundColor: accent }}
          />
        ) : null}
        <span
          className="relative size-2 rounded-full"
          style={{ backgroundColor: accent, boxShadow: isLive || isAttention ? `0 0 8px ${accent}` : undefined }}
        />
      </span>
      {!compact ? (
        <>
          <span className="max-w-[116px] truncate">{label}</span>
          {status.sessionCount > 1 ? (
            <span className="rounded-pill bg-white/10 px-1.5 font-mono text-[10px] leading-4 tabular-nums opacity-85">
              {status.sessionCount}
            </span>
          ) : null}
        </>
      ) : null}
    </button>
  );
}

/**
 * Embedded dock/studio host for the Electron Live Stage WebContentsView.
 * Reserves a resizable right-side column in mini mode and expands to an in-window studio overlay
 * when expanded, automatically yielding whenever a modal dialog or drawer opens above the page.
 */
export function EmbeddedLiveStageDock({ hasDesktopHeader = true }: { hasDesktopHeader?: boolean }) {
  const stage = useDesktopLiveStage();
  const slotRef = useRef<HTMLDivElement | null>(null);
  const [width, setWidth] = useState<number>(() => readStoredEmbeddedWidth());
  const [occluded, setOccluded] = useState(false);
  const dragRef = useRef<{ startX: number; startWidth: number } | null>(null);

  const status = stage?.status ?? null;
  const presentation = status?.presentation ?? "embedded";
  const active = Boolean(
    stage?.supported &&
      status &&
      presentation === "embedded" &&
      status.visible &&
      (status.mode === "mini" || status.mode === "expanded"),
  );
  const expanded = active && status?.mode === "expanded";

  // Watch for modals, sheets, and floating menus so the native WebContentsView never paints over them.
  useEffect(() => {
    if (!active) {
      setOccluded(false);
      return;
    }
    let rafId: number | null = null;
    const check = () => {
      rafId = null;
      const next = hasBlockingOverlay();
      setOccluded((prev) => (prev === next ? prev : next));
    };
    const schedule = () => {
      if (rafId !== null) return;
      rafId = window.requestAnimationFrame(check);
    };
    check();
    const observer = new MutationObserver(schedule);
    observer.observe(document.body, {
      childList: true,
      subtree: true,
      attributes: true,
      attributeFilter: ["style", "class", "data-state", "hidden"],
    });
    return () => {
      if (rafId !== null) window.cancelAnimationFrame(rafId);
      observer.disconnect();
    };
  }, [active]);

  // Continuously sync exact CSS pixel coordinates of the embedded slot to Electron main process.
  useEffect(() => {
    if (!stage || !active) return;
    let rafId: number | null = null;
    const sync = () => {
      rafId = null;
      const node = slotRef.current;
      if (!node || occluded) {
        stage.reportEmbeddedBounds({ x: 0, y: 0, width: 0, height: 0, visible: false });
        return;
      }
      const rect = node.getBoundingClientRect();
      stage.reportEmbeddedBounds({
        x: Math.round(rect.left),
        y: Math.round(rect.top),
        width: Math.round(rect.width),
        height: Math.round(rect.height),
        visible: rect.width >= 80 && rect.height >= 80,
      });
    };
    const schedule = () => {
      if (rafId !== null) return;
      rafId = window.requestAnimationFrame(sync);
    };

    sync();
    const observer = typeof ResizeObserver !== "undefined" ? new ResizeObserver(schedule) : null;
    if (observer && slotRef.current) observer.observe(slotRef.current);
    window.addEventListener("resize", schedule);
    return () => {
      if (rafId !== null) window.cancelAnimationFrame(rafId);
      observer?.disconnect();
      window.removeEventListener("resize", schedule);
    };
  }, [stage, active, expanded, width, occluded, hasDesktopHeader]);

  const startResize = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    dragRef.current = { startX: event.clientX, startWidth: width };
    const onMove = (moveEvent: PointerEvent) => {
      const current = dragRef.current;
      if (!current) return;
      const maxWidth = Math.min(MAX_EMBEDDED_WIDTH, Math.floor(window.innerWidth * 0.56));
      const next = Math.max(
        MIN_EMBEDDED_WIDTH,
        Math.min(maxWidth, current.startWidth + (current.startX - moveEvent.clientX)),
      );
      setWidth(next);
    };
    const onEnd = () => {
      dragRef.current = null;
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onEnd);
      window.removeEventListener("pointercancel", onEnd);
      setWidth((current) => {
        saveEmbeddedWidth(current);
        return current;
      });
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onEnd);
    window.addEventListener("pointercancel", onEnd);
  };

  if (!active) return null;

  if (expanded) {
    return (
      <div
        data-live-stage-backdrop="true"
        onClick={() => void stage?.open("mini")}
        className="fixed inset-0 z-40 flex items-center justify-center bg-[#040a08]/55 p-4 backdrop-blur-[4px] desk:left-[68px] desk:top-14 desk:p-6"
      >
        <div
          ref={slotRef}
          data-live-stage-slot="expanded"
          onClick={(event) => event.stopPropagation()}
          className="h-[min(86vh,780px)] w-[min(94vw,1220px)] overflow-hidden rounded-[16px] border border-white/10 bg-[#060c0a] shadow-2xl"
        />
      </div>
    );
  }

  const embeddedHeight = Math.round(width * EMBEDDED_ASPECT_RATIO) + EMBEDDED_HEADER_HEIGHT;

  return (
    <aside
      data-live-stage-dock=""
      style={{ width, height: embeddedHeight }}
      className={cn(
        "pointer-events-auto fixed right-3.5 z-30 flex max-w-[calc(100vw-92px)] max-h-[calc(100vh-92px)] flex-col",
        hasDesktopHeader ? "top-[68px]" : "top-3.5",
      )}
    >
      {/* Slim interactive resize sash along the left edge */}
      <div
        role="separator"
        aria-orientation="vertical"
        onPointerDown={startResize}
        className="group absolute inset-y-4 -left-2 z-20 flex w-3.5 cursor-col-resize items-center justify-center"
      >
        <span className="h-10 w-1 rounded-full bg-[#24d1a0]/35 transition-all duration-150 group-hover:h-16 group-hover:bg-[#24d1a0]" />
      </div>

      <div
        ref={slotRef}
        data-live-stage-slot="embedded"
        className="h-full w-full flex-1 overflow-hidden rounded-[16px] border border-white/12 bg-[#060c0a] shadow-[0_18px_40px_-12px_rgba(4,12,9,0.45)]"
      />
    </aside>
  );
}

/**
 * Compact fallback banner for pending foreground approval requests when the user is viewing
 * another page (or a collapsed Bot drawer) where the inline message-stream card is not mounted.
 */
export function ForegroundRequestToastHost() {
  const stage = useDesktopLiveStage();
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);

  const fg = stage?.status?.foreground;
  const pending = fg?.kind === "pending" ? fg : null;
  const visible = Boolean(
    stage?.supported &&
      pending &&
      !stage.status?.visible &&
      !stage.hasInlineForegroundPrompt(pending.id),
  );
  const now = useNow(visible);

  if (!visible || !pending || !stage) return null;

  const remainingSec = Math.max(0, Math.ceil((pending.expiresAt - now) / 1000));
  const detail =
    pending.reason ||
    (pending.windowTitle && pending.windowTitle !== pending.appName ? pending.windowTitle : "") ||
    foregroundCommandLabel(pending.command, t);
  const showRoute = Boolean(
    pending.previousApp && pending.previousApp.trim().toLowerCase() !== pending.appName.trim().toLowerCase(),
  );

  const act = async (fn: () => Promise<boolean>) => {
    if (busy) return;
    setBusy(true);
    try {
      await fn();
    } finally {
      setBusy(false);
    }
  };

  return (
    <div
      data-foreground-toast=""
      data-request={pending.id}
      role="alertdialog"
      aria-label={t("chat.foreground.request")}
      className="fixed bottom-4 right-4 z-40 w-[min(410px,calc(100vw-2rem))] overflow-hidden rounded-[14px] border border-warn-line bg-surface shadow-[0_16px_40px_-12px_rgba(0,0,0,0.28)] animate-rise"
    >
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-[2px]"
        style={{
          background: "linear-gradient(90deg, transparent 0%, #f2b84b 24%, #ffd479 50%, #f2b84b 76%, transparent 100%)",
        }}
      />
      <div className="flex flex-col gap-2.5 px-3.5 py-3">
        <div className="flex items-center gap-2">
          {pending.agentId ? (
            <AgentAvatar
              who={agentWho(pending.agentId)}
              size={22}
              name={pending.agentName ?? pending.appName}
            />
          ) : (
            <span className="size-2 flex-none rounded-full bg-[#f2b84b] shadow-[0_0_8px_#f2b84b]" aria-hidden="true" />
          )}
          <b className="min-w-0 truncate text-small font-semibold text-ink">
            {pending.agentName || t("chat.foreground.request")}
          </b>
          <span className="inline-flex min-w-0 items-center gap-1 rounded-pill border border-line bg-surface-2 px-2 py-0.5 text-tiny font-medium text-ink">
            {showRoute ? (
              <>
                <span className="max-w-[78px] truncate text-ink-3">{pending.previousApp}</span>
                <ArrowRight className="size-3 flex-none text-warn" aria-hidden="true" />
              </>
            ) : null}
            <span className="max-w-[116px] truncate">{pending.appName}</span>
          </span>
          <span className="ms-auto flex-none rounded-pill bg-warn-bg px-1.5 py-0.5 font-mono text-[11px] font-semibold text-warn tabular-nums">
            {remainingSec}s
          </span>
        </div>

        <div className="flex items-center gap-2">
          {pending.topicId ? (
            <button
              type="button"
              onClick={() => navigate(`topics/${pending.topicId}`)}
              className="inline-flex min-w-0 flex-1 items-center gap-1 truncate text-micro font-medium text-ink-3 transition-colors hover:text-ink"
              title={pending.topicTitle || t("chat.foreground.openTopic")}
            >
              <ExternalLink className="size-3 flex-none" aria-hidden="true" />
              <span className="truncate">{pending.topicTitle || detail || t("chat.foreground.openTopic")}</span>
            </button>
          ) : detail ? (
            <span className="min-w-0 flex-1 truncate text-micro text-ink-2">{detail}</span>
          ) : (
            <span className="flex-1" />
          )}

          <div className="flex flex-none items-center gap-1.5">
            <Button
              size="sm"
              variant="default"
              disabled={busy}
              onClick={() => void act(() => stage.denyForeground(pending.id))}
              className="h-7 px-2.5 text-micro"
            >
              {t("chat.foreground.deny")}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={busy}
              onClick={() => void act(() => stage.approveForeground(pending.id))}
              className="h-7 gap-1 px-3 text-micro"
            >
              <Check className="size-3.5" aria-hidden="true" />
              {t("chat.foreground.allow")}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
