import type { ReactNode } from "react";
import { AlertTriangle, Check, Clock, Minus, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Pill, StatusDot, Tag, type DotProps } from "@/components/ui/pill";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isOperationCancellable,
  isOperationTerminal,
  OPERATION_LABEL_KEY,
  type Cluster,
  type ClusterOperation,
  type Environment,
  type DependencyCheck,
  type IngressStatus,
  type OperationState,
} from "@/lib/infra";
import { cn } from "@/lib/cn";

type Tone = "ok" | "warn" | "err" | "info" | "run" | "neutral";

const TONE_PILL: Record<Tone, "ok" | "warn" | "err" | "info" | "run" | "neutral"> = {
  ok: "ok",
  warn: "warn",
  err: "err",
  info: "info",
  run: "run",
  neutral: "neutral",
};

const TONE_DOT: Record<Tone, DotProps["tone"]> = {
  ok: "ok",
  warn: "warn",
  err: "err",
  info: "idle",
  run: "run",
  neutral: "off",
};

export function StatePill({
  tone,
  children,
  live = false,
  icon,
  className,
}: {
  tone: Tone;
  children: ReactNode;
  live?: boolean;
  icon?: ReactNode;
  className?: string;
}) {
  return (
    <Pill tone={TONE_PILL[tone]} className={cn("gap-1.5", className)}>
      {live ? <StatusDot tone="run" /> : icon ?? <StatusDot tone={TONE_DOT[tone]} />}
      {children}
    </Pill>
  );
}

/**
 * Tone for a cluster badge: the recorded state settles over a couple of minutes, while a failed
 * probe or an expired observation is already known, so the badge follows the evidence as soon as it
 * arrives instead of claiming a healthy cluster until the state catches up.
 */
export function clusterBadgeTone(cluster: Pick<Cluster, "state" | "connectivity">): Tone {
  const tone = clusterTone(cluster.state);
  const connectivity = cluster.connectivity?.state;
  const unsettled = connectivity === "unreachable" || connectivity === "stale";
  return tone === "ok" && unsettled ? "warn" : tone;
}

export function clusterTone(state: Cluster["state"]): Tone {
  switch (state) {
    case "ready":
      return "ok";
    case "degraded":
    case "unreachable":
      return "warn";
    case "failed":
    case "destroyed":
      return "err";
    case "installing":
    case "destroying":
    case "detaching":
      return "run";
    case "detached":
    case "pending":
    default:
      return "neutral";
  }
}

export function operationTone(state: OperationState): Tone {
  switch (state) {
    case "succeeded":
      return "ok";
    case "failed":
      return "err";
    case "blocked":
    case "unknown":
      return "warn";
    case "running":
      return "run";
    case "queued":
      return "info";
    default:
      return "neutral";
  }
}

export function ingressTone(state: IngressStatus["state"]): Tone {
  switch (state) {
    case "ready":
      return "ok";
    case "not_ready":
      return "err";
    case "stale":
      return "warn";
    default:
      return "info";
  }
}

export function layerTone(state: string): Tone {
  switch (state) {
    case "resolved":
    case "valid":
    case "synced":
    case "reachable":
    case "not_required":
      return "ok";
    case "expiring":
    case "pending":
      return "warn";
    case "unresolved":
    case "expired":
    case "not_yet_valid":
    case "domain_mismatch":
    case "missing":
    case "failed":
    case "unreachable":
      return "err";
    default:
      return "neutral";
  }
}

/** Operation/resource state icon: check/cross for terminal states, mosaic spinner while running, clock while queued. */
function StateIcon({ tone, running }: { tone: Tone; running?: boolean }) {
  if (running) return <MosaicSpinner size={14} />;
  if (tone === "ok") return <Check className="ic" aria-hidden="true" />;
  if (tone === "err") return <X className="ic" aria-hidden="true" />;
  if (tone === "warn") return <AlertTriangle className="ic" aria-hidden="true" />;
  if (tone === "info") return <Clock className="ic" aria-hidden="true" />;
  return <Minus className="ic" aria-hidden="true" />;
}

export function daemonTone(state: string): Tone {
  if (state === "online") return "ok";
  if (state === "offline" || state === "revoked") return "neutral";
  if (state === "not_registered") return "neutral";
  return "warn";
}

