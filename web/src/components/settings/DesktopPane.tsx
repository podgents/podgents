import { useCallback, useEffect, useState } from "react";
import { RefreshCw, Server } from "lucide-react";

import { DesktopPermissionsPanel } from "@/components/desktop/DesktopPermissionsPanel";
import { VirtualDesktopCard } from "@/components/settings/VirtualDesktopCard";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import {
  clearStoredStandaloneWorkspace,
  switchStandaloneToastMessage,
} from "@/components/shell/DesktopRuntimeSync";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Pill } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import {
  desktopBridge,
  desktopLiveStageBridge,
  desktopPermissionsBridge,
  desktopVirtualDesktopBridge,
  type AppUpdateState,
  type DesktopLiveStageStatus,
  type DesktopPermissionsSnapshot,
  type LocalRuntimeError,
  type LocalRuntimeSettings,
  type LocalRuntimeStatus,
} from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { useMeta } from "@/hooks/useControlPlane";
import { useI18n } from "@/lib/i18n";
import {
  createLocalRuntimeToken,
  disconnectLocalRuntime,
  getLocalRuntimeStatus,
  type ServerLocalRuntimeStatus,
} from "@/lib/infra";
import { useSession } from "@/lib/session";

/** Runs a desktop can execute at once; beyond this the laptop competes with itself. */
const CAPACITY_OPTIONS = [1, 2, 3, 4, 5, 6, 7, 8];
/** Run limits in minutes; 0 means a run is never cut by duration. */
const RUN_TIMEOUT_OPTIONS = [0, 30, 60, 120, 240, 480];
/** Silence tolerated before a run counts as hung, in minutes; 0 disables the fallback. */
const IDLE_TIMEOUT_OPTIONS = [0, 15, 30, 60, 120, 240];

/**
 * Desktop-only settings: app updates and the bundled local runtime (pinned Pi + Daemon).
 * The bundled Pi follows the desktop app version (pinned in the repository versions.env) and never
 * self-updates; this pane exposes its read-only version, per-workspace connection controls
 * (connect/reconnect/disconnect), and Daemon execution limits.
 */
