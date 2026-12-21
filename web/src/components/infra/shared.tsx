import type { ReactNode } from "react";
import { AlertTriangle, ArrowRight, Check, Clock, Minus, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot, Tag, type DotProps } from "@/components/ui/pill";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isOperationCancellable, isOperationTerminal, OPERATION_LABEL_KEY,
  type Cluster, type ClusterOperation, type DependencyCheck, type Environment, type IngressStatus, type OperationState,
} from "@/lib/infra";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

export type Tone = "ok" | "warn" | "err" | "info" | "run" | "neutral";

const TONE_DOT: Record<Tone, DotProps["tone"]> = { ok: "ok", warn: "warn", err: "err", info: "idle", run: "run", neutral: "off" };
const TONE_RING: Record<Tone, string> = { ok: "var(--ok)", warn: "var(--amber)", err: "var(--err)", run: "var(--terra)", info: "var(--line-2)", neutral: "var(--line-2)" };
const CLUSTER_TONES: Record<string, Tone> = { ready: "ok", degraded: "warn", unreachable: "warn", failed: "err", destroyed: "err", installing: "run", destroying: "run", detaching: "run" };
const OP_TONES: Record<string, Tone> = { succeeded: "ok", failed: "err", blocked: "warn", unknown: "warn", running: "run", queued: "info" };
const INGRESS_TONES: Record<string, Tone> = { ready: "ok", not_ready: "err", stale: "warn" };
const LAYER_TONES: Record<string, Tone> = {
  resolved: "ok", valid: "ok", synced: "ok", reachable: "ok", not_required: "ok", expiring: "warn", pending: "warn",
  unresolved: "err", expired: "err", not_yet_valid: "err", domain_mismatch: "err", missing: "err", failed: "err", unreachable: "err",
};

export const StatePill = ({ tone, children, live = false, icon, className }: { tone: Tone; children: ReactNode; live?: boolean; icon?: ReactNode; className?: string }) => (
  <Pill tone={tone} className={cn("gap-1.5", className)}>{live ? <StatusDot tone="run" /> : icon ?? <StatusDot tone={TONE_DOT[tone]} />}{children}</Pill>
);

export const clusterTone = (state: Cluster["state"]): Tone => CLUSTER_TONES[state] ?? "neutral";
export const operationTone = (state: OperationState): Tone => OP_TONES[state] ?? "neutral";
export const ingressTone = (state: IngressStatus["state"]): Tone => INGRESS_TONES[state] ?? "info";
export const layerTone = (state: string): Tone => LAYER_TONES[state] ?? "neutral";
export const daemonTone = (state: string): Tone =>
  state === "online" ? "ok" : state === "offline" || state === "revoked" || state === "not_registered" ? "neutral" : "warn";

export function clusterBadgeTone(cluster: Pick<Cluster, "state" | "connectivity">): Tone {
  const tone = clusterTone(cluster.state), c = cluster.connectivity?.state;
  return tone === "ok" && (c === "unreachable" || c === "stale") ? "warn" : tone;
}

export function environmentHealth(environment: Environment, clusters: Cluster[]) {
  const map = new Map(clusters.map((c) => [c.id, c.state]));
  const states = environment.cluster_ids.map((id) => map.get(id));
  if (states.some((s) => s === "unreachable" || s === "failed" || s === "destroyed")) return { tone: "err" as const, labelKey: "infra.env.clusterUnreachable" };
  if (states.length === 0) return { tone: "off" as const, labelKey: "infra.env.noClusters" };
  return states.some((s) => s !== "ready") ? { tone: "warn" as const, labelKey: "infra.env.clusterAttention" } : { tone: "ok" as const, labelKey: "infra.env.clusterReady" };
}

