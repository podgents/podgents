import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  listMonitoringLabels,
  queryMonitoringRange,
  type MetricLabelFacet,
  type QueryResult,
} from "@/lib/monitoring";
import {
  MONITORING_RANGE_MS,
  resolvePanelQueryFilter,
  type MonitoringFilterState,
  type MonitoringPanelConfig,
  type MonitoringRangePreset,
} from "@/lib/monitoringPanels";

export interface PanelQueryState {
  result: QueryResult | null;
  loading: boolean;
  error: boolean;
  reload: () => void;
}

function stableLabelsKey(labels?: Record<string, string[]>): string {
  if (!labels) return "";
  return Object.keys(labels)
    .sort()
    .map((k) => `${k}=${[...(labels[k] ?? [])].sort().join(",")}`)
    .join(";");
}

/**
 * Shared live metric query hook used by both Console monitoring cards
 * and Monitoring page dashboard panels.
 */
export function useMonitoringPanelQuery(
  config: ClientConfig,
  workspaceId: string,
  panel: MonitoringPanelConfig,
  globalRange: MonitoringRangePreset = "1h",
  refreshTick = 0,
  enabled = true,
  autoRefresh = true,
  globalFilter?: MonitoringFilterState | null,
): PanelQueryState {
  const effectiveRange: MonitoringRangePreset =
    panel.range === "inherit" ? globalRange : panel.range;

  const resolvedFilter = useMemo(
    () => resolvePanelQueryFilter(panel, globalFilter),
    [panel, globalFilter],
  );

  const targetIdsKey = useMemo(
    () => [...(resolvedFilter.targetIds ?? [])].sort().join(","),
    [resolvedFilter.targetIds],
  );
  const clusterIdsKey = useMemo(
    () => [...(resolvedFilter.clusterIds ?? [])].sort().join(","),
    [resolvedFilter.clusterIds],
  );
  const labelsKey = useMemo(
    () => stableLabelsKey(resolvedFilter.labels),
    [resolvedFilter.labels],
  );

  const queryKey = `${workspaceId}|${panel.metric.trim()}|${resolvedFilter.targetKind ?? ""}|${targetIdsKey}|${clusterIdsKey}|${labelsKey}|${resolvedFilter.impossible ? "1" : "0"}|${panel.plugin ?? ""}|${panel.agg}|${effectiveRange}`;
  const prevKeyRef = useRef(queryKey);

  const [result, setResult] = useState<QueryResult | null>(null);
  const [loading, setLoading] = useState(Boolean(enabled && workspaceId && panel.metric));
  const [error, setError] = useState(false);
  const [localTick, setLocalTick] = useState(0);

  const reload = useCallback(() => setLocalTick((v) => v + 1), []);

  useEffect(() => {
    if (!enabled || !workspaceId || !panel.metric.trim()) {
      setResult(null);
      setLoading(false);
      return;
    }

    if (resolvedFilter.impossible) {
      const now = new Date();
      setResult({
        metric_name: panel.metric.trim(),
        from: new Date(now.getTime() - MONITORING_RANGE_MS[effectiveRange]).toISOString(),
        to: now.toISOString(),
        step_seconds: 60,
        aggregation: panel.agg,
        series: [],
      });
      setLoading(false);
      setError(false);
      return;
    }

    const keyChanged = prevKeyRef.current !== queryKey;
    prevKeyRef.current = queryKey;
    if (keyChanged) {
      setResult(null);
      setLoading(true);
    } else {
      setLoading((prev) => prev || result === null);
    }

    const controller = new AbortController();
    setError(false);

    const now = new Date();
    const from = new Date(now.getTime() - MONITORING_RANGE_MS[effectiveRange]).toISOString();
    const to = now.toISOString();

    void queryMonitoringRange(
      config,
      workspaceId,
      {
        metric: panel.metric.trim(),
        target_kind: resolvedFilter.targetKind,
        target_ids: resolvedFilter.targetIds,
        cluster_ids: resolvedFilter.clusterIds,
        plugin: panel.plugin,
        labels: resolvedFilter.labels,
        agg: panel.agg,
        from,
        to,
      },
      controller.signal,
    )
      .then((res) => {
        if (!controller.signal.aborted) {
          setResult(res);
          setError(false);
        }
      })
      .catch(() => {
        if (!controller.signal.aborted) {
          setError(true);
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });

    return () => controller.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, config, queryKey, refreshTick, localTick]);

  // Per-panel auto-refresh while the document is visible (disabled when dashboard owns refresh).
  useEffect(() => {
    if (!enabled || !autoRefresh || !panel.refreshSeconds || panel.refreshSeconds <= 0) return;
    const ms = Math.max(5, panel.refreshSeconds) * 1000;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") reload();
    }, ms);
    return () => window.clearInterval(timer);
  }, [enabled, autoRefresh, panel.refreshSeconds, reload]);

  return { result, loading, error, reload };
}

/** Fetches observed metric label facets for Grafana-style filter dropdowns. */
export function useMonitoringLabels(
  config: ClientConfig,
  workspaceId: string,
  enabled = true,
  refreshTick = 0,
  filter?: { metric?: string; targetKind?: string; targetId?: string },
): MetricLabelFacet[] {
  const [facets, setFacets] = useState<MetricLabelFacet[]>([]);
  const metric = filter?.metric?.trim() ?? "";
  const targetKind = filter?.targetKind?.trim() ?? "";
  const targetId = filter?.targetId?.trim() ?? "";

  useEffect(() => {
    if (!enabled || !workspaceId) {
      setFacets([]);
      return;
    }
    const controller = new AbortController();
    void listMonitoringLabels(
      config,
      workspaceId,
      metric || targetKind || targetId
        ? {
            metric: metric || undefined,
            target_kind: targetKind || undefined,
            target_id: targetId || undefined,
          }
        : undefined,
      controller.signal,
    )
      .then((items) => {
        if (!controller.signal.aborted) setFacets(items ?? []);
      })
      .catch(() => {
        /* Label suggestions are non-blocking enhancements. */
      });
    return () => controller.abort();
  }, [config, workspaceId, enabled, refreshTick, metric, targetKind, targetId]);

  return facets;
}
