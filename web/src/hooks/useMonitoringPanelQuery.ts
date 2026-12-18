import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listMonitoringLabels, queryMonitoringRange, type MetricLabelFacet, type QueryResult } from "@/lib/monitoring";
import { MONITORING_RANGE_MS, resolvePanelQueryFilter, type MonitoringFilterState, type MonitoringPanelConfig, type MonitoringRangePreset } from "@/lib/monitoringPanels";
import { useScopedFetch } from "./useAsyncResource";
import { useVisiblePolling } from "./usePolling";

export interface PanelQueryState { result: QueryResult | null; loading: boolean; error: boolean; reload: () => void; }
const labelsKey = (l?: Record<string, string[]>) => (l ? Object.keys(l).sort().map((k) => `${k}=${[...(l[k] ?? [])].sort().join(",")}`).join(";") : "");

export function useMonitoringPanelQuery(config: ClientConfig, workspaceId: string, panel: MonitoringPanelConfig, globalRange: MonitoringRangePreset = "1h", refreshTick = 0, enabled = true, autoRefresh = true, globalFilter?: MonitoringFilterState | null): PanelQueryState {
  const range = panel.range === "inherit" ? globalRange : panel.range, filter = useMemo(() => resolvePanelQueryFilter(panel, globalFilter), [panel, globalFilter]);
  const qk = `${workspaceId}|${panel.metric.trim()}|${filter.targetKind ?? ""}|${[...(filter.targetIds ?? [])].sort().join(",")}|${[...(filter.clusterIds ?? [])].sort().join(",")}|${labelsKey(filter.labels)}|${filter.impossible ? "1" : "0"}|${panel.plugin ?? ""}|${panel.agg}|${range}`;
  const prevKey = useRef(qk), [localTick, setLocalTick] = useState(0);
  const [st, setSt] = useState<{ result: QueryResult | null; loading: boolean; error: boolean }>({ result: null, loading: Boolean(enabled && workspaceId && panel.metric), error: false });
  const reload = useCallback(() => setLocalTick((v) => v + 1), []);

  useEffect(() => {
    const metric = panel.metric.trim();
    if (!enabled || !workspaceId || !metric) { setSt({ result: null, loading: false, error: false }); return; }
    const now = new Date(), from = new Date(now.getTime() - MONITORING_RANGE_MS[range]).toISOString(), to = now.toISOString();
    if (filter.impossible) { setSt({ result: { metric_name: metric, from, to, step_seconds: 60, aggregation: panel.agg, series: [] }, loading: false, error: false }); return; }
    const changed = prevKey.current !== qk; prevKey.current = qk;
    setSt((p) => (changed ? { result: null, loading: true, error: false } : { ...p, loading: p.loading || p.result === null, error: false }));
    const ctrl = new AbortController();
    void queryMonitoringRange(config, workspaceId, { metric, target_kind: filter.targetKind, target_ids: filter.targetIds, cluster_ids: filter.clusterIds, plugin: panel.plugin, labels: filter.labels, agg: panel.agg, from, to }, ctrl.signal).then(
      (result) => !ctrl.signal.aborted && setSt({ result, loading: false, error: false }),
      () => !ctrl.signal.aborted && setSt((p) => ({ ...p, loading: false, error: true })),
    );
    return () => ctrl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, config, qk, refreshTick, localTick]);

  useVisiblePolling(reload, Boolean(enabled && autoRefresh && panel.refreshSeconds && panel.refreshSeconds > 0), Math.max(5, panel.refreshSeconds ?? 0) * 1000);
  return { ...st, reload };
}

export function useMonitoringLabels(config: ClientConfig, workspaceId: string, enabled = true, refreshTick = 0, filter?: { metric?: string; targetKind?: string; targetId?: string }): MetricLabelFacet[] {
  const m = filter?.metric?.trim() ?? "", tk = filter?.targetKind?.trim() ?? "", tid = filter?.targetId?.trim() ?? "";
  return useScopedFetch<MetricLabelFacet[]>(`${config.baseUrl}|${workspaceId}|${m}|${tk}|${tid}`, Boolean(enabled && workspaceId), (sig) => listMonitoringLabels(config, workspaceId, m || tk || tid ? { metric: m || undefined, target_kind: tk || undefined, target_id: tid || undefined } : undefined, sig).then((x) => x ?? []), { resetOnDisable: true, refreshKey: String(refreshTick) }).data ?? [];
}
