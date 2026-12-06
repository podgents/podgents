import type { ReactNode } from "react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Tag } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { useStatsT, type StatsMessageKey } from "@/lib/statsMessages";
import { MISSING_VALUE, formatStatsCount, formatStatsPercent } from "@/lib/statsFormat";
import type { StatsBreakdown, StatsOverview, StatsReason } from "@/lib/stats";

/**
 * Resources and machines card.
 *
 * Three invariants:
 * 1. Missing data is never zero — not sampled / no access / empty denominator each get
 *    their own marker; only a real 0 renders as 0;
 * 2. Environment rollback rate comes from release rows with `dimension=environment`; a zero
 *    denominator renders "—" rather than 0%;
 * 3. CPU/memory render only the server's `resources`: units come from `cpu_unit`/`memory_unit`,
 *    while sample time, staleness and partial samples come from the `sample_*` fields; this
 *    component never fills in values, converts units, or treats missing data as 0.
 */
export function ResourceCard({
  overview,
  environments,
}: {
  overview: StatsOverview;
  environments: StatsBreakdown | null;
}) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { number, time, dateTime } = useFormat();
  const { resources } = overview;
  const instances = resources.instances;
  // The server decides the missing reason; with no sample and no reason code, fall back to
  // "not sampled", with no app access handled separately.
  const sampleReason: StatsReason = resources.sample_reason ?? (overview.scope.delivery === "no_app_access" ? "no_app_access" : "not_sampled");
  const sampledAt = resources.sample_sampled_at;

  // Every environment with release activity is listed (including in-flight only, where the
  // terminal denominator is 0 and "—" is shown), capped at three rows.
  const rollbackRows = (environments?.rows ?? []).filter((row) => row.releases > 0 || row.terminal > 0).slice(0, 3);

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader>
        <CardTitle>{t("stats.resources.title")}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-0.5">
        <UsageRow label={t("stats.resources.machines")} value={`${number(resources.machines_online)} / ${number(resources.machines_total)}`} />

        <UsageRow
          label={
            <span className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
              {t("stats.resources.instances")}
              {instances.observed_at ? (
                <span className="text-tiny text-ink-4">{t("stats.resources.observedAt", { time: time(instances.observed_at) })}</span>
              ) : null}
            </span>
          }
          value={
            instances.healthy === null || instances.total === null ? (
              <ReasonTag reason={instances.reason} />
            ) : (
              <span className="flex flex-wrap items-center justify-end gap-1.5">
                {`${number(instances.healthy)} / ${number(instances.total)}`}
                {instances.stale ? <Tag className="text-warn" title={dateTime(instances.observed_at ?? "")}>{t("stats.resources.stale")}</Tag> : null}
              </span>
            )
          }
        />

        <UsageRow
          label={<SampleLabel label={t("stats.resources.cpu")} sampledAt={resources.cpu_cores_used === null ? null : sampledAt} />}
          value={
            resources.cpu_cores_used === null ? (
              <ReasonTag reason={sampleReason} />
            ) : (
              <SampleValue
                text={formatSampleNumber(resources.cpu_cores_used, locale)}
                unit={resources.cpu_unit === "cores" ? t("stats.unit.cores") : resources.cpu_unit}
                exact={String(resources.cpu_cores_used)}
                resources={resources}
              />
            )
          }
        />

        <UsageRow
          label={<SampleLabel label={t("stats.resources.memory")} sampledAt={resources.memory_bytes_used === null ? null : sampledAt} />}
          value={
            resources.memory_bytes_used === null ? (
              <ReasonTag reason={sampleReason} />
            ) : (
              <SampleValue
                text={formatSampleBytes(resources.memory_bytes_used, resources.memory_unit === "bytes")}
                unit={resources.memory_unit === "bytes" ? t("stats.unit.gib") : resources.memory_unit}
                exact={`${formatStatsCount(resources.memory_bytes_used, locale)} ${resources.memory_unit}`}
                resources={resources}
              />
            )
          }
        />

        {rollbackRows.map((row) => {
          const name = row.name || (row.key === "unassigned" ? t("stats.agents.unassigned") : row.key);
          // Contract §13.1: the rate must use the terminal count as denominator; in-flight
          // releases do not count, and a zero denominator means no rate.
          const rate = row.terminal > 0 ? (row.rollbacks / row.terminal) * 100 : null;
          return (
            <UsageRow
              key={row.key}
              label={t("stats.resources.rollbackRate", { name })}
              value={
                rate === null ? (
                  <span className="font-mono text-ink-4" title={t("stats.resources.noDenominator")}>
                    {MISSING_VALUE}
                  </span>
                ) : (
                  <span className="font-mono">{formatStatsPercent(rate, locale, 1)}</span>
                )
              }
            />
          );
        })}

        <p className="m-0 mt-2 text-tiny text-ink-3">{t("stats.resources.note")}</p>
      </CardContent>
    </Card>
  );
}

