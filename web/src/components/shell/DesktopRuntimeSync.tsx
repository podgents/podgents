import { useEffect, useState } from "react";
import { Laptop, Server } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Modal } from "@/components/ui/modal";
import { Pill } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import {
  desktopLiveStageBridge,
  desktopPermissionsBridge,
  localRuntimeBridge,
  type DesktopPermissionsSnapshot,
  type StopStandaloneResult,
} from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createLocalRuntimeToken,
  getLocalRuntimeStatus,
  type StandaloneMachine,
} from "@/lib/infra";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

const KEEP_STANDALONE_STORAGE_KEY = "podgents:desktop:keep-standalone";

interface StandaloneConflict {
  workspaceId: string;
  workspaceName?: string;
  serverUrl: string;
  userId: string;
  target: { machineId?: string; deviceId?: string };
  machine: StandaloneMachine;
}

type RuntimeChoice = "standalone" | "desktop";

function hasPendingOnboarding(snapshot: DesktopPermissionsSnapshot | null | undefined): boolean {
  if (!snapshot || snapshot.onboardingCompleted) return false;
  return snapshot.items.some((item) => item.state !== "granted" && item.state !== "unsupported");
}

function readStoredStandaloneWorkspaces(): string[] {
  if (typeof window === "undefined") return [];
  try {
    const raw = window.localStorage.getItem(KEEP_STANDALONE_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw) as unknown;
    return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === "string") : [];
  } catch {
    return [];
  }
}

function writeStoredStandaloneWorkspace(workspaceId: string, keep: boolean): void {
  if (typeof window === "undefined") return;
  try {
    const current = new Set(readStoredStandaloneWorkspaces());
    if (keep) current.add(workspaceId);
    else current.delete(workspaceId);
    window.localStorage.setItem(KEEP_STANDALONE_STORAGE_KEY, JSON.stringify(Array.from(current)));
  } catch {
    /* Ignore storage failures; the shell's own preferences file is authoritative. */
  }
}

export function clearStoredStandaloneWorkspace(workspaceId: string): void {
  writeStoredStandaloneWorkspace(workspaceId, false);
}

export function switchStandaloneToastMessage(
  cleanup: StopStandaloneResult | null | undefined,
  t: (key: string, params?: Record<string, string | number>) => string,
): string {
  if (!cleanup || cleanup.outcome === "not_found") {
    return t("desktop.runtimeChoice.switched");
  }
  if (cleanup.outcome === "stopped") {
    return t("desktop.runtimeChoice.switchedStopped");
  }
  if (cleanup.outcome === "kept_for_other_workspaces") {
    return t("desktop.runtimeChoice.switchedKeptOther");
  }
  return t("desktop.runtimeChoice.switchedManual", {
    command: cleanup.command || "podgents daemon service uninstall",
  });
}

/**
 * Keeps the Pi runtime bundled with the desktop app aligned with the workspace's control-plane state.
 *
 * The web build has no bridge, so this is a no-op in a browser. Enrollment respects server-side
 * revocation, user-initiated disconnects, and any active standalone Daemon already serving this
 * same computer in the same workspace: when one is detected, the user chooses whether to keep the
 * standalone Daemon or switch this workspace over to the desktop runtime.
 */
