import { Camera, Hand, Maximize2, PanelRight, PictureInPicture2, RefreshCw, X } from "lucide-react";

import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import type { RemoteStageController } from "@/hooks/useBot";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { StageDisplayMode } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";

export type TopicStageSurface = "browser" | "virtual" | "desktop";

export interface TopicStageAgentOption {
  id: string;
  name: string;
  avatar?: string | null;
  active: boolean;
  virtualDesktopEnabled: boolean;
  /** True when an official-runtime Bot exposes only the workspace remote virtual desktop pool. */
  officialBotPoolOnly?: boolean;
  machineName?: string;
  machineState?: string;
}

export interface TopicStagePanelProps {
  agents: TopicStageAgentOption[];
  selectedAgentId: string | null;
  onSelectAgent: (agentId: string) => void;
  displayMode: StageDisplayMode;
  onDisplayModeChange: (mode: StageDisplayMode) => void;
  surface: TopicStageSurface;
  surfaces: TopicStageSurface[];
  onSurfaceChange: (surface: TopicStageSurface) => void;
  remoteStage: RemoteStageController;
  onExpand: () => void;
  onSaveScreenshot: () => void;
  onClose: () => void;
  className?: string;
}

/**
 * Embedded live stage panel rendered alongside the topic message stream.
 * Surfaces agent identity, display-mode switch (embedded/window), unified live viewport
 * across browser, virtual desktop, and host desktop surfaces, and takeover controls.
 */
