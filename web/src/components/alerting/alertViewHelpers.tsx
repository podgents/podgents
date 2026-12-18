import { memo, type ReactNode } from "react";
import { AlertTriangle, BellOff, Clock, ShieldAlert, SlidersHorizontal } from "lucide-react";

import { Card, CardContent } from "@/components/ui/card";
import type { AlertEvent, AlertRule, AlertSeverity, AlertSummary } from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

/** Maps alert severity to badge tone. */
export function severityTone(sev: AlertSeverity) {
  if (sev === "critical") return "err" as const;
  if (sev === "warning") return "warn" as const;
  return "info" as const;
}

/** Maps alert event lifecycle state to badge tone. */
export function eventStateTone(state: AlertEvent["state"]) {
  if (state === "firing") return "err" as const;
  if (state === "acknowledged") return "warn" as const;
  if (state === "resolved") return "ok" as const;
  return "neutral" as const;
}

/** Infers display unit for a metric value from its metric name. */
export function guessUnit(metricName: string) {
  const lower = (metricName || "").toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active")) return "percent" as const;
  if (lower.includes("millicores")) return "millicores" as const;
  if (lower.includes("bytes") || lower.includes("mem_used") || lower.includes("mem_total")) return "bytes" as const;
  return "number" as const;
}

/** Filters alert events by severity, scope, target id, and search text. */
export function filterAlertEvents(
  events: AlertEvent[],
  severity: string,
  scope: string,
  scopeTargetId: string,
  search: string,
): AlertEvent[] {
  const kw = search.trim().toLowerCase();
  return events.filter((ev) => {
    if (severity !== "all" && ev.severity !== severity) return false;
    if (scope !== "all" && ev.scope_kind !== scope) return false;
    if (scopeTargetId && ev.scope_id !== scopeTargetId) return false;
    if (!kw) return true;
    return (
      ev.rule_name.toLowerCase().includes(kw) ||
      ev.target_name.toLowerCase().includes(kw) ||
      ev.metric_name.toLowerCase().includes(kw)
    );
  });
}

/** Filters alert rules by scope, target id, source type, and search text. */
export function filterAlertRules(
  rules: AlertRule[],
  scope: string,
  scopeTargetId: string,
  source: "all" | "builtin" | "custom",
  search: string,
): AlertRule[] {
  const kw = search.trim().toLowerCase();
  return rules.filter((r) => {
    if (scope !== "all" && r.scope_kind !== scope) return false;
    if (scopeTargetId && r.scope_id !== scopeTargetId) return false;
    if (source === "builtin" && !r.is_builtin) return false;
    if (source === "custom" && r.is_builtin) return false;
    if (!kw) return true;
    return (
      r.name.toLowerCase().includes(kw) ||
      (r.target_name ?? "").toLowerCase().includes(kw) ||
      r.metric_name.toLowerCase().includes(kw) ||
      r.compiled_promql.toLowerCase().includes(kw)
    );
  });
}

/** Displays top-level alerting KPI summary cards. */
export const AlertKpiStrip = memo(function AlertKpiStrip({ summary }: { summary: AlertSummary | null }) {
  const { t } = useI18n();
  const criticalCount = summary?.firing_critical ?? 0;
  const warningCount = summary?.firing_warning ?? 0;

  return (
    <div className="grid grid-cols-2 gap-3 desk:grid-cols-5">
      <AlertKpiCard
        icon={<ShieldAlert className={cn("size-4", criticalCount > 0 ? "text-err" : "text-ink-3")} />}
        label={t("alerting.kpi.critical")}
        value={criticalCount}
        tone={criticalCount > 0 ? "err" : undefined}
      />
      <AlertKpiCard
        icon={<AlertTriangle className={cn("size-4", warningCount > 0 ? "text-warn" : "text-ink-3")} />}
        label={t("alerting.kpi.warning")}
        value={warningCount}
        tone={warningCount > 0 ? "warn" : undefined}
      />
      <AlertKpiCard
        icon={<Clock className="size-4 text-ink-3" />}
        label={t("alerting.kpi.acknowledged")}
        value={summary?.acknowledged ?? 0}
      />
      <AlertKpiCard
        icon={<BellOff className="size-4 text-ink-3" />}
        label={t("alerting.kpi.silences")}
        value={summary?.active_silences ?? 0}
      />
      <AlertKpiCard
        icon={<SlidersHorizontal className="size-4 text-ink-3" />}
        label={t("alerting.kpi.rules")}
        value={summary?.enabled_rules ?? 0}
      />
    </div>
  );
});

function AlertKpiCard({
  icon,
  label,
  value,
  tone,
}: {
  icon: ReactNode;
  label: string;
  value: number;
  tone?: "err" | "warn";
}) {
  return (
    <Card
      className={cn(
        "transition-colors hover:border-line-2",
        tone === "err" && "border-err-line bg-err-bg/30",
        tone === "warn" && "border-warn-line bg-warn-bg/30",
      )}
    >
      <CardContent className="flex items-center justify-between gap-3 px-4 py-3.5">
        <div className="min-w-0">
          <div className="truncate text-micro text-ink-4">{label}</div>
          <div
            className={cn(
              "mt-0.5 font-mono text-heading-sm font-semibold tabular-nums",
              tone === "err" ? "text-err" : tone === "warn" ? "text-warn" : "text-ink",
            )}
          >
            {value}
          </div>
        </div>
        <span className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2">
          {icon}
        </span>
      </CardContent>
    </Card>
  );
}
