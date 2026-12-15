import { useEffect, useMemo, useState, type FormEvent } from "react";
import {
  Activity,
  AreaChart,
  BarChart3,
  Gauge,
  Hash,
  LineChart,
  ListOrdered,
  Sparkles,
} from "lucide-react";

import { PanelSheetTargetFilter } from "@/components/monitoring/MonitoringFilterControls";
import { MonitoringPanelCard } from "@/components/monitoring/MonitoringPanelCard";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Sheet, SheetContent, SheetFooter } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import { listMonitoringMetrics, type MetricDescriptor } from "@/lib/monitoring";
import {
  COMMON_METRIC_SUGGESTIONS,
  MONITORING_COLOR_PALETTES,
  MONITORING_PRESETS,
  createDefaultCustomPanel,
  getPanelTargetIds,
  normalizeMonitoringPanel,
  presetToPanelConfig,
  type MonitoringAggMode,
  type MonitoringColorScheme,
  type MonitoringPanelConfig,
  type MonitoringRangePreset,
  type MonitoringTargetKind,
  type MonitoringUnit,
  type MonitoringVizType,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

export interface PanelTargetCatalog {
  machines: { id: string; name: string }[];
  clusters: { id: string; name: string }[];
  environments?: { id: string; name: string }[];
  apps: { id: string; name: string }[];
}

const VIZ_OPTIONS: { value: MonitoringVizType; icon: typeof LineChart; labelKey: string }[] = [
  { value: "line", icon: LineChart, labelKey: "monitoring.viz.line" },
  { value: "area", icon: AreaChart, labelKey: "monitoring.viz.area" },
  { value: "bar", icon: BarChart3, labelKey: "monitoring.viz.bar" },
  { value: "stat", icon: Hash, labelKey: "monitoring.viz.stat" },
  { value: "gauge", icon: Gauge, labelKey: "monitoring.viz.gauge" },
  { value: "table", icon: ListOrdered, labelKey: "monitoring.viz.table" },
];

const COLOR_SCHEMES: MonitoringColorScheme[] = ["default", "emerald", "sky", "amber", "terra", "plum"];
const CONSOLE_SIZES: WidgetSize[] = ["1x1", "2x1", "2x2", "3x2", "4x2", "4x4", "6x4"];
const COL_SPANS = [3, 4, 6, 8, 12] as const;
const ROW_SPANS = [1, 2, 3] as const;

/**
 * Shared panel configurator drawer used identically by Console monitoring widgets
 * and Monitoring page dashboards. Includes a live interactive preview, one-click
 * system presets, and granular controls for metric, target, aggregation, unit,
 * thresholds, palette, and layout sizing.
 */
export function MonitoringPanelSheet({
  open,
  mode,
  initialPanel,
  initialSize,
  globalRange = "1h",
  targets,
  onClose,
  onSave,
}: {
  open: boolean;
  mode: "console" | "dashboard";
  initialPanel: MonitoringPanelConfig | null;
  initialSize?: WidgetSize;
  globalRange?: MonitoringRangePreset;
  targets?: PanelTargetCatalog;
  onClose: () => void;
  onSave: (panel: MonitoringPanelConfig, widgetSize?: WidgetSize) => void;
}) {
  const { t, locale } = useI18n();
  const { config, can } = useSession();
  const ws = config.workspaceId ?? "";

  const [draft, setDraft] = useState<MonitoringPanelConfig>(() => createDefaultCustomPanel(locale));
  const [widgetSize, setWidgetSize] = useState<WidgetSize>(initialSize ?? "4x2");
  const [presetCategory, setPresetCategory] = useState<"all" | "host" | "cluster" | "app" | "probe">("all");
  const [liveMetrics, setLiveMetrics] = useState<MetricDescriptor[]>([]);
  const [metricQuery, setMetricQuery] = useState("");

  useEffect(() => {
    if (!open) return;
    if (initialPanel) {
      setDraft(normalizeMonitoringPanel(initialPanel));
    } else {
      const base = createDefaultCustomPanel(locale);
      if (mode === "dashboard") base.range = "inherit";
      setDraft(base);
    }
    setWidgetSize(initialSize ?? "4x2");
    setMetricQuery("");
  }, [open, initialPanel, initialSize, mode, locale]);

  useEffect(() => {
    if (!open || !ws || !can("infra.read")) return;
    const controller = new AbortController();
    void listMonitoringMetrics(config, ws, undefined, controller.signal)
      .then((items) => {
        if (!controller.signal.aborted) setLiveMetrics(items ?? []);
      })
      .catch(() => {
        /* Fallback to built-in suggestions when metrics list is unavailable. */
      });
    return () => controller.abort();
  }, [open, ws, config, can]);

  const metricSuggestions = useMemo(() => {
    const seen = new Set<string>();
    const list: { name: string; kind?: string }[] = [];
    for (const m of liveMetrics) {
      if (draft.targetKind !== "all" && m.target_kind && m.target_kind !== draft.targetKind) continue;
      if (!seen.has(m.metric_name)) {
        seen.add(m.metric_name);
        list.push({ name: m.metric_name, kind: m.target_kind });
      }
    }
    for (const name of COMMON_METRIC_SUGGESTIONS) {
      if (!seen.has(name)) {
        seen.add(name);
        list.push({ name });
      }
    }
    const kw = metricQuery.trim().toLowerCase();
    if (!kw) return list.slice(0, 24);
    return list.filter((item) => item.name.toLowerCase().includes(kw)).slice(0, 24);
  }, [liveMetrics, draft.targetKind, metricQuery]);

  const targetNameMap = useMemo(() => {
    const map = new Map<string, string>();
    if (!targets) return map;
    for (const m of targets.machines) map.set(`machine:${m.id}`, m.name);
    for (const c of targets.clusters) map.set(`cluster:${c.id}`, c.name);
    for (const e of targets.environments ?? []) map.set(`environment:${e.id}`, e.name);
    for (const a of targets.apps) map.set(`app:${a.id}`, a.name);
    return map;
  }, [targets]);

  const labelFacets = useMonitoringLabels(config, ws, open && can("infra.read"), 0, {
    metric: draft.metric.trim() || undefined,
    targetKind: draft.targetKind === "all" ? undefined : draft.targetKind,
  });
  const panelTargetIds = useMemo(() => getPanelTargetIds(draft), [draft]);

  const filteredPresets = useMemo(
    () =>
      MONITORING_PRESETS.filter((p) => presetCategory === "all" || p.category === presetCategory),
    [presetCategory],
  );

  const patch = (next: Partial<MonitoringPanelConfig>) => {
    setDraft((prev) => ({ ...prev, ...next }));
  };

  const handleApplyPreset = (presetId: string) => {
    const found = MONITORING_PRESETS.find((p) => p.id === presetId);
    if (!found) return;
    const next = presetToPanelConfig(found, locale, {
      id: draft.id,
      range: mode === "dashboard" ? "inherit" : found.panel.range,
    });
    setDraft(next);
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    const cleaned = normalizeMonitoringPanel(draft, draft.metric);
    onSave(cleaned, mode === "console" ? widgetSize : undefined);
    onClose();
  };

  return (
    <Sheet open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 desk:w-[min(94vw,560px)]">
        <EditorSheetHeader
          parent={t("monitoring.title")}
          title={initialPanel ? t("monitoring.panel.edit") : t("monitoring.panel.add")}
        />

        <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 desk:px-5">
            {/* Live Preview */}
            <div className="h-[192px] flex-none">
              <MonitoringPanelCard
                panel={draft}
                variant="dashboard"
                globalRange={globalRange}
                targetNameMap={targetNameMap}
              />
            </div>

            {/* Preset Quick-Picker */}
            <div className="flex flex-col gap-2 rounded-xl border border-line-soft bg-surface-2 p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="inline-flex items-center gap-1.5 text-tiny font-medium text-ink-2">
                  <Sparkles className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                  {t("monitoring.presets.title")}
                </span>
                <div className="flex flex-wrap gap-1">
                  {(["all", "host", "cluster", "app", "probe"] as const).map((cat) => (
                    <button
                      key={cat}
                      type="button"
                      onClick={() => setPresetCategory(cat)}
                      className={cn(
                        "h-6 rounded-pill border px-2 text-[11px] font-medium transition-colors duration-150",
                        presetCategory === cat
                          ? "border-brand bg-brand-solid text-on-brand"
                          : "border-line bg-surface text-ink-3 hover:text-ink",
                      )}
                    >
                      {t(`monitoring.presets.cat.${cat}`)}
                    </button>
                  ))}
                </div>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {filteredPresets.map((preset) => {
                  const active = draft.presetId === preset.id;
                  const PresetIcon = VIZ_OPTIONS.find((v) => v.value === preset.panel.viz)?.icon ?? Activity;
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      onClick={() => handleApplyPreset(preset.id)}
                      className={cn(
                        "inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-micro font-medium transition-all duration-150 active:scale-95",
                        active
                          ? "border-brand bg-sage-100 text-brand-600"
                          : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                      )}
                    >
                      <PresetIcon className="h-3 w-3 opacity-75" aria-hidden="true" />
                      {preset.title[locale] ?? preset.title.en}
                    </button>
                  );
                })}
              </div>
            </div>

            <FieldGroup>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="panel-title">{t("monitoring.panel.title")}</FieldLabel>
                  <Input
                    id="panel-title"
                    value={draft.title}
                    onChange={(e) => patch({ title: e.target.value })}
                    placeholder={t("monitoring.panel.titlePlaceholder")}
                  />
                </Field>

                <Field>
                  <FieldLabel>{t("monitoring.panel.viz")}</FieldLabel>
                  <ToggleGroup
                    type="single"
                    value={draft.viz}
                    onValueChange={(next) => {
                      if (next) patch({ viz: next as MonitoringVizType });
                    }}
                    className="w-full justify-between"
                  >
                    {VIZ_OPTIONS.map((opt) => {
                      const Icon = opt.icon;
                      return (
                        <ToggleGroupItem
                          key={opt.value}
                          value={opt.value}
                          size="sm"
                          title={t(opt.labelKey as never)}
                          aria-label={t(opt.labelKey as never)}
                          className="flex-1"
                        >
                          <Icon className="h-3.5 w-3.5" aria-hidden="true" />
                        </ToggleGroupItem>
                      );
                    })}
                  </ToggleGroup>
                </Field>
              </div>

              {/* Metric input + quick selector */}
              <Field>
                <FieldLabel htmlFor="panel-metric">{t("monitoring.panel.metric")}</FieldLabel>
                <div className="flex flex-col gap-1.5">
                  <Input
                    id="panel-metric"
                    value={draft.metric}
                    onChange={(e) => {
                      patch({ metric: e.target.value, presetId: undefined });
                      setMetricQuery(e.target.value);
                    }}
                    placeholder="cpu_usage_active"
                    className="font-mono text-small"
                  />
                  <div className="flex flex-wrap gap-1">
                    {metricSuggestions.slice(0, 8).map((m) => (
                      <button
                        key={m.name}
                        type="button"
                        onClick={() => patch({ metric: m.name, presetId: undefined })}
                        className={cn(
                          "rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors duration-150",
                          draft.metric === m.name
                            ? "border-brand bg-brand-solid text-on-brand"
                            : "border-line bg-surface-2 text-ink-3 hover:border-line-2 hover:text-ink",
                        )}
                      >
                        {m.name}
                      </button>
                    ))}
                  </div>
                </div>
              </Field>

              {/* Scope and aggregation */}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel>{t("monitoring.config.scope")}</FieldLabel>
                  <Select
                    value={draft.targetKind}
                    onValueChange={(val) =>
                      patch({
                        targetKind: val as MonitoringTargetKind,
                        targetId: undefined,
                        targetIds: undefined,
                      })
                    }
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="all">{t("monitoring.target.all")}</SelectItem>
                        <SelectItem value="machine">{t("monitoring.target.machine")}</SelectItem>
                        <SelectItem value="cluster">{t("monitoring.target.cluster")}</SelectItem>
                        <SelectItem value="environment">{t("monitoring.target.environment")}</SelectItem>
                        <SelectItem value="app">{t("monitoring.target.app")}</SelectItem>
                        <SelectItem value="container">{t("monitoring.panel.container")}</SelectItem>
                        <SelectItem value="system">{t("monitoring.target.system")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel>{t("monitoring.panel.agg")}</FieldLabel>
                  <Select value={draft.agg} onValueChange={(val) => patch({ agg: val as MonitoringAggMode })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="avg">{t("monitoring.explorer.agg.avg")}</SelectItem>
                        <SelectItem value="max">{t("monitoring.explorer.agg.max")}</SelectItem>
                        <SelectItem value="min">{t("monitoring.explorer.agg.min")}</SelectItem>
                        <SelectItem value="sum">{t("monitoring.explorer.agg.sum")}</SelectItem>
                        <SelectItem value="last">{t("monitoring.explorer.agg.last")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              </div>

              {/* Target and label filters */}
              {targets ? (
                <Field>
                  <FieldLabel>{t("monitoring.filter.button")}</FieldLabel>
                  <PanelSheetTargetFilter
                    targetKind={draft.targetKind}
                    targetIds={panelTargetIds}
                    labels={draft.labels}
                    targets={targets}
                    labelFacets={labelFacets}
                    onChangeTargets={(nextIds) =>
                      patch({
                        targetIds: nextIds.length > 0 ? nextIds : undefined,
                        targetId: nextIds.length === 1 ? nextIds[0] : undefined,
                      })
                    }
                    onChangeLabels={(labels) => patch({ labels })}
                  />
                </Field>
              ) : null}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <Field>
                  <FieldLabel>{t("monitoring.panel.range")}</FieldLabel>
                  <Select
                    value={draft.range}
                    onValueChange={(val) => patch({ range: val as MonitoringRangePreset | "inherit" })}
                  >
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {mode === "dashboard" ? (
                          <SelectItem value="inherit">{t("monitoring.panel.rangeInherit")}</SelectItem>
                        ) : null}
                        <SelectItem value="15m">{t("monitoring.range.15m")}</SelectItem>
                        <SelectItem value="1h">{t("monitoring.range.1h")}</SelectItem>
                        <SelectItem value="6h">{t("monitoring.range.6h")}</SelectItem>
                        <SelectItem value="24h">{t("monitoring.range.24h")}</SelectItem>
                        <SelectItem value="7d">{t("monitoring.range.7d")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel>{t("monitoring.panel.unit")}</FieldLabel>
                  <Select value={draft.unit} onValueChange={(val) => patch({ unit: val as MonitoringUnit })}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="auto">{t("monitoring.panel.unitAuto")}</SelectItem>
                        <SelectItem value="percent">%</SelectItem>
                        <SelectItem value="bytes">Bytes</SelectItem>
                        <SelectItem value="millicores">Millicores</SelectItem>
                        <SelectItem value="ms">ms</SelectItem>
                        <SelectItem value="seconds">s</SelectItem>
                        <SelectItem value="rps">req/s</SelectItem>
                        <SelectItem value="number">Number</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel>{t("monitoring.panel.refresh")}</FieldLabel>
                  <Select
                    value={String(draft.refreshSeconds)}
                    onValueChange={(val) => patch({ refreshSeconds: Number(val) })}
                  >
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
              </div>

              {/* Thresholds & Bounds */}
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                <Field>
                  <FieldLabel htmlFor="panel-warn">{t("monitoring.panel.warn")}</FieldLabel>
                  <Input
                    id="panel-warn"
                    type="number"
                    step="any"
                    value={draft.warnThreshold ?? ""}
                    onChange={(e) =>
                      patch({ warnThreshold: e.target.value === "" ? undefined : Number(e.target.value) })
                    }
                    placeholder="75"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="panel-crit">{t("monitoring.panel.crit")}</FieldLabel>
                  <Input
                    id="panel-crit"
                    type="number"
                    step="any"
                    value={draft.critThreshold ?? ""}
                    onChange={(e) =>
                      patch({ critThreshold: e.target.value === "" ? undefined : Number(e.target.value) })
                    }
                    placeholder="90"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="panel-min">{t("monitoring.panel.min")}</FieldLabel>
                  <Input
                    id="panel-min"
                    type="number"
                    step="any"
                    value={draft.min ?? ""}
                    onChange={(e) => patch({ min: e.target.value === "" ? undefined : Number(e.target.value) })}
                    placeholder="0"
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="panel-max">{t("monitoring.panel.max")}</FieldLabel>
                  <Input
                    id="panel-max"
                    type="number"
                    step="any"
                    value={draft.max ?? ""}
                    onChange={(e) => patch({ max: e.target.value === "" ? undefined : Number(e.target.value) })}
                    placeholder="100"
                  />
                </Field>
              </div>

              {/* Color scheme, series limit, legend */}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel>{t("monitoring.panel.palette")}</FieldLabel>
                  <div className="flex h-9 items-center gap-2">
                    {COLOR_SCHEMES.map((scheme) => {
                      const active = draft.colorScheme === scheme;
                      const swatch = MONITORING_COLOR_PALETTES[scheme][0];
                      return (
                        <button
                          key={scheme}
                          type="button"
                          aria-label={scheme}
                          onClick={() => patch({ colorScheme: scheme })}
                          className={cn(
                            "size-6 rounded-full transition-transform duration-150 hover:scale-110",
                            active && "ring-2 ring-ink/50 ring-offset-2 ring-offset-surface",
                          )}
                          style={{ background: swatch }}
                        />
                      );
                    })}
                  </div>
                </Field>

                <Field orientation="horizontal" className="items-center justify-between pt-4">
                  <FieldLabel htmlFor="panel-legend">{t("monitoring.panel.legend")}</FieldLabel>
                  <Switch
                    id="panel-legend"
                    checked={draft.legend}
                    onCheckedChange={(checked) => patch({ legend: checked })}
                  />
                </Field>
              </div>

              {/* Layout Size controls */}
              {mode === "dashboard" ? (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel>{t("monitoring.panel.width")}</FieldLabel>
                    <Segmented
                      size="sm"
                      value={String(draft.colSpan)}
                      options={COL_SPANS.map((span) => ({
                        value: String(span),
                        label: `${span}/12`,
                      }))}
                      onValueChange={(val) => patch({ colSpan: Number(val) })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t("monitoring.panel.height")}</FieldLabel>
                    <Segmented
                      size="sm"
                      value={String(draft.rowSpan)}
                      options={ROW_SPANS.map((span) => ({
                        value: String(span),
                        label: `${span}x`,
                      }))}
                      onValueChange={(val) => patch({ rowSpan: Number(val) })}
                    />
                  </Field>
                </div>
              ) : (
                <Field>
                  <FieldLabel>{t("console.widget.size")}</FieldLabel>
                  <div className="flex flex-wrap gap-1.5">
                    {CONSOLE_SIZES.map((sz) => (
                      <button
                        key={sz}
                        type="button"
                        onClick={() => setWidgetSize(sz)}
                        className={cn(
                          "rounded-md border px-2.5 py-1 font-mono text-[11px] font-medium transition-colors duration-150",
                          widgetSize === sz
                            ? "border-brand bg-brand-solid text-on-brand"
                            : "border-line bg-surface-2 text-ink-2 hover:border-line-2",
                        )}
                      >
                        {sz}
                      </button>
                    ))}
                  </div>
                </Field>
              )}
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row flex-wrap flex-none items-center justify-end gap-2 border-t border-line px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            <Button type="button" variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button type="submit" variant="primary" disabled={!draft.metric.trim()}>
              {t("common.save")}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  );
}
