import { useEffect, useMemo, useState } from "react";
import { Download, XCircle } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Checkbox } from "@/components/ui/checkbox";
import { Pill, StatusDot } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useI18n, type Translate } from "@/lib/i18n";
import { getMachineUpdateTarget, requestMachineUpdate } from "@/lib/infra";
import type { Machine } from "@/lib/catalog";
import { useSession } from "@/lib/session";
import { ConfirmActionModal, ModalLead, useAsyncAction } from "./primitives";

function parseVersion(raw?: string): number[] | null {
  if (!raw) return null;
  const parts = raw.trim().replace(/^v/, "").split(".");
  return parts.length < 2 || parts.length > 4 || parts.some((p) => !/^\d{1,9}$/.test(p)) ? null : parts.map(Number);
}

function cmp(a: number[], b: number[]): number {
  for (let i = 0; i < Math.max(a.length, b.length); i += 1) {
    if ((a[i] ?? 0) !== (b[i] ?? 0)) return (a[i] ?? 0) < (b[i] ?? 0) ? -1 : 1;
  }
  return 0;
}

export const isBelow = (a?: string, b?: string) => { const l = parseVersion(a), r = parseVersion(b); return Boolean(l && r && cmp(l, r) < 0); };
export const isAtLeast = (a?: string, b?: string) => { const l = parseVersion(a), r = parseVersion(b); return !l || !r || cmp(l, r) >= 0; };
export const managesOwnDaemon = (m: Machine) => m.kind !== "desktop" && (m.update_capabilities?.includes("update-v1") ?? false);

type BadgeTone = "ok" | "info" | "warn" | "err" | "neutral";
const ACTIVE_PHASES = new Set(["pending", "downloading", "verifying", "activating"]);
const TONE_TEXT: Record<BadgeTone, string> = { ok: "text-ok", err: "text-err", warn: "text-warn", info: "text-info", neutral: "text-ink-4" };

/** Computes the update status badge for a machine relative to the target daemon version. */
export function machineVersionBadge(m: Machine, target: string | undefined, t: Translate): { tone: BadgeTone; label: string; detail?: string; busy?: boolean } {
  const phase = m.update_state ?? "idle";
  if (ACTIVE_PHASES.has(phase)) return { tone: "info", label: t(`infra.machine.update.${phase}`), busy: true };
  if (phase === "deferred") return { tone: "warn", label: t("infra.machine.update.deferred") };
  if (phase === "failed") return { tone: "err", label: t("infra.machine.update.failed"), detail: m.update_error_code ? t(`infra.machine.update.error.${m.update_error_code}`) : undefined };
  if (phase === "rolled_back") return { tone: "err", label: t("infra.machine.update.rolledBack", { version: m.update_target_version ?? "" }) };
  if (phase === "blocked" || (m.update_policy === "off" && m.desired_daemon_version)) return { tone: "warn", label: t("infra.machine.update.blocked") };
  if (phase === "awaiting_approval") return { tone: "info", label: t("infra.machine.update.awaiting") };
  if (m.kind === "desktop") return { tone: "neutral", label: t("infra.machine.update.followsApp") };
  if (!managesOwnDaemon(m)) return { tone: "neutral", label: t("infra.machine.update.needMigration") };
  if (!parseVersion(m.daemon_version)) return { tone: "neutral", label: t("infra.machine.update.localBuild") };
  if (!target || !parseVersion(target)) return { tone: "neutral", label: t("infra.machine.update.unreachable") };
  return isBelow(m.daemon_version, target) ? { tone: "info", label: t("infra.machine.update.available", { version: target }) } : { tone: "ok", label: t("infra.machine.update.latest") };
}

