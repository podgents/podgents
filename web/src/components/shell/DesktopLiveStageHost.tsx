import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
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
  type DesktopLiveStagePresentation,
  type DesktopLiveStageSessionKind,
  type DesktopLiveStageStatus,
} from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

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
}

const DesktopLiveStageContext = createContext<DesktopLiveStageContextValue | null>(null);

function accentColorForKind(kind?: DesktopLiveStageSessionKind, attention = false): string {
  if (attention) return "#f2b84b";
  if (kind === "virtual") return "#9584ff";
  if (kind === "desktop") return "#55b5ff";
  return "#24d1a0";
}

/**
 * Provides desktop Live Stage status and foreground approval actions across the shell.
 */
export function DesktopLiveStageProvider({ children }: { children: ReactNode }) {
  const bridge = useMemo(() => desktopLiveStageBridge(), []);
  const [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [busy, setBusy] = useState(false);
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
    ],
  );

  return <DesktopLiveStageContext.Provider value={value}>{children}</DesktopLiveStageContext.Provider>;
}

export function useDesktopLiveStage(): DesktopLiveStageContextValue | null {
  return useContext(DesktopLiveStageContext);
}

/**
 * Kinetic topbar status pill for active desktop Live Stage sessions.
 * In floating mode it toggles the OS floating stage window; in embedded mode it jumps to
 * the owning topic or Bot without opening a global dock or floating popup.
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
  const isFloating = (status.presentation ?? "embedded") === "floating";
  const embeddedTarget = status.activeSessionTopicId
    ? `topics/${status.activeSessionTopicId}`
    : status.activeSessionAgentId
      ? `agents/${status.activeSessionAgentId}/bot`
      : null;
  const hasActivity = isFloating
    ? Boolean(status.sessionCount > 0 || status.visible || status.foregroundPending || status.foregroundActive)
    : Boolean((status.sessionCount > 0 || status.foregroundPending || status.foregroundActive) && embeddedTarget);
  if (!hasActivity) return null;

  const isLive = Boolean(status.sessionCount > 0 || status.foregroundActive);
  const isAttention = Boolean(status.foregroundPending);
  const accent = accentColorForKind(status.activeSessionKind, isAttention);
  const provenanceLabel = [status.activeSessionAgentName, status.activeSessionTopicTitle].filter(Boolean).join(" · ");
  const label = provenanceLabel || status.activeSessionTitle || t("bot.desktop.stageTitle");
  const isOpen = isFloating && status.visible && status.mode !== "collapsed";

  const handleClick = () => {
    if (isFloating) {
      void stage.toggle();
      return;
    }
    if (embeddedTarget) {
      navigate(embeddedTarget);
    }
  };

  return (
    <button
      type="button"
      data-live-stage-pill=""
      data-open={isOpen ? "true" : "false"}
      data-attention={isAttention ? "true" : "false"}
      aria-label={label}
      aria-pressed={isFloating ? isOpen : undefined}
      title={label}
      onClick={handleClick}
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