/** Circular readiness indicator showing ready/total ratio and exact counts. */
export function ReadinessRing({ ready, total, label, size = 76, tone, compact = false, known = true }: {
  ready: number; total: number; label: string; size?: number; tone?: Tone; compact?: boolean; known?: boolean;
}) {
  const stroke = compact ? 4 : 5, r = (size - stroke) / 2, circ = 2 * Math.PI * r;
  const ratio = known && total > 0 ? Math.max(0, Math.min(1, ready / total)) : 0;
  const resolved: Tone = !known ? "neutral" : (tone ?? (total === 0 ? "neutral" : ratio >= 1 ? "ok" : ratio > 0 ? "warn" : "err"));
  return (
    <div role="img" aria-label={known ? `${label} ${ready}/${total}` : `${label} —/${total}`} className="relative inline-flex flex-none items-center justify-center" style={{ width: size, height: size }}>
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="-rotate-90" aria-hidden="true">
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke="var(--line-soft)" strokeWidth={stroke} />
        <circle cx={size / 2} cy={size / 2} r={r} fill="none" stroke={TONE_RING[resolved]} strokeWidth={stroke} strokeLinecap="round" strokeDasharray={`${circ * ratio} ${circ}`} className="transition-[stroke-dasharray] duration-500 ease-ease" />
      </svg>
      <div className="absolute flex flex-col items-center">
        <span className={cn("font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink", compact ? "text-[13px]" : "text-[15px]")}>
          {known ? ready : <span className="text-ink-3">—</span>}<span className="text-ink-4">/{total}</span>
        </span>
        {!compact && label ? <span className="mt-0.5 text-micro leading-none text-ink-3">{label}</span> : null}
      </div>
    </div>
  );
}