/** Displays a machine's daemon version and its status relative to the fleet target. */
export function MachineVersionCell({ machine, target, minVersion }: { machine: Machine; target?: string; minVersion?: string }) {
  const { t } = useI18n();
  const badge = machineVersionBadge(machine, target, t);
  const belowMin = Boolean(minVersion) && isBelow(machine.daemon_version, minVersion);
  return (
    <div className="flex min-w-0 items-center gap-1.5">
      <span className="flex-none font-mono text-mini text-ink-2">{machine.daemon_version || "—"}</span>
      {belowMin ? (
        <span className="inline-flex min-w-0 items-center gap-1 truncate text-micro text-err"><StatusDot tone="err" /><span className="truncate">{t("infra.machine.update.belowMin")}</span></span>
      ) : (
        <span className={`inline-flex min-w-0 items-center gap-1 truncate text-micro ${TONE_TEXT[badge.tone]}`} title={badge.detail ?? badge.label}>
          {badge.busy ? <MosaicSpinner size={12} /> : null}
          {badge.tone === "err" ? <XCircle className="h-3 w-3 flex-none" aria-hidden="true" /> : null}
          <span className="truncate">{badge.label}</span>
        </span>
      )}
    </div>
  );
}

/** Fetches the fleet-wide daemon target version for a workspace. */
export function useUpdateTarget(workspaceId: string | null) {
  const session = useSession();
  const [target, setTarget] = useState<{ target_version: string; min_daemon_version?: string; artifact_available: boolean } | null>(null);
  useEffect(() => {
    if (!workspaceId) return;
    let cancelled = false;
    void getMachineUpdateTarget(session.config, workspaceId).then((v) => !cancelled && setTarget(v)).catch(() => !cancelled && setTarget(null));
    return () => { cancelled = true; };
  }, [session.config.baseUrl, session.config.token, workspaceId]);
  return target;
}

/** Confirms a single or batch daemon update to the target version. */
export function DaemonUpdateDialog({ machines, targetVersion, canForce, onClose, onDone }: {
  machines: Machine[]; targetVersion: string; canForce: boolean; onClose: () => void; onDone: () => void;
}) {
  const { t } = useI18n(), session = useSession(), { toast } = useToast(), action = useAsyncAction();
  const [force, setForce] = useState(false);
  const blocked = useMemo(() => machines.filter((m) => m.update_policy === "off").length, [machines]);
  const forceRequired = blocked > 0 && blocked === machines.length;
  const offline = machines.filter((m) => m.daemon_state !== "online").length;

  return (
    <ConfirmActionModal
      open onClose={onClose} title={t("infra.machine.update.title")}
      description={machines.length === 1 ? machines[0]?.name : t("infra.machine.update.targets", { count: machines.length })}
      lead={<ModalLead icon={<Download className="ic" aria-hidden="true" />} tone="info" />}
      confirmLabel={t("infra.machine.update.action")} confirmVariant="primary"
      busy={action.busyVisible} disabled={forceRequired && !force} failure={action.failure}
      onConfirm={() => !action.busy && !(forceRequired && !force) && void action.run(async () => {
        const res = await requestMachineUpdate(session.config, session.config.workspaceId ?? "", { machine_ids: machines.map((m) => m.id), target_version: targetVersion, force: force && canForce });
        toast({ message: res.operation.machine_total === 0 ? t("infra.machine.update.skipped", { count: res.targets.length }) : t("infra.machine.update.started", { count: res.operation.machine_total }) });
        onDone(); onClose();
      })}
    >
      <div className="space-y-3">
        <div className="rounded-xl border border-line bg-surface-2 px-3.5 py-3">
          <div className="flex items-center gap-2"><span className="text-mini text-ink-3">{t("infra.machine.update.targetLabel")}</span><Pill tone="info" size="sm" className="font-mono">{targetVersion}</Pill></div>
          <p className="mt-2 text-mini text-ink-2">{t("infra.machine.update.body", { version: targetVersion })}</p>
          {offline > 0 ? <p className="mt-1 text-micro text-ink-3">{t("infra.machine.update.offline", { count: offline })}</p> : null}
        </div>
        {blocked > 0 && canForce ? (
          <label className="flex items-start gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-3">
            <Checkbox checked={force} onCheckedChange={(v) => setForce(v === true)} />
            <span className="space-y-0.5"><span className="block text-mini font-medium text-ink">{t("infra.machine.update.forceLabel")}</span><span className="block text-micro text-ink-3">{t("infra.machine.update.forceHint", { count: blocked })}</span></span>
          </label>
        ) : null}
      </div>
    </ConfirmActionModal>
  );
}
