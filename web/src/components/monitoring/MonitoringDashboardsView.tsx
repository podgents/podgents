import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { ArrowLeft, ArrowRight, Copy, GripVertical, LayoutDashboard, MoreHorizontal, Pencil, Plus, SlidersHorizontal, Star, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MonitoringFilterBar, PanelFilterPopover } from "@/components/monitoring/MonitoringFilterControls";
import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { MonitoringPanelSheet, type PanelTargetCatalog } from "@/components/monitoring/MonitoringPanelSheet";
import { DeleteConfirmModal, PillButtons, refreshSelectOptions, SelectField, SimpleSelect, useAbortableData } from "@/components/monitoring/monitoringShared";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Modal } from "@/components/ui/modal";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { createMonitoringDashboard, deleteMonitoringDashboard, listMonitoringDashboards, updateMonitoringDashboard, type MonitoringDashboard } from "@/lib/monitoring";
import {
  MONITORING_DASHBOARD_TEMPLATES, MONITORING_PRESETS, createPanelId, fromApiMonitoringFilter, monitoringFiltersEqual,
  normalizeFilterIdList, panelToPayload, payloadToPanel, presetToPanelConfig, toApiMonitoringFilter,
  type MonitoringFilterState, type MonitoringPanelConfig, type MonitoringPanelFilterPatch, type MonitoringRangePreset,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

const COL_CLASS: Record<number, string> = {
  2: "col-span-1 sm:col-span-3 desk:col-span-2", 3: "col-span-1 sm:col-span-3 desk:col-span-3", 4: "col-span-1 sm:col-span-3 desk:col-span-4",
  6: "col-span-1 sm:col-span-6 desk:col-span-6", 8: "col-span-1 sm:col-span-6 desk:col-span-8", 12: "col-span-1 sm:col-span-6 desk:col-span-12",
};
const ROW_CLASS = ["", "row-span-1", "row-span-2", "row-span-3", "row-span-4"];
const colClassOf = (s: number) => COL_CLASS[s <= 2 ? 2 : s <= 3 ? 3 : s <= 4 ? 4 : s <= 6 ? 6 : s <= 8 ? 8 : 12]!;
type DashboardPatch = Partial<{ name: string; description: string; time_range: MonitoringRangePreset; refresh_seconds: number; is_default: boolean; filters: MonitoringFilterState; panels: MonitoringPanelConfig[] }>;
type ModalForm = { mode: "create" | "settings"; name: string; templateId: string; refresh: string; isDefault: boolean } | null;

const DashedEmpty = ({ children }: { children: ReactNode }) => (
  <div className="flex flex-col items-center justify-center gap-4 rounded-[18px] border border-dashed border-line-2 bg-surface p-8 text-center">{children}</div>
);

/** Multi-dashboard workspace view sharing MonitoringPanelCard and MonitoringPanelSheet with Console. */
export function MonitoringDashboardsView({ range, refreshTick, canEdit, targets, targetNameMap, onSyncRange }: {
  range: MonitoringRangePreset; refreshTick: number; canEdit: boolean; targets: PanelTargetCatalog;
  targetNameMap: Map<string, string>; onSyncRange?: (next: MonitoringRangePreset) => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [selectedId, setSelectedId] = useState("");
  const [saving, setSaving] = useState(false);
  const [autoTick, setAutoTick] = useState(0);
  const [dragPanelId, setDragPanelId] = useState<string | null>(null);
  const [filterState, setFilterState] = useState<MonitoringFilterState>({});
  const [panelSheet, setPanelSheet] = useState<{ open: boolean; editing: MonitoringPanelConfig | null }>({ open: false, editing: null });
  const [modalForm, setModalForm] = useState<ModalForm>(null);
  const [deleting, setDeleting] = useState<MonitoringDashboard | null>(null);

  const refs = useRef({
    timer: null as number | null, pending: null as { id: string; filters: MonitoringFilterState } | null,
    queue: Promise.resolve(), synced: false, dashboards: [] as MonitoringDashboard[], filters: {} as MonitoringFilterState, activeId: "",
  });

  const { data: dashboards, setData: setDashboards, loading, failure, setFailure, retry } = useAbortableData<MonitoringDashboard[]>([], async (signal) => {
    const items = (await listMonitoringDashboards(config, ws, signal)) ?? [];
    const initial = items.find((d) => d.is_default) ?? items[0];
    setSelectedId((prev) => (prev && items.some((d) => d.id === prev) ? prev : (initial?.id ?? "")));
    if (!refs.current.synced && initial) { refs.current.synced = true; onSyncRange?.(initial.time_range); }
    return items;
  }, Boolean(ws), ws);

  const active = useMemo(() => dashboards.find((d) => d.id === selectedId) ?? dashboards[0] ?? null, [dashboards, selectedId]);
  Object.assign(refs.current, { dashboards, filters: filterState, activeId: active?.id ?? "" });

  const panels = useMemo(() => (active?.panels ?? []).map(payloadToPanel), [active]);
  const labelFacets = useMonitoringLabels(config, ws, Boolean(ws), refreshTick + autoTick);
  const refreshOptions = useMemo(() => refreshSelectOptions(t), [t]);
  const canDrag = canEdit && (typeof window === "undefined" || typeof window.matchMedia !== "function" || !window.matchMedia("(pointer: coarse)").matches);

  useEffect(() => { setFilterState(fromApiMonitoringFilter(active?.filters)); }, [active?.id]);
  useEffect(() => {
    const secs = active?.refresh_seconds ?? 0;
    if (secs <= 0) return;
    const id = window.setInterval(() => { if (document.visibilityState === "visible") setAutoTick((v) => v + 1); }, Math.max(5, secs) * 1000);
    return () => window.clearInterval(id);
  }, [active?.refresh_seconds]);

  const withSaving = useCallback(async (fn: () => Promise<void>) => {
    setSaving(true);
    try { await fn(); } catch (err) { if (err instanceof ApiFailure) setFailure(err); } finally { setSaving(false); }
  }, [setFailure]);

  const cancelPending = (onlyId?: string) => {
    if (onlyId && refs.current.pending?.id !== onlyId) return;
    if (refs.current.timer !== null) { window.clearTimeout(refs.current.timer); refs.current.timer = null; }
    refs.current.pending = null;
  };

  const persistDashboard = useCallback((target: MonitoringDashboard, patch: DashboardPatch, silent = false) => {
    if (!ws || !canEdit) return Promise.resolve();
    const run = refs.current.queue.then(() => withSaving(async () => {
      const cur = refs.current.dashboards.find((d) => d.id === target.id) ?? target;
      const effFilters = patch.filters ?? (cur.id === refs.current.activeId ? refs.current.filters : fromApiMonitoringFilter(cur.filters));
      cancelPending(cur.id);
      const updated = await updateMonitoringDashboard(config, ws, cur.id, {
        name: patch.name ?? cur.name, description: patch.description ?? cur.description, time_range: patch.time_range ?? cur.time_range,
        refresh_seconds: patch.refresh_seconds ?? cur.refresh_seconds, is_default: patch.is_default ?? cur.is_default,
        filters: toApiMonitoringFilter(effFilters), panels: (patch.panels ?? cur.panels.map(payloadToPanel)).map(panelToPayload),
      });
      setDashboards((prev) => prev.map((d) => (d.id === updated.id ? updated : updated.is_default && d.is_default ? { ...d, is_default: false } : d)));
      if (!silent) toast({ message: t("monitoring.dashboards.saved") });
    }));
    refs.current.queue = run.catch(() => {});
    return run;
  }, [ws, canEdit, config, t, toast, withSaving, setDashboards]);

  const flushPending = useCallback(() => {
    const p = refs.current.pending;
    cancelPending();
    const d = p ? refs.current.dashboards.find((x) => x.id === p.id) : null;
    if (p && d) void persistDashboard(d, { filters: p.filters }, true);
  }, [persistDashboard]);
  useEffect(() => () => flushPending(), [flushPending]);

  const createDashboard = (payload: Parameters<typeof createMonitoringDashboard>[2], syncRange = false) =>
    ws && canEdit && withSaving(async () => {
      const created = await createMonitoringDashboard(config, ws, payload);
      setDashboards((prev) => [created, ...prev.map((d) => (created.is_default ? { ...d, is_default: false } : d))]);
      setSelectedId(created.id);
      if (syncRange) onSyncRange?.(created.time_range);
      setModalForm(null);
      toast({ message: t("monitoring.dashboards.saved") });
    });

  const createFromTemplate = (templateId: string, customName?: string, makeDefault?: boolean) => {
    const tmpl = MONITORING_DASHBOARD_TEMPLATES.find((i) => i.id === templateId) ?? MONITORING_DASHBOARD_TEMPLATES[0]!;
    return createDashboard({
      name: (customName ?? "").trim() || tmpl.title[locale] || tmpl.title.en, time_range: tmpl.timeRange, refresh_seconds: tmpl.refreshSeconds, is_default: makeDefault ?? dashboards.length === 0,
      panels: tmpl.panels.map((p) => { const pr = MONITORING_PRESETS.find((x) => x.id === p.presetId); return panelToPayload({ ...p, id: createPanelId("panel"), title: pr ? (pr.title[locale] ?? pr.title.en) : p.title }); }),
    }, true);
  };

  const handleFilterChange = (next: MonitoringFilterState) => {
    setFilterState(next);
    if (!active || !canEdit) return;
    if (monitoringFiltersEqual(next, fromApiMonitoringFilter(active.filters))) return cancelPending(active.id);
    const target = active;
    cancelPending();
    refs.current.pending = { id: target.id, filters: next };
    refs.current.timer = window.setTimeout(() => { refs.current.timer = null; if (refs.current.pending?.id === target.id) { const f = refs.current.pending.filters; refs.current.pending = null; void persistDashboard(target, { filters: f }, true); } }, 500);
  };

  const updatePanels = (fn: (cur: MonitoringPanelConfig[]) => MonitoringPanelConfig[], silent = false, withFilters = false) =>
    active ? persistDashboard(active, { ...(withFilters ? { filters: filterState } : {}), panels: fn(panels) }, silent) : Promise.resolve();
  const patchPanel = (id: string, patch: Partial<MonitoringPanelConfig>, silent = false, withFilters = false) =>
    updatePanels((cur) => cur.map((p) => (p.id === id ? { ...p, ...patch } : p)), silent, withFilters);
  const reorderPanels = (from: number, to: number) => {
    if (from < 0 || to < 0 || to >= panels.length || from === to) return;
    const next = [...panels]; next.splice(to, 0, next.splice(from, 1)[0]!); void updatePanels(() => next);
  };

  if (loading && dashboards.length === 0) return <div className="grid min-h-[320px] place-items-center"><MosaicSpinner size={22} label={t("common.loading")} /></div>;

  const isCreate = modalForm?.mode === "create";
  const prefix = isCreate ? "dash-new" : "dash-edit";

  return (
    <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
      {failure ? <ErrorNotice failure={failure} onRetry={retry} /> : null}
      {dashboards.length === 0 ? (
        <DashedEmpty>
          <div className="grid size-11 place-items-center rounded-2xl bg-sage-100 text-brand-500"><LayoutDashboard className="h-5 w-5" aria-hidden="true" /></div>
          <div className="text-title font-semibold text-ink">{t("monitoring.dashboards.empty")}</div>
          {canEdit ? <div className="flex flex-wrap items-center justify-center gap-2.5">{MONITORING_DASHBOARD_TEMPLATES.map((tmpl) => <Button key={tmpl.id} variant={tmpl.id === "host-overview" ? "primary" : "outline"} size="sm" disabled={saving} onClick={() => void createFromTemplate(tmpl.id)}><Plus className="ic" aria-hidden="true" />{tmpl.title[locale] ?? tmpl.title.en}</Button>)}</div> : null}
        </DashedEmpty>
      ) : (
        <>
          <div className="flex flex-wrap items-center justify-between gap-2.5 rounded-[14px] border border-line bg-surface px-3.5 py-2.5">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-2 sm:flex-initial">
              <SimpleSelect value={active?.id ?? ""} ariaLabel={t("monitoring.dashboards.select")} className="h-8 min-w-0 flex-1 font-medium sm:w-auto sm:flex-initial sm:min-w-[180px] sm:max-w-[280px]" options={dashboards.map((d) => ({ value: d.id, label: <span className="inline-flex items-center gap-1.5">{d.is_default ? <Star className="h-3 w-3 fill-amber text-amber" aria-hidden="true" /> : null}<span className="truncate">{d.name}</span></span> }))} onValueChange={(id) => { flushPending(); setSelectedId(id); const f = dashboards.find((d) => d.id === id); if (f) onSyncRange?.(f.time_range); }} />
              {active && canEdit ? <SimpleSelect value={String(active.refresh_seconds)} ariaLabel={t("monitoring.panel.refresh")} className="h-8 w-[108px] text-tiny" options={refreshOptions} onValueChange={(v) => void persistDashboard(active, { refresh_seconds: Number(v) })} /> : null}
            </div>
            {canEdit ? (
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" variant="primary" disabled={saving || !active} onClick={() => setPanelSheet({ open: true, editing: null })}><Plus className="ic" aria-hidden="true" />{t("monitoring.panel.add")}</Button>
                <Button size="sm" variant="outline" disabled={saving} onClick={() => setModalForm({ mode: "create", name: "", templateId: "host-overview", refresh: "0", isDefault: false })}><LayoutDashboard className="ic" aria-hidden="true" />{t("monitoring.dashboards.new")}</Button>
                {active ? (
                  <Menu align="end" trigger={() => <Button size="icon-sm" variant="ghost" aria-label={t("monitoring.dashboards.actions")}><MoreHorizontal className="ic" aria-hidden="true" /></Button>}>
                    {({ close }) => <>
                      <MenuItem icon={<SlidersHorizontal className="h-3.5 w-3.5" />} onSelect={() => { close(); setModalForm({ mode: "settings", name: active.name, templateId: "host-overview", refresh: String(active.refresh_seconds), isDefault: active.is_default }); }}>{t("monitoring.dashboards.settings")}</MenuItem>
                      {!active.is_default ? <MenuItem icon={<Star className="h-3.5 w-3.5" />} onSelect={() => { close(); void persistDashboard(active, { is_default: true }); }}>{t("monitoring.dashboards.setDefault")}</MenuItem> : null}
                      <MenuItem icon={<Copy className="h-3.5 w-3.5" />} onSelect={() => { close(); void createDashboard({ name: `${active.name} (${t("common.copy")})`, description: active.description, time_range: active.time_range, refresh_seconds: active.refresh_seconds, is_default: false, filters: toApiMonitoringFilter(fromApiMonitoringFilter(active.filters)), panels: active.panels.map((p) => ({ ...p, id: createPanelId("panel") })) }); }}>{t("monitoring.dashboards.duplicate")}</MenuItem>
                      <MenuSeparator />
                      <MenuItem icon={<Trash2 className="h-3.5 w-3.5 text-err" />} onSelect={() => { close(); setDeleting(active); }}><span className="text-err">{t("common.delete")}</span></MenuItem>
                    </>}
                  </Menu>
                ) : null}
              </div>
            ) : null}
          </div>

          <MonitoringFilterBar targets={targets} value={filterState} onChange={handleFilterChange} labelFacets={labelFacets} />

          {panels.length === 0 ? (
            <DashedEmpty>
              <div className="text-body text-ink-3">{t("monitoring.dashboards.noPanels")}</div>
              {canEdit ? <div className="flex flex-wrap items-center justify-center gap-2"><Button size="sm" variant="primary" onClick={() => setPanelSheet({ open: true, editing: null })}><Plus className="ic" aria-hidden="true" />{t("monitoring.panel.add")}</Button>{MONITORING_PRESETS.slice(0, 4).map((pr) => <Button key={pr.id} size="sm" variant="outline" onClick={() => void updatePanels((cur) => [...cur, presetToPanelConfig(pr, locale, { range: "inherit" })])}><Plus className="ic" aria-hidden="true" />{pr.title[locale] ?? pr.title.en}</Button>)}</div> : null}
            </DashedEmpty>
          ) : (
            <div className="grid auto-rows-[136px] grid-cols-1 gap-4 sm:grid-cols-6 desk:grid-cols-12">
              {panels.map((panel, index) => (
                <div
                  key={panel.id} draggable={canDrag} onDragStart={() => setDragPanelId(panel.id)} onDragEnd={() => setDragPanelId(null)}
                  onDragOver={(e) => { if (dragPanelId && dragPanelId !== panel.id) e.preventDefault(); }}
                  onDrop={() => { const from = dragPanelId ? panels.findIndex((p) => p.id === dragPanelId) : -1; setDragPanelId(null); reorderPanels(from, index); }}
                  className={cn("group/panel min-h-0 min-w-0 transition-transform duration-150", colClassOf(panel.colSpan), ROW_CLASS[Math.max(1, Math.min(4, panel.rowSpan))] ?? "row-span-2", dragPanelId === panel.id && "opacity-60")}
                >
                  <MonitoringPanelCard
                    panel={panel} variant="dashboard" globalRange={range} globalFilter={filterState} refreshTick={refreshTick + autoTick} targetNameMap={targetNameMap}
                    onConfigure={canEdit ? () => setPanelSheet({ open: true, editing: panel }) : undefined}
                    headerActions={canEdit ? (
                      <div className="flex items-center gap-0.5 opacity-0 transition-opacity duration-150 focus-within:opacity-100 group-hover/panel:opacity-100 [@media(hover:none)]:opacity-100">
                        <PanelFilterPopover panel={panel} targets={targets} labelFacets={labelFacets} onFilterChange={(p: MonitoringPanelFilterPatch) => { const ids = normalizeFilterIdList(p.targetIds); void patchPanel(panel.id, { targetId: ids.length === 1 ? ids[0] : undefined, targetIds: ids.length > 0 ? ids : undefined, labels: p.labels }, true, true); }} />
                        <span className="hidden cursor-grab rounded p-1 text-ink-4 hover:bg-surface-3 hover:text-ink desk:inline-flex" title={t("monitoring.panel.drag")}><GripVertical className="h-3.5 w-3.5" aria-hidden="true" /></span>
                        <Button size="icon-xs" variant="ghost" aria-label={t("monitoring.panel.edit")} onClick={() => setPanelSheet({ open: true, editing: panel })}><Pencil className="h-3 w-3" aria-hidden="true" /></Button>
                        <Menu align="end" trigger={() => <Button size="icon-xs" variant="ghost" aria-label={t("monitoring.dashboards.actions")}><MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" /></Button>}>
                          {({ close }) => <>
                            {([[t("monitoring.panel.width"), [3, 4, 6, 8, 12], "/12", "colSpan"], [t("monitoring.panel.height"), [1, 2, 3], "x", "rowSpan"]] as const).map(([label, spans, suffix, prop]) => (
                              <div key={prop}><MenuLabel>{label}</MenuLabel><PillButtons items={spans} value={panel[prop]} className="px-2 pb-1.5 pt-0.5" itemClass="rounded-md border px-1.5 py-0.5 font-mono text-[11px] transition-colors" activeClass="border-brand bg-brand-solid text-on-brand" idleClass="border-line bg-surface text-ink-2 hover:border-line-2" getLabel={(s) => `${s}${suffix}`} onChange={(s) => { close(); void patchPanel(panel.id, { [prop]: s }); }} /></div>
                            ))}
                            <MenuSeparator />
                            {index > 0 ? <MenuItem icon={<ArrowLeft className="h-3.5 w-3.5" />} onSelect={() => { close(); reorderPanels(index, index - 1); }}>{t("console.zone.moveLeft")}</MenuItem> : null}
                            {index < panels.length - 1 ? <MenuItem icon={<ArrowRight className="h-3.5 w-3.5" />} onSelect={() => { close(); reorderPanels(index, index + 1); }}>{t("console.zone.moveRight")}</MenuItem> : null}
                            <MenuItem icon={<Copy className="h-3.5 w-3.5" />} onSelect={() => { close(); void updatePanels((cur) => [...cur, { ...panel, id: createPanelId("panel"), title: `${panel.title} · 2` }]); }}>{t("monitoring.panel.duplicate")}</MenuItem>
                            <MenuSeparator />
                            <MenuItem icon={<Trash2 className="h-3.5 w-3.5 text-err" />} onSelect={() => { close(); void updatePanels((cur) => cur.filter((p) => p.id !== panel.id)); }}><span className="text-err">{t("common.delete")}</span></MenuItem>
                          </>}
                        </Menu>
                      </div>
                    ) : undefined}
                  />
                </div>
              ))}
            </div>
          )}
        </>
      )}

      <MonitoringPanelSheet open={panelSheet.open} mode="dashboard" initialPanel={panelSheet.editing} globalRange={range} targets={targets} onClose={() => setPanelSheet({ open: false, editing: null })} onSave={(next) => void updatePanels((cur) => (cur.some((p) => p.id === next.id) ? cur.map((p) => (p.id === next.id ? next : p)) : [...cur, next]))} />

      <Modal
        open={modalForm !== null} onClose={() => setModalForm(null)} parent={t("monitoring.title")} title={t(isCreate ? "monitoring.dashboards.new" : "monitoring.dashboards.settings")}
        footer={<><Button onClick={() => setModalForm(null)}>{t("common.cancel")}</Button><Button variant="primary" disabled={saving || (!isCreate && (!modalForm?.name.trim() || !active))} onClick={() => { if (!modalForm) return; if (isCreate) void createFromTemplate(modalForm.templateId, modalForm.name, modalForm.isDefault); else if (active) { void persistDashboard(active, { name: modalForm.name.trim(), refresh_seconds: Number(modalForm.refresh) || 0, is_default: modalForm.isDefault }); setModalForm(null); } }}>{t(isCreate ? "common.create" : "common.save")}</Button></>}
      >
        {modalForm ? (
          <FieldGroup>
            <Field><FieldLabel htmlFor={`${prefix}-name`}>{t("monitoring.config.name")}</FieldLabel><Input id={`${prefix}-name`} value={modalForm.name} onChange={(e) => setModalForm((f) => (f ? { ...f, name: e.target.value } : f))} placeholder={isCreate ? (MONITORING_DASHBOARD_TEMPLATES.find((x) => x.id === modalForm.templateId)?.title[locale] ?? "") : undefined} /></Field>
            {isCreate ? (
              <Field><FieldLabel>{t("monitoring.dashboards.template")}</FieldLabel><div className="grid grid-cols-1 gap-2 sm:grid-cols-2">{MONITORING_DASHBOARD_TEMPLATES.map((tmpl) => <button key={tmpl.id} type="button" onClick={() => setModalForm((f) => (f ? { ...f, templateId: tmpl.id } : f))} className={cn("flex items-center justify-between rounded-xl border px-3 py-2.5 text-left text-small font-medium transition-colors", modalForm.templateId === tmpl.id ? "border-brand bg-sage-100 text-brand-600" : "border-line bg-surface-2 text-ink-2 hover:border-line-2")}><span>{tmpl.title[locale] ?? tmpl.title.en}</span><span className="font-mono text-micro text-ink-4">{tmpl.panels.length}</span></button>)}</div></Field>
            ) : <SelectField label={t("monitoring.panel.refresh")} value={modalForm.refresh} options={refreshOptions} onValueChange={(refresh) => setModalForm((f) => (f ? { ...f, refresh } : f))} />}
            <Field orientation="horizontal" className="items-center justify-between"><FieldLabel htmlFor={`${prefix}-default`}>{t("monitoring.dashboards.setDefault")}</FieldLabel><Switch id={`${prefix}-default`} checked={modalForm.isDefault} onCheckedChange={(isDefault) => setModalForm((f) => (f ? { ...f, isDefault } : f))} /></Field>
          </FieldGroup>
        ) : null}
      </Modal>

      <DeleteConfirmModal
        open={deleting !== null} parent={t("monitoring.title")} disabled={saving} title={t("monitoring.dashboards.deleteConfirm", { name: deleting?.name ?? "" })} detail={deleting?.name ?? ""} onClose={() => setDeleting(null)}
        onConfirm={() => void (deleting && ws && canEdit && withSaving(async () => { await deleteMonitoringDashboard(config, ws, deleting.id); const rest = dashboards.filter((d) => d.id !== deleting.id); setDashboards(rest); if (selectedId === deleting.id) setSelectedId(rest.find((d) => d.is_default)?.id ?? rest[0]?.id ?? ""); setDeleting(null); toast({ message: t("monitoring.dashboards.deleted") }); }))}
      />
    </div>
  );
}
