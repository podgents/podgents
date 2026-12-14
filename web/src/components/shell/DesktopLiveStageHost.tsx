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
import { AppWindow, ArrowRight, Check, ExternalLink, Globe, Monitor } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { foregroundCommandLabel } from "@/components/topics/ForegroundRequestCard";
import { Button } from "@/components/ui/button";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { useNow } from "@/hooks/useNow";
import { agentWho } from "@/lib/agentIdentity";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import {
  desktopLiveStageBridge,
  type DesktopLiveStagePresentation,
  type DesktopLiveStageSessionKind,
  type DesktopLiveStageSessionSummary,
  type DesktopLiveStageStatus,
} from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { useOptionalBotDock, type BotDockValue } from "@/providers/botDock";
import { useOptionalTopicDrawer, type TopicDrawerValue } from "@/providers/topicDrawer";

const HOVER_CLOSE_DELAY_MS = 140;

export type LiveStageTarget =
  | { kind: "bot"; agentId: string; surface?: DesktopLiveStageSessionKind }
  | { kind: "topic"; topicId: string; agentId?: string; surface?: DesktopLiveStageSessionKind };

interface LiveStageTargetInput {
  agentId?: string;
  topicId?: string;
  kind?: DesktopLiveStageSessionKind;
}

interface LiveStageActivityItem {
  key: string;
  sessionId?: string;
  kind: DesktopLiveStageSessionKind;
  title: string;
  detail?: string;
  attention: boolean;
  target: LiveStageTarget | null;
}