/** Sample time follows the metric name, matching the instance health row. */
function SampleLabel({ label, sampledAt }: { label: string; sampledAt?: string | null }) {
  const t = useStatsT();
  const { time } = useFormat();
  return (
    <span className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
      {label}
      {sampledAt ? <span className="text-tiny text-ink-4">{t("stats.resources.observedAt", { time: time(sampledAt) })}</span> : null}
    </span>
  );
}

/**
 * Value + unit + freshness marker when a sample exists.
 * Stale: the value is the last real sample, flagged but not hidden; partial: the sample covers
 * only some targets, so the value is a lower bound.
 */
function SampleValue({
  text,
  unit,
  exact,
  resources,
}: {
  text: string;
  unit: string;
  exact: string;
  resources: StatsOverview["resources"];
}) {
  const t = useStatsT();
  const { dateTime } = useFormat();
  // Stale wins: the sampled count is necessarily 0 then, so "0/15 partial" would only mislead.
  const partial = !resources.sample_stale && resources.sample_targets_sampled < resources.sample_targets_total;
  return (
    <span className="flex flex-wrap items-center justify-end gap-1.5">
      <span title={exact}>
        {text}
        <span className="ml-1 text-tiny font-normal text-ink-3">{unit}</span>
      </span>
      {resources.sample_stale ? (
        <Tag className="text-warn" title={resources.sample_sampled_at ? dateTime(resources.sample_sampled_at) : undefined}>
          {t("stats.sample.stale")}
        </Tag>
      ) : null}
      {partial ? (
        <Tag
          className="text-ink-3"
          title={t("stats.sample.partial", {
            sampled: String(resources.sample_targets_sampled),
            total: String(resources.sample_targets_total),
          })}
        >
          {t("stats.sample.partial", {
            sampled: String(resources.sample_targets_sampled),
            total: String(resources.sample_targets_total),
          })}
        </Tag>
      ) : null}
    </span>
  );
}

/** CPU is a fractional core count (e.g. 1.75), shown with at most two decimals, never rounded up to 2. */
function formatSampleNumber(value: number, locale: string): string {
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(value);
}

/** Memory is shown in GiB (the contract unit is bytes); the exact byte count goes in the title, so no rounding is lost. */
function formatSampleBytes(bytes: number, inBytes: boolean): string {
  if (!inBytes) return String(bytes);
  const gib = bytes / 1024 ** 3;
  return gib >= 10 ? gib.toFixed(1) : gib.toFixed(2);
}

function UsageRow({ label, value }: { label: ReactNode; value: ReactNode }) {
  return (
    <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-1.5 text-body">
      <span className="min-w-0 text-ink">{label}</span>
      <b className="flex flex-none items-center gap-1.5 font-mono text-small font-semibold text-ink">{value}</b>
    </div>
  );
}

function ReasonTag({ reason }: { reason: StatsReason | undefined }) {
  const t = useStatsT();
  const key: StatsMessageKey = reason ? (`stats.reason.${reason}` as StatsMessageKey) : "stats.reason.not_sampled";
  return <Tag className="text-ink-3">{t(key)}</Tag>;
}