export function TopicStagePanel({
  agents,
  selectedAgentId,
  onSelectAgent,
  displayMode,
  onDisplayModeChange,
  surface,
  surfaces,
  onSurfaceChange,
  remoteStage,
  onExpand,
  onSaveScreenshot,
  onClose,
  className,
}: TopicStagePanelProps) {
  const { t } = useI18n();
  const currentAgent = agents.find((item) => item.id === selectedAgentId) ?? agents[0] ?? null;

  const occupiedByOther = Boolean(remoteStage.controller && !remoteStage.youAreController);
  const controllerLabel = remoteStage.controller?.user_name || remoteStage.controller?.user_id?.slice(0, 8) || "";
  const stageError = remoteStage.connectionState === "error" || remoteStage.streamState === "error";

  const statusBadge = remoteStage.youAreController
    ? { tone: "ok" as const, text: t("bot.desktop.inControl"), cls: "bg-ok-bg text-ok" }
    : occupiedByOther
      ? { tone: "warn" as const, text: t("bot.desktop.inControlBy", { name: controllerLabel }), cls: "bg-warn-bg text-warn" }
      : remoteStage.streamState === "live"
        ? { tone: "ok" as const, text: t("bot.desktop.live"), cls: "bg-ok-bg text-ok" }
        : remoteStage.connectionState === "connecting"
          ? { tone: "warn" as const, text: t("bot.desktop.connecting"), cls: "bg-surface-2 text-ink-2" }
          : stageError
            ? remoteStage.errorReason === "screen_recording_required"
              ? { tone: "warn" as const, text: t("bot.desktop.screenRecordingRequired"), cls: "bg-warn-bg text-warn" }
              : remoteStage.errorReason === "desktop_unavailable"
                ? { tone: "idle" as const, text: t("bot.desktop.desktopUnavailable"), cls: "bg-surface-2 text-ink-3" }
                : remoteStage.errorReason === "machine_offline" || currentAgent?.machineState === "offline"
                  ? { tone: "idle" as const, text: t("bot.desktop.offline"), cls: "bg-surface-2 text-ink-3" }
                  : { tone: "err" as const, text: t("bot.desktop.disconnected"), cls: "bg-err-bg text-err" }
            : {
                tone: "idle" as const,
                text:
                  currentAgent?.machineState === "offline"
                    ? t("bot.desktop.offline")
                    : surface === "virtual"
                      ? t("bot.desktop.virtualWaiting")
                      : surface === "desktop"
                        ? t("bot.desktop.desktopWaiting")
                        : t("bot.desktop.waitingSession"),
                cls: "bg-surface-2 text-ink-3",
              };

  return (
    <aside
      data-slot="topic-stage-panel"
      aria-label={t("chat.stage.title")}
      className={cn("flex h-full min-h-0 flex-col border-l border-line-soft bg-surface", className)}
    >
      <header className="flex h-[54px] flex-none items-center gap-2 border-b border-line-soft px-3">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          {currentAgent ? (
            <>
              <AgentAvatar who={agentWho(currentAgent.id)} avatar={currentAgent.avatar} size={22} name={currentAgent.name} />
              <span className="truncate text-small font-semibold text-ink">{currentAgent.name}</span>
              {currentAgent.active ? <StatusDot tone="ok" className="h-1.5 w-1.5 flex-none" aria-hidden="true" /> : null}
            </>
          ) : (
            <span className="truncate text-small font-semibold text-ink">{t("chat.stage.title")}</span>
          )}
        </div>

        <div className="flex flex-none items-center gap-1">
          <div
            role="tablist"
            aria-label={t("chat.stage.modeLabel")}
            className="inline-flex items-center rounded-lg bg-surface-2 p-0.5"
          >
            {(["embedded", "window"] as const).map((mode) => {
              const active = displayMode === mode;
              const Icon = mode === "embedded" ? PanelRight : PictureInPicture2;
              return (
                <button
                  key={mode}
                  type="button"
                  role="tab"
                  aria-selected={active}
                  data-stage-mode={mode}
                  onClick={() => onDisplayModeChange(mode)}
                  className={cn(
                    "inline-flex h-6 items-center gap-1 rounded-[6px] px-2 text-[11px] font-medium transition-colors",
                    active ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink",
                  )}
                >
                  <Icon className="h-3 w-3" aria-hidden="true" />
                  <span>{t(`chat.stage.mode.${mode}`)}</span>
                </button>
              );
            })}
          </div>

          <Button
            size="icon"
            variant="ghost"
            aria-label={t("chat.stage.expand")}
            title={t("chat.stage.expand")}
            onClick={onExpand}
            className="size-7 text-ink-2 hover:text-ink"
          >
            <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>

          <Button
            size="icon"
            variant="ghost"
            aria-label={t("chat.stage.close")}
            title={t("chat.stage.close")}
            onClick={onClose}
            className="size-7 text-ink-3 hover:text-ink"
          >
            <X className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      </header>

      {agents.length > 1 ? (
        <div
          role="tablist"
          aria-label={t("chat.stage.title")}
          className="flex flex-none items-center gap-1.5 overflow-x-auto border-b border-line-soft bg-surface px-3 py-2 scrollbar-none"
        >
          {agents.map((item) => {
            const selected = item.id === currentAgent?.id;
            return (
              <button
                key={item.id}
                type="button"
                role="tab"
                aria-selected={selected}
                onClick={() => onSelectAgent(item.id)}
                className={cn(
                  "inline-flex h-7 flex-none items-center gap-1.5 rounded-full border px-2.5 text-micro font-medium transition-colors",
                  selected
                    ? "border-line bg-surface-2 text-ink"
                    : "border-transparent text-ink-3 hover:bg-surface-2/70 hover:text-ink",
                )}
              >
                <AgentAvatar who={agentWho(item.id)} avatar={item.avatar} size={18} name={item.name} />
                <span>{item.name}</span>
                {item.active ? <StatusDot tone="ok" className="h-1.5 w-1.5 flex-none" aria-hidden="true" /> : null}
              </button>
            );
          })}
        </div>
      ) : null}

      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto bg-surface-2/50 p-3">
        <section
          className={cn(
            "overflow-hidden rounded-[12px] border bg-surface",
            remoteStage.youAreController ? "border-ok-line" : "border-line-soft",
          )}
        >
          <div className="flex items-center justify-between gap-1.5 border-b border-line-soft px-2.5 py-2">
            {surfaces.length > 1 ? (
              <div
                role="tablist"
                aria-label={t("chat.stage.title")}
                className="inline-flex min-w-0 items-center rounded-lg bg-surface-2 p-0.5"
              >
                {surfaces.map((item) => {
                  const selected = surface === item;
                  return (
                    <button
                      key={item}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      data-topic-stage-surface={item}
                      onClick={() => onSurfaceChange(item)}
                      className={cn(
                        "inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-[6px] px-1.5 py-0.5 text-[11px] font-medium transition-colors",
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
                      <span className="truncate">{t(`chat.stage.surface.${item}`)}</span>
                    </button>
                  );
                })}
              </div>
            ) : (
              <span
                className={cn(
                  "inline-flex min-w-0 items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium",
                  statusBadge.cls,
                )}
              >
                <StatusDot tone={statusBadge.tone} className="h-1.5 w-1.5 flex-none" aria-hidden="true" />
                <span className="truncate">{statusBadge.text}</span>
              </span>
            )}

            <div className="flex flex-none items-center gap-0.5">
              {surfaces.length > 1 ? (
                <span
                  title={statusBadge.text}
                  className={cn(
                    "mr-0.5 inline-flex size-5 items-center justify-center rounded-full",
                    statusBadge.cls,
                  )}
                >
                  <StatusDot tone={statusBadge.tone} className="h-1.5 w-1.5 flex-none" aria-hidden="true" />
                  <span className="sr-only">{statusBadge.text}</span>
                </span>
              ) : null}

              <Button
                size="icon"
                variant="ghost"
                disabled={!remoteStage.supported || remoteStage.connectionState !== "open"}
                aria-label={t("bot.desktop.refreshFrame")}
                title={t("bot.desktop.refreshFrame")}
                onClick={remoteStage.requestScreenshot}
                className="size-6 text-ink-2 hover:text-ink"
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
                className="size-6 text-ink-2 hover:text-ink"
              >
                <Camera className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
          </div>

          <div className="p-2">
            <BotRemoteStageViewport
              stage={remoteStage}
              interactive
              compact
              onExpand={onExpand}
              className="aspect-[16/10] w-full"
            />
          </div>

          <div className="flex items-center gap-1.5 border-t border-line-soft px-3 py-2">
            {remoteStage.youAreController ? (
              <Button
                size="sm"
                variant="default"
                disabled={remoteStage.controlBusy}
                onClick={remoteStage.releaseControl}
                className="h-7 flex-1 gap-1.5 border-ok-line bg-ok-bg px-2.5 text-micro text-ok hover:border-ok"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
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
                className="h-7 flex-1 gap-1.5 px-2.5 text-micro"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.takeControl")}
              </Button>
            )}
          </div>
        </section>
      </div>
    </aside>
  );
}
