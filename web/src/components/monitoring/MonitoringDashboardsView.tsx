import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Copy,
  GripVertical,
  LayoutDashboard,
  MoreHorizontal,
  Pencil,
  Plus,
  SlidersHorizontal,
  Star,
  Trash2,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { MonitoringFilterBar, PanelFilterPopover } from "@/components/monitoring/MonitoringFilterControls";
import { MonitoringPanelSheet, type PanelTargetCatalog } from "@/components/monitoring/MonitoringPanelSheet";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createMonitoringDashboard,
  deleteMonitoringDashboard,
  listMonitoringDashboards,
  updateMonitoringDashboard,
  type MonitoringDashboard,
} from "@/lib/monitoring";
import {
  MONITORING_DASHBOARD_TEMPLATES,
  MONITORING_PRESETS,
  createPanelId,
  fromApiMonitoringFilter,
  monitoringFiltersEqual,
  normalizeFilterIdList,
  panelToPayload,
  payloadToPanel,
  presetToPanelConfig,
  toApiMonitoringFilter,
  type MonitoringFilterState,
  type MonitoringPanelConfig,
  type MonitoringPanelFilterPatch,
  type MonitoringRangePreset,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

const COL_SPAN_CLASS: Record<number, string> = {
  2: "col-span-1 sm:col-span-3 desk:col-span-2",
  3: "col-span-1 sm:col-span-3 desk:col-span-3",
  4: "col-span-1 sm:col-span-3 desk:col-span-4",
  6: "col-span-1 sm:col-span-6 desk:col-span-6",
  8: "col-span-1 sm:col-span-6 desk:col-span-8",
  12: "col-span-1 sm:col-span-6 desk:col-span-12",
};

const ROW_SPAN_CLASS: Record<number, string> = {
  1: "row-span-1",
  2: "row-span-2",
  3: "row-span-3",
  4: "row-span-4",
};

function colClassOf(span: number): string {
  if (span <= 2) return COL_SPAN_CLASS[2]!;
  if (span <= 3) return COL_SPAN_CLASS[3]!;
  if (span <= 4) return COL_SPAN_CLASS[4]!;
  if (span <= 6) return COL_SPAN_CLASS[6]!;
  if (span <= 8) return COL_SPAN_CLASS[8]!;
  return COL_SPAN_CLASS[12]!;
}

function rowClassOf(span: number): string {
  return ROW_SPAN_CLASS[Math.max(1, Math.min(4, span))] ?? ROW_SPAN_CLASS[2]!;
}

/**
 * Grafana-style multi-dashboard workspace view on the Monitoring page.
 * Uses the exact same MonitoringPanelCard and MonitoringPanelSheet as Console widgets.
 */
export function MonitoringDashboardsView({
  range,
  refreshTick,
  canEdit,
  targets,
  targetNameMap,
  onSyncRange,
}: {
  range: MonitoringRangePreset;
  refreshTick: number;
  canEdit: boolean;
  targets: PanelTargetCatalog;
  targetNameMap: Map<string, string>;
  onSyncRange?: (next: MonitoringRangePreset) => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [dashboards, setDashboards] = useState<MonitoringDashboard[]>([]);
  const [selectedId, setSelectedId] = useState<string>("");
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [autoTick, setAutoTick] = useState(0);
  const [dragPanelId, setDragPanelId] = useState<string | null>(null);
  const [filterState, setFilterState] = useState<MonitoringFilterState>({});
  const filterPersistTimer = useRef<number | null>(null);
  const dashboardsRef = useRef<MonitoringDashboard[]>(dashboards);
  dashboardsRef.current = dashboards;
  const filterStateRef = useRef<MonitoringFilterState>(filterState);
  filterStateRef.current = filterState;
  const activeDashboardIdRef = useRef<string>("");
  const pendingFilterSaveRef = useRef<{ dashboardId: string; filters: MonitoringFilterState } | null>(null);
  const persistQueueRef = useRef<Promise<void>>(Promise.resolve());

  // Panel editor sheet state
  const [panelSheetOpen, setPanelSheetOpen] = useState(false);
  const [editingPanel, setEditingPanel] = useState<MonitoringPanelConfig | null>(null);

  // Dashboard create / settings / delete modals
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState("");
  const [newTemplateId, setNewTemplateId] = useState("host-overview");
  const [newIsDefault, setNewIsDefault] = useState(false);

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [editName, setEditName] = useState("");
  const [editRefresh, setEditRefresh] = useState("0");
  const [editDefault, setEditDefault] = useState(false);

  const [deletingDashboard, setDeletingDashboard] = useState<MonitoringDashboard | null>(null);
  const syncedInitialRangeRef = useRef(false);
  const onSyncRangeRef = useRef(onSyncRange);
  onSyncRangeRef.current = onSyncRange;

  const loadDashboards = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws) return;
      setLoading(true);
      setFailure(null);
      try {
        const list = await listMonitoringDashboards(config, ws, signal);
        if (signal?.aborted) return;
        const items = list ?? [];
        setDashboards(items);
        setSelectedId((prev) => {
          if (prev && items.some((d) => d.id === prev)) return prev;
          return items.find((d) => d.is_default)?.id ?? items[0]?.id ?? "";
        });
        if (!syncedInitialRangeRef.current && items.length > 0) {
          const initial = items.find((d) => d.is_default) ?? items[0];
          if (initial) {
            syncedInitialRangeRef.current = true;
            onSyncRangeRef.current?.(initial.time_range);
          }
        }
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadDashboards(controller.signal);
    return () => controller.abort();
  }, [loadDashboards]);

  const activeDashboard = useMemo(
    () => dashboards.find((d) => d.id === selectedId) ?? dashboards[0] ?? null,
    [dashboards, selectedId],
  );
  activeDashboardIdRef.current = activeDashboard?.id ?? "";

  const panels = useMemo(
    () => (activeDashboard?.panels ?? []).map(payloadToPanel),
    [activeDashboard],
  );

  const labelFacets = useMonitoringLabels(config, ws, Boolean(ws), refreshTick + autoTick);

  // Dashboard filters are stored per dashboard; keep local state in sync when switching.
  useEffect(() => {
    setFilterState(fromApiMonitoringFilter(activeDashboard?.filters));
  }, [activeDashboard?.id]);

  // Dashboard-level auto-refresh while visible.
  useEffect(() => {
    const secs = activeDashboard?.refresh_seconds ?? 0;
    if (!secs || secs <= 0) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") setAutoTick((v) => v + 1);
    }, Math.max(5, secs) * 1000);
    return () => window.clearInterval(timer);
  }, [activeDashboard?.refresh_seconds]);

  const persistDashboard = useCallback(
    (
      target: MonitoringDashboard,
      patch: Partial<{
        name: string;
        description: string;
        time_range: MonitoringRangePreset;
        refresh_seconds: number;
        is_default: boolean;
        filters: MonitoringFilterState;
        panels: MonitoringPanelConfig[];
      }>,
      options?: { silent?: boolean },
    ) => {
      if (!ws || !canEdit) return Promise.resolve();
      const run = persistQueueRef.current.then(async () => {
        const latest = dashboardsRef.current.find((d) => d.id === target.id) ?? target;
        const effectiveFilters =
          patch.filters !== undefined
            ? patch.filters
            : latest.id === activeDashboardIdRef.current
              ? filterStateRef.current
              : fromApiMonitoringFilter(latest.filters);
        // Cancel any pending debounced filter save superseded by this mutation.
        if (pendingFilterSaveRef.current?.dashboardId === latest.id) {
          if (filterPersistTimer.current !== null) {
            window.clearTimeout(filterPersistTimer.current);
            filterPersistTimer.current = null;
          }
          pendingFilterSaveRef.current = null;
        }
        setSaving(true);
        try {
          const updated = await updateMonitoringDashboard(config, ws, latest.id, {
            name: patch.name ?? latest.name,
            description: patch.description ?? latest.description,
            time_range: patch.time_range ?? latest.time_range,
            refresh_seconds: patch.refresh_seconds ?? latest.refresh_seconds,
            is_default: patch.is_default ?? latest.is_default,
            filters: toApiMonitoringFilter(effectiveFilters),
            panels: (patch.panels ?? latest.panels.map(payloadToPanel)).map(panelToPayload),
          });
          setDashboards((prev) =>
            prev.map((d) => {
              if (d.id === updated.id) return updated;
              if (updated.is_default && d.is_default) return { ...d, is_default: false };
              return d;
            }),
          );
          if (!options?.silent) toast({ message: t("monitoring.dashboards.saved") });
        } catch (err) {
          if (err instanceof ApiFailure) setFailure(err);
        } finally {
          setSaving(false);
        }
      });
      persistQueueRef.current = run.catch(() => {});
      return run;
    },
    [ws, canEdit, config, t, toast],
  );

  const flushPendingFilterSave = useCallback(() => {
    if (filterPersistTimer.current !== null) {
      window.clearTimeout(filterPersistTimer.current);
      filterPersistTimer.current = null;
    }
    const pending = pendingFilterSaveRef.current;
    pendingFilterSaveRef.current = null;
    if (!pending) return;
    const dashboard = dashboardsRef.current.find((d) => d.id === pending.dashboardId);
    if (!dashboard) return;
    void persistDashboard(dashboard, { filters: pending.filters }, { silent: true });
  }, [persistDashboard]);

  useEffect(() => () => flushPendingFilterSave(), [flushPendingFilterSave]);

  const handleCreateFromTemplate = async (templateId: string, customName?: string, makeDefault?: boolean) => {
    if (!ws || !canEdit) return;
    const tmpl =
      MONITORING_DASHBOARD_TEMPLATES.find((item) => item.id === templateId) ??
      MONITORING_DASHBOARD_TEMPLATES[0]!;
    const name = (customName ?? "").trim() || tmpl.title[locale] || tmpl.title.en;
    const builtPanels = tmpl.panels.map((p) => {
      const preset = MONITORING_PRESETS.find((pr) => pr.id === p.presetId);
      return panelToPayload({
        ...p,
        id: createPanelId("panel"),
        title: preset ? preset.title[locale] ?? preset.title.en : p.title,
      });
    });

    setSaving(true);
    try {
      const created = await createMonitoringDashboard(config, ws, {
        name,
        time_range: tmpl.timeRange,
        refresh_seconds: tmpl.refreshSeconds,
        is_default: makeDefault ?? dashboards.length === 0,
        panels: builtPanels,
      });
      setDashboards((prev) => [
        created,
        ...prev.map((d) => (created.is_default ? { ...d, is_default: false } : d)),
      ]);
      setSelectedId(created.id);
      onSyncRange?.(created.time_range);
      setCreateOpen(false);
      setNewName("");
      toast({ message: t("monitoring.dashboards.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handleDuplicateDashboard = async () => {
    if (!activeDashboard || !ws || !canEdit) return;
    setSaving(true);
    try {
      const created = await createMonitoringDashboard(config, ws, {
        name: `${activeDashboard.name} (${t("common.copy")})`,
        description: activeDashboard.description,
        time_range: activeDashboard.time_range,
        refresh_seconds: activeDashboard.refresh_seconds,
        is_default: false,
        filters: toApiMonitoringFilter(fromApiMonitoringFilter(activeDashboard.filters)),
        panels: activeDashboard.panels.map((p) => ({ ...p, id: createPanelId("panel") })),
      });
      setDashboards((prev) => [created, ...prev]);
      setSelectedId(created.id);
      toast({ message: t("monitoring.dashboards.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handleDeleteDashboard = async () => {
    if (!deletingDashboard || !ws || !canEdit) return;
    setSaving(true);
    try {
      await deleteMonitoringDashboard(config, ws, deletingDashboard.id);
      const remaining = dashboards.filter((d) => d.id !== deletingDashboard.id);
      setDashboards(remaining);
      if (selectedId === deletingDashboard.id) {
        setSelectedId(remaining.find((d) => d.is_default)?.id ?? remaining[0]?.id ?? "");
      }
      setDeletingDashboard(null);
      toast({ message: t("monitoring.dashboards.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handleFilterChange = (next: MonitoringFilterState) => {
    setFilterState(next);
    if (!activeDashboard || !canEdit) return;
    if (monitoringFiltersEqual(next, fromApiMonitoringFilter(activeDashboard.filters))) {
      if (filterPersistTimer.current !== null) {
        window.clearTimeout(filterPersistTimer.current);
        filterPersistTimer.current = null;
      }
      if (pendingFilterSaveRef.current?.dashboardId === activeDashboard.id) {
        pendingFilterSaveRef.current = null;
      }
      return;
    }
    pendingFilterSaveRef.current = { dashboardId: activeDashboard.id, filters: next };
    if (filterPersistTimer.current !== null) window.clearTimeout(filterPersistTimer.current);
    const dashboard = activeDashboard;
    filterPersistTimer.current = window.setTimeout(() => {
      filterPersistTimer.current = null;
      const pending = pendingFilterSaveRef.current;
      if (!pending || pending.dashboardId !== dashboard.id) return;
      pendingFilterSaveRef.current = null;
      void persistDashboard(dashboard, { filters: pending.filters }, { silent: true });
    }, 500);
  };

  const handlePanelFilterChange = async (panel: MonitoringPanelConfig, patch: MonitoringPanelFilterPatch) => {
    if (!activeDashboard) return;
    const targetIds = normalizeFilterIdList(patch.targetIds);
    const nextPanel: MonitoringPanelConfig = {
      ...panel,
      targetId: targetIds.length === 1 ? targetIds[0] : undefined,
      targetIds: targetIds.length > 0 ? targetIds : undefined,
      labels: patch.labels,
    };
    await persistDashboard(
      activeDashboard,
      {
        filters: filterState,
        panels: panels.map((p) => (p.id === panel.id ? nextPanel : p)),
      },
      { silent: true },
    );
  };

  const handleSavePanel = async (nextPanel: MonitoringPanelConfig) => {
    if (!activeDashboard) return;
    const exists = panels.some((p) => p.id === nextPanel.id);
    const nextPanels = exists
      ? panels.map((p) => (p.id === nextPanel.id ? nextPanel : p))
      : [...panels, nextPanel];
    await persistDashboard(activeDashboard, { panels: nextPanels });
  };

  const handleResizePanel = async (panelId: string, patch: { colSpan?: number; rowSpan?: number }) => {
    if (!activeDashboard) return;
    const nextPanels = panels.map((p) => (p.id === panelId ? { ...p, ...patch } : p));
    await persistDashboard(activeDashboard, { panels: nextPanels });
  };

  const handleMovePanel = async (panelId: string, delta: -1 | 1) => {
    if (!activeDashboard) return;
    const idx = panels.findIndex((p) => p.id === panelId);
    const target = idx + delta;
    if (idx === -1 || target < 0 || target >= panels.length) return;
    const next = [...panels];
    const [item] = next.splice(idx, 1);
    next.splice(target, 0, item!);
    await persistDashboard(activeDashboard, { panels: next });
  };

  const handleDropPanel = async (targetPanelId: string) => {
    if (!activeDashboard || !dragPanelId || dragPanelId === targetPanelId) {
      setDragPanelId(null);
      return;
    }
    const fromIdx = panels.findIndex((p) => p.id === dragPanelId);
    const toIdx = panels.findIndex((p) => p.id === targetPanelId);
    setDragPanelId(null);
    if (fromIdx === -1 || toIdx === -1) return;
    const next = [...panels];
    const [moved] = next.splice(fromIdx, 1);
    next.splice(toIdx, 0, moved!);
    await persistDashboard(activeDashboard, { panels: next });
  };

  const handleDuplicatePanel = async (panel: MonitoringPanelConfig) => {
    if (!activeDashboard) return;
    const copy: MonitoringPanelConfig = {
      ...panel,
      id: createPanelId("panel"),
      title: `${panel.title} · 2`,
    };
    await persistDashboard(activeDashboard, { panels: [...panels, copy] });
  };

  const handleRemovePanel = async (panelId: string) => {
    if (!activeDashboard) return;
    await persistDashboard(activeDashboard, { panels: panels.filter((p) => p.id !== panelId) });
  };

  const openDashboardSettings = () => {
    if (!activeDashboard) return;
    setEditName(activeDashboard.name);
    setEditRefresh(String(activeDashboard.refresh_seconds));
    setEditDefault(activeDashboard.is_default);
    setSettingsOpen(true);
  };

  if (loading && dashboards.length === 0) {
    return (
      <div className="grid min-h-[320px] place-items-center">
        <MosaicSpinner size={22} label={t("common.loading")} />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
      {failure ? <ErrorNotice failure={failure} onRetry={() => void loadDashboards()} /> : null}

      {dashboards.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-5 rounded-[18px] border border-dashed border-line-2 bg-surface p-8 text-center">
          <div className="grid size-11 place-items-center rounded-2xl bg-sage-100 text-brand-500">
            <LayoutDashboard className="h-5 w-5" aria-hidden="true" />
          </div>
          <div className="text-title font-semibold text-ink">{t("monitoring.dashboards.empty")}</div>
          {canEdit ? (
            <div className="flex flex-wrap items-center justify-center gap-2.5">
              {MONITORING_DASHBOARD_TEMPLATES.map((tmpl) => (
                <Button
                  key={tmpl.id}
                  variant={tmpl.id === "host-overview" ? "primary" : "outline"}
                  size="sm"
                  disabled={saving}
                  onClick={() => void handleCreateFromTemplate(tmpl.id)}
                >
                  <Plus className="ic" aria-hidden="true" />
                  {tmpl.title[locale] ?? tmpl.title.en}
                </Button>
              ))}
            </div>
          ) : null}
        </div>
      ) : (
        <>
          {/* Grafana-style Dashboard Toolbar */}
          <div className="flex flex-wrap items-center justify-between gap-2.5 rounded-[14px] border border-line bg-surface px-3.5 py-2.5">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2 sm:flex-initial">
              <Select
                value={activeDashboard?.id ?? ""}
                onValueChange={(nextId) => {
                  flushPendingFilterSave();
                  setSelectedId(nextId);
                  const found = dashboards.find((d) => d.id === nextId);
                  if (found) onSyncRange?.(found.time_range);
                }}
              >
                <SelectTrigger className="h-8 min-w-0 flex-1 font-medium sm:w-auto sm:flex-initial sm:min-w-[180px] sm:max-w-[280px]" aria-label={t("monitoring.dashboards.select")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {dashboards.map((d) => (
                      <SelectItem key={d.id} value={d.id}>
                        <span className="inline-flex items-center gap-1.5">
                          {d.is_default ? <Star className="h-3 w-3 fill-amber text-amber" aria-hidden="true" /> : null}
                          <span className="truncate">{d.name}</span>
                        </span>
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>

              {activeDashboard && canEdit ? (
                <Select
                  value={String(activeDashboard.refresh_seconds)}
                  onValueChange={(val) =>
                    void persistDashboard(activeDashboard, { refresh_seconds: Number(val) })
                  }
                >
                  <SelectTrigger className="h-8 w-[108px] text-tiny" aria-label={t("monitoring.panel.refresh")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="0">{t("monitoring.panel.refreshOff")}</SelectItem>
                      <SelectItem value="15">15s</SelectItem>
                      <SelectItem value="30">30s</SelectItem>
                      <SelectItem value="60">60s</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              ) : null}
            </div>

            {canEdit ? (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  size="sm"
                  variant="primary"
                  disabled={saving || !activeDashboard}
                  onClick={() => {
                    setEditingPanel(null);
                    setPanelSheetOpen(true);
                  }}
                >
                  <Plus className="ic" aria-hidden="true" />
                  {t("monitoring.panel.add")}
                </Button>

                <Button
                  size="sm"
                  variant="outline"
                  disabled={saving}
                  onClick={() => {
                    setNewName("");
                    setNewTemplateId("host-overview");
                    setNewIsDefault(false);
                    setCreateOpen(true);
                  }}
                >
                  <LayoutDashboard className="ic" aria-hidden="true" />
                  {t("monitoring.dashboards.new")}
                </Button>

                {activeDashboard ? (
                  <Menu
                    align="end"
                    trigger={() => (
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t("monitoring.dashboards.actions")}
                      >
                        <MoreHorizontal className="ic" aria-hidden="true" />
                      </Button>
                    )}
                  >
                    {({ close }) => (
                      <>
                        <MenuItem
                          icon={<SlidersHorizontal className="h-3.5 w-3.5" />}
                          onSelect={() => {
                            close();
                            openDashboardSettings();
                          }}
                        >
                          {t("monitoring.dashboards.settings")}
                        </MenuItem>
                        {!activeDashboard.is_default ? (
                          <MenuItem
                            icon={<Star className="h-3.5 w-3.5" />}
                            onSelect={() => {
                              close();
                              void persistDashboard(activeDashboard, { is_default: true });
                            }}
                          >
                            {t("monitoring.dashboards.setDefault")}
                          </MenuItem>
                        ) : null}
                        <MenuItem
                          icon={<Copy className="h-3.5 w-3.5" />}
                          onSelect={() => {
                            close();
                            void handleDuplicateDashboard();
                          }}
                        >
                          {t("monitoring.dashboards.duplicate")}
                        </MenuItem>
                        <MenuSeparator />
                        <MenuItem
                          icon={<Trash2 className="h-3.5 w-3.5 text-err" />}
                          onSelect={() => {
                            close();
                            setDeletingDashboard(activeDashboard);
                          }}
                        >
                          <span className="text-err">{t("common.delete")}</span>
                        </MenuItem>
                      </>
                    )}
                  </Menu>
                ) : null}
              </div>
            ) : null}
          </div>

          <MonitoringFilterBar
            targets={targets}
            value={filterState}
            onChange={handleFilterChange}
            labelFacets={labelFacets}
          />

          {/* 12-column Grafana-style Dashboard Grid */}
          {panels.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-4 rounded-[18px] border border-dashed border-line-2 bg-surface p-8 text-center">
              <div className="text-body text-ink-3">{t("monitoring.dashboards.noPanels")}</div>
              {canEdit ? (
                <div className="flex flex-wrap items-center justify-center gap-2">
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => {
                      setEditingPanel(null);
                      setPanelSheetOpen(true);
                    }}
                  >
                    <Plus className="ic" aria-hidden="true" />
                    {t("monitoring.panel.add")}
                  </Button>
                  {MONITORING_PRESETS.slice(0, 4).map((preset) => (
                    <Button
                      key={preset.id}
                      size="sm"
                      variant="outline"
                      onClick={() =>
                        void handleSavePanel(
                          presetToPanelConfig(preset, locale, { range: "inherit" }),
                        )
                      }
                    >
                      <Plus className="ic" aria-hidden="true" />
                      {preset.title[locale] ?? preset.title.en}
                    </Button>
                  ))}
                </div>
              ) : null}
            </div>
          ) : (
            <div className="grid auto-rows-[136px] grid-cols-1 gap-4 sm:grid-cols-6 desk:grid-cols-12">
              {panels.map((panel, index) => (
                <div
                  key={panel.id}
                  draggable={
                    canEdit &&
                    (typeof window === "undefined" ||
                      typeof window.matchMedia !== "function" ||
                      !window.matchMedia("(pointer: coarse)").matches)
                  }
                  onDragStart={() => setDragPanelId(panel.id)}
                  onDragOver={(e) => {
                    if (dragPanelId && dragPanelId !== panel.id) e.preventDefault();
                  }}
                  onDrop={() => void handleDropPanel(panel.id)}
                  onDragEnd={() => setDragPanelId(null)}
                  className={cn(
                    "group/panel min-h-0 min-w-0 transition-transform duration-150",
                    colClassOf(panel.colSpan),
                    rowClassOf(panel.rowSpan),
                    dragPanelId === panel.id && "opacity-60",
                  )}
                >
                  <MonitoringPanelCard
                    panel={panel}
                    variant="dashboard"
                    globalRange={range}
                    globalFilter={filterState}
                    refreshTick={refreshTick + autoTick}
                    targetNameMap={targetNameMap}
                    onConfigure={
                      canEdit
                        ? () => {
                            setEditingPanel(panel);
                            setPanelSheetOpen(true);
                          }
                        : undefined
                    }
                    headerActions={
                      canEdit ? (
                        <div className="flex items-center gap-0.5 opacity-0 transition-opacity duration-150 focus-within:opacity-100 group-hover/panel:opacity-100 [@media(hover:none)]:opacity-100">
                          <PanelFilterPopover
                            panel={panel}
                            targets={targets}
                            labelFacets={labelFacets}
                            onFilterChange={(patch) => void handlePanelFilterChange(panel, patch)}
                          />
                          <span
                            className="hidden cursor-grab rounded p-1 text-ink-4 hover:bg-surface-3 hover:text-ink desk:inline-flex"
                            title={t("monitoring.panel.drag")}
                          >
                            <GripVertical className="h-3.5 w-3.5" aria-hidden="true" />
                          </span>
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t("monitoring.panel.edit")}
                            onClick={() => {
                              setEditingPanel(panel);
                              setPanelSheetOpen(true);
                            }}
                          >
                            <Pencil className="h-3 w-3" aria-hidden="true" />
                          </Button>
                          <Menu
                            align="end"
                            trigger={() => (
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                aria-label={t("monitoring.dashboards.actions")}
                              >
                                <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
                              </Button>
                            )}
                          >
                            {({ close }) => (
                              <>
                                <MenuLabel>{t("monitoring.panel.width")}</MenuLabel>
                                <div className="flex flex-wrap gap-1 px-2 pb-1.5 pt-0.5">
                                  {[3, 4, 6, 8, 12].map((span) => (
                                    <button
                                      key={span}
                                      type="button"
                                      onClick={() => {
                                        close();
                                        void handleResizePanel(panel.id, { colSpan: span });
                                      }}
                                      className={cn(
                                        "rounded-md border px-1.5 py-0.5 font-mono text-[11px] transition-colors",
                                        panel.colSpan === span
                                          ? "border-brand bg-brand-solid text-on-brand"
                                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                                      )}
                                    >
                                      {span}/12
                                    </button>
                                  ))}
                                </div>
                                <MenuLabel>{t("monitoring.panel.height")}</MenuLabel>
                                <div className="flex gap-1 px-2 pb-1.5 pt-0.5">
                                  {[1, 2, 3].map((r) => (
                                    <button
                                      key={r}
                                      type="button"
                                      onClick={() => {
                                        close();
                                        void handleResizePanel(panel.id, { rowSpan: r });
                                      }}
                                      className={cn(
                                        "rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors",
                                        panel.rowSpan === r
                                          ? "border-brand bg-brand-solid text-on-brand"
                                          : "border-line bg-surface text-ink-2 hover:border-line-2",
                                      )}
                                    >
                                      {r}x
                                    </button>
                                  ))}
                                </div>
                                <MenuSeparator />
                                {index > 0 ? (
                                  <MenuItem
                                    icon={<ArrowLeft className="h-3.5 w-3.5" />}
                                    onSelect={() => {
                                      close();
                                      void handleMovePanel(panel.id, -1);
                                    }}
                                  >
                                    {t("console.zone.moveLeft")}
                                  </MenuItem>
                                ) : null}
                                {index < panels.length - 1 ? (
                                  <MenuItem
                                    icon={<ArrowRight className="h-3.5 w-3.5" />}
                                    onSelect={() => {
                                      close();
                                      void handleMovePanel(panel.id, 1);
                                    }}
                                  >
                                    {t("console.zone.moveRight")}
                                  </MenuItem>
                                ) : null}
                                <MenuItem
                                  icon={<Copy className="h-3.5 w-3.5" />}
                                  onSelect={() => {
                                    close();
                                    void handleDuplicatePanel(panel);
                                  }}
                                >
                                  {t("monitoring.panel.duplicate")}
                                </MenuItem>
                                <MenuSeparator />
                                <MenuItem
                                  icon={<Trash2 className="h-3.5 w-3.5 text-err" />}
                                  onSelect={() => {
                                    close();
                                    void handleRemovePanel(panel.id);
                                  }}
                                >
                                  <span className="text-err">{t("common.delete")}</span>
                                </MenuItem>
                              </>
                            )}
                          </Menu>
                        </div>
                      ) : undefined
                    }
                  />
                </div>
              ))}
            </div>
          )}
        </>
      )}

      {/* Shared Panel Configurator Sheet */}
      <MonitoringPanelSheet
        open={panelSheetOpen}
        mode="dashboard"
        initialPanel={editingPanel}
        globalRange={range}
        targets={targets}
        onClose={() => {
          setPanelSheetOpen(false);
          setEditingPanel(null);
        }}
        onSave={(nextPanel) => void handleSavePanel(nextPanel)}
      />

      {/* Create Dashboard Modal */}
      <Modal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        parent={t("monitoring.title")}
        title={t("monitoring.dashboards.new")}
        footer={
          <>
            <Button onClick={() => setCreateOpen(false)}>{t("common.cancel")}</Button>
            <Button
              variant="primary"
              disabled={saving}
              onClick={() => void handleCreateFromTemplate(newTemplateId, newName, newIsDefault)}
            >
              {t("common.create")}
            </Button>
          </>
        }
      >
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="dash-new-name">{t("monitoring.config.name")}</FieldLabel>
            <Input
              id="dash-new-name"
              value={newName}
              onChange={(e) => setNewName(e.target.value)}
              placeholder={
                MONITORING_DASHBOARD_TEMPLATES.find((tmpl) => tmpl.id === newTemplateId)?.title[locale] ?? ""
              }
            />
          </Field>
          <Field>
            <FieldLabel>{t("monitoring.dashboards.template")}</FieldLabel>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {MONITORING_DASHBOARD_TEMPLATES.map((tmpl) => (
                <button
                  key={tmpl.id}
                  type="button"
                  onClick={() => setNewTemplateId(tmpl.id)}
                  className={cn(
                    "flex items-center justify-between rounded-xl border px-3 py-2.5 text-left text-small font-medium transition-colors",
                    newTemplateId === tmpl.id
                      ? "border-brand bg-sage-100 text-brand-600"
                      : "border-line bg-surface-2 text-ink-2 hover:border-line-2",
                  )}
                >
                  <span>{tmpl.title[locale] ?? tmpl.title.en}</span>
                  <span className="font-mono text-micro text-ink-4">{tmpl.panels.length}</span>
                </button>
              ))}
            </div>
          </Field>
          <Field orientation="horizontal" className="items-center justify-between">
            <FieldLabel htmlFor="dash-new-default">{t("monitoring.dashboards.setDefault")}</FieldLabel>
            <Switch id="dash-new-default" checked={newIsDefault} onCheckedChange={setNewIsDefault} />
          </Field>
        </FieldGroup>
      </Modal>

      {/* Dashboard Settings Modal */}
      <Modal
        open={settingsOpen}
        onClose={() => setSettingsOpen(false)}
        parent={t("monitoring.title")}
        title={t("monitoring.dashboards.settings")}
        footer={
          <>
            <Button onClick={() => setSettingsOpen(false)}>{t("common.cancel")}</Button>
            <Button
              variant="primary"
              disabled={!editName.trim() || saving || !activeDashboard}
              onClick={() => {
                if (!activeDashboard) return;
                void persistDashboard(activeDashboard, {
                  name: editName.trim(),
                  refresh_seconds: Number(editRefresh) || 0,
                  is_default: editDefault,
                });
                setSettingsOpen(false);
              }}
            >
              {t("common.save")}
            </Button>
          </>
        }
      >
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="dash-edit-name">{t("monitoring.config.name")}</FieldLabel>
            <Input
              id="dash-edit-name"
              value={editName}
              onChange={(e) => setEditName(e.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel>{t("monitoring.panel.refresh")}</FieldLabel>
            <Select value={editRefresh} onValueChange={setEditRefresh}>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="0">{t("monitoring.panel.refreshOff")}</SelectItem>
                  <SelectItem value="15">15s</SelectItem>
                  <SelectItem value="30">30s</SelectItem>
                  <SelectItem value="60">60s</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          <Field orientation="horizontal" className="items-center justify-between">
            <FieldLabel htmlFor="dash-edit-default">{t("monitoring.dashboards.setDefault")}</FieldLabel>
            <Switch id="dash-edit-default" checked={editDefault} onCheckedChange={setEditDefault} />
          </Field>
        </FieldGroup>
      </Modal>

      {/* Delete Confirmation Modal */}
      <Modal
        open={deletingDashboard !== null}
        onClose={() => setDeletingDashboard(null)}
        parent={t("monitoring.title")}
        title={t("monitoring.dashboards.deleteConfirm", { name: deletingDashboard?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => setDeletingDashboard(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" disabled={saving} onClick={() => void handleDeleteDashboard()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="text-small text-ink-3">{deletingDashboard?.name ?? ""}</div>
      </Modal>
    </div>
  );
}
