import { memo } from "react";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { QuotaWindowGrid } from "@/components/quota/QuotaSummary";
import { StatsCard } from "@/components/stats/statsShared";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { TOOL_META, type AgentTool } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import type { StatsQuotasOverview } from "@/lib/stats";
import { formatTokenAmount } from "@/lib/statsFormat";

const DAEMON_TONE = { online: "ok", offline: "off" } as const;

/** Workspace-wide runtime quota overview aggregating per-machine tools and model service usage. */
export const QuotaOverviewCard = memo(function QuotaOverviewCard({ quotas }: { quotas: StatsQuotasOverview }) {
  const { t, locale } = useI18n();
  const { summary, machine_quotas: items, model_service } = quotas;
  const models = model_service?.models ?? [];
  const pills = ([["ok", "quota.status.ok", summary.healthy, ""], ["warn", "quota.status.warning", summary.warning, "text-warn"], ["err", "quota.status.exhausted", summary.exhausted, "text-err"]] as const).filter(([, , n], i) => i === 0 || n > 0);
  return (
    <StatsCard
      title={t("stats.quotas.title")} headerClassName="flex flex-wrap items-center justify-between gap-2" contentClassName="flex flex-col gap-3"
      headerExtra={summary.total > 0 && (
        <div className="flex flex-wrap items-center gap-3 text-micro tabular-nums text-ink-3">
          {pills.map(([tone, key, count, cls]) => <span key={key} className={`inline-flex items-center gap-1.5 ${cls}`.trim()}><StatusDot tone={tone} /><span>{t(key)}</span><span className="font-mono">{count}</span></span>)}
        </div>
      )}
    >
      {items.length === 0 ? <p className="m-0 py-4 text-center text-small text-ink-4">{t("stats.quotas.empty")}</p> : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 desk:grid-cols-3">
          {items.map((item) => {
            const toolKey = item.quota.tool as AgentTool;
            return (
              <div key={`${item.machine_id}:${item.quota.tool}`} className="flex flex-col gap-2.5 rounded-xl border border-line bg-surface-2/50 p-3 transition-colors duration-150 hover:bg-surface-2">
                <div className="flex min-w-0 items-center gap-2">
                  <span className="runtime-tile"><RuntimeLogo tool={toolKey} /></span>
                  <div className="min-w-0">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate text-small font-semibold text-ink">{TOOL_META[toolKey]?.name ?? item.quota.tool}</span>
                      {item.quota.plan && <span className="rounded-pill bg-surface px-1.5 py-0.5 font-mono text-[10px] text-ink-3 ring-1 ring-line-soft">{item.quota.plan}</span>}
                    </div>
                    <EntityLink kind="machine" id={item.machine_id} name={item.machine_name} className="gap-1 text-micro text-ink-3" icon={<StatusDot tone={DAEMON_TONE[item.daemon_state as keyof typeof DAEMON_TONE] ?? "warn"} />} />
                  </div>
                </div>
                <QuotaWindowGrid quota={item.quota} />
              </div>
            );
          })}
        </div>
      )}
      {models.length > 0 && (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 border-t border-line-soft pt-3 text-micro text-ink-3">
          <span className="font-medium text-ink-2">{t("stats.quotas.modelService")}</span>
          {models.slice(0, 4).map((m) => <span key={m.model} className="inline-flex items-center gap-1.5 font-mono tabular-nums"><span className="text-ink-2">{m.model}</span><span className="text-ink-4">{formatTokenAmount((m.input_tokens ?? 0) + (m.output_tokens ?? 0), locale)}</span></span>)}
        </div>
      )}
    </StatsCard>
  );
});