export function formatBytes(value?: number | null): string {
  if (value == null) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let size = value, i = 0;
  while (size >= 1024 && i < units.length - 1) { size /= 1024; i += 1; }
  return `${size.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export const formatMillicores = (value?: number | null): string =>
  value == null ? "—" : (value / 1000).toFixed(value % 1000 === 0 ? 0 : 2);

export function formatDuration(from?: string, to?: string): string {
  if (!from) return "—";
  const start = Date.parse(from), end = to ? Date.parse(to) : Date.now();
  if (!Number.isFinite(start) || !Number.isFinite(end)) return "—";
  const s = Math.max(0, Math.round((end - start) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  return m < 60 ? `${m}m ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}m`;
}

export function formatCountdown(expiresAt: string, now: number): string {
  const remaining = Math.max(0, Date.parse(expiresAt) - now);
  if (!Number.isFinite(remaining)) return "—";
  const total = Math.ceil(remaining / 1000);
  return `${String(Math.floor(total / 60)).padStart(2, "0")}:${String(total % 60).padStart(2, "0")}`;
}

/** Shared clickable cluster operation history row used in overview and ops tab. */
export function OperationRow({ op, showId, py = "py-2.5", onOpen }: { op: ClusterOperation; showId?: boolean; py?: string; onOpen: (op: ClusterOperation) => void }) {
  const { t } = useI18n(), format = useFormat();
  return (
    <button type="button" onClick={() => onOpen(op)} className={cn("flex w-full items-center gap-2 px-[18px] text-left text-mini transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring-inset", py)}>
      <StatePill tone={operationTone(op.state)} live={op.state === "running"}>{t(`infra.op.state.${op.state}`)}</StatePill>
      {showId ? <span className="font-mono text-tiny text-ink-3">{op.id.slice(0, 8)}</span> : null}
      <span className="truncate text-ink-2">{t(OPERATION_LABEL_KEY[op.kind] ?? op.kind)}</span>
      <span className="ml-auto font-mono text-micro text-ink-4">{op.progress}%</span>
      {op.created_at ? <span className="text-micro text-ink-4">{format.relative(op.created_at)}</span> : null}
      <ArrowRight className="ic h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
    </button>
  );
}

/** Renders an API failure along with optional infra reason, detail, and dependency checks. */
export function InfraError({ failure, onRetry, checks, className }: { failure: ApiFailure; onRetry?: () => void; checks?: DependencyCheck[]; className?: string }) {
  const { t } = useI18n();
  const reason = typeof failure.details.reason === "string" ? t(`infra.reason.${failure.details.reason}`) : "";
  const detail = typeof failure.details.detail === "string" ? failure.details.detail : "";
  const resolvedChecks = checks ?? (Array.isArray(failure.details.checks) ? (failure.details.checks as DependencyCheck[]) : undefined);
  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <ErrorNotice failure={failure} onRetry={onRetry} />
      {reason || detail ? (
        <div className="rounded-xl border border-err-line bg-err-bg/50 px-3.5 py-2.5 text-mini text-ink-2">
          {reason ? <div className="font-medium text-ink">{reason}</div> : null}
          {detail ? <div className="mt-0.5 text-small">{detail}</div> : null}
        </div>
      ) : null}
      {resolvedChecks?.length ? (
        <div className="divide-y divide-line-soft rounded-xl border border-line bg-surface-2">
          {resolvedChecks.map((check) => (
            <div key={check.name} className="flex flex-col gap-1 px-3.5 py-2.5">
              <div className="flex items-center gap-2 text-mini">
                <StatePill tone={check.state === "ok" ? "ok" : check.state === "blocked" ? "err" : "warn"}>{t(`infra.dependency.${check.name}`)}</StatePill>
                {check.detail ? <span className="text-tiny text-ink-3">{check.detail}</span> : null}
              </div>
              {check.items.length > 0 ? (
                <ul className="m-0 flex list-none flex-col gap-1 p-0">
                  {check.items.map((item) => (
                    <li key={`${item.kind}-${item.id}`} className="flex flex-wrap items-center gap-2 text-tiny text-ink-2">
                      <Tag className="h-[18px] text-micro">{t(`infra.dependency.kind.${item.kind}`)}</Tag>
                      <b className="font-medium">{item.name || item.id.slice(0, 8)}</b>
                      {item.detail ? <span className="text-ink-3">{item.detail}</span> : null}
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}

/** Displays server-reported cluster operation progress, steps, errors, logs, and retry/cancel actions. */
export function OperationProgress({ operation: op, onRetry, retryDisabled, onCancel, cancelDisabled }: {
  operation: ClusterOperation; onRetry?: () => void; retryDisabled?: boolean; onCancel?: () => void; cancelDisabled?: boolean;
}) {
  const { t } = useI18n();
  const tone = operationTone(op.state);
  const failedStep = op.steps?.find((s) => s.state === "failed" || s.state === "blocked");
  const waiting = !isOperationTerminal(op.state) && Boolean(op.steps?.length) && op.steps!.every((s) => s.state === "queued");
  const showRetry = Boolean(onRetry && (op.state === "failed" || op.state === "blocked"));
  const showCancel = Boolean(onCancel && isOperationCancellable(op.state));
  const barCls = tone === "ok" ? "bg-ok" : tone === "err" ? "bg-err" : tone === "warn" ? "bg-amber" : "bg-terra";

  return (
    <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
      <div className="flex flex-wrap items-center gap-2">
        <StatePill tone={tone} live={op.state === "running"}>{t(`infra.op.state.${op.state}`)}</StatePill>
        <span className="text-mini text-ink-2">{t(OPERATION_LABEL_KEY[op.kind] ?? op.kind)}</span>
        <span className="ml-auto font-mono text-tiny text-ink-3">{op.id.slice(0, 8)}</span>
      </div>
      <div>
        <div className="mb-1 flex items-center justify-between text-tiny text-ink-3">
          <span>{op.stage ? t("infra.op.stage", { stage: op.stage }) : t("infra.op.progress", { progress: op.progress })}</span>
          <span className="font-mono">{op.progress}%</span>
        </div>
        <div className="h-1.5 overflow-hidden rounded-pill bg-surface-3">
          <div className={cn("h-full rounded-pill transition-[width] duration-500 ease-ease", barCls)} style={{ width: `${Math.max(0, Math.min(100, op.progress))}%` }} />
        </div>
      </div>
      {waiting ? <div className="flex items-center gap-2 rounded-[10px] border border-dashed border-line-2 bg-surface-2 px-3 py-2 text-tiny text-ink-2"><MosaicSpinner size={14} className="text-terra" />{t("infra.op.waitingMachine")}</div> : null}
      {op.steps?.length ? (
        <div className="flex flex-col gap-1.5">
          <div className="text-tiny font-medium text-ink-3">{t("infra.op.steps")}</div>
          {op.steps.map((step) => {
            const st = OP_TONES[step.state] ?? "neutral";
            const Icon = st === "ok" ? Check : st === "err" ? X : st === "warn" ? AlertTriangle : st === "info" ? Clock : Minus;
            return (
              <div key={step.id} className="flex items-start gap-2 text-mini">
                {step.state === "running" ? <MosaicSpinner size={14} /> : <Icon className="ic" aria-hidden="true" />}
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="font-mono text-tiny text-ink-3">{step.seq}.</span><span className="text-ink">{step.name}</span>
                    <Tag className="h-[18px] text-micro">{t(`infra.op.step.${step.state}`)}</Tag>
                    {step.attempt > 1 ? <span className="text-micro text-ink-3">{t("infra.op.attempt", { n: step.attempt })}</span> : null}
                    {step.finished_at && step.started_at ? <span className="ml-auto font-mono text-micro text-ink-4">{formatDuration(step.started_at, step.finished_at)}</span> : null}
                  </div>
                  {step.error ? <div className="mt-0.5 font-mono text-micro text-err">{[String(step.error.code ?? step.error.reason ?? ""), String(step.error.detail ?? step.error.message ?? "")].filter(Boolean).join(" ")}</div> : null}
                </div>
              </div>
            );
          })}
        </div>
      ) : null}
      {op.error ? (
        <div className="rounded-[10px] border border-err-line bg-err-bg px-3 py-2 text-mini text-ink-2">
          <div className="font-mono text-micro text-err">{op.error.code ?? op.error.category ?? "failure"}{op.error.stage ? ` · ${op.error.stage}` : ""}</div>
          {op.error.message ? <div className="mt-0.5">{op.error.message}</div> : null}
        </div>
      ) : null}
      {op.logs?.length ? (
        <details className="rounded-[10px] border border-line-soft bg-surface-2">
          <summary className="cursor-pointer px-3 py-2 text-tiny font-medium text-ink-2">{t("infra.op.logs")}</summary>
          <div className="max-h-48 overflow-auto border-t border-line-soft px-3 py-2 font-mono text-micro leading-relaxed">
            {op.logs.map((log) => (
              <div key={log.seq} className="flex gap-2">
                <span className="flex-none text-ink-4">{new Date(log.at).toLocaleTimeString()}</span>
                <span className={log.level === "error" ? "text-err" : log.level === "warn" ? "text-warn" : "text-ink-2"}>{log.message}</span>
              </div>
            ))}
          </div>
        </details>
      ) : null}
      {op.state === "blocked" || op.state === "unknown" ? <div className="text-tiny text-warn">{t(op.state === "blocked" ? "infra.op.blockedHint" : "infra.op.unknownHint")}</div> : null}
      {showRetry || showCancel ? (
        <div className="flex items-center justify-end gap-2 border-t border-line-soft pt-2.5">
          {failedStep ? <span className="mr-auto text-micro text-ink-3">{t("infra.op.error", { stage: failedStep.name })}</span> : null}
          {showCancel ? <Button size="sm" variant="outline" className="border-err-line text-err hover:bg-err-bg" onClick={onCancel} disabled={cancelDisabled}>{t("infra.op.cancel")}</Button> : null}
          {showRetry ? <Button size="sm" onClick={onRetry} disabled={retryDisabled}>{t("infra.op.retry")}</Button> : null}
        </div>
      ) : null}
    </div>
  );
}
