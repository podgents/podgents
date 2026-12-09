import { useEffect, useRef, useState } from "react";
import {
  Camera,
  ExternalLink,
  Hand,
  Maximize2,
  Minimize2,
  PanelRight,
  RefreshCw,
  X,
} from "lucide-react";

import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import {
  LocalDesktopViewport,
  type TopicStageAgentOption,
  type TopicStageSurface,
} from "@/components/topics/TopicStagePanel";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { StatusDot } from "@/components/ui/pill";
import type { RemoteStageController } from "@/hooks/useBot";
import { agentWho } from "@/lib/agentIdentity";
import { compactUrlLabel, isSafeHttpUrl } from "@/lib/bot";
import { cn } from "@/lib/cn";
import type { DesktopFramePreview, DesktopStageSessionSummary } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";

export interface TopicStageWindowProps {
  /** "floating" renders the draggable corner PiP window; "expanded" renders the full modal. */
  presentation: "floating" | "expanded";
  topicTitle: string;
  agent: TopicStageAgentOption | null;
  agents: TopicStageAgentOption[];
  onSelectAgent: (agentId: string) => void;
  surface: TopicStageSurface;
  surfaces: TopicStageSurface[];
  onSurfaceChange: (surface: TopicStageSurface) => void;
  remoteStage: RemoteStageController;
  localDesktopSession: DesktopStageSessionSummary | null;
  localDesktopPreview: DesktopFramePreview | null;
  onFocusDesktopApp?: () => void;
  onDockEmbedded: () => void;
  onToggleExpanded: (expanded: boolean) => void;
  onSaveScreenshot: () => void;
  onClose: () => void;
}

/**
 * Detached topic live stage window.
 * Clearly shows the owning topic title and operating agent in its header,
 * supports dragging in floating PiP mode, full-window expansion, and one-click docking back to embedded mode.
 */
