import { useEffect, useMemo, useState, type FormEvent } from "react";
import { Activity, AreaChart, BarChart3, Gauge, Hash, LineChart, ListOrdered, Sparkles } from "lucide-react";

import { PanelSheetTargetFilter } from "@/components/monitoring/MonitoringFilterControls";
import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { buildTargetNameMap, i18nOptions, MonitoringSheetShell, PillButtons, RANGE_PRESETS, refreshSelectOptions, SelectField, useAbortableData, type TargetCatalog } from "@/components/monitoring/monitoringShared";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { MessageKey } from "@/lib/messages";
import { listMonitoringMetrics, type MetricDescriptor } from "@/lib/monitoring";
import {
  COMMON_METRIC_SUGGESTIONS, MONITORING_COLOR_PALETTES, MONITORING_PRESETS, createDefaultCustomPanel,
  getPanelTargetIds, normalizeMonitoringPanel, presetToPanelConfig, type MonitoringAggMode,
  type MonitoringColorScheme, type MonitoringPanelConfig, type MonitoringRangePreset,
  type MonitoringTargetKind, type MonitoringUnit, type MonitoringVizType,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

export type PanelTargetCatalog = TargetCatalog;

const VIZ_OPTIONS: [MonitoringVizType, typeof LineChart, MessageKey][] = [
  ["line", LineChart, "monitoring.viz.line"], ["area", AreaChart, "monitoring.viz.area"], ["bar", BarChart3, "monitoring.viz.bar"],
  ["stat", Hash, "monitoring.viz.stat"], ["gauge", Gauge, "monitoring.viz.gauge"], ["table", ListOrdered, "monitoring.viz.table"],
];
const PRESET_CATS = ["all", "host", "cluster", "app", "probe"] as const;
const COLOR_SCHEMES: MonitoringColorScheme[] = ["default", "emerald", "sky", "amber", "terra", "plum"];
const CONSOLE_SIZES: WidgetSize[] = ["1x1", "2x1", "2x2", "3x2", "4x2", "4x4", "6x4"];
const SCOPE_OPTIONS: [MonitoringTargetKind, MessageKey][] = [
  ["all", "monitoring.target.all"], ["machine", "monitoring.target.machine"], ["cluster", "monitoring.target.cluster"],
  ["environment", "monitoring.target.environment"], ["app", "monitoring.target.app"], ["container", "monitoring.panel.container"], ["system", "monitoring.target.system"],
];
const AGG_MODES: readonly MonitoringAggMode[] = ["avg", "max", "min", "sum", "last"];
const UNIT_OPTIONS: [MonitoringUnit, string][] = [["auto", ""], ["percent", "%"], ["bytes", "Bytes"], ["millicores", "Millicores"], ["ms", "ms"], ["seconds", "s"], ["rps", "req/s"], ["number", "Number"]];
const BOUND_FIELDS: ["warnThreshold" | "critThreshold" | "min" | "max", string, MessageKey, string][] = [
  ["warnThreshold", "panel-warn", "monitoring.panel.warn", "75"], ["critThreshold", "panel-crit", "monitoring.panel.crit", "90"],
  ["min", "panel-min", "monitoring.panel.min", "0"], ["max", "panel-max", "monitoring.panel.max", "100"],
];

/** Shared panel configurator drawer used by Console monitoring widgets and Monitoring dashboards. */
export function MonitoringPanelSheet({ open, mode, initialPanel, initialSize, globalRange = "1h", targets, onClose, onSave }: {
  open: boolean; mode: "console" | "dashboard"; initialPanel: MonitoringPanelConfig | null; initialSize?: WidgetSize;
  globalRange?: MonitoringRangePreset; targets?: PanelTargetCatalog; onClose: () => void;
  onSave: (panel: MonitoringPanelConfig, widgetSize?: WidgetSize) => void;
}) {
  const { t, locale } = useI18n();
  const { config, can } = useSession();
  const ws = config.workspaceId ?? "";

  const [draft, setDraft] = useState<MonitoringPanelConfig>(() => createDefaultCustomPanel(locale));
  const [widgetSize, setWidgetSize] = useState<WidgetSize>(initialSize ?? "4x2");
  const [presetCategory, setPresetCategory] = useState<(typeof PRESET_CATS)[number]>("all");
  const [metricQuery, setMetricQuery] = useState("");
  const { data: liveMetrics } = useAbortableData<MetricDescriptor[]>([], async (s) => (await listMonitoringMetrics(config, ws, undefined, s)) ?? [], open && Boolean(ws && can("infra.read")), `${ws}:${open}`, { swallowError: true });

  useEffect(() => {
    if (!open) return;
    const base = initialPanel ? normalizeMonitoringPanel(initialPanel) : createDefaultCustomPanel(locale);
    if (!initialPanel && mode === "dashboard") base.range = "inherit";
    setDraft(base); setWidgetSize(initialSize ?? "4x2"); setMetricQuery("");
  }, [open, initialPanel, initialSize, mode, locale]);

  const metricSuggestions = useMemo(() => {
    const names = Array.from(new Set([...liveMetrics.filter((m) => draft.targetKind === "all" || !m.target_kind || m.target_kind === draft.targetKind).map((m) => m.metric_name), ...COMMON_METRIC_SUGGESTIONS]));
    const kw = metricQuery.trim().toLowerCase();
    return (kw ? names.filter((n) => n.toLowerCase().includes(kw)) : names).slice(0, 8);
  }, [liveMetrics, draft.targetKind, metricQuery]);

  const targetNameMap = useMemo(() => buildTargetNameMap(targets), [targets]);
  const labelFacets = useMonitoringLabels(config, ws, open && can("infra.read"), 0, { metric: draft.metric.trim() || undefined, targetKind: draft.targetKind === "all" ? undefined : draft.targetKind });
  const panelTargetIds = useMemo(() => getPanelTargetIds(draft), [draft]);
  const filteredPresets = useMemo(() => MONITORING_PRESETS.filter((p) => presetCategory === "all" || p.category === presetCategory), [presetCategory]);
  const patch = (next: Partial<MonitoringPanelConfig>) => setDraft((p) => ({ ...p, ...next }));

  const handleSubmit = (e: FormEvent) => { e.preventDefault(); onSave(normalizeMonitoringPanel(draft, draft.metric), mode === "console" ? widgetSize : undefined); onClose(); };

  return (
    <MonitoringSheetShell
      open={open} parent={t("monitoring.title")} title={t(initialPanel ? "monitoring.panel.edit" : "monitoring.panel.add")}
      bodyClassName="console-board-scroll gap-4" footerClassName="justify-end" onClose={onClose} onSubmit={handleSubmit}
      footer={<><Button type="button" variant="ghost" onClick={onClose}>{t("common.cancel")}</Button><Button type="submit" variant="primary" disabled={!draft.metric.trim()}>{t("common.save")}</Button></>}
    >
      <div className="h-[192px] flex-none"><MonitoringPanelCard panel={draft} variant="dashboard" globalRange={globalRange} targetNameMap={targetNameMap} /></div>

      <div className="flex flex-col gap-2 rounded-xl border border-line-soft bg-surface-2 p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="inline-flex items-center gap-1.5 text-tiny font-medium text-ink-2"><Sparkles className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />{t("monitoring.presets.title")}</span>
          <PillButtons items={PRESET_CATS} value={presetCategory} onChange={setPresetCategory} itemClass="h-6 rounded-pill border px-2 text-[11px] font-medium transition-colors duration-150" activeClass="border-brand bg-brand-solid text-on-brand" idleClass="border-line bg-surface text-ink-3 hover:text-ink" getLabel={(cat) => t(`monitoring.presets.cat.${cat}`)} />
        </div>
        <div className="flex flex-wrap gap-1.5">
          {filteredPresets.map((preset) => {
            const PresetIcon = VIZ_OPTIONS.find(([v]) => v === preset.panel.viz)?.[1] ?? Activity;
            return <button key={preset.id} type="button" onClick={() => setDraft(presetToPanelConfig(preset, locale, { id: draft.id, range: mode === "dashboard" ? "inherit" : preset.panel.range }))} className={cn("inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-micro font-medium transition-all duration-150 active:scale-95", draft.presetId === preset.id ? "border-brand bg-sage-100 text-brand-600" : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink")}><PresetIcon className="h-3 w-3 opacity-75" aria-hidden="true" />{preset.title[locale] ?? preset.title.en}</button>;
          })}
        </div>
      </div>

      <FieldGroup>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field><FieldLabel htmlFor="panel-title">{t("monitoring.panel.title")}</FieldLabel><Input id="panel-title" value={draft.title} onChange={(e) => patch({ title: e.target.value })} placeholder={t("monitoring.panel.titlePlaceholder")} /></Field>
          <Field>
            <FieldLabel>{t("monitoring.panel.viz")}</FieldLabel>
            <ToggleGroup type="single" value={draft.viz} onValueChange={(v) => { if (v) patch({ viz: v as MonitoringVizType }); }} className="w-full justify-between">
              {VIZ_OPTIONS.map(([value, Icon, key]) => <ToggleGroupItem key={value} value={value} size="sm" title={t(key)} aria-label={t(key)} className="flex-1"><Icon className="h-3.5 w-3.5" aria-hidden="true" /></ToggleGroupItem>)}
            </ToggleGroup>
          </Field>
        </div>

        <Field>
          <FieldLabel htmlFor="panel-metric">{t("monitoring.panel.metric")}</FieldLabel>
          <div className="flex flex-col gap-1.5">
            <Input id="panel-metric" value={draft.metric} onChange={(e) => { patch({ metric: e.target.value, presetId: undefined }); setMetricQuery(e.target.value); }} placeholder="cpu_usage_active" className="font-mono text-small" />
            <PillButtons items={metricSuggestions} value={draft.metric} onChange={(metric) => patch({ metric, presetId: undefined })} itemClass="rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors duration-150" activeClass="border-brand bg-brand-solid text-on-brand" idleClass="border-line bg-surface-2 text-ink-3 hover:border-line-2 hover:text-ink" getLabel={(n) => n} />
          </div>
        </Field>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <SelectField label={t("monitoring.config.scope")} value={draft.targetKind} options={SCOPE_OPTIONS.map(([value, key]) => ({ value, label: t(key) }))} onValueChange={(v) => patch({ targetKind: v as MonitoringTargetKind, targetId: undefined, targetIds: undefined })} />
          <SelectField label={t("monitoring.panel.agg")} value={draft.agg} options={i18nOptions(t, "monitoring.explorer.agg", AGG_MODES)} onValueChange={(v) => patch({ agg: v as MonitoringAggMode })} />
        </div>

        {targets ? <Field><FieldLabel>{t("monitoring.filter.button")}</FieldLabel><PanelSheetTargetFilter targetKind={draft.targetKind} targetIds={panelTargetIds} labels={draft.labels} targets={targets} labelFacets={labelFacets} onChangeTargets={(ids) => patch({ targetIds: ids.length > 0 ? ids : undefined, targetId: ids.length === 1 ? ids[0] : undefined })} onChangeLabels={(labels) => patch({ labels })} /></Field> : null}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          <SelectField label={t("monitoring.panel.range")} value={draft.range} options={[...(mode === "dashboard" ? [{ value: "inherit", label: t("monitoring.panel.rangeInherit") }] : []), ...i18nOptions(t, "monitoring.range", RANGE_PRESETS)]} onValueChange={(v) => patch({ range: v as MonitoringRangePreset | "inherit" })} />
          <SelectField label={t("monitoring.panel.unit")} value={draft.unit} options={UNIT_OPTIONS.map(([v, l]) => ({ value: v, label: l || t("monitoring.panel.unitAuto") }))} onValueChange={(v) => patch({ unit: v as MonitoringUnit })} />
          <SelectField label={t("monitoring.panel.refresh")} value={String(draft.refreshSeconds)} options={refreshSelectOptions(t)} onValueChange={(v) => patch({ refreshSeconds: Number(v) })} />
        </div>

        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          {BOUND_FIELDS.map(([key, id, labelKey, ph]) => <Field key={key}><FieldLabel htmlFor={id}>{t(labelKey)}</FieldLabel><Input id={id} type="number" step="any" value={draft[key] ?? ""} onChange={(e) => patch({ [key]: e.target.value === "" ? undefined : Number(e.target.value) })} placeholder={ph} /></Field>)}
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <Field><FieldLabel>{t("monitoring.panel.palette")}</FieldLabel><div className="flex h-9 items-center gap-2">{COLOR_SCHEMES.map((s) => <button key={s} type="button" aria-label={s} onClick={() => patch({ colorScheme: s })} className={cn("size-6 rounded-full transition-transform duration-150 hover:scale-110", draft.colorScheme === s && "ring-2 ring-ink/50 ring-offset-2 ring-offset-surface")} style={{ background: MONITORING_COLOR_PALETTES[s][0] }} />)}</div></Field>
          <Field orientation="horizontal" className="items-center justify-between pt-4"><FieldLabel htmlFor="panel-legend">{t("monitoring.panel.legend")}</FieldLabel><Switch id="panel-legend" checked={draft.legend} onCheckedChange={(legend) => patch({ legend })} /></Field>
        </div>

        {mode === "dashboard" ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <Field><FieldLabel>{t("monitoring.panel.width")}</FieldLabel><Segmented size="sm" value={String(draft.colSpan)} options={[3, 4, 6, 8, 12].map((s) => ({ value: String(s), label: `${s}/12` }))} onValueChange={(v) => patch({ colSpan: Number(v) })} /></Field>
            <Field><FieldLabel>{t("monitoring.panel.height")}</FieldLabel><Segmented size="sm" value={String(draft.rowSpan)} options={[1, 2, 3].map((s) => ({ value: String(s), label: `${s}x` }))} onValueChange={(v) => patch({ rowSpan: Number(v) })} /></Field>
          </div>
        ) : <Field><FieldLabel>{t("console.widget.size")}</FieldLabel><PillButtons items={CONSOLE_SIZES} value={widgetSize} onChange={setWidgetSize} className="gap-1.5" itemClass="rounded-md border px-2.5 py-1 font-mono text-[11px] font-medium transition-colors duration-150" activeClass="border-brand bg-brand-solid text-on-brand" idleClass="border-line bg-surface-2 text-ink-2 hover:border-line-2" getLabel={(sz) => sz} /></Field>}
      </FieldGroup>
    </MonitoringSheetShell>
  );
}