/**
 * Environment health is derived from its mapped clusters: missing or degraded clusters need
 * attention, while failed or unreachable ones make the environment unusable.
 */
export function environmentHealth(environment: Environment, clusters: Cluster[]) {
  const states = environment.cluster_ids.map((id) => clusters.find((cluster) => cluster.id === id)?.state);
  if (states.some((state) => state === "unreachable" || state === "failed" || state === "destroyed")) {
    return { tone: "err" as const, labelKey: "infra.env.clusterUnreachable" };
  }
  if (states.length === 0) {
    return { tone: "off" as const, labelKey: "infra.env.noClusters" };
  }
  if (states.some((state) => state !== "ready")) {
    return { tone: "warn" as const, labelKey: "infra.env.clusterAttention" };
  }
  return { tone: "ok" as const, labelKey: "infra.env.clusterReady" };
}

/** Node readiness ring: the arc is the ready share, the centre carries the exact count. */
export function ReadinessRing({
  ready,
  total,
  label,
  size = 76,
  tone,
  compact = false,
  known = true,
}: {
  ready: number;
  total: number;
  label: string;
  size?: number;
  tone?: Tone;
  /** Compact ring for card media: the count stays, the caption moves to the surrounding text. */
  compact?: boolean;
  /** When the observation behind the counts is no longer current, the ring shows no readiness claim. */
  known?: boolean;
}) {
  const stroke = compact ? 4 : 5;
  const radius = (size - stroke) / 2;
  const circumference = 2 * Math.PI * radius;
  const ratio = known && total > 0 ? Math.max(0, Math.min(1, ready / total)) : 0;
  const resolved = !known ? "neutral" : (tone ?? (total === 0 ? "neutral" : ratio >= 1 ? "ok" : ratio > 0 ? "warn" : "err"));
  const color =
    resolved === "ok"
      ? "var(--ok)"
      : resolved === "warn"
        ? "var(--amber)"
        : resolved === "err"
          ? "var(--err)"
          : resolved === "run"
            ? "var(--terra)"
            : "var(--line-2)";

  return (
    <div
      role="img"
      aria-label={known ? `${label} ${ready}/${total}` : `${label} —/${total}`}
      className="relative inline-flex flex-none items-center justify-center"
      style={{ width: size, height: size }}
    >
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="-rotate-90" aria-hidden="true">
        <circle cx={size / 2} cy={size / 2} r={radius} fill="none" stroke="var(--line-soft)" strokeWidth={stroke} />
        <circle
          cx={size / 2}
          cy={size / 2}
          r={radius}
          fill="none"
          stroke={color}
          strokeWidth={stroke}
          strokeLinecap="round"
          strokeDasharray={`${circumference * ratio} ${circumference}`}
          className="transition-[stroke-dasharray] duration-500 ease-ease"
        />
      </svg>
      <div className="absolute flex flex-col items-center">
        <span
          className={cn(
            "font-semibold leading-none tabular-nums tracking-[-0.02em] text-ink",
            compact ? "text-[13px]" : "text-[15px]",
          )}
        >
          {known ? ready : <span className="text-ink-3">—</span>}
          <span className="text-ink-4">/{total}</span>
        </span>
        {!compact && label ? (
          <span className="mt-0.5 text-micro leading-none text-ink-3">{label}</span>
        ) : null}
      </div>
    </div>
  );
}

export function formatBytes(value?: number | null): string {
  if (value == null) return "—";
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let size = value;
  let index = 0;
  while (size >= 1024 && index < units.length - 1) {
    size /= 1024;
    index += 1;
  }
  return `${size.toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
}

export function formatMillicores(value?: number | null): string {
  if (value == null) return "—";
  return `${(value / 1000).toFixed(value % 1000 === 0 ? 0 : 2)}`;
}

export function formatDuration(from?: string, to?: string): string {
  if (!from) return "—";
  const start = new Date(from).getTime();
  const end = to ? new Date(to).getTime() : Date.now();
  if (!Number.isFinite(start) || !Number.isFinite(end)) return "—";
  const seconds = Math.max(0, Math.round((end - start) / 1000));
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  const hours = Math.floor(minutes / 60);
  return `${hours}h ${minutes % 60}m`;
}

/** Countdown derives only from the real `expires_at`; stops at zero and never loops. */
export function formatCountdown(expiresAt: string, now: number): string {
  const remaining = Math.max(0, new Date(expiresAt).getTime() - now);
  if (!Number.isFinite(remaining)) return "—";
  const total = Math.ceil(remaining / 1000);
  const minutes = Math.floor(total / 60);
  const seconds = total % 60;
  return `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
}

