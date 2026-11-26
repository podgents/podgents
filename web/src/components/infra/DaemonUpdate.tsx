import { useEffect, useMemo, useState } from "react";
import { Download,XCircle } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n, type Translate } from "@/lib/i18n";
import {
  getMachineUpdateTarget,
  requestMachineUpdate,
} from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { InfraError } from "./shared";

/** Parses dotted numeric versions (x.y.z or x.y.z.rev); returns null when not comparable, so no up-to-date/update claims are made. */
function parseVersion(raw?: string): number[] | null {
  if (!raw) return null;
  const parts = raw.trim().replace(/^v/, "").split(".");
  if (parts.length < 2 || parts.length > 4) return null;
  if (parts.some((part) => !/^\d{1,9}$/.test(part))) return null;
  return parts.map(Number);
}

/** Compares parsed versions; missing trailing segments count as 0, so 0.1.2 and 0.1.2.0 are the same release. */
function compareVersions(left: number[], right: number[]): number {
  const length = Math.max(left.length, right.length);
  for (let index = 0; index < length; index += 1) {
    const a = left[index] ?? 0;
    const b = right[index] ?? 0;
    if (a !== b) return a < b ? -1 : 1;
  }
  return 0;
}

export function isBelow(a?: string, b?: string): boolean {
  const left = parseVersion(a);
  const right = parseVersion(b);
  if (!left || !right) return false;
  return compareVersions(left, right) < 0;
}

export function isAtLeast(a?: string, b?: string): boolean {
  const left = parseVersion(a);
  const right = parseVersion(b);
  if (!left || !right) return true;
  return compareVersions(left, right) >= 0;
}

interface VersionBadge {
  tone: "ok" | "info" | "warn" | "err" | "neutral";
  label: string;
  detail?: string;
  /** An update is running, so the list can show live motion instead of a static hint. */
  busy?: boolean;
}

/**
 * Machines that manage their own binary. The Daemon inside the desktop app follows the app, so the
 * control plane never pushes an update to it.
 */
export function managesOwnDaemon(machine: Machine): boolean {
  return machine.kind !== "desktop" && (machine.update_capabilities?.includes("update-v1") ?? false);
}

/**
 * Machine version badge: expresses only status relative to the target version.
 *
 * Priority: updating > failed/rolled back > migration needed > below minimum > update available > up to date.
 * Non-comparable local builds are not claimed "up to date", since that would promise something before the version is understood.
 */
export function machineVersionBadge(
  machine: Machine,
  target: string | undefined,
  t: Translate,
): VersionBadge {
  const phase = machine.update_state ?? "idle";
  if (phase === "pending" || phase === "downloading" || phase === "verifying" || phase === "activating") {
    return { tone: "info", label: t(`infra.machine.update.${phase}`), busy: true };
  }
  if (phase === "deferred") {
    return { tone: "warn", label: t("infra.machine.update.deferred") };
  }
  if (phase === "failed") {
    return {
      tone: "err",
      label: t("infra.machine.update.failed"),
      detail: machine.update_error_code
        ? t(`infra.machine.update.error.${machine.update_error_code}`)
        : undefined,
    };
  }
  if (phase === "rolled_back") {
    return {
      tone: "err",
      label: t("infra.machine.update.rolledBack", { version: machine.update_target_version ?? "" }),
    };
  }
  if (phase === "blocked" || (machine.update_policy === "off" && machine.desired_daemon_version)) {
    return { tone: "warn", label: t("infra.machine.update.blocked") };
  }
  if (phase === "awaiting_approval") {
    return { tone: "info", label: t("infra.machine.update.awaiting") };
  }
  if (machine.kind === "desktop") {
    return { tone: "neutral", label: t("infra.machine.update.followsApp") };
  }
  if (!managesOwnDaemon(machine)) {
    return { tone: "neutral", label: t("infra.machine.update.needMigration") };
  }
  if (!parseVersion(machine.daemon_version)) {
    return { tone: "neutral", label: t("infra.machine.update.localBuild") };
  }
  if (!target || !parseVersion(target)) {
    // No comparable target says nothing about this machine; claiming "up to date" here would hide a real update.
    return { tone: "neutral", label: t("infra.machine.update.unreachable") };
  }
  if (isBelow(machine.daemon_version, target)) {
    return { tone: "info", label: t("infra.machine.update.available", { version: target }) };
  }
  return { tone: "ok", label: t("infra.machine.update.latest") };
}

