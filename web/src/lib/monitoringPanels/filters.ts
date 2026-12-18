import type { MonitoringFilter } from "@/lib/monitoring";
import type { MonitoringFilterState, MonitoringPanelConfig, ResolvedPanelQueryFilter } from "./types";

/** Filter normalization, comparison, and panel/dashboard filter intersection helpers. */

export function normalizeFilterIdList(raw: unknown): string[] {
  if (!Array.isArray(raw)) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const item of raw) {
    if (typeof item !== "string") continue;
    const trimmed = item.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

export function normalizeFilterLabels(raw: unknown): Record<string, string[]> | undefined {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out: Record<string, string[]> = {};
  for (const [rawKey, rawVals] of Object.entries(raw as Record<string, unknown>)) {
    const key = rawKey.trim();
    if (!key) continue;
    const vals = normalizeFilterIdList(rawVals);
    if (vals.length > 0) out[key] = vals;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

export function normalizeMonitoringFilterState(raw: unknown): MonitoringFilterState {
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return {};
  const obj = raw as Record<string, unknown>;
  const clusterIds = normalizeFilterIdList(obj.clusterIds ?? obj.cluster_ids);
  const environmentIds = normalizeFilterIdList(obj.environmentIds ?? obj.environment_ids);
  const machineIds = normalizeFilterIdList(obj.machineIds ?? obj.machine_ids);
  const appIds = normalizeFilterIdList(obj.appIds ?? obj.app_ids);
  const labels = normalizeFilterLabels(obj.labels);
  return {
    clusterIds: clusterIds.length > 0 ? clusterIds : undefined,
    environmentIds: environmentIds.length > 0 ? environmentIds : undefined,
    machineIds: machineIds.length > 0 ? machineIds : undefined,
    appIds: appIds.length > 0 ? appIds : undefined,
    labels,
  };
}

export function fromApiMonitoringFilter(raw?: MonitoringFilter | null): MonitoringFilterState {
  return normalizeMonitoringFilterState(raw);
}

export function toApiMonitoringFilter(state?: MonitoringFilterState | null): MonitoringFilter {
  const norm = normalizeMonitoringFilterState(state);
  return {
    cluster_ids: norm.clusterIds,
    environment_ids: norm.environmentIds,
    machine_ids: norm.machineIds,
    app_ids: norm.appIds,
    labels: norm.labels,
  };
}

export function countMonitoringFilters(state?: MonitoringFilterState | null): number {
  if (!state) return 0;
  let count =
    (state.clusterIds?.length ?? 0) +
    (state.environmentIds?.length ?? 0) +
    (state.machineIds?.length ?? 0) +
    (state.appIds?.length ?? 0);
  if (state.labels) {
    for (const vals of Object.values(state.labels)) count += vals.length;
  }
  return count;
}

export function isMonitoringFilterEmpty(state?: MonitoringFilterState | null): boolean {
  return countMonitoringFilters(state) === 0;
}

export function monitoringFiltersEqual(a?: MonitoringFilterState | null, b?: MonitoringFilterState | null): boolean {
  const normA = normalizeMonitoringFilterState(a);
  const normB = normalizeMonitoringFilterState(b);
  const sortList = (items?: string[]) => [...(items ?? [])].sort().join("\0");
  if (sortList(normA.clusterIds) !== sortList(normB.clusterIds)) return false;
  if (sortList(normA.environmentIds) !== sortList(normB.environmentIds)) return false;
  if (sortList(normA.machineIds) !== sortList(normB.machineIds)) return false;
  if (sortList(normA.appIds) !== sortList(normB.appIds)) return false;
  const keysA = Object.keys(normA.labels ?? {}).sort();
  const keysB = Object.keys(normB.labels ?? {}).sort();
  if (keysA.join("\0") !== keysB.join("\0")) return false;
  for (const key of keysA) {
    if (sortList(normA.labels?.[key]) !== sortList(normB.labels?.[key])) return false;
  }
  return true;
}

function intersectLists(left: string[], right: string[]): string[] {
  const rightSet = new Set(right);
  return left.filter((item) => rightSet.has(item));
}

/** Merges a panel's target and label filters with an optional dashboard or zone filter. */
export function resolvePanelQueryFilter(
  panel: Pick<MonitoringPanelConfig, "targetKind" | "targetId" | "targetIds" | "labels">,
  globalFilter?: MonitoringFilterState | null,
): ResolvedPanelQueryFilter {
  const panelTargets = normalizeFilterIdList([
    ...(panel.targetId ? [panel.targetId] : []),
    ...(panel.targetIds ?? []),
  ]);
  const globalClusterIds = normalizeFilterIdList(globalFilter?.clusterIds);
  const globalEnvironmentIds = normalizeFilterIdList(globalFilter?.environmentIds);

  let globalTargets: string[] = [];
  if (globalFilter) {
    if (panel.targetKind === "machine") {
      globalTargets = normalizeFilterIdList(globalFilter.machineIds);
    } else if (panel.targetKind === "cluster") {
      globalTargets = globalClusterIds;
    } else if (panel.targetKind === "environment") {
      globalTargets = globalEnvironmentIds;
    } else if (panel.targetKind === "app" || panel.targetKind === "container") {
      globalTargets = normalizeFilterIdList(globalFilter.appIds);
    } else if (panel.targetKind === "system") {
      globalTargets = [];
    } else {
      globalTargets = normalizeFilterIdList([
        ...(globalFilter.machineIds ?? []),
        ...(globalFilter.appIds ?? []),
      ]);
    }
  }

  let effectiveTargets: string[] | undefined;
  if (panelTargets.length > 0 && globalTargets.length > 0) {
    const overlap = intersectLists(panelTargets, globalTargets);
    if (overlap.length === 0) return { impossible: true };
    effectiveTargets = overlap;
  } else if (panelTargets.length > 0) {
    effectiveTargets = panelTargets;
  } else if (globalTargets.length > 0) {
    effectiveTargets = globalTargets;
  }

  const mergedLabels: Record<string, string[]> = {};
  const addLabelConstraint = (key: string, values: string[]): boolean => {
    const cleaned = normalizeFilterIdList(values);
    if (cleaned.length === 0) return true;
    const existing = mergedLabels[key];
    if (existing && existing.length > 0) {
      const overlap = intersectLists(existing, cleaned);
      if (overlap.length === 0) return false;
      mergedLabels[key] = overlap;
    } else {
      mergedLabels[key] = cleaned;
    }
    return true;
  };

  if (panel.labels) {
    for (const [k, vals] of Object.entries(panel.labels)) {
      if (!addLabelConstraint(k, vals)) return { impossible: true };
    }
  }
  if (globalFilter?.labels) {
    for (const [k, vals] of Object.entries(globalFilter.labels)) {
      if (!addLabelConstraint(k, vals)) return { impossible: true };
    }
  }
  if ((panel.targetKind === "app" || panel.targetKind === "container") && globalClusterIds.length > 0) {
    if (!addLabelConstraint("cluster_id", globalClusterIds)) return { impossible: true };
  }
  if ((panel.targetKind === "app" || panel.targetKind === "container") && globalEnvironmentIds.length > 0) {
    if (!addLabelConstraint("environment_id", globalEnvironmentIds)) return { impossible: true };
  }

  const clusterIds =
    globalClusterIds.length > 0 && panel.targetKind !== "cluster" && panel.targetKind !== "system"
      ? globalClusterIds
      : undefined;

  return {
    targetKind: panel.targetKind === "all" ? undefined : panel.targetKind,
    targetIds: effectiveTargets,
    clusterIds,
    labels: Object.keys(mergedLabels).length > 0 ? mergedLabels : undefined,
    impossible: false,
  };
}

export function getPanelTargetIds(panel: Pick<MonitoringPanelConfig, "targetId" | "targetIds">): string[] {
  return normalizeFilterIdList([...(panel.targetId ? [panel.targetId] : []), ...(panel.targetIds ?? [])]);
}

export function countPanelFilters(panel: Pick<MonitoringPanelConfig, "targetId" | "targetIds" | "labels">): number {
  let count = getPanelTargetIds(panel).length;
  if (panel.labels) {
    for (const vals of Object.values(panel.labels)) count += vals.length;
  }
  return count;
}