export function DesktopRuntimeSync() {
  const { t } = useI18n();
  const { toast } = useToast();
  const session = useSession();
  const bridge = localRuntimeBridge();
  const permissionsBridge = desktopPermissionsBridge();
  const liveStageBridge = desktopLiveStageBridge();
  const workspaceId = session.config.workspaceId ?? "";
  const workspaceName = session.workspace?.name;
  const userId = session.user?.id ?? "";
  const authenticated = session.status === "authenticated";
  const allowed = session.can("infra.runtime.local");
  const config = session.config;

  const [conflict, setConflict] = useState<StandaloneConflict | null>(null);
  const [choice, setChoice] = useState<RuntimeChoice>("standalone");
  const [stopStandalone, setStopStandalone] = useState(true);
  const [busy, setBusy] = useState(false);
  const [permissionsBlocking, setPermissionsBlocking] = useState(false);

  // Navigate to the topic when the user clicks a topic provenance badge or docks the floating stage window.
  useEffect(() => {
    if (!liveStageBridge?.onOpenTopic || !authenticated) return;
    return liveStageBridge.onOpenTopic((topicId) => {
      const trimmed = topicId.trim();
      if (trimmed) navigate(`topics/${trimmed}`);
    });
  }, [liveStageBridge, authenticated]);

  // Wait until the first-run permissions onboarding modal closes before presenting the runtime choice.
  useEffect(() => {
    if (!permissionsBridge || !authenticated) {
      setPermissionsBlocking(false);
      return;
    }
    let active = true;
    void permissionsBridge
      .status()
      .then((snapshot) => {
        if (active) setPermissionsBlocking(hasPendingOnboarding(snapshot));
      })
      .catch(() => {
        if (active) setPermissionsBlocking(false);
      });
    const unsubscribe = permissionsBridge.onStatus?.((snapshot) => {
      if (active) setPermissionsBlocking(hasPendingOnboarding(snapshot));
    });
    return () => {
      active = false;
      unsubscribe?.();
    };
  }, [permissionsBridge, authenticated]);

  useEffect(() => {
    setConflict(null);
    setChoice("standalone");
    setStopStandalone(true);
    setBusy(false);

    if (!bridge || !authenticated || !workspaceId || !userId || !allowed) return;
    let cancelled = false;
    const serverUrl = (config.baseUrl || window.location.origin).replace(/\/+$/, "");

    void (async () => {
      const status = await bridge.status();
      if (cancelled || status.state === "unavailable") return;

      const localMachineId = status.machineIds?.[workspaceId];
      const target = { machineId: localMachineId, deviceId: status.deviceId };
      const remote = await getLocalRuntimeStatus(config, workspaceId, target).catch(() => null);
      if (cancelled) return;

      const locallyEnrolled =
        status.serverUrl === serverUrl &&
        Boolean(status.workspaces?.includes(workspaceId)) &&
        status.owners?.[workspaceId] === userId;

      if (remote?.state === "admin_revoked" || remote?.state === "disconnected") {
        if (status.workspaces?.includes(workspaceId)) {
          await bridge.disable?.(workspaceId).catch(() => undefined);
        }
        return;
      }

      if (locallyEnrolled) {
        if (!remote || (remote.state === "active" && (!localMachineId || localMachineId === remote.machine_id))) {
          return;
        }
      }

      const keptStandalone =
        Boolean(status.standaloneWorkspaces?.includes(workspaceId)) ||
        (!bridge.keepStandalone && readStoredStandaloneWorkspaces().includes(workspaceId));

      if (remote?.standalone_machine) {
        if (keptStandalone) return;
        setConflict({
          workspaceId,
          workspaceName,
          serverUrl,
          userId,
          target,
          machine: remote.standalone_machine,
        });
        return;
      }

      if (keptStandalone) return;

      const issued = await createLocalRuntimeToken(config, workspaceId, target);
      if (cancelled) return;
      await bridge.enable({ serverUrl, token: issued.token, workspaceId, userId });
    })().catch(() => {
      /* A failed enrollment stays invisible here: Desktop Settings and each Agent report the blocker. */
    });

    return () => {
      cancelled = true;
    };
  }, [bridge, authenticated, workspaceId, workspaceName, userId, allowed, config]);

  if (!bridge || !conflict || permissionsBlocking) return null;

  const isOnline = conflict.machine.daemon_state === "online";
  const machineStateLabel =
    conflict.machine.daemon_state === "online" ||
    conflict.machine.daemon_state === "offline" ||
    conflict.machine.daemon_state === "unknown"
      ? t(`machine.state.${conflict.machine.daemon_state}`)
      : conflict.machine.daemon_state;

  const dismiss = () => {
    if (busy) return;
    setConflict(null);
  };

  const confirm = async () => {
    if (busy) return;
    setBusy(true);
    try {
      if (choice === "standalone") {
        if (bridge.keepStandalone) {
          await bridge.keepStandalone(conflict.workspaceId);
        }
        writeStoredStandaloneWorkspace(conflict.workspaceId, true);
        setConflict(null);
        toast({ message: t("desktop.runtimeChoice.kept") });
        return;
      }

      const issued = await createLocalRuntimeToken(config, conflict.workspaceId, conflict.target);
      await bridge.enable({
        serverUrl: conflict.serverUrl,
        token: issued.token,
        workspaceId: conflict.workspaceId,
        userId: conflict.userId,
      });
      writeStoredStandaloneWorkspace(conflict.workspaceId, false);
      const cleanup =
        stopStandalone && bridge.stopStandalone
          ? await bridge.stopStandalone(conflict.workspaceId).catch(() => null)
          : null;
      setConflict(null);
      toast({ message: switchStandaloneToastMessage(cleanup, t) });
    } catch (error) {
      if (error instanceof ApiFailure && error.details?.reason === "desktop_runtime_revoked") {
        toast({ message: t("settings.desktop.runtimeAdminRevokedHint"), tone: "error" });
        setConflict(null);
      } else {
        toast({ message: t("desktop.runtimeChoice.switchFailed"), tone: "error" });
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={dismiss}
      title={t("desktop.runtimeChoice.title")}
      description={conflict.workspaceName}
      footer={
        <Button variant="primary" onClick={() => void confirm()} disabled={busy} aria-busy={busy}>
          {busy ? <MosaicSpinner size={12} /> : null}
          {choice === "standalone"
            ? t("desktop.runtimeChoice.confirmKeep")
            : t("desktop.runtimeChoice.confirmSwitch")}
        </Button>
      }
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-2.5">
          <Server className="h-4 w-4 flex-none text-ink-3" aria-hidden="true" />
          <div className="flex min-w-0 flex-1 items-baseline gap-2">
            <b className="truncate text-body text-ink">{conflict.machine.name}</b>
            {conflict.machine.daemon_version ? (
              <span className="flex-none font-mono text-mini text-ink-3">
                v{conflict.machine.daemon_version}
              </span>
            ) : null}
          </div>
          <Pill tone={isOnline ? "ok" : "warn"} size="sm">
            {machineStateLabel}
          </Pill>
        </div>

        <div role="radiogroup" aria-label={t("desktop.runtimeChoice.title")} className="flex flex-col gap-2">
          <button
            type="button"
            role="radio"
            aria-checked={choice === "standalone"}
            onClick={() => setChoice("standalone")}
            className={cn(
              "flex w-full items-start gap-3 rounded-xl border px-3.5 py-3 text-left transition-colors",
              choice === "standalone"
                ? "border-brand-500 bg-surface-2"
                : "border-line bg-surface hover:border-line-2",
            )}
          >
            <Server
              className={cn("mt-0.5 h-4 w-4 flex-none", choice === "standalone" ? "text-brand-500" : "text-ink-3")}
              aria-hidden="true"
            />
            <div className="min-w-0 flex-1">
              <div className="text-body font-medium text-ink">{t("desktop.runtimeChoice.keepTitle")}</div>
              <div className="mt-0.5 text-small text-ink-3">{t("desktop.runtimeChoice.keepSummary")}</div>
            </div>
            <span
              aria-hidden="true"
              className={cn(
                "mt-0.5 grid h-4 w-4 flex-none place-items-center rounded-full border-[1.5px]",
                choice === "standalone" ? "border-brand-500" : "border-line-2",
              )}
            >
              {choice === "standalone" ? <span className="h-2 w-2 rounded-full bg-brand-500" /> : null}
            </span>
          </button>

          <button
            type="button"
            role="radio"
            aria-checked={choice === "desktop"}
            onClick={() => setChoice("desktop")}
            className={cn(
              "flex w-full items-start gap-3 rounded-xl border px-3.5 py-3 text-left transition-colors",
              choice === "desktop"
                ? "border-brand-500 bg-surface-2"
                : "border-line bg-surface hover:border-line-2",
            )}
          >
            <Laptop
              className={cn("mt-0.5 h-4 w-4 flex-none", choice === "desktop" ? "text-brand-500" : "text-ink-3")}
              aria-hidden="true"
            />
            <div className="min-w-0 flex-1">
              <div className="text-body font-medium text-ink">{t("desktop.runtimeChoice.switchTitle")}</div>
              <div className="mt-0.5 text-small text-ink-3">{t("desktop.runtimeChoice.switchSummary")}</div>
            </div>
            <span
              aria-hidden="true"
              className={cn(
                "mt-0.5 grid h-4 w-4 flex-none place-items-center rounded-full border-[1.5px]",
                choice === "desktop" ? "border-brand-500" : "border-line-2",
              )}
            >
              {choice === "desktop" ? <span className="h-2 w-2 rounded-full bg-brand-500" /> : null}
            </span>
          </button>
        </div>

        {choice === "desktop" && bridge.stopStandalone ? (
          <label className="flex cursor-pointer items-center gap-2.5 px-1 text-small text-ink-2">
            <Checkbox
              checked={stopStandalone}
              onCheckedChange={(checked) => setStopStandalone(checked === true)}
            />
            <span>{t("desktop.runtimeChoice.stopStandalone")}</span>
          </label>
        ) : null}
      </div>
    </Modal>
  );
}
