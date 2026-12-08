import { useEffect, useState } from "react";
import { MoreHorizontal, Play, Power, RotateCw, Trash2 } from "lucide-react";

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

const RESOLUTION_OPTIONS = [
  { value: "1024x768", label: "1024 × 768" },
  { value: "1280x800", label: "1280 × 800" },
  { value: "1440x900", label: "1440 × 900" },
  { value: "1920x1080", label: "1920 × 1080" },
];

const PROFILE_OPTIONS: VirtualDesktopProfile[] = ["light", "standard", "plus"];
const IDLE_SLEEP_OPTIONS = [15, 30, 60, 0];

/**
 * Minimal machine-level card controlling the optional isolated Linux virtual desktop.
 * Stays collapsed to a single row while disabled; exposes only essential controls when enabled.
 */
export function VirtualDesktopCard({
  bridge,
  initialStatus = null,
}: {
  bridge: DesktopVirtualDesktopBridge;
  /** Optional pre-populated snapshot for deterministic previews and tests. */
  initialStatus?: VirtualDesktopStatus | null;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [status, setStatus] = useState<VirtualDesktopStatus | null>(initialStatus);
  const [busy, setBusy] = useState(false);
  const [resetOpen, setResetOpen] = useState(false);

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

  if (!status || status.error_reason === "runtime_unavailable") return null;

  const unavailable = status.state === "unavailable";
  const preparing = status.state === "preparing";
  const starting = status.state === "starting";
  const running = status.state === "running";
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

  const unavailableLabel =
    status.error_reason === "docker_required"
      ? t("settings.vdesktop.needDocker")
      : status.error_reason === "xvfb_required"
        ? t("settings.vdesktop.needXvfb")
        : status.error_reason === "kvm_required"
          ? t("settings.vdesktop.needKvm")
          : t("settings.vdesktop.state.unavailable");

  const statusPill = preparing
    ? { tone: "run" as const, text: t("settings.vdesktop.state.preparing", { percent }), cls: "bg-surface-2 text-ink-2" }
    : starting
      ? { tone: "run" as const, text: t("settings.vdesktop.state.starting"), cls: "bg-surface-2 text-ink-2" }
      : running
        ? { tone: "ok" as const, text: t("settings.vdesktop.state.running"), cls: "bg-ok-bg text-ok" }
        : status.state === "error"
          ? { tone: "err" as const, text: t("settings.vdesktop.state.error"), cls: "bg-err-bg text-err" }
          : { tone: "idle" as const, text: t("settings.vdesktop.state.sleeping"), cls: "bg-surface-2 text-ink-3" };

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
        <CardHeader className={cn("relative", !status.enabled && "border-b-0")}>
          <div className="flex min-w-0 items-center gap-2">
            <CardTitle>{t("settings.vdesktop.title")}</CardTitle>
            <span className="inline-flex items-center rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] font-medium text-ink-3">
              {t("settings.vdesktop.badge")}
            </span>
          </div>

          <div className="ml-auto flex items-center gap-2">
            {unavailable ? (
              <span className="text-mini text-ink-3">{unavailableLabel}</span>
            ) : status.enabled ? (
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
                ) : running ? (
                  <Button
                    size="sm"
                    onClick={() => void bridge.openInStage("expanded")}
                    disabled={busy}
                  >
                    {t("settings.vdesktop.action.open")}
                  </Button>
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

                {!transitioning ? (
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
              disabled={busy || (unavailable && !status.enabled)}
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
          </CardContent>
        ) : null}
      </Card>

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
