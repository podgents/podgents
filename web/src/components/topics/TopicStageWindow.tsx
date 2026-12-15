import { useCallback, useEffect, useRef, useState } from "react";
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
import type {
  TopicStageAgentOption,
  TopicStageSurface,
} from "@/components/topics/TopicStagePanel";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { StatusDot } from "@/components/ui/pill";
import type { RemoteStageController } from "@/hooks/useBot";
import { agentWho } from "@/lib/agentIdentity";
import { compactUrlLabel, isSafeHttpUrl } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

const FLOATING_MARGIN = 12;
const FLOATING_BOTTOM = 88;
const FLOATING_DESKTOP_RIGHT = 20;

function clampFloatingOffset(rawX: number, rawY: number, node: HTMLElement | null): { x: number; y: number } {
  if (typeof window === "undefined") return { x: rawX, y: rawY };
  const rect = node?.getBoundingClientRect();
  const width = rect && rect.width > 0 ? rect.width : Math.min(window.innerWidth - FLOATING_MARGIN * 2, 392);
  const height = rect && rect.height > 0 ? rect.height : 320;
  const rightInset = window.innerWidth >= 761 ? FLOATING_DESKTOP_RIGHT : FLOATING_MARGIN;
  const naturalLeft = window.innerWidth - rightInset - width;
  const naturalTop = window.innerHeight - FLOATING_BOTTOM - height;
  const minX = FLOATING_MARGIN - naturalLeft;
  const maxX = Math.max(minX, window.innerWidth - FLOATING_MARGIN - width - naturalLeft);
  const minY = FLOATING_MARGIN - naturalTop;
  const maxY = Math.max(minY, window.innerHeight - FLOATING_MARGIN - height - naturalTop);
  return {
    x: Math.round(Math.min(maxX, Math.max(minX, rawX))),
    y: Math.round(Math.min(maxY, Math.max(minY, rawY))),
  };
}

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
  onDockEmbedded,
  onToggleExpanded,
  onSaveScreenshot,
  onClose,
}: TopicStageWindowProps) {
  const { t } = useI18n();
  const occupiedByOther = Boolean(remoteStage.controller && !remoteStage.youAreController);
  const controllerLabel = remoteStage.controller?.user_name || remoteStage.controller?.user_id?.slice(0, 8) || "";
  const stageError = remoteStage.connectionState === "error" || remoteStage.streamState === "error";

  const badge = remoteStage.youAreController
    ? { tone: "ok" as const, text: t("bot.desktop.inControl"), cls: "bg-ok-bg text-ok" }
    : occupiedByOther
      ? { tone: "warn" as const, text: t("bot.desktop.inControlBy", { name: controllerLabel }), cls: "bg-warn-bg text-warn" }
      : remoteStage.streamState === "live"
        ? { tone: "ok" as const, text: t("bot.desktop.live"), cls: "bg-ok-bg text-ok" }
        : remoteStage.connectionState === "connecting"
          ? { tone: "warn" as const, text: t("bot.desktop.connecting"), cls: "bg-surface-3 text-ink-2" }
          : stageError
            ? remoteStage.errorReason === "screen_recording_required"
              ? { tone: "warn" as const, text: t("bot.desktop.screenRecordingRequired"), cls: "bg-warn-bg text-warn" }
              : remoteStage.errorReason === "desktop_unavailable"
                ? { tone: "idle" as const, text: t("bot.desktop.desktopUnavailable"), cls: "bg-surface-3 text-ink-3" }
                : { tone: "err" as const, text: t("bot.desktop.disconnected"), cls: "bg-err-bg text-err" }
            : {
                tone: "idle" as const,
                text:
                  surface === "virtual"
                    ? t("bot.desktop.virtualWaiting")
                    : surface === "desktop"
                      ? t("bot.desktop.desktopWaiting")
                      : t("bot.desktop.waitingSession"),
                cls: "bg-surface-3 text-ink-3",
              };

  const displayUrl = remoteStage.frameUrl || "";
  const safeDisplayUrl = isSafeHttpUrl(displayUrl) ? displayUrl : undefined;

  const [offset, setOffset] = useState({ x: 0, y: 0 });
  const floatingRef = useRef<HTMLElement | null>(null);
  const dragRef = useRef<{ pointerId: number; startX: number; startY: number; origX: number; origY: number } | null>(null);

  const clampCurrentOffset = useCallback(() => {
    setOffset((curr) => clampFloatingOffset(curr.x, curr.y, floatingRef.current));
  }, []);

  useEffect(() => {
    if (presentation !== "floating") return;
    clampCurrentOffset();

    const onMove = (event: PointerEvent) => {
      const curr = dragRef.current;
      if (!curr || event.pointerId !== curr.pointerId) return;
      const dx = event.clientX - curr.startX;
      const dy = event.clientY - curr.startY;
      setOffset(clampFloatingOffset(curr.origX + dx, curr.origY + dy, floatingRef.current));
    };
    const onEnd = (event: PointerEvent) => {
      const curr = dragRef.current;
      if (!curr || event.pointerId !== curr.pointerId) return;
      dragRef.current = null;
    };
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onEnd);
    window.addEventListener("pointercancel", onEnd);
    window.addEventListener("resize", clampCurrentOffset);
    window.addEventListener("orientationchange", clampCurrentOffset);
    return () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onEnd);
      window.removeEventListener("pointercancel", onEnd);
      window.removeEventListener("resize", clampCurrentOffset);
      window.removeEventListener("orientationchange", clampCurrentOffset);
    };
  }, [presentation, agents.length, surfaces.length, clampCurrentOffset]);

  if (presentation === "expanded") {
    return (
      <Dialog open onOpenChange={(open) => { if (!open) onToggleExpanded(false); }}>
        <DialogContent
          showClose={false}
          onEscapeKeyDown={(event) => {
            if (remoteStage.youAreController) event.preventDefault();
          }}
          className="flex h-[min(90dvh,860px)] w-[min(96vw,1360px)] max-w-none flex-col gap-0 overflow-hidden p-0"
        >
          <DialogTitle className="sr-only">
            {agent ? `${agent.name} · ${topicTitle}` : topicTitle}
          </DialogTitle>
          <DialogDescription className="sr-only">{remoteStage.sessionName}</DialogDescription>

          <header className="flex min-h-12 flex-none flex-wrap items-center gap-x-2 gap-y-1.5 border-b border-line-soft bg-surface px-3 py-2 desk:h-12 desk:flex-nowrap desk:px-3.5 desk:py-0">
            <div className="flex w-full min-w-0 items-center gap-2 desk:w-auto desk:flex-initial">
              {agent ? (
                <AgentAvatar who={agentWho(agent.id)} avatar={agent.avatar} size={22} name={agent.name} />
              ) : null}
              <span className="max-w-[120px] flex-none truncate text-small font-semibold text-ink desk:max-w-[140px]">
                {agent?.name ?? t("chat.stage.title")}
              </span>
              <span className="flex-none text-ink-4" aria-hidden="true">
                ·
              </span>
              <span className="min-w-0 flex-1 truncate text-small text-ink-2 desk:max-w-[220px] desk:flex-initial" title={topicTitle}>
                {topicTitle}
              </span>

              <span
                className={cn(
                  "inline-flex flex-none items-center gap-1.5 whitespace-nowrap rounded-pill px-2 py-0.5 text-[11px] font-medium",
                  badge.cls,
                )}
              >
                <StatusDot tone={badge.tone} className="h-1.5 w-1.5 flex-none" aria-hidden="true" />
                <span>{badge.text}</span>
              </span>
            </div>

            {surfaces.length > 1 ? (
              <div
                role="tablist"
                aria-label={t("chat.stage.title")}
                className="mr-auto inline-flex flex-none items-center rounded-lg bg-surface-2 p-0.5 desk:mr-0"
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
                        "inline-flex items-center gap-1 whitespace-nowrap rounded-[6px] px-1.5 py-0.5 text-[11px] font-medium transition-colors desk:gap-1.5 desk:px-2",
                        selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink-2",
                      )}
                    >
                      <span
                        className={cn(
                          "h-1.5 w-1.5 flex-none rounded-full",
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

            <div className="hidden min-w-0 flex-1 justify-center px-2 lg:flex">
              {safeDisplayUrl ? (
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
              ) : displayUrl ? (
                <span className="inline-flex h-7 max-w-[420px] items-center rounded-pill bg-surface-2 px-3 font-mono text-[11.5px] text-ink-3">
                  <span className="truncate">{compactUrlLabel(displayUrl)}</span>
                </span>
              ) : null}
            </div>

            <div className="ml-auto flex flex-none flex-wrap items-center justify-end gap-1 desk:flex-nowrap desk:gap-1.5 lg:ml-0">
              {remoteStage.youAreController ? (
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
            <BotRemoteStageViewport stage={remoteStage} interactive compact={false} className="h-full w-full flex-1" />
          </div>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <section
      ref={floatingRef}
      data-slot="topic-stage-window"
      aria-label={agent ? `${agent.name} · ${topicTitle}` : topicTitle}
      style={{ transform: `translate3d(${offset.x}px, ${offset.y}px, 0)` }}
      className="fixed bottom-[88px] right-3 z-40 flex max-h-[calc(100dvh-24px)] w-[min(calc(100vw-24px),392px)] flex-col overflow-hidden rounded-[14px] border border-line bg-surface shadow-lg desk:right-5"
    >
      <header
        onPointerDown={(event) => {
          if ((event.target as HTMLElement).closest("button")) return;
          dragRef.current = {
            pointerId: event.pointerId,
            startX: event.clientX,
            startY: event.clientY,
            origX: offset.x,
            origY: offset.y,
          };
        }}
        className="flex h-10 cursor-grab touch-none items-center gap-2 border-b border-line-soft bg-surface px-2.5 active:cursor-grabbing"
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
        <BotRemoteStageViewport
          stage={remoteStage}
          interactive
          compact
          onExpand={() => onToggleExpanded(true)}
          className="aspect-[16/10] w-full"
        />
      </div>

      <footer className="flex items-center gap-1.5 border-t border-line-soft px-2.5 py-1.5">
        {remoteStage.youAreController ? (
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
      </footer>
    </section>
  );
}