export function DesktopPane() {
  const { t } = useI18n();
  const { toast } = useToast();
  const session = useSession();
  const metaState = useMeta(session.config);
  const desktop = desktopBridge();
  const updates = desktop?.updates;
  const desktopWindow = desktop?.window;
  const runtime = desktop?.localRuntime;
  const permissions = desktopPermissionsBridge();
  const liveStage = desktopLiveStageBridge();
  const virtualDesktop = desktopVirtualDesktopBridge();
  const workspaceId = session.config.workspaceId ?? "";
  const userId = session.user?.id ?? "";
  const canLocalRuntime = session.status === "authenticated" && Boolean(workspaceId) && Boolean(userId) && session.can("infra.runtime.local");

  const [autoUpdate, setAutoUpdate] = useState(true);
  const [closeToBackground, setCloseToBackground] = useState(true);
  const [updateState, setUpdateState] = useState<AppUpdateState | null>(null);
  const [checking, setChecking] = useState(false);
  const [permissionsSnapshot, setPermissionsSnapshot] = useState<DesktopPermissionsSnapshot | null>(null);
  const [refreshingPermissions, setRefreshingPermissions] = useState(false);
  const [liveStageStatus, setLiveStageStatus] = useState<DesktopLiveStageStatus | null>(null);
  const [runtimeStatus, setRuntimeStatus] = useState<LocalRuntimeStatus | null>(null);
  const [remoteStatus, setRemoteStatus] = useState<ServerLocalRuntimeStatus | null>(null);
  const [runtimeError, setRuntimeError] = useState<LocalRuntimeError | null>(null);
  const [savedSettings, setSavedSettings] = useState<LocalRuntimeSettings | null>(null);
  const [draft, setDraft] = useState<LocalRuntimeSettings | null>(null);
  const [saving, setSaving] = useState(false);
  const [connectionBusy, setConnectionBusy] = useState(false);

  useEffect(() => {
    if (!runtime) return;
    let active = true;
    const apply = (next: LocalRuntimeStatus) => {
      if (!active) return;
      setRuntimeStatus(next);
      setRuntimeError(next.state === "enrolled" ? next.error ?? null : null);
    };
    void runtime.status().then(apply).catch(() => undefined);
    const unsubscribe = runtime.onStatus?.(apply);
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [runtime]);

  const localMachineId = workspaceId ? runtimeStatus?.machineIds?.[workspaceId] : undefined;
  const localDeviceId = runtimeStatus?.deviceId;

  useEffect(() => {
    if (!runtime || !canLocalRuntime || !runtimeStatus) {
      setRemoteStatus(null);
      return;
    }
    const controller = new AbortController();
    void getLocalRuntimeStatus(session.config, workspaceId, {
      machineId: localMachineId,
      deviceId: localDeviceId,
      signal: controller.signal,
    })
      .then((next) => {
        if (!controller.signal.aborted) setRemoteStatus(next);
      })
      .catch(() => undefined);
    return () => controller.abort();
  }, [runtime, canLocalRuntime, runtimeStatus, localMachineId, localDeviceId, session.config, workspaceId]);

  useEffect(() => {
    if (!runtime?.settings) return;
    let active = true;
    void runtime
      .settings()
      .then((next) => {
        if (!active) return;
        setSavedSettings(next);
        setDraft(next);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [runtime]);

  const refreshPermissions = useCallback(async () => {
    if (!permissions || refreshingPermissions) return;
    setRefreshingPermissions(true);
    try {
      const next = await permissions.status();
      setPermissionsSnapshot(next);
    } catch {
      /* Keep last snapshot when the bridge is busy. */
    } finally {
      setRefreshingPermissions(false);
    }
  }, [permissions, refreshingPermissions]);

  useEffect(() => {
    if (!permissions) return;
    let active = true;
    void permissions
      .status()
      .then((next) => {
        if (active) setPermissionsSnapshot(next);
      })
      .catch(() => undefined);
    const unsubscribe = permissions.onStatus?.((next) => {
      if (active) setPermissionsSnapshot(next);
    });
    const onFocus = () => {
      void permissions
        .status()
        .then((next) => {
          if (active) setPermissionsSnapshot(next);
        })
        .catch(() => undefined);
    };
    window.addEventListener("focus", onFocus);
    return () => {
      active = false;
      unsubscribe?.();
      window.removeEventListener("focus", onFocus);
    };
  }, [permissions]);

  useEffect(() => {
    if (!liveStage) return;
    let active = true;
    void liveStage
      .status()
      .then((next) => {
        if (active && next) setLiveStageStatus(next);
      })
      .catch(() => undefined);
    const unsubscribe = liveStage.onStatus?.((next) => {
      if (active) setLiveStageStatus(next);
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [liveStage]);

  useEffect(() => {
    if (!updates) return;
    let active = true;
    void updates
      .state()
      .then((next) => {
        if (active) setUpdateState(next);
      })
      .catch(() => undefined);
    const unsubscribe = updates.onState?.((next) => {
      if (active) setUpdateState(next);
    });
    void updates
      .getAutoUpdate()
      .then((value) => {
        if (active) setAutoUpdate(value);
      })
      .catch(() => undefined);
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [updates]);

  useEffect(() => {
    if (!desktopWindow?.getCloseToBackground) return;
    let active = true;
    void desktopWindow
      .getCloseToBackground()
      .then((value) => {
        if (active) setCloseToBackground(value);
      })
      .catch(() => undefined);
    return () => {
      active = false;
    };
  }, [desktopWindow]);

  if (!desktop) return null;

  const checkApp = async () => {
    if (!updates || checking) return;
    setChecking(true);
    try {
      await updates.check();
    } catch {
      /* The shell reports failures through the update state. */
    } finally {
      setChecking(false);
    }
  };

  const toggleApp = (next: boolean) => {
    setAutoUpdate(next);
    void updates
      ?.setAutoUpdate(next)
      .then((value) => setAutoUpdate(value))
      .catch(() => setAutoUpdate(!next));
  };

  const toggleCloseToBackground = (next: boolean) => {
    setCloseToBackground(next);
    void desktopWindow
      ?.setCloseToBackground(next)
      .then((value) => setCloseToBackground(value))
      .catch(() => setCloseToBackground(!next));
  };

  const configurable = Boolean(runtime?.settings && runtime?.saveSettings);
  const showRuntimeCard = Boolean(runtime) && runtimeStatus?.state !== "unavailable" && (configurable || canLocalRuntime);
  const runTimeoutOptions = withCurrent(RUN_TIMEOUT_OPTIONS, draft?.runTimeoutMinutes);
  const idleTimeoutOptions = withCurrent(IDLE_TIMEOUT_OPTIONS, draft?.idleTimeoutMinutes);
  const changed =
    Boolean(draft && savedSettings) &&
    (draft!.capacity !== savedSettings!.capacity ||
      draft!.runTimeoutMinutes !== savedSettings!.runTimeoutMinutes ||
      draft!.idleTimeoutMinutes !== savedSettings!.idleTimeoutMinutes);

  const serverUrl = (session.config.baseUrl || (typeof window !== "undefined" ? window.location.origin : "")).replace(/\/+$/, "");
  const locallyConnectedForWorkspace = workspaceId
    ? Boolean(
        runtimeStatus?.state === "enrolled" &&
          runtimeStatus.workspaces?.includes(workspaceId) &&
          (!userId || !runtimeStatus.owners?.[workspaceId] || runtimeStatus.owners[workspaceId] === userId),
      )
    : runtimeStatus?.state === "enrolled";

  const standaloneMachine = remoteStatus?.standalone_machine ?? null;
  const connectionState: "admin_revoked" | "connected" | "standalone" | "disconnected" =
    remoteStatus?.state === "admin_revoked"
      ? "admin_revoked"
      : locallyConnectedForWorkspace && (!remoteStatus || remoteStatus.state === "active")
        ? "connected"
        : standaloneMachine
          ? "standalone"
          : "disconnected";

  const reconnectRuntime = async () => {
    if (!runtime || !canLocalRuntime || connectionBusy) return;
    const switchingStandalone = Boolean(standaloneMachine);
    setConnectionBusy(true);
    try {
      const target = { machineId: localMachineId, deviceId: localDeviceId };
      const issued = await createLocalRuntimeToken(session.config, workspaceId, target);
      const next = await runtime.enable({ serverUrl, token: issued.token, workspaceId, userId });
      clearStoredStandaloneWorkspace(workspaceId);
      setRuntimeStatus(next);
      setRuntimeError(next.state === "enrolled" ? next.error ?? null : null);
      const cleanup =
        switchingStandalone && runtime.stopStandalone
          ? await runtime.stopStandalone(workspaceId).catch(() => null)
          : null;
      const remote = await getLocalRuntimeStatus(session.config, workspaceId, {
        machineId: next.machineIds?.[workspaceId] ?? localMachineId,
        deviceId: next.deviceId ?? localDeviceId,
      }).catch(() => null);
      if (remote) setRemoteStatus(remote);
      toast({
        message: switchingStandalone
          ? switchStandaloneToastMessage(cleanup, t)
          : t("settings.desktop.runtimeReconnected"),
      });
    } catch (error) {
      if (error instanceof ApiFailure && error.details?.reason === "desktop_runtime_revoked") {
        setRemoteStatus({ state: "admin_revoked" });
        toast({ message: t("settings.desktop.runtimeAdminRevokedHint"), tone: "error" });
      } else {
        toast({
          message: switchingStandalone
            ? t("desktop.runtimeChoice.switchFailed")
            : t("settings.desktop.runtimeReconnectFailed"),
          tone: "error",
        });
      }
    } finally {
      setConnectionBusy(false);
    }
  };

  const canTargetCurrentDevice = Boolean(localMachineId || localDeviceId);

  const disconnectRuntime = async () => {
    if (!runtime || !canLocalRuntime || connectionBusy || !canTargetCurrentDevice) return;
    setConnectionBusy(true);
    try {
      const remote = await disconnectLocalRuntime(session.config, workspaceId, {
        machineId: localMachineId,
        deviceId: localDeviceId,
      });
      setRemoteStatus(remote);
      if (runtime.disable) {
        const next = await runtime.disable(workspaceId);
        setRuntimeStatus(next);
        setRuntimeError(next.state === "enrolled" ? next.error ?? null : null);
      }
      toast({ message: t("settings.desktop.runtimeDisconnected") });
    } catch {
      toast({ message: t("settings.desktop.runtimeDisconnectFailed"), tone: "error" });
    } finally {
      setConnectionBusy(false);
    }
  };

  const saveRuntime = async () => {
    if (!runtime?.saveSettings || !draft) return;
    setSaving(true);
    try {
      const next = await runtime.saveSettings(draft);
      setSavedSettings(next);
      setDraft(next);
      toast({ message: t("settings.desktop.runtimeSaved") });
      void runtime
        .status()
        .then((status) => {
          setRuntimeStatus(status);
          setRuntimeError(status.state === "enrolled" ? status.error ?? null : null);
        })
        .catch(() => undefined);
    } catch {
      toast({ message: t("settings.desktop.runtimeSaveFailed"), tone: "error" });
    } finally {
      setSaving(false);
    }
  };

  if (!updates && !desktopWindow && !showRuntimeCard && !permissionsSnapshot && !liveStageStatus && !virtualDesktop) {
    return null;
  }

  const isUnsignedMac = updateState?.unsupportedReason === "unsigned_mac";
  /** A background rebuild owns the update flow until it finishes or is cancelled. */
  const rebuilding = updateState?.phase === "applying";
  const applicablePermissions = permissionsSnapshot?.items.filter((item) => item.state !== "unsupported") ?? [];
  const readyPermissions = applicablePermissions.filter((item) => item.state === "granted").length;
  const isFloatingStage = (liveStageStatus?.presentation ?? "embedded") === "floating";

  return (
    <div className="flex flex-col gap-4">
      {permissionsSnapshot ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("desktop.permissions.title")}</CardTitle>
            <div className="ml-auto flex items-center gap-2">
              <span className="font-mono text-mini text-ink-3">
                {t("desktop.permissions.progress", {
                  ready: readyPermissions,
                  total: applicablePermissions.length,
                })}
              </span>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t("desktop.permissions.refresh")}
                onClick={() => void refreshPermissions()}
                disabled={refreshingPermissions}
              >
                <RefreshCw
                  className={`ic h-3.5 w-3.5 ${refreshingPermissions ? "animate-spin" : ""}`}
                  aria-hidden="true"
                />
              </Button>
            </div>
          </CardHeader>
          <CardContent>
            <DesktopPermissionsPanel snapshot={permissionsSnapshot} onSnapshot={setPermissionsSnapshot} />
          </CardContent>
        </Card>
      ) : null}

      {liveStage && liveStageStatus ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.desktop.liveStage")}</CardTitle>
            {isFloatingStage ? (
              <div className="ml-auto">
                <Button
                  size="sm"
                  onClick={() =>
                    void (liveStageStatus.visible ? liveStage.hide() : liveStage.open("mini"))
                      .then((next) => {
                        if (next) setLiveStageStatus(next);
                      })
                      .catch(() => undefined)
                  }
                >
                  {liveStageStatus.visible ? t("settings.desktop.liveStageHide") : t("settings.desktop.liveStageOpen")}
                </Button>
              </div>
            ) : null}
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            {typeof liveStage.setPresentation === "function" ? (
              <div className="flex items-center gap-4">
                <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.liveStageMode")}</b>
                <div
                  role="tablist"
                  aria-label={t("settings.desktop.liveStageMode")}
                  className="inline-flex items-center rounded-full bg-surface-2 p-0.5 border border-line-soft"
                >
                  {(["embedded", "floating"] as const).map((mode) => {
                    const selected = (liveStageStatus.presentation ?? "embedded") === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        role="tab"
                        aria-selected={selected}
                        onClick={() => {
                          setLiveStageStatus((current) => (current ? { ...current, presentation: mode } : current));
                          void liveStage
                            .setPresentation?.(mode)
                            .then((updated) => {
                              if (updated) setLiveStageStatus(updated);
                            })
                            .catch(() => undefined);
                        }}
                        className={`rounded-full px-3 py-1 text-small font-medium transition-colors ${
                          selected ? "bg-surface text-ink shadow-xs" : "text-ink-3 hover:text-ink-2"
                        }`}
                      >
                        {t(`settings.desktop.liveStageMode.${mode}`)}
                      </button>
                    );
                  })}
                </div>
              </div>
            ) : null}

            {isFloatingStage ? (
              <div className="flex items-center gap-4">
                <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.liveStageAuto")}</b>
                <Switch
                  checked={liveStageStatus.enabled}
                  onCheckedChange={(next) => {
                    setLiveStageStatus((current) => (current ? { ...current, enabled: next } : current));
                    void liveStage
                      .setEnabled(next)
                      .then((updated) => {
                        if (updated) setLiveStageStatus(updated);
                      })
                      .catch(() => undefined);
                  }}
                  aria-label={t("settings.desktop.liveStageAuto")}
                />
              </div>
            ) : null}

            {typeof liveStage.setForegroundApprovalRequired === "function" ? (
              <div className="flex items-center gap-4">
                <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.foregroundApproval")}</b>
                <Switch
                  checked={liveStageStatus.foregroundApprovalRequired !== false}
                  onCheckedChange={(next) => {
                    setLiveStageStatus((current) =>
                      current ? { ...current, foregroundApprovalRequired: next } : current,
                    );
                    void liveStage
                      .setForegroundApprovalRequired?.(next)
                      .then((updated) => {
                        if (updated) setLiveStageStatus(updated);
                      })
                      .catch(() => undefined);
                  }}
                  aria-label={t("settings.desktop.foregroundApproval")}
                />
              </div>
            ) : null}

            {liveStageStatus.supportsDesktopCursorOverlay ? (
              <div className="flex items-center gap-4">
                <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.desktopCursorOverlay")}</b>
                <Switch
                  checked={liveStageStatus.desktopCursorOverlay}
                  onCheckedChange={(next) => {
                    setLiveStageStatus((current) => (current ? { ...current, desktopCursorOverlay: next } : current));
                    void liveStage
                      .setDesktopCursorOverlay(next)
                      .then((updated) => {
                        if (updated) setLiveStageStatus(updated);
                      })
                      .catch(() => undefined);
                  }}
                  aria-label={t("settings.desktop.desktopCursorOverlay")}
                />
              </div>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      {virtualDesktop ? (
        <VirtualDesktopCard
          bridge={virtualDesktop}
          vdesktopMeta={metaState.meta?.virtual_desktop}
          canOpenInStage={isFloatingStage}
        />
      ) : null}

      {desktopWindow ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.desktop.window")}</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <div className="flex items-center gap-4">
              <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.closeToBackground")}</b>
              <Switch
                checked={closeToBackground}
                onCheckedChange={toggleCloseToBackground}
                aria-label={t("settings.desktop.closeToBackground")}
              />
            </div>
          </CardContent>
        </Card>
      ) : null}

      {updates ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.desktop.title")}</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <div className="flex flex-col gap-3 desk:flex-row desk:items-center desk:gap-4">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                  <b className="text-body text-ink">{t("settings.desktop.app")}</b>
                  <span className="font-mono text-mini text-ink-3">v{desktop.version}</span>
                </div>
                {isUnsignedMac ? (
                  <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.desktop.unsignedMacHint")}</p>
                ) : null}
              </div>
              <Button
                size="sm"
                onClick={() => void checkApp()}
                disabled={checking || rebuilding}
                aria-busy={checking || rebuilding}
              >
                {checking || rebuilding ? <MosaicSpinner size={12} /> : null}
                {checking || rebuilding ? t("settings.desktop.checking") : t("settings.desktop.check")}
              </Button>
            </div>

            {!isUnsignedMac ? (
              <div className="flex items-center gap-4">
                <div className="min-w-0 flex-1">
                  <b className="block text-body text-ink">{t("settings.desktop.autoUpdate")}</b>
                  <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.desktop.autoUpdateHint")}</p>
                </div>
                <Switch checked={autoUpdate} onCheckedChange={toggleApp} aria-label={t("settings.desktop.autoUpdate")} />
              </div>
            ) : null}
          </CardContent>
        </Card>
      ) : null}

      {showRuntimeCard ? (
        <Card>
          <CardHeader>
            <CardTitle>{t("settings.desktop.runtime")}</CardTitle>
            {runtimeStatus ? (
              <span
                className={`ml-auto text-mini ${
                  connectionState === "admin_revoked" ? "text-err" : "text-ink-3"
                }`}
              >
                {connectionState === "admin_revoked"
                  ? t("settings.desktop.runtimeAdminRevoked")
                  : connectionState === "connected"
                    ? t("settings.desktop.runtimeEnrolled")
                    : connectionState === "standalone"
                      ? t("settings.desktop.runtimeStandalone")
                      : t("settings.desktop.runtimeIdle")}
              </span>
            ) : null}
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <div className="flex flex-col gap-3 desk:flex-row desk:items-center desk:gap-4">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                  <b className="text-body text-ink">{t("settings.desktop.bundledPi")}</b>
                  <span className="font-mono text-mini text-ink-3">
                    {runtimeStatus?.piVersion ? `v${runtimeStatus.piVersion}` : "—"}
                  </span>
                </div>
                <p className="m-0 mt-0.5 text-small text-ink-3">{t("settings.desktop.bundledPiHint")}</p>
              </div>
              {canLocalRuntime ? (
                connectionState === "connected" ? (
                  <Button
                    size="sm"
                    onClick={() => void disconnectRuntime()}
                    disabled={connectionBusy || !canTargetCurrentDevice}
                    aria-busy={connectionBusy}
                  >
                    {connectionBusy ? <MosaicSpinner size={12} /> : null}
                    {t("settings.desktop.runtimeDisconnect")}
                  </Button>
                ) : connectionState === "standalone" || connectionState === "disconnected" ? (
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => void reconnectRuntime()}
                    disabled={connectionBusy}
                    aria-busy={connectionBusy}
                  >
                    {connectionBusy ? <MosaicSpinner size={12} /> : null}
                    {connectionState === "standalone"
                      ? t("settings.desktop.runtimeSwitchToDesktop")
                      : t("settings.desktop.runtimeReconnect")}
                  </Button>
                ) : null
              ) : null}
            </div>

            {connectionState === "standalone" && standaloneMachine ? (
              <div className="flex items-center gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-2.5">
                <Server className="h-4 w-4 flex-none text-ink-3" aria-hidden="true" />
                <div className="flex min-w-0 flex-1 items-baseline gap-2">
                  <b className="truncate text-body text-ink">{standaloneMachine.name}</b>
                  {standaloneMachine.daemon_version ? (
                    <span className="flex-none font-mono text-mini text-ink-3">
                      v{standaloneMachine.daemon_version}
                    </span>
                  ) : null}
                </div>
                <Pill tone={standaloneMachine.daemon_state === "online" ? "ok" : "warn"} size="sm">
                  {standaloneMachine.daemon_state === "online" ||
                  standaloneMachine.daemon_state === "offline" ||
                  standaloneMachine.daemon_state === "unknown"
                    ? t(`machine.state.${standaloneMachine.daemon_state}`)
                    : standaloneMachine.daemon_state}
                </Pill>
              </div>
            ) : null}

            {connectionState === "admin_revoked" ? (
              <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-2.5 text-small text-ink-2">
                {t("settings.desktop.runtimeAdminRevokedHint")}
              </div>
            ) : null}

            {configurable ? (
              <>
                <div className="flex items-center gap-4">
                  <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.capacity")}</b>
                  <Select
                    value={String(draft?.capacity ?? 1)}
                    onValueChange={(value) => setDraft((current) => (current ? { ...current, capacity: Number(value) } : current))}
                  >
                    <SelectTrigger className="w-[120px]" aria-label={t("settings.desktop.capacity")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {CAPACITY_OPTIONS.map((value) => (
                          <SelectItem key={value} value={String(value)}>
                            {t("settings.desktop.tasks", { count: value })}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex items-center gap-4">
                  <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.runLimit")}</b>
                  <Select
                    value={String(draft?.runTimeoutMinutes ?? 0)}
                    onValueChange={(value) =>
                      setDraft((current) => (current ? { ...current, runTimeoutMinutes: Number(value) } : current))
                    }
                  >
                    <SelectTrigger className="w-[120px]" aria-label={t("settings.desktop.runLimit")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {runTimeoutOptions.map((value) => (
                          <SelectItem key={value} value={String(value)}>
                            {minutesLabel(value, t)}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex items-center gap-4">
                  <b className="min-w-0 flex-1 text-body text-ink">{t("settings.desktop.idleLimit")}</b>
                  <Select
                    value={String(draft?.idleTimeoutMinutes ?? 120)}
                    onValueChange={(value) =>
                      setDraft((current) => (current ? { ...current, idleTimeoutMinutes: Number(value) } : current))
                    }
                  >
                    <SelectTrigger className="w-[120px]" aria-label={t("settings.desktop.idleLimit")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {idleTimeoutOptions.map((value) => (
                          <SelectItem key={value} value={String(value)}>
                            {value === 0 ? t("settings.desktop.idleOff") : minutesLabel(value, t)}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                <div className="flex items-center gap-4">
                  <p
                    role="status"
                    className={`m-0 min-w-0 flex-1 text-small ${runtimeError ? "text-err" : "text-ink-3"}`}
                  >
                    {runtimeError ? runtimeErrorText(runtimeError, t) : t("settings.desktop.runtimeRestartHint")}
                  </p>
                  <Button size="sm" variant="primary" onClick={() => void saveRuntime()} disabled={!changed || saving}>
                    {saving ? t("common.saving") : t("common.save")}
                  </Button>
                </div>
              </>
            ) : null}
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}

function runtimeErrorText(
  error: LocalRuntimeError,
  t: (key: string, params?: Record<string, string | number>) => string,
): string {
  const holder = error.holder;
  if (error.reason === "already_running" && holder?.pid) {
    return t("settings.desktop.runtimeBlocked", {
      pid: holder.pid,
      version: holder.version ?? t("settings.desktop.runtimeUnknownVersion"),
    });
  }
  return error.detail || t("settings.desktop.runtimeDown");
}

/** Keeps a hand-edited value selectable instead of leaving the trigger empty. */
function withCurrent(options: number[], current: number | undefined): number[] {
  if (current === undefined || options.includes(current)) return options;
  return [...options, current].sort((left, right) => left - right);
}

function minutesLabel(
  minutes: number,
  t: (key: string, params?: Record<string, string | number>) => string,
): string {
  if (minutes === 0) return t("settings.desktop.noLimit");
  if (minutes % 60 === 0) return t("settings.desktop.hours", { count: minutes / 60 });
  return t("settings.desktop.minutes", { count: minutes });
}
