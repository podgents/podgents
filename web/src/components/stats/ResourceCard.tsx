import { memo, type ReactNode } from "react";
import { StatsCard } from "@/components/stats/statsShared";
import { Tag } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import type { StatsBreakdown, StatsOverview, StatsReason } from "@/lib/stats";
import { MISSING_VALUE, formatStatsCount, formatStatsPercent } from "@/lib/statsFormat";
import { useStatsT, type StatsMessageKey } from "@/lib/statsMessages";
import { useFormat } from "@/lib/useFormat";

/** Renders machine health, resource usage samples, and per-environment rollback rates without fabricating zeros. */
export const ResourceCard = memo(function ResourceCard({ overview, environments }: { overview: StatsOverview; environments: StatsBreakdown | null }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { number, time, dateTime } = useFormat();
  const { resources: res } = overview;
  const { instances: inst } = res;
  const sampleReason: StatsReason = res.sample_reason ?? (overview.scope.delivery === "no_app_access" ? "no_app_access" : "not_sampled");
  const partial = !res.sample_stale && res.sample_targets_sampled < res.sample_targets_total
    ? t("stats.sample.partial", { sampled: String(res.sample_targets_sampled), total: String(res.sample_targets_total) })
    : null;
  const tag = (r?: StatsReason) => <Tag className="text-ink-3">{t((r ? `stats.reason.${r}` : "stats.reason.not_sampled") as StatsMessageKey)}</Tag>;
  const timed = (label: string, at?: string | null) => <span className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">{label}{at && <span className="text-tiny text-ink-4">{t("stats.resources.observedAt", { time: time(at) })}</span>}</span>;
  const sampleVal = (text: string, unit: string, exact: string) => (
    <span className="flex flex-wrap items-center justify-end gap-1.5">
      <span title={exact}>{text}<span className="ml-1 text-tiny font-normal text-ink-3">{unit}</span></span>
      {res.sample_stale && <Tag className="text-warn" title={res.sample_sampled_at ? dateTime(res.sample_sampled_at) : undefined}>{t("stats.sample.stale")}</Tag>}
      {partial && <Tag className="text-ink-3" title={partial}>{partial}</Tag>}
    </span>
  );
  const gib = (res.memory_bytes_used ?? 0) / 1024 ** 3;
  const rows: [string, ReactNode, ReactNode][] = [
    ["machines", t("stats.resources.machines"), `${number(res.machines_online)} / ${number(res.machines_total)}`],
    ["instances", timed(t("stats.resources.instances"), inst.observed_at), inst.healthy === null || inst.total === null ? tag(inst.reason) : <span className="flex flex-wrap items-center justify-end gap-1.5">{`${number(inst.healthy)} / ${number(inst.total)}`}{inst.stale && <Tag className="text-warn" title={dateTime(inst.observed_at ?? "")}>{t("stats.resources.stale")}</Tag>}</span>],
    ["cpu", timed(t("stats.resources.cpu"), res.cpu_cores_used === null ? null : res.sample_sampled_at), res.cpu_cores_used === null ? tag(sampleReason) : sampleVal(new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(res.cpu_cores_used), res.cpu_unit === "cores" ? t("stats.unit.cores") : res.cpu_unit, String(res.cpu_cores_used))],
    ["memory", timed(t("stats.resources.memory"), res.memory_bytes_used === null ? null : res.sample_sampled_at), res.memory_bytes_used === null ? tag(sampleReason) : sampleVal(res.memory_unit === "bytes" ? gib.toFixed(gib >= 10 ? 1 : 2) : String(res.memory_bytes_used), res.memory_unit === "bytes" ? t("stats.unit.gib") : res.memory_unit, `${formatStatsCount(res.memory_bytes_used, locale)} ${res.memory_unit}`)],
    ...(environments?.rows ?? []).filter((r) => r.releases > 0 || r.terminal > 0).slice(0, 3).map((r): [string, ReactNode, ReactNode] => [
      r.key, t("stats.resources.rollbackRate", { name: r.name || (r.key === "unassigned" ? t("stats.agents.unassigned") : r.key) }),
      r.terminal === 0 ? <span className="font-mono text-ink-4" title={t("stats.resources.noDenominator")}>{MISSING_VALUE}</span> : <span className="font-mono">{formatStatsPercent((r.rollbacks / r.terminal) * 100, locale, 1)}</span>,
    ]),
  ];
  return (
    <StatsCard title={t("stats.resources.title")} contentClassName="flex flex-col gap-0.5">
      {rows.map(([key, label, value]) => <div key={key} className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 py-1.5 text-body"><span className="min-w-0 text-ink">{label}</span><b className="flex flex-none items-center gap-1.5 font-mono text-small font-semibold text-ink">{value}</b></div>)}
      <p className="m-0 mt-2 text-tiny text-ink-3">{t("stats.resources.note")}</p>
    </StatsCard>
  );
});
