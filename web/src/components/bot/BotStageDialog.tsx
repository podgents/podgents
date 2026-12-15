import { useState } from "react";
import { Camera, Check, ExternalLink, Hand, RefreshCw, X } from "lucide-react";

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import type { RemoteStageController } from "@/hooks/useBot";
import { compactUrlLabel, isSafeHttpUrl, type BotTakeover } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export interface BotStageDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  agentName: string;
  stage: RemoteStageController;
  virtualDesktopEnabled?: boolean;
  stageSurfaces?: BotStageSurface[];
  stageSurface?: BotStageSurface;
  onStageSurfaceChange?: (surface: BotStageSurface) => void;
  activeTakeover: BotTakeover | null;
  currentUserId: string | null;
  canManage?: boolean;
  takeoverBusy?: boolean;
  onSaveScreenshot: () => void;
  onCompleteTakeover?: (takeover: BotTakeover, note: string) => void;
  onSkipTakeover?: (takeover: BotTakeover, note: string) => void;
}

/**
 * Full-window obsidian-glass remote browser/desktop focus studio modal sharing the active WebSocket controller.
 * Suppresses Escape dismissal while the user holds interactive input control so Escape reaches the remote page.
 */
export function BotStageDialog({
  open,
  onOpenChange,
  agentName,
  stage,
  virtualDesktopEnabled = false,
  stageSurfaces,
  stageSurface = "browser",
  onStageSurfaceChange,
  activeTakeover,
  currentUserId,
  canManage = false,
  takeoverBusy = false,
  onSaveScreenshot,
  onCompleteTakeover,
  onSkipTakeover,
}: BotStageDialogProps) {
  const { t } = useI18n();
  const [note, setNote] = useState("");

  const occupiedByOther = Boolean(stage.controller && !stage.youAreController);
  const controllerLabel =
    stage.controller?.user_name ||
    stage.controller?.user_id?.slice(0, 8) ||
    activeTakeover?.controller_name ||
    "";
  const takeoverOccupiedByOther = Boolean(
    activeTakeover?.status === "in_control" &&
      activeTakeover.controller_user_id &&
      activeTakeover.controller_user_id !== currentUserId,
  );
  const canResolveTakeover = Boolean(activeTakeover && (!takeoverOccupiedByOther || canManage));

  const surfaces: BotStageSurface[] = stageSurfaces ?? (virtualDesktopEnabled ? ["browser", "virtual"] : ["browser"]);
  const accentColor = stage.youAreController
    ? "#24d1a0"
    : occupiedByOther || activeTakeover
      ? "#f2b84b"
      : stageSurface === "virtual"
        ? "#9584ff"
        : stageSurface === "desktop"
          ? "#55b5ff"
          : "#24d1a0";

  const stageError = stage.connectionState === "error" || stage.streamState === "error";
  const badge = stage.youAreController
    ? { dot: "#24d1a0", text: t("bot.desktop.inControl"), cls: "border-[#24d1a0]/40 bg-[#24d1a0]/16 text-[#5ff0c6]" }
    : occupiedByOther
      ? {
          dot: "#f2b84b",
          text: t("bot.desktop.inControlBy", { name: controllerLabel }),
          cls: "border-[#f2b84b]/40 bg-[#f2b84b]/16 text-[#f9d98c]",
        }
      : activeTakeover
        ? { dot: "#f2b84b", text: t("bot.desktop.needsYou"), cls: "border-[#f2b84b]/40 bg-[#f2b84b]/16 text-[#f9d98c]" }
        : stage.streamState === "live"
          ? { dot: accentColor, text: t("bot.desktop.live"), cls: "border-white/12 bg-white/[0.06] text-[#eef7f3]" }
          : stage.connectionState === "connecting"
            ? { dot: "#f2b84b", text: t("bot.desktop.connecting"), cls: "border-white/10 bg-white/[0.05] text-[#cbdcd4]" }
            : !stage.supported
              ? {
                  dot: "#6c8279",
                  text:
                    stage.unsupportedReason === "machine_offline"
                      ? t("bot.desktop.offline")
                      : stageSurface === "virtual"
                        ? t("bot.desktop.virtualWaiting")
                        : stageSurface === "desktop"
                          ? t("bot.desktop.desktopWaiting")
                          : t("bot.desktop.offline"),
                  cls: "border-white/10 bg-white/[0.04] text-[#a9bfb5]",
                }
              : stageError
                ? stage.errorReason === "machine_offline"
                  ? { dot: "#6c8279", text: t("bot.desktop.offline"), cls: "border-white/10 bg-white/[0.04] text-[#a9bfb5]" }
                  : stage.errorReason === "vdesktop_not_leased"
                    ? {
                        dot: "#6c8279",
                        text: t("bot.desktop.virtualWaiting"),
                        cls: "border-white/10 bg-white/[0.04] text-[#a9bfb5]",
                      }
                    : stage.errorReason === "screen_recording_required"
                      ? {
                          dot: "#f2b84b",
                          text: t("bot.desktop.screenRecordingRequired"),
                          cls: "border-[#f2b84b]/40 bg-[#f2b84b]/16 text-[#f9d98c]",
                        }
                      : stage.errorReason === "desktop_unavailable"
                        ? {
                            dot: "#6c8279",
                            text: t("bot.desktop.desktopUnavailable"),
                            cls: "border-white/10 bg-white/[0.04] text-[#a9bfb5]",
                          }
                        : {
                            dot: "#f26d66",
                            text: t("bot.desktop.disconnected"),
                            cls: "border-[#f26d66]/35 bg-[#f26d66]/12 text-[#ffb4af]",
                          }
                : {
                    dot: "#6c8279",
                    text:
                      stageSurface === "virtual"
                        ? t("bot.desktop.virtualWaiting")
                        : stageSurface === "desktop"
                          ? t("bot.desktop.desktopWaiting")
                          : t("bot.desktop.waitingSession"),
                    cls: "border-white/10 bg-white/[0.04] text-[#a9bfb5]",
                  };

  const displayUrl = stage.frameUrl || activeTakeover?.target_url || "";
  const safeDisplayUrl = isSafeHttpUrl(displayUrl) ? displayUrl : undefined;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        showClose={false}
        onEscapeKeyDown={(event) => {
          if (stage.youAreController) {
            event.preventDefault();
          }
        }}
        className={cn(
          "relative flex h-[min(90dvh,860px)] w-[min(96vw,1360px)] max-w-none flex-col gap-0 overflow-hidden rounded-[18px] bg-[#070d0b] p-0 text-[#eef7f3] shadow-2xl",
          stage.youAreController ? "border border-[#24d1a0]/65" : "border border-white/12",
        )}
      >
        <DialogTitle className="sr-only">
          {agentName} · {t("bot.desktop.remoteTitle")}
        </DialogTitle>
        <DialogDescription className="sr-only">{stage.sessionName}</DialogDescription>

        {/* Living top edge energy beam */}
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[1.5px]"
          style={{
            background: `linear-gradient(90deg, transparent 0%, ${accentColor}75 22%, ${accentColor} 50%, ${accentColor}75 78%, transparent 100%)`,
          }}
        />

        <header className="flex min-h-12 flex-none flex-wrap items-center gap-x-2 gap-y-1.5 border-b border-white/[0.07] bg-[#0b1512] px-3 py-2 desk:h-12 desk:flex-nowrap desk:px-3.5 desk:py-0">
          <div className="flex w-full min-w-0 items-center gap-2 desk:w-auto desk:flex-initial">
            <span className="min-w-0 flex-1 truncate text-small font-semibold text-[#eef7f3] desk:flex-initial">{agentName}</span>
            {surfaces.length > 1 && onStageSurfaceChange ? (
              <div
                role="tablist"
                aria-label={t("bot.desktop.remoteTitle")}
                className="inline-flex flex-none items-center rounded-full bg-white/[0.06] p-0.5"
              >
                {surfaces.map((surface) => {
                  const selected = stageSurface === surface;
                  return (
                    <button
                      key={surface}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      onClick={() => onStageSurfaceChange(surface)}
                      className={cn(
                        "inline-flex items-center gap-1.5 whitespace-nowrap rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors",
                        selected ? "bg-white/14 text-white" : "text-[#a9bfb5] hover:text-white",
                      )}
                    >
                      <span
                        className={cn(
                          "h-1.5 w-1.5 flex-none rounded-full",
                          surface === "browser"
                            ? "bg-[#24d1a0]"
                            : surface === "virtual"
                              ? "bg-[#9584ff]"
                              : "bg-[#55b5ff]",
                        )}
                        aria-hidden="true"
                      />
                      <span>{t(`bot.desktop.surface.${surface}`)}</span>
                    </button>
                  );
                })}
              </div>
            ) : null}
            <span
              data-stage-status-badge="expanded"
              className={cn(
                "inline-flex flex-none items-center gap-1.5 whitespace-nowrap rounded-pill border px-2.5 py-0.5 text-[11px] font-medium",
                badge.cls,
              )}
            >
              <span
                className="size-1.5 flex-none rounded-full"
                style={{ backgroundColor: badge.dot, boxShadow: `0 0 8px ${badge.dot}` }}
                aria-hidden="true"
              />
              <span>{badge.text}</span>
            </span>
          </div>

          <div className="hidden min-w-0 flex-1 justify-center px-2 lg:flex">
            {safeDisplayUrl ? (
              <a
                href={safeDisplayUrl}
                target="_blank"
                rel="noopener noreferrer"
                title={safeDisplayUrl}
                className="inline-flex h-7 max-w-[460px] items-center gap-1.5 rounded-pill border border-white/10 bg-white/[0.05] px-3 font-mono text-[11.5px] text-[#bfd2c9] transition-colors hover:border-white/20 hover:bg-white/[0.1] hover:text-white"
              >
                <span className="truncate">{compactUrlLabel(safeDisplayUrl)}</span>
                <ExternalLink className="h-3 w-3 flex-none text-[#789186]" aria-hidden="true" />
              </a>
            ) : displayUrl ? (
              <span className="inline-flex h-7 max-w-[460px] items-center rounded-pill border border-white/10 bg-white/[0.05] px-3 font-mono text-[11.5px] text-[#a9bfb5]">
                <span className="truncate">{compactUrlLabel(displayUrl)}</span>
              </span>
            ) : (
              <span className="inline-flex h-7 items-center rounded-pill border border-white/8 bg-white/[0.04] px-3 font-mono text-[11px] text-[#789186]">
                {stage.sessionName}
              </span>
            )}
          </div>

          <div className="flex w-full flex-wrap items-center justify-end gap-1 desk:ml-auto desk:w-auto desk:flex-none desk:flex-nowrap desk:gap-1.5 lg:ml-0">
            {stage.youAreController ? (
              <button
                type="button"
                disabled={stage.controlBusy}
                onClick={stage.releaseControl}
                className="inline-flex h-8 items-center gap-1.5 rounded-full border border-[#24d1a0]/70 bg-[#24d1a0]/20 px-3 text-[12px] font-medium text-[#5ff0c6] transition-colors hover:bg-[#24d1a0]/30 disabled:opacity-50"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.releaseControl")}
              </button>
            ) : (
              <button
                type="button"
                disabled={
                  !stage.supported ||
                  stage.connectionState !== "open" ||
                  stage.controlBusy ||
                  occupiedByOther
                }
                onClick={() => stage.acquireControl(activeTakeover?.id)}
                className="inline-flex h-8 items-center gap-1.5 rounded-full border border-[#24d1a0]/75 bg-[#24d1a0] px-3 text-[12px] font-semibold text-[#04130e] transition-colors hover:bg-[#5ff0c6] disabled:opacity-45"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.takeControl")}
              </button>
            )}

            <button
              type="button"
              disabled={!stage.supported || stage.connectionState !== "open"}
              aria-label={t("bot.desktop.refreshFrame")}
              title={t("bot.desktop.refreshFrame")}
              onClick={stage.requestScreenshot}
              className="grid size-8 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40"
            >
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
            </button>

            <button
              type="button"
              disabled={!stage.supported || stage.screenshotBusy}
              aria-label={t("bot.desktop.saveScreenshot")}
              title={t("bot.desktop.saveScreenshot")}
              onClick={onSaveScreenshot}
              className="inline-flex h-8 items-center gap-1.5 rounded-full px-2.5 text-[12px] font-medium text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40"
            >
              <Camera className="h-3.5 w-3.5" aria-hidden="true" />
              <span className="hidden md:inline">{t("bot.desktop.saveScreenshot")}</span>
            </button>

            <button
              type="button"
              aria-label={t("bot.desktop.closeExpanded")}
              title={t("bot.desktop.closeExpanded")}
              onClick={() => onOpenChange(false)}
              className="grid size-8 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white"
            >
              <X className="h-4 w-4" aria-hidden="true" />
            </button>
          </div>
        </header>

        <div className="flex min-h-0 flex-1 bg-[#060c0a]">
          <BotRemoteStageViewport stage={stage} interactive compact={false} flush className="h-full w-full flex-1" />
        </div>

        {activeTakeover && (activeTakeover.status === "pending" || activeTakeover.status === "in_control") ? (
          <footer className="flex flex-wrap items-center gap-2 border-t border-white/[0.08] bg-[#0b1512]/95 px-3.5 py-2.5">
            <span
              className="size-2 flex-none rounded-full"
              style={{
                backgroundColor: activeTakeover.status === "in_control" || stage.youAreController ? "#24d1a0" : "#f2b84b",
                boxShadow:
                  activeTakeover.status === "in_control" || stage.youAreController
                    ? "0 0 8px #24d1a0"
                    : "0 0 8px #f2b84b",
              }}
              aria-hidden="true"
            />
            <span className="min-w-0 flex-1 truncate text-small font-medium text-[#eef7f3]" title={activeTakeover.reason}>
              {activeTakeover.reason}
            </span>
            {canResolveTakeover && onCompleteTakeover && onSkipTakeover ? (
              <div className="flex flex-none flex-wrap items-center gap-1.5">
                <input
                  type="text"
                  value={note}
                  disabled={takeoverBusy}
                  maxLength={2000}
                  onChange={(event) => setNote(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" && !event.nativeEvent.isComposing && !takeoverBusy) {
                      event.preventDefault();
                      const text = note.trim();
                      setNote("");
                      onCompleteTakeover(activeTakeover, text);
                    }
                  }}
                  placeholder={t("bot.takeover.notePlaceholder")}
                  aria-label={t("bot.takeover.notePlaceholder")}
                  className="h-8 w-44 rounded-full border border-white/12 bg-white/[0.06] px-3 text-micro text-[#eef7f3] placeholder:text-[#789186] focus:border-[#24d1a0]/70 focus:outline-none sm:w-56"
                />
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={takeoverBusy}
                  onClick={() => {
                    const text = note.trim();
                    setNote("");
                    onSkipTakeover(activeTakeover, text);
                  }}
                  className="h-8 rounded-full px-3 text-micro text-[#a9bfb5] hover:bg-white/10 hover:text-white"
                >
                  {t("bot.takeover.skip")}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  disabled={takeoverBusy}
                  onClick={() => {
                    const text = note.trim();
                    setNote("");
                    onCompleteTakeover(activeTakeover, text);
                  }}
                  className="h-8 gap-1 rounded-full border-[#24d1a0] bg-[#24d1a0] px-3.5 text-micro font-semibold text-[#04130e] hover:bg-[#5ff0c6]"
                >
                  <Check className="h-3.5 w-3.5" aria-hidden="true" />
                  {t("bot.takeover.complete")}
                </Button>
              </div>
            ) : null}
          </footer>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