/** Infra error: adds a readable reason and dependency list on top of the generic error display. */
export function InfraError({
  failure,
  onRetry,
  checks,
  className,
}: {
  failure: ApiFailure;
  onRetry?: () => void;
  checks?: DependencyCheck[];
  className?: string;
}) {
  const { t } = useI18n();
  const reason = typeof failure.details.reason === "string" ? failure.details.reason : "";
  const reasonText = reason ? t(`infra.reason.${reason}`) : "";
  const details = failure.details.detail;
  const detailChecks = Array.isArray(failure.details.checks) ? (failure.details.checks as DependencyCheck[]) : undefined;
  const resolvedChecks = checks ?? detailChecks;
  return (
    <div className={cn("flex flex-col gap-2", className)}>
      <ErrorNotice failure={failure} onRetry={onRetry} />
      {reasonText || (typeof details === "string" && details) ? (
        <div className="rounded-xl border border-err-line bg-err-bg/50 px-3.5 py-2.5 text-mini text-ink-2">
          {reasonText ? <div className="font-medium text-ink">{reasonText}</div> : null}
          {typeof details === "string" && details ? <div className="mt-0.5 text-small">{details}</div> : null}
        </div>
      ) : null}
      {resolvedChecks && resolvedChecks.length > 0 ? <DependencyChecks checks={resolvedChecks} /> : null}
    </div>
  );
}