/** The version column shows only the version number and whether an update exists relative to the target; policy is configured per machine and not repeated in the list. */
export function MachineVersionCell({
  machine,
  target,
  minVersion,
}: {
  machine: Machine;
  target?: string;
  minVersion?: string;
}) {
  const { t } = useI18n();
  const badge = machineVersionBadge(machine, target, t);
  const belowMin = Boolean(minVersion) && isBelow(machine.daemon_version, minVersion);
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <span className="flex-none font-mono text-mini text-ink-2">{machine.daemon_version || "—"}</span>
      {belowMin ? (
        <span className="inline-flex min-w-0 items-center gap-1 truncate text-micro text-err">
          <StatusDot tone="err" />
          <span className="truncate">{t("infra.machine.update.belowMin")}</span>
        </span>
      ) : (
        <span
          className={
            badge.tone === "ok"
              ? "inline-flex min-w-0 items-center gap-1 truncate text-micro text-ok"
              : badge.tone === "err"
                ? "inline-flex min-w-0 items-center gap-1 truncate text-micro text-err"
                : badge.tone === "warn"
                  ? "inline-flex min-w-0 items-center gap-1 truncate text-micro text-warn"
                  : badge.tone === "info"
                    ? "inline-flex min-w-0 items-center gap-1 truncate text-micro text-info"
                    : "inline-flex min-w-0 items-center gap-1 truncate text-micro text-ink-4"
          }
          title={badge.detail ?? badge.label}
        >
          {badge.busy ? <MosaicSpinner size={12} /> : null}
          {badge.tone === "err" ? <XCircle className="h-3 w-3 flex-none" aria-hidden="true" /> : null}
          <span className="truncate">{badge.label}</span>
        </span>
      )}
    </div>
  );
}

/** Fleet target is fetched separately from the machine list so the list endpoint does not carry config. */
export function useUpdateTarget(workspaceId: string | null) {
  const session = useSession();
  const [target, setTarget] = useState<{
    target_version: string;
    min_daemon_version?: string;
    artifact_available: boolean;
  } | null>(null);
  useEffect(() => {
    if (!workspaceId) return;
    let cancelled = false;
    void getMachineUpdateTarget(session.config, workspaceId)
      .then((value) => {
        if (!cancelled) setTarget(value);
      })
      .catch(() => {
        if (!cancelled) setTarget(null);
      });
    return () => {
      cancelled = true;
    };
  }, [session.config, workspaceId]);
  return target;
}

/** Update confirmation: single and batch share one flow; only the title and count differ. */
export function DaemonUpdateDialog({
  machines,
  targetVersion,
  canForce,
  onClose,
  onDone,
}: {
  machines: Machine[];
  targetVersion: string;
  canForce: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [force, setForce] = useState(false);
  const [busy, setBusy] = useState(false);
  // Minimum spinner display duration.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const blockedByPolicy = useMemo(
    () => machines.filter((machine) => machine.update_policy === "off").length,
    [machines],
  );
  // Force is required only when every selected machine is blocked; mixed selections follow each machine's own policy, so one checkbox does not change the semantics for all.
  const forceRequired = blockedByPolicy > 0 && blockedByPolicy === machines.length;
  const offline = machines.filter((machine) => machine.daemon_state !== "online").length;

  const submit = async () => {
    if (busy) return;
    if (forceRequired && !force) return;
    setBusy(true);
    setFailure(null);
    try {
      const result = await requestMachineUpdate(session.config, session.config.workspaceId ?? "", {
        machine_ids: machines.map((machine) => machine.id),
        target_version: targetVersion,
        force: force && canForce,
      });
      toast({
        message:
          result.operation.machine_total === 0
            ? t("infra.machine.update.skipped", { count: result.targets.length })
            : t("infra.machine.update.started", { count: result.operation.machine_total }),
      });
      onDone();
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.machine.update.title")}
      description={
        machines.length === 1
          ? machines[0]?.name
          : t("infra.machine.update.targets", { count: machines.length })
      }
      lead={
        <span className="grid h-9 w-9 place-items-center rounded-[10px] bg-info-bg text-info">
          <Download className="ic" aria-hidden="true" />
        </span>
      }
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={busyVisible || (forceRequired && !force)}>
            {busyVisible ? <MosaicSpinner size={14} /> : null}
            {t("infra.machine.update.action")}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3">
          <div className="flex items-center gap-2">
            <span className="text-mini text-ink-3">{t("infra.machine.update.targetLabel")}</span>
            <Pill tone="info" size="sm" className="font-mono">
              {targetVersion}
            </Pill>
          </div>
          <p className="mt-2 text-mini text-ink-2">{t("infra.machine.update.body", { version: targetVersion })}</p>
          {offline > 0 ? (
            <p className="mt-1 text-micro text-ink-3">{t("infra.machine.update.offline", { count: offline })}</p>
          ) : null}
        </div>
        {blockedByPolicy > 0 && canForce ? (
          <label className="flex items-start gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-3">
            <Checkbox checked={force} onCheckedChange={(value) => setForce(value === true)} />
            <span className="space-y-0.5">
              <span className="block text-mini font-medium text-ink">{t("infra.machine.update.forceLabel")}</span>
              <span className="block text-micro text-ink-3">
                {t("infra.machine.update.forceHint", { count: blockedByPolicy })}
              </span>
            </span>
          </label>
        ) : null}
        {failure ? <InfraError failure={failure} /> : null}
      </div>
    </Modal>
  );
}