import { useState } from "react";
import { Camera, Check, ExternalLink, Hand, RefreshCw, X } from "lucide-react";

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogTitle } from "@/components/ui/dialog";
import { StatusDot } from "@/components/ui/pill";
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
 * Full-window remote browser/desktop stage modal sharing the active WebSocket controller.
 * Suppresses Escape dismissal while the user holds interactive input control so Escape reaches
 * the remote browser page.
 */
export function BotStageDialog({
  open,
  onOpenChange,
  agentName,
  stage,
  virtualDesktopEnabled = false,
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

  const badge = stage.youAreController
    ? { tone: "ok" as const, text: t("bot.desktop.inControl"), cls: "bg-ok-bg text-ok" }
    : occupiedByOther
      ? {
          tone: "warn" as const,
          text: t("bot.desktop.inControlBy", { name: controllerLabel }),
          cls: "bg-warn-bg text-warn",
        }
      : activeTakeover
        ? { tone: "warn" as const, text: t("bot.desktop.needsYou"), cls: "bg-warn-bg text-warn" }
        : stage.streamState === "live"
          ? { tone: "ok" as const, text: t("bot.desktop.live"), cls: "bg-ok-bg text-ok" }
          : { tone: "idle" as const, text: t("bot.desktop.waitingSession"), cls: "bg-surface-3 text-ink-3" };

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
        className="flex h-[min(90vh,860px)] w-[min(96vw,1360px)] max-w-none flex-col gap-0 overflow-hidden p-0"
      >
        <DialogTitle className="sr-only">
          {agentName} · {t("bot.desktop.remoteTitle")}
        </DialogTitle>
        <DialogDescription className="sr-only">{stage.sessionName}</DialogDescription>

        <header className="flex h-12 flex-none items-center gap-2 border-b border-line-soft bg-surface px-3.5">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-small font-semibold text-ink">{agentName}</span>
            {virtualDesktopEnabled && onStageSurfaceChange ? (
              <div
                role="tablist"
                aria-label={t("bot.desktop.remoteTitle")}
                className="inline-flex flex-none items-center rounded-lg bg-surface-2 p-0.5"
              >
                {(["browser", "virtual"] as const).map((surface) => {
                  const selected = stageSurface === surface;
                  return (
                    <button
                      key={surface}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      onClick={() => onStageSurfaceChange(surface)}
                      className={cn(
                        "inline-flex items-center gap-1.5 rounded-[6px] px-2 py-0.5 text-[11px] font-medium transition-colors",
                        selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink-2",
                      )}
                    >
                      <span
                        className={cn(
                          "h-1.5 w-1.5 rounded-full",
                          surface === "browser" ? "bg-[#23b58e]" : "bg-[#8b7cf6]",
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
                "inline-flex flex-none items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium",
                badge.cls,
              )}
            >
              <StatusDot tone={badge.tone} className="h-1.5 w-1.5" aria-hidden="true" />
              <span>{badge.text}</span>
            </span>
          </div>

          <div className="hidden min-w-0 flex-1 justify-center px-2 sm:flex">
            {safeDisplayUrl ? (
              <a
                href={safeDisplayUrl}
                target="_blank"
                rel="noopener noreferrer"
                title={safeDisplayUrl}
                className="inline-flex h-7 max-w-[460px] items-center gap-1.5 rounded-pill bg-surface-2 px-3 font-mono text-[11.5px] text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
              >
                <span className="truncate">{compactUrlLabel(safeDisplayUrl)}</span>
                <ExternalLink className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
              </a>
            ) : displayUrl ? (
              <span className="inline-flex h-7 max-w-[460px] items-center rounded-pill bg-surface-2 px-3 font-mono text-[11.5px] text-ink-3">
                <span className="truncate">{compactUrlLabel(displayUrl)}</span>
              </span>
            ) : (
              <span className="inline-flex h-7 items-center rounded-pill bg-surface-2 px-3 font-mono text-[11px] text-ink-4">
                {stage.sessionName}
              </span>
            )}
          </div>

          <div className="ml-auto flex flex-none items-center gap-1.5 sm:ml-0">
            {stage.youAreController ? (
              <Button
                size="sm"
                variant="default"
                disabled={stage.controlBusy}
                onClick={stage.releaseControl}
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
                  !stage.supported ||
                  stage.connectionState !== "open" ||
                  stage.controlBusy ||
                  occupiedByOther
                }
                onClick={() => stage.acquireControl(activeTakeover?.id)}
                className="h-8 gap-1.5 px-2.5"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.takeControl")}
              </Button>
            )}

            <Button
              size="icon"
              variant="ghost"
              disabled={!stage.supported || stage.connectionState !== "open"}
              aria-label={t("bot.desktop.refreshFrame")}
              title={t("bot.desktop.refreshFrame")}
              onClick={stage.requestScreenshot}
              className="size-8 text-ink-2 hover:text-ink"
            >
              <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>

            <Button
              size="sm"
              variant="ghost"
              disabled={!stage.supported || stage.screenshotBusy}
              aria-label={t("bot.desktop.saveScreenshot")}
              title={t("bot.desktop.saveScreenshot")}
              onClick={onSaveScreenshot}
              className="h-8 gap-1.5 px-2 text-ink-2 hover:text-ink"
            >
              <Camera className="h-3.5 w-3.5" aria-hidden="true" />
              <span className="hidden md:inline">{t("bot.desktop.saveScreenshot")}</span>
            </Button>

            <Button
              size="icon"
              variant="ghost"
              aria-label={t("bot.desktop.closeExpanded")}
              title={t("bot.desktop.closeExpanded")}
              onClick={() => onOpenChange(false)}
              className="size-8 text-ink-3 hover:text-ink"
            >
              <X className="h-4 w-4" aria-hidden="true" />
            </Button>
          </div>
        </header>

        <div className="flex min-h-0 flex-1 bg-surface-2 p-2.5">
          <BotRemoteStageViewport stage={stage} interactive compact={false} className="h-full w-full flex-1" />
        </div>

        {activeTakeover && (activeTakeover.status === "pending" || activeTakeover.status === "in_control") ? (
          <footer className="flex flex-wrap items-center gap-2 border-t border-line-soft bg-surface px-3.5 py-2.5">
            <StatusDot
              tone={activeTakeover.status === "in_control" || stage.youAreController ? "ok" : "warn"}
              className="h-2 w-2 flex-none"
              aria-hidden="true"
            />
            <span className="min-w-0 flex-1 truncate text-small font-medium text-ink" title={activeTakeover.reason}>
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
                  className="h-8 w-44 rounded-lg border border-line bg-surface-2 px-2.5 text-micro text-ink placeholder:text-ink-4 focus:border-ok focus:outline-none sm:w-56"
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
                  className="h-8 px-2.5 text-micro text-ink-2 hover:text-ink"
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
                  className="h-8 gap-1 px-3 text-micro"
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
