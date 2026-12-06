import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { agentWho } from "@/lib/agentIdentity";
import { useStatsT } from "@/lib/statsMessages";
import { formatStatsCount } from "@/lib/statsFormat";
import type { StatsBreakdown } from "@/lib/stats";
import { useI18n } from "@/lib/i18n";

/**
 * Run counts per agent (prototype `.bar-h`).
 *
 * Values are `runs` for `dimension=agent`, counted per run (retries merge into one run);
 * bar widths normalize to this chart's max only, not total volume — values stay unchanged even when
 * rows don't add up to the total run count.
 * Growth reuses the existing `grow-w` animation; the global reduced-motion rule stops it.
 */
export function AgentRuns({ breakdown }: { breakdown: StatsBreakdown }) {
  const t = useStatsT();
  const { locale } = useI18n();
  const rows = breakdown.rows;
  const peak = rows.reduce((max, row) => Math.max(max, row.runs), 0);
  const noReply = breakdown.total.no_reply;
  const waiting = breakdown.total.waiting;

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader>
        <CardTitle className="whitespace-nowrap">{t("stats.agents.title")}</CardTitle>
        <span className="hidden text-mini text-ink-3 desk:inline">{t("stats.agents.subtitle")}</span>
      </CardHeader>
      <CardContent className="flex min-w-0 flex-1 flex-col">
        {rows.length === 0 ? (
          <div className="grid min-h-[180px] flex-1 place-items-center text-body text-ink-3">{t("stats.agents.empty")}</div>
        ) : (
          <div className="flex flex-col">
            {rows.map((row) => {
              const width = peak > 0 ? Math.max(2, (row.runs / peak) * 100) : 0;
              const displayName = row.name || (row.key === "unassigned" ? t("stats.agents.unassigned") : row.key);
              return (
                <div key={row.key} className="flex items-center gap-2 py-1.5 text-mini sm:gap-2.5">
                  <EntityLink
                    kind="agent"
                    id={row.key}
                    name={displayName}
                    className="w-20 flex-none gap-1.5 font-medium text-ink sm:w-24 sm:gap-2"
                  >
                    <AgentAvatar who={agentWho(row.key)} size={22} showRing={false} name={displayName} />
                    <span className="truncate">{displayName}</span>
                  </EntityLink>
                  <span className="relative h-3.5 flex-1">
                    <i
                      className="absolute inset-y-0 left-0 max-w-full rounded-r-[4px] bg-chart-1 motion-safe:animate-grow-w"
                      style={{ width: `${width}%` }}
                    />
                  </span>
                  <span className="w-12 flex-none text-right font-mono text-small text-ink-2 sm:w-16">{formatStatsCount(row.runs, locale)}</span>
                </div>
              );
            })}
          </div>
        )}

        <div className="my-3 h-px bg-line-soft" />
        <div className="flex flex-col gap-1.5 text-tiny text-ink-3">
          {noReply > 0 ? <span>{t("stats.agents.noReply", { count: formatStatsCount(noReply, locale) })}</span> : null}
          {waiting > 0 ? <span>{t("stats.agents.waiting", { count: formatStatsCount(waiting, locale) })}</span> : null}
        </div>
      </CardContent>
    </Card>
  );
}
