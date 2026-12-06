import { Activity, Check, Clock, Layers, Rocket } from "lucide-react";
import type { ReactNode } from "react";

import { Card } from "@/components/ui/card";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { useStatsT } from "@/lib/statsMessages";
import { MISSING_VALUE, formatStatsPercent, formatTokenAmount, tokenParts } from "@/lib/statsFormat";
import { rangeDays, type StatsOverview } from "@/lib/stats";
import { cn } from "@/lib/cn";

/**
 * Five metric cards (the `.card.stat` row).
 *
 * All values come from `overview`: `null` renders as "—", and the detail line says whether data is uncollected, unauthorized, or has a zero denominator;
 * "vs. previous N days" uses `previous` (the server-provided previous equal-length window) and is not recomputed on the client.
 */
export function StatCards({ overview }: { overview: StatsOverview }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { number } = useFormat();
  const { runs, releases, scope, previous } = overview;
  const noAppAccess = scope.delivery === "no_app_access";

  return (
    <div className="grid grid-cols-2 gap-3 desk:grid-cols-5 desk:gap-4">
      <StatCard
        icon={<Activity className="ic" />}
        label={t("stats.card.runs")}
        value={number(runs.total)}
        detail={<CompareLine percent={previous?.runs_total_percent ?? null} days={previous ? rangeDays(previous.range) : 0} />}
      />
      <StatCard
        icon={<Check className="ic" />}
        label={t("stats.card.successRate")}
        value={formatStatsPercent(runs.success_rate, locale)}
        detail={
          runs.terminal > 0
            ? t("stats.card.runsDetail", { terminal: number(runs.terminal), inFlight: number(runs.in_flight) })
            : t("stats.card.noTerminal")
        }
      />
      <StatCard
        icon={<Clock className="ic" />}
        label={t("stats.card.latency")}
        value={<LatencyValue waitMs={runs.wait_ms.ms} runMs={runs.run_ms.ms} />}
        detail={runs.wait_ms.sample > 0 || runs.run_ms.sample > 0 ? t("stats.card.waitDetail") : t("stats.card.noSamples")}
      />
      <StatCard
        icon={<Layers className="ic" />}
        label={t("stats.card.inputTokens")}
        value={<TokenValue value={runs.tokens.input_including_cache} />}
        detail={<TokenDetail overview={overview} />}
      />
      <StatCard
        className="col-span-2 desk:col-span-1"
        icon={<Rocket className="ic" />}
        label={t("stats.card.releases")}
        value={
          noAppAccess ? (
            <span className="text-ink-4">{MISSING_VALUE}</span>
          ) : (
            <>
              {number(releases.total)}
              <span className="text-base font-medium text-ink-3">{t("stats.unit.releases")}</span>
            </>
          )
        }
        detail={
          noAppAccess
            ? t("stats.card.noAppAccess")
            : releases.terminal > 0
              ? t("stats.card.releaseDetail", {
                  rate: formatStatsPercent(releases.success_rate, locale),
                  rollbacks: number(releases.rollbacks),
                })
              : t("stats.card.releaseNoTerminal")
        }
      />
    </div>
  );
}

function StatCard({
  icon,
  label,
  value,
  detail,
  className,
}: {
  icon: ReactNode;
  label: string;
  value: ReactNode;
  detail: ReactNode;
  className?: string;
}) {
  return (
    <Card className={cn("flex min-w-0 flex-col gap-1 px-3.5 py-3 desk:px-[18px] desk:py-4", className)}>
      <small className="flex items-center gap-1.5 text-mini text-ink-3">
        <span className="text-ink-3 [&_svg]:h-3.5 [&_svg]:w-3.5">{icon}</span>
        <span className="truncate">{label}</span>
      </small>
      <div className="flex items-baseline gap-0.5 text-[22px] font-bold leading-tight tracking-[-0.02em] text-ink desk:text-[26px]">{value}</div>
      <div className="text-small text-ink-3">{detail}</div>
    </Card>
  );
}

function CompareLine({ percent, days }: { percent: number | null; days: number }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const label = days > 0 ? t("stats.card.compare", { days }) : t("stats.card.compare");
  if (percent === null) {
    return (
      <span title={t("stats.card.compareNone")} className="cursor-default">
        {label} <span className="text-ink-4">{MISSING_VALUE}</span>
      </span>
    );
  }
  const rising = percent >= 0;
  return (
    <span>
      {label}{" "}
      <span className={cn("font-semibold", rising ? "text-ok" : "text-err")}>
        {rising ? "↑" : "↓"} {formatStatsPercent(Math.abs(percent), locale, 1)}
      </span>
    </span>
  );
}

function LatencyValue({ waitMs, runMs }: { waitMs: number | null; runMs: number | null }) {
  const wait = durationParts(waitMs);
  const run = durationParts(runMs);
  return (
    <span className="flex flex-wrap items-baseline gap-x-1 text-[22px] desk:text-[26px]">
      <span className="whitespace-nowrap">
        {wait.value}
        {wait.unit ? <span className="text-base font-medium text-ink-3">{wait.unit}</span> : null}
      </span>
      <span className="text-base font-normal text-ink-4">/</span>
      <span className="whitespace-nowrap">
        {run.value}
        {run.unit ? <span className="text-base font-medium text-ink-3">{run.unit}</span> : null}
      </span>
    </span>
  );
}

function TokenValue({ value }: { value: number | null }) {
  const parts = tokenParts(value);
  return (
    <>
      {parts.value}
      {parts.unit ? <span className="text-base font-medium text-ink-3">{parts.unit}</span> : null}
    </>
  );
}

function TokenDetail({ overview }: { overview: StatsOverview }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const tokens = overview.runs.tokens;
  if (tokens.input_including_cache === null) {
    return tokens.attempts > 0 ? t("stats.card.usageMissing") : t("stats.card.noSamples");
  }
  const cached = tokens.cache_read;
  if (cached === null) return t("stats.card.usageMissing");
  const share = tokens.input_including_cache > 0 ? (cached / tokens.input_including_cache) * 100 : null;
  return t("stats.card.cacheDetail", {
    cached: formatTokenAmount(cached, locale, 1),
    percent: formatStatsPercent(share, locale, 1),
  });
}

/** Splits a duration into value and unit so the unit renders one size smaller. */
function durationParts(ms: number | null): { value: string; unit: string } {
  if (ms === null || !Number.isFinite(ms) || ms < 0) return { value: MISSING_VALUE, unit: "" };
  if (ms < 1_000) return { value: String(Math.round(ms)), unit: "ms" };
  const seconds = ms / 1_000;
  if (seconds < 60) return { value: seconds.toFixed(1), unit: "s" };
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return { value: `${minutes}m${String(Math.round(seconds % 60)).padStart(2, "0")}`, unit: "s" };
  const hours = Math.floor(minutes / 60);
  return { value: `${hours}h${String(minutes % 60).padStart(2, "0")}`, unit: "m" };
}
