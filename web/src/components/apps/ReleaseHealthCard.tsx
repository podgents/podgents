import { useState } from "react";
import { Activity, RotateCcw } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { useRelease } from "@/hooks/useDelivery";
import { cn } from "@/lib/cn";
import { createRelease, type Release } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

const tones = { observing: "run", healthy: "ok", degraded: "err", inconclusive: "warn", superseded: "neutral" } as const;

export function TopicHealthReceipt({ appId, releaseId, receiptId, fallback }: {
  appId: string;
  releaseId: string;
  receiptId: string;
  fallback: string;
}) {
  const session = useSession();
  const { data, reload, failure } = useRelease(session.config, appId, session.can("app.read") ? releaseId : null);
  // A retry reuses the release ID. Never attach its action to the earlier attempt's message.
  if (failure || !data || data.health_receipt?.id !== receiptId) {
    return <div className="py-2 text-center text-mini text-ink-3">{fallback}</div>;
  }
  return (
    <div className="mx-auto w-full max-w-xl py-2">
      <ReleaseHealthCard release={data} onRollback={reload} topic />
    </div>
  );
}

export function ReleaseHealthCard({ release, onRollback, topic }: {
  release: Release;
  onRollback: () => void;
  topic?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const h = release.health_receipt;
  if (!h) return null;
  const { metrics, logs } = h;
  const baseline = metrics?.baseline;
  const latest = metrics?.latest;
  const target = h.rollback_release_id;
  const rollback = async () => {
    if (busy || !target) return;
    setBusy(true);
    setFailure(null);
    try {
      await createRelease(session.config, session.config.workspaceId ?? "", release.app_id, {
        environment_id: release.environment_id, intent: "rollback", rollback_of_release_id: target, health_receipt_id: h.id,
      });
      toast({ message: t("apps.deploy.started") });
    } catch (err) {
      setFailure(err instanceof ApiFailure ? err : new ApiFailure({
        code: "unavailable", message_key: "error.unavailable", schema_version: "v1", retryable: true,
      }));
    } finally {
      setBusy(false);
      onRollback();
    }
  };

  const signals = [
    { label: t("apps.health.ready"), value: h.readiness_gap || !h.expected ? "—" : `${h.ready}/${h.expected}`, alert: Boolean(h.unready_target) },
    ...(logs ? [{ label: t("apps.health.errors"), value: logs.incomplete ? (logs.errors ? `≥${logs.errors}` : "—") : logs.errors, alert: logs.errors > 0 }] : []),
    ...(metrics ? [
      { label: "CPU", value: baseline && latest ? `${baseline.cpu_millicores} → ${latest.cpu_millicores} m` : "—", alert: metrics.cpu_spike },
      { label: t("apps.health.memory"), value: baseline && latest ? `${Math.round(baseline.memory_bytes / 1048576)} → ${Math.round(latest.memory_bytes / 1048576)} MiB` : "—", alert: metrics.memory_spike },
    ] : []),
  ];
  const canRollback = h.status === "degraded" && target && session.can("app.release.rollback");
  const clues = [
    release.state === "partial" && t("apps.health.partial"),
    h.unready_target && t("apps.health.unready", { target: h.unready_target }),
    logs?.pod && logs.pod !== h.unready_target && t("apps.health.errorSource", { pod: logs.pod }),
    metrics?.cpu_spike && t("apps.health.cpuSpike"),
    metrics?.memory_spike && t("apps.health.memorySpike"),
  ].filter(Boolean);

  return (
    <section className="min-w-0 space-y-3 rounded-xl border border-line bg-surface p-3 text-mini text-ink sm:p-4">
      {topic ? (
        <div className="flex min-w-0 items-center gap-2 text-ink-2">
          <EntityLink kind="app" id={release.app_id} name={h.app_name} showIcon className="font-semibold" routeOptions={{ environment: release.environment_id, tab: "deploy" }} />
          <span className="truncate">{h.environment_name}</span>
          <span className="ml-auto font-mono text-micro text-ink-3">{release.id.slice(0, 8)}</span>
        </div>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <Activity aria-hidden className="size-4 text-ink-3" />
        <span className="font-semibold">{t("apps.health.title")}</span>
        <Pill tone={tones[h.status]} size="sm">{t(`apps.health.${h.status}`)}</Pill>
        <span className="ml-auto text-micro tabular-nums text-ink-3">{format.time(h.started_at, true)} – {format.time(h.ends_at, true)}</span>
      </div>
      {h.samples > 0 ? (
        <dl className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,120px),1fr))] gap-3 rounded-lg bg-surface-2 px-3 py-2.5">
          {signals.map(({ label, value, alert }) => (
            <div key={label}>
              <dt className="text-micro text-ink-3">{label}</dt>
              <dd className={cn("mt-0.5 break-words font-semibold tabular-nums", alert && "text-err")}>{value}</dd>
            </div>
          ))}
        </dl>
      ) : null}
      {clues.length || canRollback ? (
        <div className="flex flex-wrap items-center justify-between gap-2">
          {clues.length ? <div className="min-w-0 flex-auto text-err [overflow-wrap:anywhere]">{clues.join(" · ")}</div> : null}
          {canRollback && target ? (
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void rollback()}>
              <RotateCcw aria-hidden className="size-3.5" />
              {t("apps.health.rollback", { id: target.slice(0, 8) })}
            </Button>
          ) : null}
        </div>
      ) : null}
      {failure ? <ErrorNotice failure={failure} /> : null}
    </section>
  );
}
