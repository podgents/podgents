import { useEffect, useState } from "react";
import { Download, MoreHorizontal, Play, Power, RotateCw, Trash2 } from "lucide-react";

import type { MetaVirtualDesktop } from "@contracts/meta";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type {
  DesktopVirtualDesktopBridge,
  VirtualDesktopBackend,
  VirtualDesktopConfigPatch,
  VirtualDesktopProfile,
  VirtualDesktopStatus,
} from "@/lib/desktop";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import {
  inspectVDesktopImage,
  isValidVDesktopImageRef,
  resolveUserVDesktopImageInput,
  resolveVDesktopCatalog,
  selectableOfficialTags,
} from "@/lib/vdesktopImage";

const RESOLUTION_OPTIONS = [
  { value: "1024x768", label: "1024 × 768" },
  { value: "1280x800", label: "1280 × 800" },
  { value: "1440x900", label: "1440 × 900" },
  { value: "1920x1080", label: "1920 × 1080" },
];

const PROFILE_OPTIONS: VirtualDesktopProfile[] = ["light", "standard", "plus"];
const IDLE_SLEEP_OPTIONS = [15, 30, 60, 0];

type SetupConfirmKind = "install" | "upgrade" | "wsl" | "permission" | null;

const RECHECK_REASONS = new Set([
  "docker_restart_required",
  "docker_relogin_required",
  "docker_low_disk",
  "docker_virtualization_disabled",
]);

const CUSTOM_IMAGE_VALUE = "__custom__";

/**
 * Minimal machine-level card controlling the optional isolated Linux virtual desktop.
 * Stays collapsed to a single row while disabled; exposes only essential controls when enabled.
 */
