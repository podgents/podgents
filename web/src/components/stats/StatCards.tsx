import { Activity, Check, Clock, Layers, Rocket } from "lucide-react";
import { memo, type ReactNode } from "react";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { rangeDays, type StatsOverview } from "@/lib/stats";
import { MISSING_VALUE, formatDuration, formatStatsPercent, formatTokenAmount, tokenParts } from "@/lib/statsFormat";
import { useStatsT } from "@/lib/statsMessages";
import { useFormat } from "@/lib/useFormat";

const UnitVal = ({ value, unit }: { value: string; unit?: string }) => <>{value}{unit && <span className="text-base font-medium text-ink-3">{unit}</span>}</>;
const durVal = (ms: number | null) => {
  const [, value = MISSING_VALUE, unit = ""] = formatDuration(ms).match(/^(.*?)(ms|s|m)?$/) ?? [];
  return <UnitVal value={value} unit={unit} />;
};

/** Renders the five KPI summary cards from server-computed overview metrics. */
export const StatCards = memo(function StatCards({ overview }: { overview: StatsOverview }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const { number } = useFormat();
  const { runs, releases, scope, previous } = overview;
  const { tokens } = runs;
  const noApp = scope.delivery === "no_app_access";
  const days = previous ? rangeDays(previous.range) : 0;
  const cmpLabel = days > 0 ? t("stats.card.compare", { days }) : t("stats.card.compare");
  const pct = previous?.runs_total_percent ?? null;
  const compare = pct === null
    ? <span title={t("stats.card.compareNone")} className="cursor-default">{cmpLabel} <span className="text-ink-4">{MISSING_VALUE}</span></span>
    : <span>{cmpLabel} <span className={cn("font-semibold", pct >= 0 ? "text-ok" : "text-err")}>{pct >= 0 ? "↑" : "↓"} {formatStatsPercent(Math.abs(pct), locale, 1)}</span></span>;
  const tokenDetail = tokens.input_including_cache === null
    ? t(tokens.attempts > 0 ? "stats.card.usageMissing" : "stats.card.noSamples")
    : tokens.cache_read === null ? t("stats.card.usageMissing") : t("stats.card.cacheDetail", { cached: formatTokenAmount(tokens.cache_read, locale, 1), percent: formatStatsPercent(tokens.input_including_cache > 0 ? (tokens.cache_read / tokens.input_including_cache) * 100 : null, locale, 1) });
  const cards: [string, ReactNode, string, ReactNode, ReactNode, string?][] = [
    ["runs", <Activity className="ic" />, t("stats.card.runs"), number(runs.total), compare],
    ["success", <Check className="ic" />, t("stats.card.successRate"), formatStatsPercent(runs.success_rate, locale), runs.terminal > 0 ? t("stats.card.runsDetail", { terminal: number(runs.terminal), inFlight: number(runs.in_flight) }) : t("stats.card.noTerminal")],
    ["latency", <Clock className="ic" />, t("stats.card.latency"), <span className="flex flex-wrap items-baseline gap-x-1 text-[22px] desk:text-[26px]"><span className="whitespace-nowrap">{durVal(runs.wait_ms.ms)}</span><span className="text-base font-normal text-ink-4">/</span><span className="whitespace-nowrap">{durVal(runs.run_ms.ms)}</span></span>, t(runs.wait_ms.sample > 0 || runs.run_ms.sample > 0 ? "stats.card.waitDetail" : "stats.card.noSamples")],
    ["tokens", <Layers className="ic" />, t("stats.card.inputTokens"), <UnitVal {...tokenParts(tokens.input_including_cache)} />, tokenDetail],
    ["releases", <Rocket className="ic" />, t("stats.card.releases"), noApp ? <span className="text-ink-4">{MISSING_VALUE}</span> : <UnitVal value={number(releases.total)} unit={t("stats.unit.releases")} />, noApp ? t("stats.card.noAppAccess") : releases.terminal > 0 ? t("stats.card.releaseDetail", { rate: formatStatsPercent(releases.success_rate, locale), rollbacks: number(releases.rollbacks) }) : t("stats.card.releaseNoTerminal"), "col-span-2 desk:col-span-1"],
  ];
  return (
    <div className="grid grid-cols-2 gap-3 desk:grid-cols-5 desk:gap-4">
      {cards.map(([key, icon, label, value, detail, className]) => (
        <Card key={key} className={cn("flex min-w-0 flex-col gap-1 px-3.5 py-3 desk:px-[18px] desk:py-4", className)}>
          <small className="flex items-center gap-1.5 text-mini text-ink-3"><span className="text-ink-3 [&_svg]:h-3.5 [&_svg]:w-3.5">{icon}</span><span className="truncate">{label}</span></small>
          <div className="flex items-baseline gap-0.5 text-[22px] font-bold leading-tight tracking-[-0.02em] text-ink desk:text-[26px]">{value}</div>
          <div className="text-small text-ink-3">{detail}</div>
        </Card>
      ))}
    </div>
  );
});
