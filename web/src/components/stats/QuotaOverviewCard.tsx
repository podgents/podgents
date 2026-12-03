import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { QuotaWindowGrid } from "@/components/quota/QuotaSummary";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { TOOL_META, type AgentTool } from "@/lib/catalog";
import { useI18n } from "@/lib/i18n";
import type { StatsQuotasOverview } from "@/lib/stats";
import { formatTokenAmount } from "@/lib/statsFormat";

/**
 * Workspace-wide runtime quota overview card displayed on the Stats page.
 * Aggregates per-machine detected tool subscriptions/credits alongside workspace model service usage.
 */
export function QuotaOverviewCard({ quotas }: { quotas: StatsQuotasOverview }) {
  const { t, locale } = useI18n();
  const { summary, machine_quotas: items, model_service: modelService } = quotas;
  const modelTotals = modelService?.models ?? [];

  return (
    <Card className="flex min-w-0 flex-col">
      <CardHeader className="flex flex-wrap items-center justify-between gap-2">
        <CardTitle>{t("stats.quotas.title")}</CardTitle>
        {summary.total > 0 ? (
          <div className="flex flex-wrap items-center gap-3 text-micro tabular-nums text-ink-3">
            <span className="inline-flex items-center gap-1.5">
              <StatusDot tone="ok" />
              <span>{t("quota.status.ok")}</span>
              <span className="font-mono">{summary.healthy}</span>
            </span>
            {summary.warning > 0 ? (
              <span className="inline-flex items-center gap-1.5 text-warn">
                <StatusDot tone="warn" />
                <span>{t("quota.status.warning")}</span>
                <span className="font-mono">{summary.warning}</span>
              </span>
            ) : null}
            {summary.exhausted > 0 ? (
              <span className="inline-flex items-center gap-1.5 text-err">
                <StatusDot tone="err" />
                <span>{t("quota.status.exhausted")}</span>
                <span className="font-mono">{summary.exhausted}</span>
              </span>
            ) : null}
          </div>
        ) : null}
      </CardHeader>

      <CardContent className="flex flex-col gap-3">
        {items.length === 0 ? (
          <p className="m-0 py-4 text-center text-small text-ink-4">{t("stats.quotas.empty")}</p>
        ) : (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 desk:grid-cols-3">
            {items.map((item) => {
              const toolKey = item.quota.tool as AgentTool;
              const toolName = TOOL_META[toolKey]?.name ?? item.quota.tool;
              return (
                <div
                  key={`${item.machine_id}:${item.quota.tool}`}
                  className="flex flex-col gap-2.5 rounded-xl border border-line bg-surface-2/50 p-3 transition-colors duration-150 hover:bg-surface-2"
                >
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 items-center gap-2">
                      <span className="runtime-tile">
                        <RuntimeLogo tool={toolKey} />
                      </span>
                      <div className="min-w-0">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-small font-semibold text-ink">{toolName}</span>
                          {item.quota.plan ? (
                            <span className="rounded-pill bg-surface px-1.5 py-0.5 font-mono text-[10px] text-ink-3 ring-1 ring-line-soft">
                              {item.quota.plan}
                            </span>
                          ) : null}
                        </div>
                        <EntityLink
                          kind="machine"
                          id={item.machine_id}
                          name={item.machine_name}
                          className="gap-1 text-micro text-ink-3"
                          icon={
                            <StatusDot
                              tone={
                                item.daemon_state === "online"
                                  ? "ok"
                                  : item.daemon_state === "offline"
                                    ? "off"
                                    : "warn"
                              }
                            />
                          }
                        />
                      </div>
                    </div>
                  </div>

                  <QuotaWindowGrid quota={item.quota} />
                </div>
              );
            })}
          </div>
        )}

        {modelTotals.length > 0 ? (
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 border-t border-line-soft pt-3 text-micro text-ink-3">
            <span className="font-medium text-ink-2">{t("stats.quotas.modelService")}</span>
            {modelTotals.slice(0, 4).map((m) => (
              <span key={m.model} className="inline-flex items-center gap-1.5 font-mono tabular-nums">
                <span className="text-ink-2">{m.model}</span>
                <span className="text-ink-4">
                  {formatTokenAmount((m.input_tokens ?? 0) + (m.output_tokens ?? 0), locale)}
                </span>
              </span>
            ))}
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}