function DependencyChecks({ checks }: { checks: DependencyCheck[] }) {
  const { t } = useI18n();
  return (
    <div className="rounded-xl border border-line bg-surface-2">
      {checks.map((check) => (
        <div key={check.name} className="flex flex-col gap-1 border-b border-line-soft px-3.5 py-2.5 last:border-b-0">
          <div className="flex items-center gap-2 text-mini">
            <StatePill tone={check.state === "ok" ? "ok" : check.state === "blocked" ? "err" : "warn"}>
              {t(`infra.dependency.${check.name}`)}
            </StatePill>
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
  );
}

/** Operation progress: stage, percentage, steps and logs come from the server; no "in progress" after a terminal state. */
export function OperationProgress({
  operation,
  onRetry,
  retryDisabled,
  onCancel,
  cancelDisabled,
}: {
  operation: ClusterOperation;
  onRetry?: () => void;
  retryDisabled?: boolean;
  onCancel?: () => void;
  cancelDisabled?: boolean;
}) {
  const { t } = useI18n();
  const tone = operationTone(operation.state);
  const running = !isOperationTerminal(operation.state);
  const failedStep = operation.steps?.find((step) => step.state === "failed" || step.state === "blocked");
  const waiting = running && (operation.steps?.length ?? 0) > 0 && operation.steps?.every((step) => step.state === "queued");
  const showRetry = Boolean(onRetry && (operation.state === "failed" || operation.state === "blocked"));
  const showCancel = Boolean(onCancel && isOperationCancellable(operation.state));

  return (
    <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface p-3.5">
      <div className="flex flex-wrap items-center gap-2">
        <StatePill tone={tone} live={operation.state === "running"}>
          {t(`infra.op.state.${operation.state}`)}
        </StatePill>
        <span className="text-mini text-ink-2">{t(OPERATION_LABEL_KEY[operation.kind] ?? operation.kind)}</span>
        <span className="ml-auto font-mono text-tiny text-ink-3">{operation.id.slice(0, 8)}</span>
      </div>

      <div>
        <div className="mb-1 flex items-center justify-between text-tiny text-ink-3">
          <span>{operation.stage ? t("infra.op.stage", { stage: operation.stage }) : t("infra.op.progress", { progress: operation.progress })}</span>
          <span className="font-mono">{operation.progress}%</span>
        </div>
        <div className="h-1.5 overflow-hidden rounded-pill bg-surface-3">
          <div
            className={cn(
              "h-full rounded-pill transition-[width] duration-500 ease-ease",
              tone === "ok" ? "bg-ok" : tone === "err" ? "bg-err" : tone === "warn" ? "bg-amber" : "bg-terra",
            )}
            style={{ width: `${Math.max(0, Math.min(100, operation.progress))}%` }}
          />
        </div>
      </div>

      {waiting ? (
        <div className="flex items-center gap-2 rounded-[10px] border border-dashed border-line-2 bg-surface-2 px-3 py-2 text-tiny text-ink-2">
          <MosaicSpinner size={14} className="text-terra" />
          {t("infra.op.waitingMachine")}
        </div>
      ) : null}

      {operation.steps && operation.steps.length > 0 ? (
        <div className="flex flex-col gap-1.5">
          <div className="text-tiny font-medium text-ink-3">{t("infra.op.steps")}</div>
          {operation.steps.map((step) => (
            <div key={step.id} className="flex items-start gap-2 text-mini">
              <StateIcon
                tone={
                  step.state === "succeeded"
                    ? "ok"
                    : step.state === "failed"
                      ? "err"
                      : step.state === "blocked"
                        ? "warn"
                        : step.state === "running"
                          ? "run"
                          : "neutral"
                }
                running={step.state === "running"}
              />
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-tiny text-ink-3">{step.seq}.</span>
                  <span className="text-ink">{step.name}</span>
                  <Tag className="h-[18px] text-micro">{t(`infra.op.step.${step.state}`)}</Tag>
                  {step.attempt > 1 ? (
                    <span className="text-micro text-ink-3">{t("infra.op.attempt", { n: step.attempt })}</span>
                  ) : null}
                  {step.finished_at && step.started_at ? (
                    <span className="ml-auto font-mono text-micro text-ink-4">
                      {formatDuration(step.started_at, step.finished_at)}
                    </span>
                  ) : null}
                </div>
                {step.error ? (
                  <div className="mt-0.5 font-mono text-micro text-err">
                    {[String(step.error.code ?? step.error.reason ?? ""), String(step.error.detail ?? step.error.message ?? "")]
                      .filter(Boolean)
                      .join(" ")}
                  </div>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      ) : null}

      {operation.error ? (
        <div className="rounded-[10px] border border-err-line bg-err-bg px-3 py-2 text-mini text-ink-2">
          <div className="font-mono text-micro text-err">
            {operation.error.code ?? operation.error.category ?? "failure"}
            {operation.error.stage ? ` · ${operation.error.stage}` : ""}
          </div>
          {operation.error.message ? <div className="mt-0.5">{operation.error.message}</div> : null}
        </div>
      ) : null}

      {operation.logs && operation.logs.length > 0 ? (
        <details className="rounded-[10px] border border-line-soft bg-surface-2">
          <summary className="cursor-pointer px-3 py-2 text-tiny font-medium text-ink-2">{t("infra.op.logs")}</summary>
          <div className="max-h-48 overflow-auto border-t border-line-soft px-3 py-2 font-mono text-micro leading-relaxed">
            {operation.logs.map((log) => (
              <div key={log.seq} className="flex gap-2">
                <span className="flex-none text-ink-4">{new Date(log.at).toLocaleTimeString()}</span>
                <span className={log.level === "error" ? "text-err" : log.level === "warn" ? "text-warn" : "text-ink-2"}>
                  {log.message}
                </span>
              </div>
            ))}
          </div>
        </details>
      ) : null}

      {operation.state === "blocked" ? (
        <div className="text-tiny text-warn">{t("infra.op.blockedHint")}</div>
      ) : null}
      {operation.state === "unknown" ? (
        <div className="text-tiny text-warn">{t("infra.op.unknownHint")}</div>
      ) : null}

      {showRetry || showCancel ? (
        <div className="flex items-center justify-end gap-2 border-t border-line-soft pt-2.5">
          {failedStep ? (
            <span className="mr-auto text-micro text-ink-3">
              {t("infra.op.error", { stage: failedStep.name })}
            </span>
          ) : null}
          {showCancel ? (
            <Button
              size="sm"
              variant="outline"
              className="border-err-line text-err hover:bg-err-bg"
              onClick={onCancel}
              disabled={cancelDisabled}
            >
              {t("infra.op.cancel")}
            </Button>
          ) : null}
          {showRetry ? (
            <Button size="sm" onClick={onRetry} disabled={retryDisabled}>
              {t("infra.op.retry")}
            </Button>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}


