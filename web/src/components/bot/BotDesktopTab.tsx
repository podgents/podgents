import { useState } from "react";
import { AlertTriangle, Camera, Check, ExternalLink, EyeOff, Hand, Maximize2, Monitor, PanelRight, PictureInPicture2, Play, RotateCw, Trash2 } from "lucide-react";

import { ToolBadge } from "@/components/agents/AgentMark";
import { agentRuntimeLabel } from "@/components/agents/runtime";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { LiveStageController, RemoteStageController } from "@/hooks/useBot";
import { useNow } from "@/hooks/useNow";
import type { ClientConfig } from "@/lib/api";
import type { BotStatus, BotTakeover } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { desktopVirtualDesktopBridge, type DesktopLiveStagePresentation } from "@/lib/desktop";
import { formatDuration } from "@/lib/conversationFormat";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { acquireBotVirtualDesktop, isBotRemoteVirtualDesktopMode, releaseBotVirtualDesktop, resetBotVirtualDesktop } from "@/lib/vdesktop";

export type BotStageSurface = "browser" | "virtual";

/**
 * Right-panel Desktop tab.
 * Supports embedded (default) and floating mini-window modes for both local desktop hosts
 * and remote user machines, with unified obsidian-glass preview and exclusive takeover controls.
 */
