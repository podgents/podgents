import { useMemo } from "react";

import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import type { WidgetOptions, WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { MonitoringFilterState, MonitoringRangePreset } from "@/lib/monitoringPanels";
import { createDefaultCustomPanel, normalizeMonitoringPanel } from "@/lib/monitoringPanels";

/**
 * Console monitoring widget wrapper that delegates rendering to the shared
 * MonitoringPanelCard so Console and Monitoring dashboards use the exact same component.
 */
export function MonitoringWidget({
  size,
  options,
  globalRange,
  globalFilter,
  onConfigure,
}: {
  size: WidgetSize;
  options?: WidgetOptions;
  globalRange?: MonitoringRangePreset;
  globalFilter?: MonitoringFilterState;
  onConfigure?: () => void;
}) {
  const { locale } = useI18n();
  const { machines, clusters, environments, apps, monitoringRefreshTick } = useConsoleData();

  const panel = useMemo(
    () =>
      options?.monitoring
        ? normalizeMonitoringPanel(options.monitoring)
        : createDefaultCustomPanel(locale),
    [options?.monitoring, locale],
  );

  const targetNameMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const m of machines) map.set(`machine:${m.id}`, m.name);
    for (const c of clusters) map.set(`cluster:${c.id}`, c.name);
    for (const e of environments) map.set(`environment:${e.id}`, e.name);
    for (const a of apps) map.set(`app:${a.id}`, a.name);
    return map;
  }, [machines, clusters, environments, apps]);

  return (
    <MonitoringPanelCard
      panel={panel}
      variant="console"
      widgetSize={size}
      globalRange={globalRange}
      globalFilter={globalFilter}
      refreshTick={monitoringRefreshTick}
      targetNameMap={targetNameMap}
      onConfigure={onConfigure}
    />
  );
}