export function VirtualDesktopCard({
  bridge,
  initialStatus = null,
  vdesktopMeta = null,
  canOpenInStage = true,
}: {
  bridge: DesktopVirtualDesktopBridge;
  /** Optional pre-populated snapshot for deterministic previews and tests. */
  initialStatus?: VirtualDesktopStatus | null;
  /** Platform-advertised virtual desktop image metadata from /api/v1/meta. */
  vdesktopMeta?: MetaVirtualDesktop | null;
  /** Shows the floating stage launch button only when floating stage presentation is active. */
  canOpenInStage?: boolean;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [status, setStatus] = useState<VirtualDesktopStatus | null>(initialStatus);
  const [busy, setBusy] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);
  const [setupConfirm, setSetupConfirm] = useState<SetupConfirmKind>(null);
  const [virtGuideOpen, setVirtGuideOpen] = useState(false);
  const [customOpen, setCustomOpen] = useState(false);
  const [customDraft, setCustomDraft] = useState("");

  useEffect(() => {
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

  // Refresh availability silently when returning to the window after installing/starting Docker or toggling BIOS settings.
  const shouldWatchFocus =
    (status?.state === "unavailable" || (status?.state === "error" && status?.error_reason === "setup_failed")) &&
    !busy;
  useEffect(() => {
    if (!shouldWatchFocus) return;
    let active = true;
    const onFocus = () => {
      void bridge
        .status()
        .then((next) => {
          if (active && next) setStatus(next);
        })
        .catch(() => undefined);
    };
    window.addEventListener("focus", onFocus);
    return () => {
      active = false;
      window.removeEventListener("focus", onFocus);
    };
  }, [bridge, shouldWatchFocus]);

  if (!status || status.error_reason === "runtime_unavailable") return null;

  const unavailable = status.state === "unavailable";
  const preparing = status.state === "preparing";
  const starting = status.state === "starting";
  const running = status.state === "running";
  const isError = status.state === "error";
  const transitioning = preparing || starting;
  const percent = Math.max(0, Math.min(100, status.progress ?? 0));
  const supportedBackends = status.supported_backends ?? [];
  const backendChoices: VirtualDesktopBackend[] = [
    "auto",
    ...supportedBackends.filter(
      (b): b is Exclude<VirtualDesktopBackend, "auto"> => b === "xvfb" || b === "boxlite" || b === "docker",
    ),
  ];
  const hideProfile = status.backend === "xvfb";
  const hideImage = status.backend === "xvfb";
  const catalog = resolveVDesktopCatalog(vdesktopMeta);
  const configuredImageInfo = inspectVDesktopImage(status.image, catalog);
  const effectiveActiveImage =
    running && status.running_image ? status.running_image : status.image;
  const activeImageInfo = inspectVDesktopImage(effectiveActiveImage, catalog);
  const restartPending = Boolean(
    !hideImage && running && status.running_image && status.image && status.running_image !== status.image,
  );
  const updateAvailable = Boolean(
    !hideImage && status.enabled && (configuredImageInfo.updateAvailable || activeImageInfo.updateAvailable),
  );
  const officialTags = selectableOfficialTags(catalog, status.image);
  const showingCustomRow = customOpen || !configuredImageInfo.isOfficial;
  const selectImageValue = showingCustomRow ? CUSTOM_IMAGE_VALUE : configuredImageInfo.tag;

  const applyImageChange = async (targetImage: string, forcePull: boolean) => {
    if (busy) return;
    if (!isValidVDesktopImageRef(targetImage)) {
      toast({ message: t("settings.vdesktop.imageInvalid"), tone: "error" });
      return;
    }
    const wasRunning = running;
    const previousImage = status.image ?? "";
    let configUpdated = false;
    setBusy(true);
    try {
      const updated = await bridge.updateConfig({ image: targetImage });
      configUpdated = true;
      if (updated) setStatus(updated);
      if (wasRunning) {
        const restarted = await bridge.restart({ pull: forcePull });
        if (restarted) setStatus(restarted);
      } else if (bridge.prepare) {
        const prepared = await bridge.prepare({ pull: forcePull });
        if (prepared) setStatus(prepared);
      }
      setCustomOpen(false);
      setCustomDraft("");
      toast({ message: t("settings.vdesktop.imageUpdated") });
    } catch {
      if (configUpdated && previousImage !== targetImage) {
        const rolledBack = await bridge.updateConfig({ image: previousImage }).catch(() => null);
        if (rolledBack) setStatus(rolledBack);
      }
      toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const pullLatestImage = () => {
    if (running) {
      void runAction(() => bridge.restart({ pull: true }), t("settings.vdesktop.imageUpdated"));
      return;
    }
    if (bridge.prepare) {
      void runAction(() => bridge.prepare!({ pull: true }), t("settings.vdesktop.imageUpdated"));
      return;
    }
    void runAction(() => bridge.restart({ pull: true }), t("settings.vdesktop.imageUpdated"));
  };

  const applyPatch = async (patch: VirtualDesktopConfigPatch, autoStart = false) => {
    if (busy) return;
    setBusy(true);
    try {
      const updated = await bridge.updateConfig(patch);
      if (updated) setStatus(updated);
      if (autoStart && updated?.enabled && updated.state !== "unavailable") {
        setBusy(false);
        void bridge
          .start()
          .then((started) => {
            if (started) setStatus(started);
          })
          .catch(() => {
            toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
          });
        return;
      }
    } catch {
      toast({ message: t("settings.vdesktop.saveFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const runAction = async (fn: () => Promise<VirtualDesktopStatus>, successMsg?: string) => {
    if (busy) return;
    setBusy(true);
    try {
      const updated = await fn();
      if (updated) setStatus(updated);
      if (successMsg) toast({ message: successMsg });
    } catch {
      toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const runSetup = async () => {
    if (busy || !bridge.setup) return;
    setSetupConfirm(null);
    setBusy(true);
    try {
      const result = await bridge.setup();
      if (result) setStatus(result);
      if (result?.error_reason === "docker_elevation_canceled") {
        toast({ message: t("settings.vdesktop.dockerAuthCanceled") });
        const refreshed = await bridge.status().catch(() => null);
        if (refreshed) setStatus(refreshed);
        return;
      }
      if (
        result?.error_reason === "docker_restart_required" ||
        result?.error_reason === "docker_relogin_required"
      ) {
        return;
      }
      if (result && result.state !== "unavailable" && result.state !== "error") {
        let current = result;
        if (!current.enabled) {
          current = await bridge.updateConfig({ enabled: true });
          if (current) setStatus(current);
        }
        if (current.enabled && current.state !== "running" && current.state !== "unavailable") {
          setBusy(false);
          void bridge
            .start()
            .then((started) => {
              if (started) setStatus(started);
            })
            .catch(() => {
              toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
            });
          return;
        }
      }
    } catch {
      toast({ message: t("settings.vdesktop.actionFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const reason = status.error_reason ?? "";
  const unavailableLabel =
    reason === "docker_required"
      ? t("settings.vdesktop.needDocker")
      : reason === "docker_not_running"
        ? t("settings.vdesktop.dockerStopped")
        : reason === "docker_outdated"
          ? t("settings.vdesktop.dockerOutdated")
          : reason === "docker_windows_containers"
            ? t("settings.vdesktop.dockerWindowsMode")
            : reason === "docker_context_invalid" || reason === "docker_config_corrupt"
              ? t("settings.vdesktop.dockerConfigIssue")
              : reason === "docker_permission_denied"
                ? t("settings.vdesktop.dockerPermission")
                : reason === "docker_wsl_required"
                  ? t("settings.vdesktop.dockerWsl")
                  : reason === "docker_restart_required"
                    ? t("settings.vdesktop.dockerRestart")
                    : reason === "docker_relogin_required"
                      ? t("settings.vdesktop.dockerRelogin")
                      : reason === "docker_virtualization_disabled"
                        ? t("settings.vdesktop.dockerVirt")
                        : reason === "docker_os_unsupported"
                          ? t("settings.vdesktop.dockerOsUnsupported")
                          : reason === "docker_low_disk"
                            ? t("settings.vdesktop.dockerLowDisk")
                            : reason === "docker_elevation_canceled"
                              ? t("settings.vdesktop.dockerAuthCanceled")
                              : reason === "xvfb_required"
                                ? t("settings.vdesktop.needXvfb")
                                : reason === "kvm_required"
                                  ? t("settings.vdesktop.needKvm")
                                  : t("settings.vdesktop.state.unavailable");

  const setupAction = (() => {
    if (!unavailable || !status.can_setup || !bridge.setup) return null;
    switch (reason) {
      case "docker_required":
        return { label: t("settings.vdesktop.action.installDocker"), confirm: "install" as SetupConfirmKind };
      case "docker_outdated":
        return { label: t("settings.vdesktop.action.upgradeDocker"), confirm: "upgrade" as SetupConfirmKind };
      case "docker_wsl_required":
        return { label: t("settings.vdesktop.action.enableWsl"), confirm: "wsl" as SetupConfirmKind };
      case "docker_permission_denied":
        return { label: t("settings.vdesktop.action.fixPermission"), confirm: "permission" as SetupConfirmKind };
      case "docker_not_running":
        return { label: t("settings.vdesktop.action.startDocker"), confirm: null };
      case "docker_windows_containers":
        return { label: t("settings.vdesktop.action.switchLinux"), confirm: null };
      case "docker_context_invalid":
      case "docker_config_corrupt":
        return { label: t("settings.vdesktop.action.repairDocker"), confirm: null };
      case "docker_elevation_canceled":
        return { label: t("settings.vdesktop.action.retry"), confirm: null };
      default:
        return null;
    }
  })();

  const showRecheck = unavailable && !setupAction && RECHECK_REASONS.has(reason);
  const showVirtGuide = unavailable && reason === "docker_virtualization_disabled";

  const preparingText = (() => {
    switch (status.progress_phase) {
      case "wsl":
        return t("settings.vdesktop.phase.wsl", { percent });
      case "download":
        return t("settings.vdesktop.phase.download", { percent });
      case "install":
        return t("settings.vdesktop.phase.install", { percent });
      case "config":
        return t("settings.vdesktop.phase.config", { percent });
      case "permission":
        return t("settings.vdesktop.phase.permission", { percent });
      case "docker_start":
        return t("settings.vdesktop.phase.docker_start", { percent });
      case "image":
        return t("settings.vdesktop.phase.image", { percent });
      default:
        return t("settings.vdesktop.state.preparing", { percent });
    }
  })();

  const statusPill = preparing
    ? { tone: "run" as const, text: preparingText, cls: "bg-surface-2 text-ink-2" }
    : starting
      ? { tone: "run" as const, text: t("settings.vdesktop.state.starting"), cls: "bg-surface-2 text-ink-2" }
      : running
        ? { tone: "ok" as const, text: t("settings.vdesktop.state.running"), cls: "bg-ok-bg text-ok" }
        : isError
          ? { tone: "err" as const, text: t("settings.vdesktop.state.error"), cls: "bg-err-bg text-err" }
          : { tone: "idle" as const, text: t("settings.vdesktop.state.sleeping"), cls: "bg-surface-2 text-ink-3" };

  const isSetupError = isError && reason === "setup_failed";
  const showStatusControls = status.enabled || transitioning || isError;

  const currentRes = status.resolution || "1280x800";
  const currentProfile = status.profile || "standard";
  const currentIdle = status.idle_sleep_minutes ?? 30;
  const currentMount = status.mount_workspace !== false;
  const currentBackend = status.preferred_backend || "auto";

  const resolutionList = RESOLUTION_OPTIONS.some((item) => item.value === currentRes)
    ? RESOLUTION_OPTIONS
    : [...RESOLUTION_OPTIONS, { value: currentRes, label: currentRes.replace("x", " × ") }];

  return (
    <>
      <Card className="overflow-hidden" data-testid="virtual-desktop-card">
        <CardHeader className={cn("relative", (!status.enabled || unavailable || preparing) && "border-b-0")}>
          <div className="flex min-w-0 items-center gap-2">
            <CardTitle className="whitespace-nowrap">{t("settings.vdesktop.title")}</CardTitle>
            <span className="inline-flex shrink-0 items-center rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] font-medium text-ink-3">
              {t("settings.vdesktop.badge")}
            </span>
            {updateAvailable && !unavailable && !transitioning ? (
              <span
                data-testid="vdesktop-update-badge"
                className="inline-flex shrink-0 items-center whitespace-nowrap rounded-pill bg-info-bg px-2 py-0.5 font-mono text-[11px] font-medium text-info"
              >
                {t("settings.vdesktop.updateAvailable", { version: catalog.recommendedTag })}
              </span>
            ) : restartPending && !unavailable && !transitioning ? (
              <span className="inline-flex shrink-0 items-center whitespace-nowrap rounded-pill bg-warn-bg px-2 py-0.5 text-[11px] font-medium text-warn">
                {t("settings.vdesktop.restartPending")}
              </span>
            ) : null}
          </div>

          <div className="ml-auto flex items-center gap-2">
            {unavailable ? (
              <>
                <span className="text-mini text-ink-3">{unavailableLabel}</span>
                {setupAction ? (
                  <Button
                    size="sm"
                    disabled={busy}
                    onClick={() => {
                      if (setupAction.confirm) {
                        setSetupConfirm(setupAction.confirm);
                      } else {
                        void runSetup();
                      }
                    }}
                  >
                    {setupAction.label}
                  </Button>
                ) : null}
                {showVirtGuide ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => setVirtGuideOpen(true)}
                    className="h-7 px-2 text-micro text-ink-2"
                  >
                    {t("settings.vdesktop.action.guide")}
                  </Button>
                ) : null}
                {showRecheck ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => void runAction(() => bridge.status())}
                    className="h-7 px-2 text-micro text-ink-2"
                  >
                    {t("settings.vdesktop.action.recheck")}
                  </Button>
                ) : null}
              </>
            ) : showStatusControls ? (
              <>
                <span
                  data-vdesktop-state={status.state}
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium tabular-nums",
                    statusPill.cls,
                  )}
                >
                  <StatusDot tone={statusPill.tone} className="h-1.5 w-1.5" aria-hidden="true" />
                  <span>{statusPill.text}</span>
                </span>

                {preparing ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => void bridge.cancelPrepare()}
                    className="h-7 px-2 text-micro text-ink-2"
                  >
                    {t("settings.vdesktop.action.cancel")}
                  </Button>
                ) : isSetupError ? (
                  <>
                    {bridge.openDockerDownload ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={busy}
                        onClick={() => void bridge.openDockerDownload?.()}
                        className="h-7 px-2 text-micro text-ink-2"
                      >
                        {t("settings.vdesktop.action.downloadManual")}
                      </Button>
                    ) : null}
                    {bridge.setup ? (
                      <Button size="sm" disabled={busy} onClick={() => void runSetup()}>
                        {t("settings.vdesktop.action.retry")}
                      </Button>
                    ) : null}
                  </>
                ) : running ? (
                  canOpenInStage ? (
                    <Button
                      size="sm"
                      onClick={() => void bridge.openInStage("expanded")}
                      disabled={busy}
                    >
                      {t("settings.vdesktop.action.open")}
                    </Button>
                  ) : null
                ) : starting ? (
                  <MosaicSpinner size={14} />
                ) : (
                  <Button
                    size="sm"
                    onClick={() => void runAction(() => bridge.start())}
                    disabled={busy}
                  >
                    {t("settings.vdesktop.action.start")}
                  </Button>
                )}

                {status.enabled && !transitioning ? (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        disabled={busy}
                        aria-label={t("settings.vdesktop.more")}
                      >
                        <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
                      </Button>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="min-w-[168px]">
                      {running ? (
                        <DropdownMenuItem onSelect={() => void runAction(() => bridge.stop())}>
                          <Power className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                          {t("settings.vdesktop.action.sleep")}
                        </DropdownMenuItem>
                      ) : (
                        <DropdownMenuItem onSelect={() => void runAction(() => bridge.start())}>
                          <Play className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                          {t("settings.vdesktop.action.start")}
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuItem onSelect={() => void runAction(() => bridge.restart())}>
                        <RotateCw className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                        {t("settings.vdesktop.action.restart")}
                      </DropdownMenuItem>
                      {!hideImage ? (
                        <DropdownMenuItem onSelect={pullLatestImage}>
                          <Download className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                          {t("settings.vdesktop.action.pullLatest")}
                        </DropdownMenuItem>
                      ) : null}

                      {backendChoices.length > 2 ? (
                        <>
                          <DropdownMenuSeparator />
                          <DropdownMenuLabel className="text-tiny font-normal text-ink-3">
                            {t("settings.vdesktop.backend")}
                          </DropdownMenuLabel>
                          <DropdownMenuRadioGroup
                            value={currentBackend}
                            onValueChange={(value) =>
                              void applyPatch({ backend: value as VirtualDesktopBackend })
                            }
                          >
                            {backendChoices.map((choice) => (
                              <DropdownMenuRadioItem key={choice} value={choice}>
                                {t(`settings.vdesktop.backend.${choice}`)}
                              </DropdownMenuRadioItem>
                            ))}
                          </DropdownMenuRadioGroup>
                        </>
                      ) : null}

                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        className="text-err focus:text-err"
                        onSelect={() => setResetOpen(true)}
                      >
                        <Trash2 className="mr-2 h-3.5 w-3.5" aria-hidden="true" />
                        {t("settings.vdesktop.action.reset")}
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                ) : null}
              </>
            ) : null}

            <Switch
              checked={status.enabled}
              disabled={busy || ((unavailable || transitioning || isSetupError) && !status.enabled)}
              aria-label={t("settings.vdesktop.title")}
              onCheckedChange={(checked) => {
                if (!checked && transitioning) {
                  void bridge.cancelPrepare();
                }
                void applyPatch({ enabled: checked }, checked);
              }}
            />
          </div>

          {preparing ? (
            <div
              role="progressbar"
              aria-valuenow={percent}
              aria-valuemin={0}
              aria-valuemax={100}
              className="absolute inset-x-0 bottom-0 h-[2px] bg-surface-3"
            >
              <div
                className="h-full bg-[#8b7cf6] transition-[width] duration-200"
                style={{ width: `${Math.max(4, percent)}%` }}
              />
            </div>
          ) : null}
        </CardHeader>

        {status.enabled && !unavailable && !preparing ? (
          <CardContent className="flex flex-col gap-4">
            <div className="flex items-center gap-4">
              <b className="min-w-0 flex-1 text-body text-ink">{t("settings.vdesktop.resolution")}</b>
              <Select
                value={currentRes}
                disabled={busy || transitioning}
                onValueChange={(value) => void applyPatch({ resolution: value })}
              >
                <SelectTrigger className="w-[144px]" aria-label={t("settings.vdesktop.resolution")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {resolutionList.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            {!hideProfile ? (
              <div className="flex items-center gap-4">
                <b className="min-w-0 flex-1 text-body text-ink">{t("settings.vdesktop.profile")}</b>
                <Select
                  value={currentProfile}
                  disabled={busy || transitioning}
                  onValueChange={(value) => void applyPatch({ profile: value as VirtualDesktopProfile })}
                >
                  <SelectTrigger className="w-[144px]" aria-label={t("settings.vdesktop.profile")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {PROFILE_OPTIONS.map((profile) => (
                        <SelectItem key={profile} value={profile}>
                          {t(`settings.vdesktop.profile.${profile}`)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
            ) : null}

            <div className="flex items-center gap-4">
              <b className="min-w-0 flex-1 text-body text-ink">{t("settings.vdesktop.idleSleep")}</b>
              <Select
                value={String(currentIdle)}
                disabled={busy || transitioning}
                onValueChange={(value) => void applyPatch({ idle_sleep_minutes: Number(value) })}
              >
                <SelectTrigger className="w-[144px]" aria-label={t("settings.vdesktop.idleSleep")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {IDLE_SLEEP_OPTIONS.map((mins) => (
                      <SelectItem key={mins} value={String(mins)}>
                        {mins === 0
                          ? t("settings.vdesktop.idleNever")
                          : mins % 60 === 0
                            ? t("settings.desktop.hours", { count: mins / 60 })
                            : t("settings.desktop.minutes", { count: mins })}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>

            <div className="flex items-center gap-4">
              <b className="min-w-0 flex-1 text-body text-ink">{t("settings.vdesktop.mountWorkspace")}</b>
              <Switch
                checked={currentMount}
                disabled={busy || transitioning}
                aria-label={t("settings.vdesktop.mountWorkspace")}
                onCheckedChange={(checked) => void applyPatch({ mount_workspace: checked })}
              />
            </div>

            {!hideImage ? (
              <div className="flex flex-col gap-2.5">
                <div className="flex items-center gap-3">
                  <b className="min-w-0 flex-1 text-body text-ink">{t("settings.vdesktop.image")}</b>
                  <div className="flex items-center gap-2">
                    {updateAvailable ? (
                      <Button
                        size="sm"
                        variant="primary"
                        disabled={busy || transitioning}
                        onClick={() => void applyImageChange(catalog.recommendedImage, true)}
                      >
                        {t("settings.vdesktop.action.upgrade", { version: catalog.recommendedTag })}
                      </Button>
                    ) : restartPending ? (
                      <Button
                        size="sm"
                        disabled={busy || transitioning}
                        onClick={() => void runAction(() => bridge.restart(), t("settings.vdesktop.imageUpdated"))}
                      >
                        {t("settings.vdesktop.action.applyRestart")}
                      </Button>
                    ) : null}
                    <Select
                      value={selectImageValue}
                      disabled={busy || transitioning}
                      onValueChange={(value) => {
                        if (value === CUSTOM_IMAGE_VALUE) {
                          setCustomOpen(true);
                          setCustomDraft(status.image || configuredImageInfo.image);
                          return;
                        }
                        setCustomOpen(false);
                        setCustomDraft("");
                        void applyImageChange(`${catalog.repository}:${value}`, true);
                      }}
                    >
                      <SelectTrigger className="w-[144px]" aria-label={t("settings.vdesktop.image")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {officialTags.map((tag) => (
                            <SelectItem key={tag} value={tag}>
                              {tag === catalog.recommendedTag
                                ? t("settings.vdesktop.imageRecommended", { tag })
                                : tag}
                            </SelectItem>
                          ))}
                          <SelectItem value={CUSTOM_IMAGE_VALUE}>{t("settings.vdesktop.imageCustom")}</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                {showingCustomRow ? (
                  <div className="flex items-center gap-2">
                    <Input
                      value={customOpen ? customDraft : customDraft || status.image || ""}
                      disabled={busy || transitioning}
                      placeholder={t("settings.vdesktop.imagePlaceholder")}
                      aria-label={t("settings.vdesktop.imagePlaceholder")}
                      onChange={(e) => {
                        if (!customOpen) setCustomOpen(true);
                        setCustomDraft(e.target.value);
                      }}
                      onKeyDown={(e) => {
                        if (e.key === "Enter") {
                          const resolved = resolveUserVDesktopImageInput(
                            customOpen ? customDraft : status.image || "",
                            catalog,
                          );
                          if (resolved) void applyImageChange(resolved, true);
                        }
                      }}
                      className="flex-1 font-mono text-micro"
                    />
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={
                        busy ||
                        transitioning ||
                        !(customOpen ? customDraft.trim() : false)
                      }
                      onClick={() => {
                        const resolved = resolveUserVDesktopImageInput(customDraft, catalog);
                        void applyImageChange(resolved, true);
                      }}
                    >
                      {t("settings.vdesktop.action.apply")}
                    </Button>
                    {customOpen && configuredImageInfo.isOfficial ? (
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={busy}
                        onClick={() => {
                          setCustomOpen(false);
                          setCustomDraft("");
                        }}
                      >
                        {t("settings.vdesktop.action.cancel")}
                      </Button>
                    ) : null}
                  </div>
                ) : null}
              </div>
            ) : null}
          </CardContent>
        ) : null}
      </Card>

      <Dialog open={setupConfirm !== null} onOpenChange={(open) => !open && setSetupConfirm(null)}>
        <DialogContent className="max-w-[420px]">
          <DialogHeader>
            <DialogTitle>
              {setupConfirm ? t(`settings.vdesktop.setupConfirm.${setupConfirm}Title`) : ""}
            </DialogTitle>
            <DialogDescription>
              {setupConfirm ? t(`settings.vdesktop.setupConfirm.${setupConfirm}Body`) : ""}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            {(setupConfirm === "install" || setupConfirm === "upgrade") && bridge.openDockerDownload ? (
              <Button
                size="sm"
                variant="ghost"
                className="mr-auto text-ink-2"
                onClick={() => {
                  setSetupConfirm(null);
                  void bridge.openDockerDownload?.();
                }}
              >
                {t("settings.vdesktop.action.downloadManual")}
              </Button>
            ) : null}
            <Button size="sm" variant="ghost" onClick={() => setSetupConfirm(null)}>
              {t("settings.vdesktop.action.cancel")}
            </Button>
            <Button size="sm" disabled={busy} onClick={() => void runSetup()}>
              {t("settings.vdesktop.setupConfirm.continue")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={virtGuideOpen} onOpenChange={setVirtGuideOpen}>
        <DialogContent className="max-w-[400px]">
          <DialogHeader>
            <DialogTitle>{t("settings.vdesktop.virtGuide.title")}</DialogTitle>
            <DialogDescription>{t("settings.vdesktop.virtGuide.body")}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button size="sm" variant="ghost" onClick={() => setVirtGuideOpen(false)}>
              {t("settings.vdesktop.virtGuide.close")}
            </Button>
            <Button
              size="sm"
              disabled={busy}
              onClick={() => {
                setVirtGuideOpen(false);
                void runAction(() => bridge.status());
              }}
            >
              {t("settings.vdesktop.action.recheck")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={resetOpen} onOpenChange={setResetOpen}>
        <DialogContent className="max-w-[400px]">
          <DialogHeader>
            <DialogTitle>{t("settings.vdesktop.resetTitle")}</DialogTitle>
            <DialogDescription>{t("settings.vdesktop.resetConfirm")}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button size="sm" variant="ghost" onClick={() => setResetOpen(false)}>
              {t("settings.vdesktop.action.cancel")}
            </Button>
            <Button
              size="sm"
              variant="danger"
              disabled={busy}
              onClick={() => {
                setResetOpen(false);
                void runAction(() => bridge.reset(), t("settings.vdesktop.resetDone"));
              }}
            >
              {t("settings.vdesktop.action.reset")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