export function TopicStageWindow({
  presentation,
  topicTitle,
  agent,
  agents,
  onSelectAgent,
  surface,
  surfaces,
  onSurfaceChange,
  remoteStage,
  localDesktopSession,
  localDesktopPreview,
  onFocusDesktopApp,
  onDockEmbedded,
  onToggleExpanded,
  onSaveScreenshot,
  onClose,
}: TopicStageWindowProps) {
  const { t } = useI18n();
  const isLocalDesktop = surface === "desktop";
  const occupiedByOther = Boolean(remoteStage.controller && !remoteStage.youAreController);
  const controllerLabel = remoteStage.controller?.user_name || remoteStage.controller?.user_id?.slice(0, 8) || "";

  const badge = isLocalDesktop
    ? localDesktopSession?.active
      ? { tone: "ok" as const, text: t("bot.desktop.live"), cls: "bg-ok-bg text-ok" }
      : { tone: "idle" as const, text: t("chat.stage.waitingDesktop"), cls: "bg-surface-3 text-ink-3" }
    : remoteStage.youAreController
      ? { tone: "ok" as const, text: t("bot.desktop.inControl"), cls: "bg-ok-bg text-ok" }
      : occupiedByOther
        ? { tone: "warn" as const, text: t("bot.desktop.inControlBy", { name: controllerLabel }), cls: "bg-warn-bg text-warn" }
        : remoteStage.streamState === "live"
          ? { tone: "ok" as const, text: t("bot.desktop.live"), cls: "bg-ok-bg text-ok" }
          : { tone: "idle" as const, text: t("bot.desktop.waitingSession"), cls: "bg-surface-3 text-ink-3" };

  const displayUrl = remoteStage.frameUrl || "";
  const safeDisplayUrl = isSafeHttpUrl(displayUrl) ? displayUrl : undefined;

  const [offset, setOffset] = useState({ x: 0, y: 0 });
  const dragRef = useRef<{ startX: number; startY: number; origX: number; origY: number } | null>(null);

  useEffect(() => {
    const onMove = (event: PointerEvent) => {
      if (!dragRef.current) return;
      const dx = event.clientX - dragRef.current.startX;
      const dy = event.clientY - dragRef.current.startY;
      setOffset({
        x: Math.min(20, Math.max(-window.innerWidth + 420, dragRef.current.origX + dx)),
        y: Math.min(68, Math.max(-window.innerHeight + 350, dragRef.current.origY + dy)),
      });
    };
    const onUp = () => {
      dragRef.current = null;
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onUp);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onUp);
    };
  }, []);

  if (presentation === "expanded") {
    return (
      <Dialog open onOpenChange={(open) => { if (!open) onToggleExpanded(false); }}>
        <DialogContent
          showClose={false}
          onEscapeKeyDown={(event) => {
            if (remoteStage.youAreController) event.preventDefault();
          }}
          className="flex h-[min(90vh,860px)] w-[min(96vw,1360px)] max-w-none flex-col gap-0 overflow-hidden p-0"
        >
          <DialogTitle className="sr-only">
            {agent ? `${agent.name} · ${topicTitle}` : topicTitle}
          </DialogTitle>
          <DialogDescription className="sr-only">{remoteStage.sessionName}</DialogDescription>

          <header className="flex h-12 flex-none items-center gap-2 border-b border-line-soft bg-surface px-3.5">
            <div className="flex min-w-0 items-center gap-2">
              {agent ? (
                <AgentAvatar who={agentWho(agent.id)} avatar={agent.avatar} size={22} name={agent.name} />
              ) : null}
              <span className="max-w-[140px] flex-none truncate text-small font-semibold text-ink">
                {agent?.name ?? t("chat.stage.title")}
              </span>
              <span className="text-ink-4" aria-hidden="true">
                ·
              </span>
              <span className="max-w-[220px] truncate text-small text-ink-2" title={topicTitle}>
                {topicTitle}
              </span>

              {surfaces.length > 1 ? (
                <div
                  role="tablist"
                  aria-label={t("chat.stage.title")}
                  className="inline-flex flex-none items-center rounded-lg bg-surface-2 p-0.5"
                >
                  {surfaces.map((item) => {
                    const selected = surface === item;
                    return (
                      <button
                        key={item}
                        type="button"
                        role="tab"
                        aria-selected={selected}
                        onClick={() => onSurfaceChange(item)}
                        className={cn(
                          "inline-flex items-center gap-1.5 rounded-[6px] px-2 py-0.5 text-[11px] font-medium transition-colors",
                          selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink-2",
                        )}
                      >
                        <span
                          className={cn(
                            "h-1.5 w-1.5 rounded-full",
                            item === "browser" ? "bg-[#23b58e]" : item === "virtual" ? "bg-[#8b7cf6]" : "bg-[#5ea8e6]",
                          )}
                          aria-hidden="true"
                        />
                        <span>{t(`chat.stage.surface.${item}`)}</span>
                      </button>
                    );
                  })}
                </div>
              ) : null}

              <span
                className={cn(
                  "inline-flex flex-none items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium",
                  badge.cls,
                )}
              >
                <StatusDot tone={badge.tone} className="h-1.5 w-1.5" aria-hidden="true" />
                <span>{badge.text}</span>
              </span>
            </div>

            <div className="hidden min-w-0 flex-1 justify-center px-2 sm:flex">
              {!isLocalDesktop && safeDisplayUrl ? (
                <a
                  href={safeDisplayUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  title={safeDisplayUrl}
                  className="inline-flex h-7 max-w-[420px] items-center gap-1.5 rounded-pill bg-surface-2 px-3 font-mono text-[11.5px] text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                >
                  <span className="truncate">{compactUrlLabel(safeDisplayUrl)}</span>
                  <ExternalLink className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
                </a>
              ) : !isLocalDesktop && displayUrl ? (
                <span className="inline-flex h-7 max-w-[420px] items-center rounded-pill bg-surface-2 px-3 font-mono text-[11.5px] text-ink-3">
                  <span className="truncate">{compactUrlLabel(displayUrl)}</span>
                </span>
              ) : null}
            </div>

            <div className="ml-auto flex flex-none items-center gap-1.5 sm:ml-0">
              {isLocalDesktop ? (
                <Button
                  size="sm"
                  variant="default"
                  disabled={!localDesktopSession}
                  onClick={onFocusDesktopApp}
                  className="h-8 gap-1.5 px-2.5"
                >
                  <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("chat.stage.openApp")}
                </Button>
              ) : remoteStage.youAreController ? (
                <Button
                  size="sm"
                  variant="default"
                  disabled={remoteStage.controlBusy}
                  onClick={remoteStage.releaseControl}
                  className="h-8 gap-1.5 border-ok-line bg-ok-bg px-2.5 text-ok hover:border-ok"
                >
                  <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("bot.desktop.releaseControl")}
                </Button>
              ) : (
                <Button
                  size="sm"
                  variant="primary"
                  disabled={
                    !remoteStage.supported ||
                    remoteStage.connectionState !== "open" ||
                    remoteStage.controlBusy ||
                    occupiedByOther
                  }
                  onClick={() => remoteStage.acquireControl()}
                  className="h-8 gap-1.5 px-2.5"
                >
                  <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("bot.desktop.takeControl")}
                </Button>
              )}

              {!isLocalDesktop ? (
                <>
                  <Button
                    size="icon"
                    variant="ghost"
                    disabled={!remoteStage.supported || remoteStage.connectionState !== "open"}
                    aria-label={t("bot.desktop.refreshFrame")}
                    title={t("bot.desktop.refreshFrame")}
                    onClick={remoteStage.requestScreenshot}
                    className="size-8 text-ink-2 hover:text-ink"
                  >
                    <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>

                  <Button
                    size="icon"
                    variant="ghost"
                    disabled={!remoteStage.supported || remoteStage.screenshotBusy}
                    aria-label={t("bot.desktop.saveScreenshot")}
                    title={t("bot.desktop.saveScreenshot")}
                    onClick={onSaveScreenshot}
                    className="size-8 text-ink-2 hover:text-ink"
                  >
                    <Camera className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </>
              ) : null}

              <Button
                size="sm"
                variant="ghost"
                aria-label={t("chat.stage.mode.embedded")}
                title={t("chat.stage.mode.embedded")}
                onClick={onDockEmbedded}
                className="h-8 gap-1 px-2 text-ink-2 hover:text-ink"
              >
                <PanelRight className="h-3.5 w-3.5" aria-hidden="true" />
                <span className="hidden md:inline">{t("chat.stage.mode.embedded")}</span>
              </Button>

              <Button
                size="icon"
                variant="ghost"
                aria-label={t("chat.stage.mini")}
                title={t("chat.stage.mini")}
                onClick={() => onToggleExpanded(false)}
                className="size-8 text-ink-2 hover:text-ink"
              >
                <Minimize2 className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>

              <Button
                size="icon"
                variant="ghost"
                aria-label={t("chat.stage.close")}
                title={t("chat.stage.close")}
                onClick={onClose}
                className="size-8 text-ink-3 hover:text-ink"
              >
                <X className="h-4 w-4" aria-hidden="true" />
              </Button>
            </div>
          </header>

          <div className="flex min-h-0 flex-1 bg-surface-2 p-2.5">
            {isLocalDesktop ? (
              <LocalDesktopViewport
                session={localDesktopSession}
                preview={localDesktopPreview}
                emptyLabel={t("chat.stage.waitingDesktop")}
                className="aspect-auto h-full w-full flex-1"
              />
            ) : (
              <BotRemoteStageViewport stage={remoteStage} interactive compact={false} className="h-full w-full flex-1" />
            )}
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <section
      data-slot="topic-stage-window"
      aria-label={agent ? `${agent.name} · ${topicTitle}` : topicTitle}
      style={{ transform: `translate3d(${offset.x}px, ${offset.y}px, 0)` }}
      className="fixed bottom-[88px] right-5 z-40 flex w-[min(92vw,392px)] flex-col overflow-hidden rounded-[14px] border border-line bg-surface shadow-lg"
    >
      <header
        onPointerDown={(event) => {
          if ((event.target as HTMLElement).closest("button")) return;
          dragRef.current = {
            startX: event.clientX,
            startY: event.clientY,
            origX: offset.x,
            origY: offset.y,
          };
        }}
        className="flex h-10 cursor-grab items-center gap-2 border-b border-line-soft bg-surface px-2.5 active:cursor-grabbing"
      >
        <div className="flex min-w-0 flex-1 items-center gap-1.5" title={agent ? `${agent.name} · ${topicTitle}` : topicTitle}>
          <StatusDot tone={badge.tone} className="h-1.5 w-1.5 flex-none" aria-hidden="true" />
          {agent ? (
            <AgentAvatar who={agentWho(agent.id)} avatar={agent.avatar} size={18} name={agent.name} />
          ) : null}
          <span className="max-w-[104px] flex-none truncate text-micro font-semibold text-ink">
            {agent?.name ?? t("chat.stage.title")}
          </span>
          <span className="flex-none text-ink-4" aria-hidden="true">
            ·
          </span>
          <span className="min-w-0 truncate text-micro text-ink-2">{topicTitle}</span>
        </div>

        <div className="flex flex-none items-center gap-0.5">
          <Button
            size="sm"
            variant="ghost"
            aria-label={t("chat.stage.mode.embedded")}
            title={t("chat.stage.mode.embedded")}
            onClick={onDockEmbedded}
            className="h-6 gap-1 px-1.5 text-[11px] text-ink-2 hover:text-ink"
          >
            <PanelRight className="h-3 w-3" aria-hidden="true" />
            <span>{t("chat.stage.mode.embedded")}</span>
          </Button>
          <Button
            size="icon"
            variant="ghost"
            aria-label={t("chat.stage.expand")}
            title={t("chat.stage.expand")}
            onClick={() => onToggleExpanded(true)}
            className="size-6 text-ink-2 hover:text-ink"
          >
            <Maximize2 className="h-3 w-3" aria-hidden="true" />
          </Button>
          <Button
            size="icon"
            variant="ghost"
            aria-label={t("chat.stage.close")}
            title={t("chat.stage.close")}
            onClick={onClose}
            className="size-6 text-ink-3 hover:text-ink"
          >
            <X className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      </header>

      {agents.length > 1 || surfaces.length > 1 ? (
        <div className="flex items-center justify-between gap-2 border-b border-line-soft bg-surface-2/50 px-2.5 py-1.5">
          {agents.length > 1 ? (
            <div className="flex min-w-0 items-center gap-1 overflow-x-auto scrollbar-none">
              {agents.map((item) => {
                const selected = item.id === agent?.id;
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => onSelectAgent(item.id)}
                    className={cn(
                      "inline-flex h-5 max-w-[100px] items-center gap-1 rounded-full px-1.5 text-[11px] font-medium transition-colors",
                      selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink",
                    )}
                  >
                    <span className="truncate">{item.name}</span>
                  </button>
                );
              })}
            </div>
          ) : (
            <span />
          )}

          {surfaces.length > 1 ? (
            <div className="inline-flex flex-none items-center rounded-md bg-surface-2 p-0.5">
              {surfaces.map((item) => {
                const selected = surface === item;
                return (
                  <button
                    key={item}
                    type="button"
                    onClick={() => onSurfaceChange(item)}
                    className={cn(
                      "rounded px-1.5 py-0.5 text-[10.5px] font-medium transition-colors",
                      selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink",
                    )}
                  >
                    {t(`chat.stage.surface.${item}`)}
                  </button>
                );
              })}
            </div>
          ) : null}
        </div>
      ) : null}

      <div className="p-2">
        {isLocalDesktop ? (
          <LocalDesktopViewport
            session={localDesktopSession}
            preview={localDesktopPreview}
            emptyLabel={t("chat.stage.waitingDesktop")}
            onExpand={() => onToggleExpanded(true)}
          />
        ) : (
          <BotRemoteStageViewport
            stage={remoteStage}
            interactive
            compact
            onExpand={() => onToggleExpanded(true)}
            className="aspect-[16/10] w-full"
          />
        )}
      </div>

      <footer className="flex items-center gap-1.5 border-t border-line-soft px-2.5 py-1.5">
        {isLocalDesktop ? (
          <Button
            size="sm"
            variant="default"
            disabled={!localDesktopSession}
            onClick={onFocusDesktopApp}
            className="h-6 flex-1 gap-1 text-[11px]"
          >
            <ExternalLink className="h-3 w-3" aria-hidden="true" />
            {t("chat.stage.openApp")}
          </Button>
        ) : remoteStage.youAreController ? (
          <Button
            size="sm"
            variant="default"
            disabled={remoteStage.controlBusy}
            onClick={remoteStage.releaseControl}
            className="h-6 flex-1 gap-1 border-ok-line bg-ok-bg px-2 text-[11px] text-ok hover:border-ok"
          >
            <Hand className="h-3 w-3" aria-hidden="true" />
            {t("bot.desktop.releaseControl")}
          </Button>
        ) : (
          <Button
            size="sm"
            variant="default"
            disabled={
              !remoteStage.supported ||
              remoteStage.connectionState !== "open" ||
              remoteStage.controlBusy ||
              occupiedByOther
            }
            onClick={() => remoteStage.acquireControl()}
            className="h-6 flex-1 gap-1 px-2 text-[11px]"
          >
            <Hand className="h-3 w-3" aria-hidden="true" />
            {t("bot.desktop.takeControl")}
          </Button>
        )}

        {!isLocalDesktop ? (
          <Button
            size="icon"
            variant="ghost"
            disabled={!remoteStage.supported || remoteStage.screenshotBusy}
            aria-label={t("bot.desktop.saveScreenshot")}
            title={t("bot.desktop.saveScreenshot")}
            onClick={onSaveScreenshot}
            className="size-6 text-ink-2 hover:text-ink"
          >
            <Camera className="h-3 w-3" aria-hidden="true" />
          </Button>
        ) : null}
      </footer>
    </section>
  );
}