interface DesktopLiveStageContextValue {
  supported: boolean;
  status: DesktopLiveStageStatus | null;
  busy: boolean;
  open: (mode?: "mini" | "expanded", sessionId?: string) => Promise<void>;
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

function SurfaceIcon({ kind, className }: { kind?: DesktopLiveStageSessionKind; className?: string }) {
  if (kind === "virtual") return <AppWindow className={className} aria-hidden="true" />;
  if (kind === "desktop") return <Monitor className={className} aria-hidden="true" />;
  return <Globe className={className} aria-hidden="true" />;
}

/**
 * Resolves whether an active live-stage session belongs to a Bot (open Bot drawer)
 * or a regular Topic run (open Topic drawer) without navigating away from the current page.
 */
export function resolveLiveStageTarget(
  input: LiveStageTargetInput,
  bots: readonly Agent[],
): LiveStageTarget | null {
  const surface = input.kind;
  const topicId = input.topicId?.trim() || "";
  const agentId = input.agentId?.trim() || "";

  if (topicId) {
    const botByHomeTopic = bots.find((item) => item.bot?.home_topic_id === topicId);
    if (botByHomeTopic) {
      return { kind: "bot", agentId: botByHomeTopic.id, ...(surface ? { surface } : {}) };
    }
  }

  if (agentId) {
    const botByAgent = bots.find((item) => item.id === agentId);
    if (botByAgent && (!topicId || !botByAgent.bot?.home_topic_id || botByAgent.bot.home_topic_id === topicId)) {
      return { kind: "bot", agentId: botByAgent.id, ...(surface ? { surface } : {}) };
    }
  }

  if (topicId) {
    return {
      kind: "topic",
      topicId,
      ...(agentId ? { agentId } : {}),
      ...(surface ? { surface } : {}),
    };
  }

  if (agentId) {
    return { kind: "bot", agentId, ...(surface ? { surface } : {}) };
  }

  return null;
}

function formatOwnerLabel(
  input: {
    agentName?: string;
    topicTitle?: string;
    fallbackTitle?: string;
  },
  target: LiveStageTarget | null,
  bots: readonly Agent[],
  defaultLabel: string,
): string {
  const matchedBot = target?.kind === "bot" ? bots.find((item) => item.id === target.agentId) : undefined;
  const agentName = matchedBot?.name?.trim() || input.agentName?.trim() || "";
  const topicTitle = input.topicTitle?.trim() || "";
  if (target?.kind === "bot") {
    return agentName || input.fallbackTitle?.trim() || defaultLabel;
  }
  if (agentName && topicTitle && agentName.toLowerCase() !== topicTitle.toLowerCase()) {
    return `${agentName} · ${topicTitle}`;
  }
  return agentName || topicTitle || input.fallbackTitle?.trim() || defaultLabel;
}

function openLiveStageTarget(
  target: LiveStageTarget | null,
  botDock: BotDockValue | null,
  topicDrawer: TopicDrawerValue | null,
): boolean {
  if (!target) return false;
  if (target.kind === "bot") {
    topicDrawer?.closeTopic();
    if (!botDock) return false;
    botDock.openBot(target.agentId, {
      panelTab: "desktop",
      ...(target.surface ? { stageSurface: target.surface } : {}),
      openInspector: true,
    });
    return true;
  }
  botDock?.closeBot();
  if (!topicDrawer) return false;
  topicDrawer.openTopic(target.topicId, {
    openStage: true,
    ...(target.agentId ? { agentId: target.agentId } : {}),
    ...(target.surface ? { surface: target.surface } : {}),
  });
  return true;
}

function buildActiveItems(
  status: DesktopLiveStageStatus,
  bots: readonly Agent[],
  defaultLabel: string,
): LiveStageActivityItem[] {
  const hasExplicitSessions = Array.isArray(status.sessions);
  const activeSessions: DesktopLiveStageSessionSummary[] = hasExplicitSessions
    ? status.sessions!.filter((item) => item.active)
    : [];
  const fg = status.foreground?.kind === "pending" || status.foreground?.kind === "active" ? status.foreground : null;
  const isAttention = Boolean(status.foregroundPending);

  const items: LiveStageActivityItem[] = activeSessions.map((session) => {
    const target = resolveLiveStageTarget(
      { agentId: session.agentId, topicId: session.topicId, kind: session.kind },
      bots,
    );
    const title = formatOwnerLabel(
      {
        agentName: session.agentName,
        topicTitle: session.topicTitle,
        fallbackTitle: session.title,
      },
      target,
      bots,
      defaultLabel,
    );
    const detailCandidate =
      session.kind === "desktop"
        ? session.windowTitle || session.appName || session.title
        : session.title;
    const detail =
      detailCandidate && detailCandidate.trim().toLowerCase() !== title.trim().toLowerCase()
        ? detailCandidate
        : undefined;
    const matchesForeground = Boolean(
      isAttention &&
        fg &&
        ((fg.topicId && session.topicId === fg.topicId) || (fg.agentId && session.agentId === fg.agentId)),
    );
    return {
      key: session.id,
      sessionId: session.id,
      kind: session.kind,
      title,
      detail,
      attention: matchesForeground,
      target,
    };
  });

  if (items.length === 0) {
    const hasCount = !hasExplicitSessions && status.sessionCount > 0;
    const hasForeground = Boolean(status.foregroundPending || status.foregroundActive);
    const isFloatingVisible = (status.presentation ?? "embedded") === "floating" && status.visible;
    if (hasCount || hasForeground || isFloatingVisible) {
      const kind: DesktopLiveStageSessionKind = status.activeSessionKind ?? (hasForeground ? "desktop" : "browser");
      const target = resolveLiveStageTarget(
        {
          agentId: fg?.agentId ?? status.activeSessionAgentId,
          topicId: fg?.topicId ?? status.activeSessionTopicId,
          kind,
        },
        bots,
      );
      const fallbackTitle = fg?.appName || status.activeSessionTitle;
      const title = formatOwnerLabel(
        {
          agentName: fg?.agentName ?? status.activeSessionAgentName,
          topicTitle: fg?.topicTitle ?? status.activeSessionTopicTitle,
          fallbackTitle,
        },
        target,
        bots,
        defaultLabel,
      );
      const detail =
        fallbackTitle && fallbackTitle.trim().toLowerCase() !== title.trim().toLowerCase()
          ? fallbackTitle
          : undefined;
      items.push({
        key: "primary",
        kind,
        title,
        detail,
        attention: isAttention,
        target,
      });
    }
  }

  return items;
}

/**
 * Provides desktop Live Stage status, floating-window topic routing, and foreground approval actions across the shell.
 */
export function DesktopLiveStageProvider({ children }: { children: ReactNode }) {
  const bridge = useMemo(() => desktopLiveStageBridge(), []);
  const botDock = useOptionalBotDock();
  const topicDrawer = useOptionalTopicDrawer();
  const [status, setStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const inlinePromptCountsRef = useRef<Map<string, number>>(new Map());
  const [inlinePromptVersion, setInlinePromptVersion] = useState(0);

  const botDockRef = useRef(botDock);
  botDockRef.current = botDock;
  const topicDrawerRef = useRef(topicDrawer);
  topicDrawerRef.current = topicDrawer;
  const statusRef = useRef(status);
  statusRef.current = status;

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

  // Route floating-stage provenance clicks to the matching Bot or Topic side drawer without changing routes.
  useEffect(() => {
    if (!bridge?.onOpenTopic) return;
    return bridge.onOpenTopic((topicId) => {
      const trimmed = topicId.trim();
      if (!trimmed) return;
      const currentStatus = statusRef.current;
      const matchedSession = currentStatus?.sessions?.find((item) => item.topicId === trimmed);
      const target = resolveLiveStageTarget(
        {
          topicId: trimmed,
          agentId: matchedSession?.agentId ?? currentStatus?.activeSessionAgentId,
          kind: matchedSession?.kind ?? currentStatus?.activeSessionKind,
        },
        botDockRef.current?.bots ?? [],
      );
      openLiveStageTarget(target, botDockRef.current, topicDrawerRef.current);
    });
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
    (mode: "mini" | "expanded" = "mini", sessionId?: string) => run(() => bridge!.open(mode, sessionId)),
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
 * Compact topbar live-stage icon indicator for active browser, virtual desktop, and host desktop sessions.
 * Hovering reveals details for all active sessions; clicking opens the owning Bot or Topic side drawer
 * in embedded mode (or toggles the OS floating window in floating mode) without navigating pages.
 */
export function TopbarLiveStagePill({
  compact = false,
  className,
}: {
  compact?: boolean;
  className?: string;
}) {
  const stage = useDesktopLiveStage();
  const botDock = useOptionalBotDock();
  const topicDrawer = useOptionalTopicDrawer();
  const { t } = useI18n();
  const [hoverOpen, setHoverOpen] = useState(false);
  const closeTimerRef = useRef<number | null>(null);

  const cancelClose = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
  }, []);

  const scheduleClose = useCallback(() => {
    cancelClose();
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null;
      setHoverOpen(false);
    }, HOVER_CLOSE_DELAY_MS);
  }, [cancelClose]);

  useEffect(() => cancelClose, [cancelClose]);

  const status = stage?.supported ? stage.status : null;
  const isFloating = (status?.presentation ?? "embedded") === "floating";
  const bots = botDock?.bots ?? [];
  const defaultTitle = t("bot.desktop.stageTitle");

  const activeItems = useMemo(() => {
    if (!status) return [];
    const all = buildActiveItems(status, bots, defaultTitle);
    return isFloating ? all : all.filter((item) => item.target !== null);
  }, [status, bots, defaultTitle, isFloating]);

  useEffect(() => {
    if (activeItems.length === 0) setHoverOpen(false);
  }, [activeItems.length]);

  if (!stage?.supported || !status) return null;

  const hasActivity = isFloating
    ? Boolean(activeItems.length > 0 || status.visible)
    : activeItems.length > 0;
  if (!hasActivity) return null;

  const primary = activeItems[0] ?? null;
  const activeCount = Array.isArray(status.sessions)
    ? activeItems.length
    : Math.max(activeItems.length, status.sessionCount);
  const isLive = Boolean(activeCount > 0 || status.foregroundActive);
  const isAttention = Boolean(status.foregroundPending || activeItems.some((item) => item.attention));
  const primaryKind = primary?.kind ?? status.activeSessionKind ?? "browser";
  const accent = accentColorForKind(primaryKind, isAttention);
  const label = primary?.title || status.activeSessionTitle || defaultTitle;
  const isOpen = isFloating
    ? Boolean(status.visible && status.mode !== "collapsed")
    : Boolean(
        (primary?.target?.kind === "bot" && botDock?.open && botDock.activeBotId === primary.target.agentId) ||
          (primary?.target?.kind === "topic" && topicDrawer?.open && topicDrawer.topicId === primary.target.topicId),
      );

  const handleTriggerClick = () => {
    cancelClose();
    setHoverOpen(false);
    if (isFloating) {
      void stage.toggle();
      return;
    }
    openLiveStageTarget(primary?.target ?? null, botDock, topicDrawer);
  };

  const handleRowClick = (item: LiveStageActivityItem) => {
    cancelClose();
    setHoverOpen(false);
    if (isFloating) {
      const targetMode = status.mode === "expanded" ? "expanded" : "mini";
      void stage.open(targetMode, item.sessionId);
      return;
    }
    openLiveStageTarget(item.target, botDock, topicDrawer);
  };

  return (
    <Popover open={hoverOpen} onOpenChange={setHoverOpen}>
      <PopoverAnchor asChild>
        <button
          type="button"
          data-live-stage-pill=""
          data-open={isOpen ? "true" : "false"}
          data-attention={isAttention ? "true" : "false"}
          aria-label={label}
          aria-pressed={isOpen}
          onClick={handleTriggerClick}
          onMouseEnter={() => {
            cancelClose();
            setHoverOpen(true);
          }}
          onMouseLeave={scheduleClose}
          onFocus={() => {
            cancelClose();
            setHoverOpen(true);
          }}
          onBlur={scheduleClose}
          className={cn(
            "group relative inline-grid flex-none place-items-center rounded-[9px] border transition-all duration-150 focus-visible:outline-none focus-visible:shadow-ring",
            compact ? "size-7" : "size-8",
            isOpen
              ? "border-[#24d1a0]/45 bg-[#081310] text-[#ebf6f1] shadow-xs"
              : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2 hover:text-ink",
            isAttention && "border-[#f2b84b]/55 bg-[#1a1408] text-[#f9d98c]",
            className,
          )}
        >
          <SurfaceIcon kind={primaryKind} className={compact ? "size-3.5" : "size-4"} />
          <span
            aria-hidden="true"
            className="pointer-events-none absolute -right-0.5 -top-0.5 flex size-2 items-center justify-center"
          >
            {isLive || isAttention ? (
              <span
                className="absolute inset-0 animate-ping rounded-full opacity-60 motion-reduce:animate-none"
                style={{ backgroundColor: accent }}
              />
            ) : null}
            <span
              className="relative size-2 rounded-full ring-2 ring-surface"
              style={{
                backgroundColor: accent,
                boxShadow: isLive || isAttention ? `0 0 6px ${accent}` : undefined,
              }}
            />
          </span>
          {activeCount > 1 ? (
            <span
              aria-hidden="true"
              className="pointer-events-none absolute -bottom-1 -right-1 grid h-3.5 min-w-3.5 place-items-center rounded-pill bg-surface-3 px-1 font-mono text-[9px] font-semibold leading-none text-ink ring-1 ring-line tabular-nums"
            >
              {activeCount}
            </span>
          ) : null}
        </button>
      </PopoverAnchor>

      <PopoverContent
        align="end"
        side="bottom"
        sideOffset={8}
        onOpenAutoFocus={(event) => event.preventDefault()}
        onCloseAutoFocus={(event) => event.preventDefault()}
        onMouseEnter={cancelClose}
        onMouseLeave={scheduleClose}
        data-live-stage-popover=""
        className="w-[264px] p-1.5"
      >
        <div className="flex flex-col gap-0.5">
          {activeItems.map((item) => {
            const itemAccent = accentColorForKind(item.kind, item.attention);
            return (
              <button
                key={item.key}
                type="button"
                onClick={() => handleRowClick(item)}
                className="flex w-full items-center gap-2.5 rounded-[10px] px-2.5 py-2 text-left transition-colors duration-150 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring"
              >
                <span
                  className="relative grid size-7 flex-none place-items-center rounded-lg border border-line-soft bg-surface-2 text-ink-2"
                  aria-hidden="true"
                >
                  <SurfaceIcon kind={item.kind} className="size-3.5" />
                  <span
                    className="absolute -right-0.5 -top-0.5 size-2 rounded-full ring-2 ring-surface"
                    style={{ backgroundColor: itemAccent }}
                  />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-small font-medium text-ink">{item.title}</span>
                  <span className="mt-0.5 flex items-center gap-1.5 text-micro text-ink-3">
                    <span className="flex-none">{t(`chat.stage.surface.${item.kind}`)}</span>
                    {item.detail ? (
                      <>
                        <span aria-hidden="true">·</span>
                        <span className="min-w-0 truncate font-mono text-[11px]">{item.detail}</span>
                      </>
                    ) : null}
                  </span>
                </span>
              </button>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/**
 * Compact fallback banner for pending foreground approval requests when the user is viewing
 * another page (or a collapsed Bot drawer) where the inline message-stream card is not mounted.
 */
export function ForegroundRequestToastHost() {
  const stage = useDesktopLiveStage();
  const botDock = useOptionalBotDock();
  const topicDrawer = useOptionalTopicDrawer();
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
  const pendingTarget = resolveLiveStageTarget(
    { agentId: pending.agentId, topicId: pending.topicId, kind: "desktop" },
    botDock?.bots ?? [],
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
          {pendingTarget ? (
            <button
              type="button"
              onClick={() => openLiveStageTarget(pendingTarget, botDock, topicDrawer)}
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