export function BotDesktopTab({
  agent,
  machine,
  status,
  liveStage,
  remoteStage,
  remoteStagePresentation = "embedded",
  remoteStageFloatingOpen = false,
  remoteStageExpanded = false,
  onRemoteStagePresentationChange,
  stageSurface = "browser",
  onStageSurfaceChange,
  activeTakeover = null,
  currentUserId = null,
  canManage = false,
  takeoverBusy = false,
  onExpandRemoteStage,
  onSaveScreenshot,
  onCompleteTakeover,
  onSkipTakeover,
  onOpenRun,
  config,
  onBotMutated,
}: {
  agent: Agent;
  machine?: Machine;
  status: BotStatus;
  liveStage: LiveStageController;
  remoteStage?: RemoteStageController;
  remoteStagePresentation?: DesktopLiveStagePresentation;
  remoteStageFloatingOpen?: boolean;
  remoteStageExpanded?: boolean;
  onRemoteStagePresentationChange?: (presentation: DesktopLiveStagePresentation) => void;
  stageSurface?: BotStageSurface;
  onStageSurfaceChange?: (surface: BotStageSurface) => void;
  activeTakeover?: BotTakeover | null;
  currentUserId?: string | null;
  canManage?: boolean;
  takeoverBusy?: boolean;
  onExpandRemoteStage?: () => void;
  onSaveScreenshot?: () => void;
  onCompleteTakeover?: (takeover: BotTakeover, note: string) => void;
  onSkipTakeover?: (takeover: BotTakeover, note: string) => void;
  onOpenRun?: (runId: string, topicId?: string) => void;
  config?: ClientConfig;
  onBotMutated?: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [poolBusy, setPoolBusy] = useState(false);
  const runtimeState = machine?.daemon_state ?? agent.runtime?.machine_state ?? "unknown";
  const runtimeLabel = agentRuntimeLabel(agent, machine?.name, t);
  const runtimeTone = runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn";
  const runtimeStateText =
    runtimeState === "online"
      ? t("bot.desktop.online")
      : runtimeState === "offline"
        ? t("bot.desktop.offline")
        : t("bot.desktop.unknown");

  const hasActiveRun = Boolean(status.active_run_id && status.active_run_started_at);
  const now = useNow(hasActiveRun);
  const activeElapsed =
    hasActiveRun && status.active_run_started_at
      ? formatDuration(Math.max(0, now - Date.parse(status.active_run_started_at)))
      : null;

  const stage = liveStage.status;
  const localPresentation: DesktopLiveStagePresentation = stage?.presentation ?? "embedded";
  const isOfficial = agent.runtime_kind === "official";
  const isLocalDesktopHost = Boolean(
    liveStage.supported &&
      machine?.kind !== "user" &&
      (!machine?.owner_user_id || machine.owner_user_id === currentUserId),
  );
  const virtualDesktop = machine?.virtual_desktop;
  const botVirtualDesktop = status.virtual_desktop;
  const remotePoolInstance = botVirtualDesktop?.instance ?? null;
  const pinnedMachineId = botVirtualDesktop?.pinned_machine_id || "";
  const pinnedMachineName = botVirtualDesktop?.pinned_machine_name || (pinnedMachineId ? pinnedMachineId.slice(0, 8) : "");
  const pinnedHostMismatch = Boolean(
    remotePoolInstance && pinnedMachineId && remotePoolInstance.machine_id !== pinnedMachineId,
  );
  const isRemotePoolMode = isBotRemoteVirtualDesktopMode(isOfficial, botVirtualDesktop);
  const virtualDesktopEnabled = Boolean(virtualDesktop?.enabled || isRemotePoolMode);
  const showRemoteCard = Boolean(remoteStage && ((!isOfficial && !isLocalDesktopHost) || isRemotePoolMode));
  const showSurfaceSwitch = Boolean(virtualDesktopEnabled && !isOfficial && !isLocalDesktopHost && onStageSurfaceChange);
  const localVirtualBridge = isLocalDesktopHost && !isRemotePoolMode ? desktopVirtualDesktopBridge() : null;

  const runPoolAction = async (action: "acquire" | "reset" | "release") => {
    if (!config || poolBusy) return;
    setPoolBusy(true);
    try {
      if (action === "acquire") await acquireBotVirtualDesktop(config, agent.id);
      else if (action === "reset") await resetBotVirtualDesktop(config, agent.id);
      else await releaseBotVirtualDesktop(config, agent.id);
      onBotMutated?.();
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
      toast({ message: t(reason ?? err?.messageKey ?? "settings.vdesktop.actionFailed"), tone: "error" });
    } finally {
      setPoolBusy(false);
    }
  };

  const occupiedByOther = Boolean(remoteStage?.controller && !remoteStage.youAreController);
  const controllerLabel =
    remoteStage?.controller?.user_name ||
    remoteStage?.controller?.user_id?.slice(0, 8) ||
    activeTakeover?.controller_name ||
    "";
  const hasOpenTakeover = Boolean(
    activeTakeover && (activeTakeover.status === "pending" || activeTakeover.status === "in_control"),
  );
  const takeoverOccupiedByOther = Boolean(
    activeTakeover?.status === "in_control" &&
      activeTakeover.controller_user_id &&
      activeTakeover.controller_user_id !== currentUserId,
  );
  const canResolveTakeover = Boolean(hasOpenTakeover && (!takeoverOccupiedByOther || canManage));

  const accentColor = remoteStage?.youAreController
    ? "#24d1a0"
    : occupiedByOther || hasOpenTakeover
      ? "#f2b84b"
      : stageSurface === "virtual"
        ? "#9584ff"
        : "#24d1a0";

  const usingRemoteVirtualStage = stageSurface === "virtual" && isRemotePoolMode;
  const targetMachineOffline = usingRemoteVirtualStage
    ? Boolean(remotePoolInstance && !remotePoolInstance.machine_online)
    : runtimeState === "offline";
  const remoteError = Boolean(
    remoteStage && (remoteStage.connectionState === "error" || remoteStage.streamState === "error"),
  );

  const remoteBadge = remoteStage?.youAreController
    ? { dot: "#24d1a0", text: t("bot.desktop.inControl"), cls: "border-[#24d1a0]/40 bg-[#24d1a0]/16 text-[#5ff0c6]" }
    : occupiedByOther
      ? {
          dot: "#f2b84b",
          text: t("bot.desktop.inControlBy", { name: controllerLabel }),
          cls: "border-[#f2b84b]/40 bg-[#f2b84b]/16 text-[#f9d98c]",
        }
      : hasOpenTakeover
        ? { dot: "#f2b84b", text: t("bot.desktop.needsYou"), cls: "border-[#f2b84b]/40 bg-[#f2b84b]/16 text-[#f9d98c]" }
        : remoteStage?.streamState === "live"
          ? { dot: accentColor, text: t("bot.desktop.live"), cls: "border-white/12 bg-white/[0.06] text-[#eef7f3]" }
          : remoteStage?.connectionState === "connecting"
            ? { dot: "#f2b84b", text: t("bot.desktop.connecting"), cls: "border-white/10 bg-white/[0.05] text-[#cbdcd4]" }
            : !remoteStage?.supported
              ? {
                  dot: "#6c8279",
                  text:
                    remoteStage?.unsupportedReason === "machine_offline" || targetMachineOffline
                      ? t("bot.desktop.offline")
                      : stageSurface === "virtual"
                        ? t("bot.desktop.virtualWaiting")
                        : t("bot.desktop.offline"),
                  cls: "border-white/10 bg-white/[0.04] text-[#9eb4aa]",
                }
              : remoteError
                ? remoteStage?.errorReason === "machine_offline" || targetMachineOffline
                  ? { dot: "#6c8279", text: t("bot.desktop.offline"), cls: "border-white/10 bg-white/[0.04] text-[#9eb4aa]" }
                  : remoteStage?.errorReason === "vdesktop_not_leased"
                    ? {
                        dot: "#6c8279",
                        text: t("bot.desktop.virtualWaiting"),
                        cls: "border-white/10 bg-white/[0.04] text-[#9eb4aa]",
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
                        : t("bot.desktop.waitingSession"),
                    cls: "border-white/10 bg-white/[0.04] text-[#9eb4aa]",
                  };

  const isRemoteFloatingActive = remoteStagePresentation === "floating" && remoteStageFloatingOpen;

  return (
    <div className="flex flex-col gap-3">
      {showRemoteCard && remoteStage ? (
        <section
          className={cn(
            "relative overflow-hidden rounded-[16px] bg-[#070d0b] text-[#eef7f3] shadow-sm transition-colors",
            remoteStage.youAreController
              ? "border border-[#24d1a0]/60"
              : hasOpenTakeover
                ? "border border-[#f2b84b]/55"
                : "border border-white/12",
          )}
        >
          {/* Living top edge energy beam */}
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[1.5px]"
            style={{
              background: `linear-gradient(90deg, transparent 0%, ${accentColor}75 24%, ${accentColor} 50%, ${accentColor}75 76%, transparent 100%)`,
              opacity:
                remoteStage.streamState === "live" || remoteStage.youAreController || hasOpenTakeover ? 1 : 0.35,
            }}
          />

          <div className="flex items-center justify-between gap-2 border-b border-white/[0.07] bg-[#0b1512]/90 px-3 py-2.5">
            {showSurfaceSwitch ? (
              <div
                role="tablist"
                aria-label={t("bot.desktop.remoteTitle")}
                className="inline-flex min-w-0 items-center rounded-full bg-white/[0.06] p-0.5"
              >
                {(["browser", "virtual"] as const).map((surface) => {
                  const selected = stageSurface === surface;
                  return (
                    <button
                      key={surface}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      data-stage-surface={surface}
                      onClick={() => onStageSurfaceChange?.(surface)}
                      className={cn(
                        "inline-flex shrink-0 items-center gap-1.5 whitespace-nowrap rounded-full px-2 py-0.5 text-[11px] font-medium transition-colors",
                        selected ? "bg-white/14 text-white" : "text-[#a9bfb5] hover:text-white",
                      )}
                    >
                      <span
                        className={cn(
                          "h-1.5 w-1.5 rounded-full",
                          surface === "browser" ? "bg-[#24d1a0]" : "bg-[#9584ff]",
                        )}
                        aria-hidden="true"
                      />
                      <span className="truncate">{t(`bot.desktop.surface.${surface}`)}</span>
                    </button>
                  );
                })}
              </div>
            ) : (
              <span
                data-stage-status-badge="panel"
                className={cn(
                  "inline-flex min-w-0 items-center gap-1.5 rounded-pill border px-2 py-0.5 text-[11px] font-medium",
                  remoteBadge.cls,
                )}
              >
                <span
                  className="size-1.5 flex-none rounded-full"
                  style={{ backgroundColor: remoteBadge.dot, boxShadow: `0 0 6px ${remoteBadge.dot}` }}
                  aria-hidden="true"
                />
                <span className="truncate">{remoteBadge.text}</span>
              </span>
            )}

            <div className="flex flex-none items-center gap-0.5">
              {showSurfaceSwitch ? (
                <span
                  data-stage-status-badge="panel"
                  title={remoteBadge.text}
                  className={cn(
                    "mr-1 inline-flex size-5 items-center justify-center rounded-full border",
                    remoteBadge.cls,
                  )}
                >
                  <span
                    className="size-1.5 flex-none rounded-full"
                    style={{ backgroundColor: remoteBadge.dot, boxShadow: `0 0 6px ${remoteBadge.dot}` }}
                    aria-hidden="true"
                  />
                  <span className="sr-only">{remoteBadge.text}</span>
                </span>
              ) : null}

              {onRemoteStagePresentationChange ? (
                <button
                  type="button"
                  disabled={!remoteStage.supported}
                  aria-label={isRemoteFloatingActive ? t("bot.desktop.dockIn") : t("bot.desktop.popOut")}
                  title={isRemoteFloatingActive ? t("bot.desktop.dockIn") : t("bot.desktop.popOut")}
                  onClick={() =>
                    onRemoteStagePresentationChange(isRemoteFloatingActive ? "embedded" : "floating")
                  }
                  className="grid size-7 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40"
                >
                  {isRemoteFloatingActive ? (
                    <PanelRight className="h-3.5 w-3.5" aria-hidden="true" />
                  ) : (
                    <PictureInPicture2 className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                </button>
              ) : null}

              {onSaveScreenshot ? (
                <button
                  type="button"
                  disabled={!remoteStage.supported || remoteStage.screenshotBusy}
                  aria-label={t("bot.desktop.saveScreenshot")}
                  title={t("bot.desktop.saveScreenshot")}
                  onClick={onSaveScreenshot}
                  className="grid size-7 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40"
                >
                  <Camera className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              ) : null}

              {onExpandRemoteStage ? (
                <button
                  type="button"
                  disabled={!remoteStage.supported}
                  aria-label={t("bot.desktop.expand")}
                  title={t("bot.desktop.expand")}
                  onClick={onExpandRemoteStage}
                  className="grid size-7 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-40"
                >
                  <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              ) : null}
            </div>
          </div>

          {isRemoteFloatingActive ? (
            <div className="flex items-center justify-between gap-2 bg-[#060c0a] px-3.5 py-5">
              <span className="inline-flex items-center gap-2 text-micro font-medium text-[#cbdcd4]">
                <PictureInPicture2 className="h-3.5 w-3.5 text-[#24d1a0]" aria-hidden="true" />
                <span>{t("bot.desktop.floatingActive")}</span>
              </span>
              {onRemoteStagePresentationChange ? (
                <button
                  type="button"
                  onClick={() => onRemoteStagePresentationChange("embedded")}
                  className="inline-flex h-7 items-center gap-1 rounded-full border border-white/14 bg-white/[0.08] px-2.5 text-[11px] font-medium text-white transition-colors hover:bg-white/15"
                >
                  <PanelRight className="h-3 w-3" aria-hidden="true" />
                  {t("bot.desktop.dockIn")}
                </button>
              ) : null}
            </div>
          ) : remoteStageExpanded ? (
            <div className="flex aspect-[16/10] w-full items-center justify-center bg-[#060c0a] px-3.5 text-micro font-medium text-[#cbdcd4]">
              <span className="inline-flex items-center gap-2">
                <Maximize2 className="h-3.5 w-3.5 text-[#24d1a0]" aria-hidden="true" />
                <span>{t("bot.desktop.expand")}</span>
              </span>
            </div>
          ) : (
            <div className="bg-[#060c0a]">
              <BotRemoteStageViewport
                stage={remoteStage}
                interactive
                compact
                flush
                onExpand={onExpandRemoteStage}
                className="aspect-[16/10] w-full"
              />
            </div>
          )}

          <div className="flex flex-wrap items-center gap-1.5 border-t border-white/[0.07] bg-[#0b1512]/90 px-3 py-2.5">
            {remoteStage.youAreController ? (
              <button
                type="button"
                disabled={remoteStage.controlBusy}
                onClick={remoteStage.releaseControl}
                className="inline-flex h-7 flex-1 items-center justify-center gap-1.5 rounded-full border border-[#24d1a0]/65 bg-[#24d1a0]/18 px-3 text-micro font-medium text-[#5ff0c6] transition-colors hover:bg-[#24d1a0]/28 disabled:opacity-45"
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.releaseControl")}
              </button>
            ) : (
              <button
                type="button"
                disabled={
                  !remoteStage.supported ||
                  remoteStage.connectionState !== "open" ||
                  remoteStage.controlBusy ||
                  occupiedByOther
                }
                onClick={() => remoteStage.acquireControl(activeTakeover?.id)}
                className={cn(
                  "inline-flex h-7 flex-1 items-center justify-center gap-1.5 rounded-full border px-3 text-micro font-medium transition-colors disabled:opacity-40",
                  hasOpenTakeover
                    ? "border-[#24d1a0]/80 bg-[#24d1a0] font-semibold text-[#04130e] hover:bg-[#5ff0c6]"
                    : "border-white/14 bg-white/[0.08] text-[#eef7f3] hover:bg-white/14",
                )}
              >
                <Hand className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.desktop.takeControl")}
              </button>
            )}

            {canResolveTakeover && activeTakeover && onCompleteTakeover ? (
              <button
                type="button"
                disabled={takeoverBusy}
                onClick={() => onCompleteTakeover(activeTakeover, "")}
                className={cn(
                  "inline-flex h-7 items-center gap-1 rounded-full border px-2.5 text-micro font-medium transition-colors disabled:opacity-45",
                  remoteStage.youAreController
                    ? "border-[#24d1a0]/80 bg-[#24d1a0] font-semibold text-[#04130e] hover:bg-[#5ff0c6]"
                    : "border-white/14 bg-white/[0.08] text-[#eef7f3] hover:bg-white/14",
                )}
              >
                <Check className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.takeover.complete")}
              </button>
            ) : null}

            {canResolveTakeover && activeTakeover && onSkipTakeover ? (
              <button
                type="button"
                disabled={takeoverBusy}
                onClick={() => onSkipTakeover(activeTakeover, "")}
                className="inline-flex h-7 items-center rounded-full px-2 text-micro text-[#a9bfb5] transition-colors hover:bg-white/10 hover:text-white disabled:opacity-45"
              >
                {t("bot.takeover.skip")}
              </button>
            ) : null}
          </div>
        </section>
      ) : null}

      {!showRemoteCard && !isOfficial && liveStage.supported ? (
        <section className="overflow-hidden rounded-[14px] border border-line-soft bg-surface">
          <div className="flex items-center justify-between gap-2 border-b border-line-soft px-3.5 py-3">
            <div className="flex min-w-0 items-center gap-2">
              <Monitor className="h-4 w-4 flex-none text-brand-500" aria-hidden="true" />
              <b className="truncate text-small font-semibold text-ink">{t("bot.desktop.stageTitle")}</b>
            </div>
            {stage ? (
              <span className="inline-flex flex-none items-center gap-1.5 rounded-pill bg-surface-2 px-2 py-0.5 text-[11px] font-medium text-ink-2">
                <StatusDot tone={stage.visible ? "run" : stage.sessionCount > 0 ? "ok" : "idle"} className="h-1.5 w-1.5" />
                {t(`bot.desktop.mode.${stage.mode}`)}
              </span>
            ) : null}
          </div>

          <div className="flex flex-col gap-3 px-3.5 py-3">
            {localPresentation === "embedded" && remoteStage?.active && !stage?.visible ? (
              <div className="overflow-hidden rounded-[10px] border border-white/10 bg-[#060c0a]">
                <BotRemoteStageViewport
                  stage={remoteStage}
                  interactive
                  compact
                  flush
                  onExpand={() => void liveStage.open("expanded")}
                  className="aspect-[16/10] w-full"
                />
              </div>
            ) : null}

            <div className="flex items-center justify-between text-micro text-ink-3 tabular-nums">
              <span>
                {stage && stage.sessionCount > 0
                  ? t("bot.desktop.sessions", { count: stage.sessionCount })
                  : t("bot.desktop.noSessions")}
              </span>
            </div>

            {stage && liveStage.setPresentation ? (
              <div className="flex items-center justify-between gap-2">
                <span className="text-micro font-medium text-ink-2">{t("bot.desktop.presentation")}</span>
                <div
                  role="tablist"
                  aria-label={t("bot.desktop.presentation")}
                  className="inline-flex items-center rounded-full bg-surface-2 p-0.5"
                >
                  {(["embedded", "floating"] as const).map((mode) => {
                    const selected = localPresentation === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        role="tab"
                        aria-selected={selected}
                        disabled={liveStage.busy}
                        onClick={() => void liveStage.setPresentation?.(mode)}
                        className={cn(
                          "rounded-full px-2.5 py-0.5 text-[11px] font-medium transition-colors",
                          selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink-2",
                        )}
                      >
                        {t(`bot.desktop.presentation.${mode}`)}
                      </button>
                    );
                  })}
                </div>
              </div>
            ) : null}

            <div className="flex flex-wrap items-center gap-1.5">
              {stage?.visible ? (
                <>
                  {stage.mode !== "expanded" ? (
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={liveStage.busy}
                      onClick={() => void liveStage.open("expanded")}
                      className="flex-1 gap-1.5"
                    >
                      <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("bot.desktop.expand")}
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    variant="default"
                    disabled={liveStage.busy}
                    onClick={() => void liveStage.hide()}
                    className="flex-1 gap-1.5"
                  >
                    <EyeOff className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("bot.desktop.hide")}
                  </Button>
                </>
              ) : (
                <>
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={liveStage.busy}
                    onClick={() => void liveStage.open("mini")}
                    className="flex-1 gap-1.5"
                  >
                    <Monitor className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("bot.desktop.openMini")}
                  </Button>
                  <Button
                    size="sm"
                    variant="default"
                    disabled={liveStage.busy}
                    aria-label={t("bot.desktop.expand")}
                    title={t("bot.desktop.expand")}
                    onClick={() => void liveStage.open("expanded")}
                  >
                    <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </>
              )}
            </div>

            {stage ? (
              <div className="flex flex-col gap-2.5 border-t border-line-soft pt-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-micro font-medium text-ink-2">{t("bot.desktop.autoShow")}</span>
                  <Switch
                    checked={stage.enabled}
                    disabled={liveStage.busy}
                    aria-label={t("bot.desktop.autoShow")}
                    onCheckedChange={(checked) => void liveStage.setEnabled(checked)}
                    className="scale-90"
                  />
                </div>
                {liveStage.setForegroundApprovalRequired ? (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-micro font-medium text-ink-2">{t("bot.desktop.foregroundApproval")}</span>
                    <Switch
                      checked={stage.foregroundApprovalRequired !== false}
                      disabled={liveStage.busy}
                      aria-label={t("bot.desktop.foregroundApproval")}
                      onCheckedChange={(checked) => void liveStage.setForegroundApprovalRequired?.(checked)}
                      className="scale-90"
                    />
                  </div>
                ) : null}
                {stage.supportsDesktopCursorOverlay ? (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-micro font-medium text-ink-2">{t("bot.desktop.cursorOverlay")}</span>
                    <Switch
                      checked={stage.desktopCursorOverlay}
                      disabled={liveStage.busy}
                      aria-label={t("bot.desktop.cursorOverlay")}
                      onCheckedChange={(checked) => void liveStage.setCursorOverlay(checked)}
                      className="scale-90"
                    />
                  </div>
                ) : null}
                {virtualDesktopEnabled && localVirtualBridge ? (
                  <div className="flex items-center justify-between gap-2 border-t border-line-soft pt-2.5">
                    <span className="inline-flex min-w-0 items-center gap-1.5 text-micro font-medium text-ink-2">
                      <span
                        className={cn(
                          "h-1.5 w-1.5 flex-none rounded-full",
                          virtualDesktop?.state === "running" ? "bg-ok" : "bg-[#9584ff]",
                        )}
                        aria-hidden="true"
                      />
                      <span className="truncate">{t("settings.vdesktop.title")}</span>
                    </span>
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-6 px-2 text-micro text-ink-2 hover:text-ink"
                      onClick={() => {
                        if (virtualDesktop?.state === "running") {
                          void localVirtualBridge.openInStage("expanded");
                        } else {
                          void localVirtualBridge.start().then(() => localVirtualBridge.openInStage("expanded"));
                        }
                      }}
                    >
                      {virtualDesktop?.state === "running"
                        ? t("settings.vdesktop.action.open")
                        : t("settings.vdesktop.action.start")}
                    </Button>
                  </div>
                ) : null}
              </div>
            ) : null}
          </div>
        </section>
      ) : null}

      <section className="divide-y divide-line-soft overflow-hidden rounded-[12px] border border-line-soft bg-surface">
        <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
          <span className="text-micro text-ink-3">{t("bot.desktop.runtime")}</span>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-small font-medium text-ink">
            <StatusDot tone={runtimeTone} />
            {agent.runtime_kind !== "official" && (machine?.id || agent.machine_id) ? (
              <EntityLink
                kind="machine"
                id={machine?.id ?? agent.machine_id}
                name={runtimeLabel}
                variant="inline"
                className="truncate text-ink"
              />
            ) : (
              <span className="truncate">{runtimeLabel}</span>
            )}
            <span className="flex-none text-micro font-normal text-ink-4">{runtimeStateText}</span>
          </span>
        </div>

        <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
          <ToolBadge tool={agent.tool} />
          <span className="min-w-0 truncate font-mono text-micro text-ink-2">
            {agent.model || t("agent.meta.defaultModel")}
          </span>
        </div>

        {isRemotePoolMode ? (
          <div className="flex items-center justify-between gap-2 px-3.5 py-2.5">
            <span className="text-micro text-ink-3">{t("bot.desktop.virtualHost")}</span>
            <div className="flex min-w-0 items-center gap-1.5">
              {remotePoolInstance ? (
                <>
                  <StatusDot
                    tone={
                      remotePoolInstance.state === "running"
                        ? "ok"
                        : remotePoolInstance.state === "starting"
                          ? "run"
                          : remotePoolInstance.state === "error"
                            ? "err"
                            : "idle"
                    }
                    className="h-1.5 w-1.5 flex-none"
                  />
                  <EntityLink
                    kind="machine"
                    id={remotePoolInstance.machine_id}
                    name={remotePoolInstance.machine_name || remotePoolInstance.machine_id.slice(0, 8)}
                    variant="inline"
                    className="truncate text-small font-medium text-ink"
                  />
                  <span className="flex-none font-mono text-tiny text-ink-4 tabular-nums">
                    {remotePoolInstance.cpus}C·{remotePoolInstance.memory_mib >= 1024 && remotePoolInstance.memory_mib % 1024 === 0 ? `${remotePoolInstance.memory_mib / 1024}G` : `${remotePoolInstance.memory_mib}M`}
                  </span>
                  {pinnedHostMismatch ? (
                    <span
                      title={t("bot.desktop.pinnedHostMismatch")}
                      aria-label={t("bot.desktop.pinnedHostMismatch")}
                      className="inline-flex flex-none items-center text-warn"
                    >
                      <AlertTriangle className="h-3.5 w-3.5" aria-hidden="true" />
                    </span>
                  ) : null}
                  {canManage && config ? (
                    <>
                      {remotePoolInstance.state !== "running" && remotePoolInstance.state !== "starting" ? (
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          disabled={poolBusy}
                          aria-label={t("settings.vdesktop.action.start")}
                          title={t("settings.vdesktop.action.start")}
                          onClick={() => void runPoolAction("acquire")}
                          className="size-6 text-ink-3 hover:text-ink"
                        >
                          <Play className="h-3 w-3" aria-hidden="true" />
                        </Button>
                      ) : null}
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        disabled={poolBusy}
                        aria-label={t("settings.vdesktop.action.reset")}
                        title={t("settings.vdesktop.action.reset")}
                        onClick={() => void runPoolAction("reset")}
                        className="size-6 text-ink-3 hover:text-ink"
                      >
                        <RotateCw className="h-3 w-3" aria-hidden="true" />
                      </Button>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        disabled={poolBusy}
                        aria-label={t("bot.desktop.release")}
                        title={t("bot.desktop.release")}
                        onClick={() => void runPoolAction("release")}
                        className="size-6 text-ink-3 hover:text-err"
                      >
                        <Trash2 className="h-3 w-3" aria-hidden="true" />
                      </Button>
                    </>
                  ) : null}
                </>
              ) : (
                <>
                  {pinnedMachineId ? (
                    <>
                      <StatusDot
                        tone={botVirtualDesktop?.pool_ready ? "ok" : "off"}
                        className="h-1.5 w-1.5 flex-none"
                      />
                      <EntityLink
                        kind="machine"
                        id={pinnedMachineId}
                        name={pinnedMachineName}
                        variant="inline"
                        className="truncate text-small font-medium text-ink"
                      />
                      <span className="flex-none font-mono text-micro text-ink-3 tabular-nums">
                        {botVirtualDesktop?.pool_ready
                          ? `${botVirtualDesktop.pool_in_use}/${botVirtualDesktop.pool_capacity}`
                          : t("bot.desktop.offline")}
                      </span>
                    </>
                  ) : (
                    <span className="text-micro text-ink-3 tabular-nums">
                      {t("bot.desktop.poolReady", {
                        used: botVirtualDesktop?.pool_in_use ?? 0,
                        total: botVirtualDesktop?.pool_capacity ?? 0,
                      })}
                    </span>
                  )}
                  {canManage && config && botVirtualDesktop?.pool_ready ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={poolBusy}
                      onClick={() => void runPoolAction("acquire")}
                      className="h-6 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
                    >
                      <Play className="h-3 w-3" aria-hidden="true" />
                      {t("settings.vdesktop.action.start")}
                    </Button>
                  ) : null}
                </>
              )}
            </div>
          </div>
        ) : null}

        {status.browser_session ? (
          <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
            <span className="text-micro text-ink-3">{t("bot.desktop.browserSession")}</span>
            <code className="rounded-xs bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2">
              {status.browser_session}
            </code>
          </div>
        ) : null}

        {status.active_run_id ? (
          <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
            <span className="inline-flex min-w-0 items-center gap-1.5 text-micro text-ink-3">
              <StatusDot tone="run" className="h-1.5 w-1.5 flex-none" />
              <span className="truncate">{status.active_run_topic_title || t("bot.desktop.activeRun")}</span>
            </span>
            {onOpenRun ? (
              <button
                type="button"
                onClick={() => onOpenRun(status.active_run_id!, status.active_run_topic_id)}
                className="inline-flex flex-none items-center gap-1 font-mono text-micro text-terra transition-opacity hover:opacity-80"
              >
                <span>{activeElapsed ?? status.active_run_id.slice(0, 8)}</span>
                <ExternalLink className="h-3 w-3" aria-hidden="true" />
              </button>
            ) : (
              <span className="flex-none font-mono text-micro text-ink-2 tabular-nums">
                {activeElapsed ?? status.active_run_id.slice(0, 8)}
              </span>
            )}
          </div>
        ) : null}
      </section>

      {!liveStage.supported && isOfficial && !isRemotePoolMode ? (
        <div className="flex items-center gap-2 rounded-[10px] border border-dashed border-line px-3 py-2 text-micro text-ink-4">
          <Monitor className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
          <span>{t("bot.desktop.officialUnsupported")}</span>
        </div>
      ) : !liveStage.supported && !remoteStage ? (
        <div className="flex items-center gap-2 rounded-[10px] border border-dashed border-line px-3 py-2 text-micro text-ink-4">
          <Monitor className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
          <span>{t("bot.desktop.desktopOnly")}</span>
        </div>
      ) : null}
    </div>
  );
}
