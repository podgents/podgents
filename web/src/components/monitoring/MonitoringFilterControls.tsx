import { useMemo, useState, type ReactNode } from "react";
import { Boxes, ChevronDown, Filter, Layers, Package, Plus, RotateCcw, Server, Tag, X } from "lucide-react";

import { PillButtons, type TargetCatalog, type TargetOption } from "@/components/monitoring/monitoringShared";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";
import type { MessageKey } from "@/lib/messages";
import type { MetricLabelFacet } from "@/lib/monitoring";
import {
  countMonitoringFilters, countPanelFilters, getPanelTargetIds, isMonitoringFilterEmpty, normalizeFilterIdList,
  normalizeMonitoringFilterState, type MonitoringFilterState, type MonitoringPanelConfig, type MonitoringPanelFilterPatch, type MonitoringTargetKind,
} from "@/lib/monitoringPanels";
import { useOptionalSession } from "@/lib/session";

export type FilterTargetOption = TargetOption;
export type MonitoringTargetCatalog = TargetCatalog;
type ResourceKey = "cluster" | "environment" | "machine" | "app";
type FilterTabKey = ResourceKey | "label";
type SelectedMap = Record<ResourceKey, string[]>;
type LabelsMap = Record<string, string[]> | undefined;

const RESOURCES: { key: ResourceKey; catalogKey: keyof TargetCatalog; filterKey: keyof Omit<MonitoringFilterState, "labels">; labelKey: MessageKey; icon: typeof Layers }[] = [
  { key: "cluster", catalogKey: "clusters", filterKey: "clusterIds", labelKey: "monitoring.filter.clusters", icon: Layers },
  { key: "environment", catalogKey: "environments", filterKey: "environmentIds", labelKey: "monitoring.filter.environments", icon: Boxes },
  { key: "machine", catalogKey: "machines", filterKey: "machineIds", labelKey: "monitoring.filter.machines", icon: Server },
  { key: "app", catalogKey: "apps", filterKey: "appIds", labelKey: "monitoring.filter.apps", icon: Package },
];

const resByKey = (k: ResourceKey) => RESOURCES.find((d) => d.key === k)!;
const toggleItem = (list: string[], id: string) => (list.includes(id) ? list.filter((i) => i !== id) : [...list, id]);
const activeResources = (t: TargetCatalog) => RESOURCES.filter((d) => d.key !== "environment" || Boolean(t.environments));
const resourcesFor = (kind: MonitoringTargetKind, t: TargetCatalog) => kind === "system" ? [] : kind === "all" ? activeResources(t) : [resByKey(kind === "container" ? "app" : kind)];
const stateHandlers = (value: MonitoringFilterState, onChange: (n: MonitoringFilterState) => void, norm = false) => {
  const apply = (p: Partial<MonitoringFilterState>) => onChange(norm ? normalizeMonitoringFilterState({ ...value, ...p }) : { ...value, ...p });
  return {
    selected: { cluster: value.clusterIds ?? [], environment: value.environmentIds ?? [], machine: value.machineIds ?? [], app: value.appIds ?? [] } as SelectedMap,
    labels: value.labels, onResource: (k: ResourceKey, ids: string[]) => apply({ [resByKey(k).filterKey]: ids }), onLabels: (labels: LabelsMap) => apply({ labels }),
  };
};

function toggleLabel(current: LabelsMap, key: string, value: string): LabelsMap {
  const [k, v] = [key.trim(), value.trim()];
  if (!k || !v) return current;
  const nextVals = toggleItem(current?.[k] ?? [], v);
  const next = { ...(current ?? {}) };
  if (nextVals.length > 0) next[k] = nextVals; else delete next[k];
  return Object.keys(next).length > 0 ? next : undefined;
}

function splitTargetIds(targets: TargetCatalog, kind: MonitoringTargetKind, ids: string[]): SelectedMap {
  const out: SelectedMap = { cluster: [], environment: [], machine: [], app: [] };
  for (const d of RESOURCES) {
    if (kind === d.key || (d.key === "app" && kind === "container")) out[d.key] = ids;
    else if (kind === "all") { const set = new Set((targets[d.catalogKey] ?? []).map((o) => o.id)); out[d.key] = ids.filter((id) => set.has(id)); }
  }
  return out;
}

const mergeGroup = (kind: MonitoringTargetKind, selected: SelectedMap, key: ResourceKey, nextIds: string[]) =>
  kind === "all" ? normalizeFilterIdList(RESOURCES.flatMap((d) => (d.key === key ? nextIds : selected[d.key]))) : nextIds;

interface SharedFilterProps { targets: TargetCatalog; facets: MetricLabelFacet[]; selected: SelectedMap; labels?: Record<string, string[]>; onResource: (key: ResourceKey, ids: string[]) => void; onLabels: (next: LabelsMap) => void }

function FilterPopover({ open, onOpenChange, align = "start", widthClass, trigger, count = 0, onClear, children }: {
  open?: boolean; onOpenChange?: (v: boolean) => void; align?: "start" | "end"; widthClass: string; trigger: ReactNode; count?: number; onClear?: () => void; children: ReactNode;
}) {
  const { t } = useI18n();
  const [innerOpen, setInnerOpen] = useState(false);
  return (
    <Popover open={open ?? innerOpen} onOpenChange={onOpenChange ?? setInnerOpen}>
      {trigger}
      <PopoverContent align={align} className={cn("p-0", widthClass)}>
        {children}
        {count > 0 && onClear ? <div className="flex items-center justify-between border-t border-line-soft px-2.5 py-1.5"><span className="text-micro text-ink-3">{t("monitoring.filter.selectedCount", { count })}</span><button type="button" onClick={onClear} className="text-micro font-medium text-brand-600 hover:underline">{t("monitoring.filter.clear")}</button></div> : null}
      </PopoverContent>
    </Popover>
  );
}

const SplitTrigger = ({ active, buttonClass, clearClass, ariaLabel, clearLabel, onClear, iconSize = "h-3 w-3", children }: {
  active: boolean; buttonClass: string; clearClass: string; ariaLabel: string; clearLabel: string; onClear: () => void; iconSize?: string; children: ReactNode;
}) => (
  <div className="inline-flex items-center">
    <PopoverTrigger asChild><button type="button" aria-label={ariaLabel} className={buttonClass}>{children}</button></PopoverTrigger>
    {active ? <button type="button" aria-label={clearLabel} onClick={onClear} className={clearClass}><X className={iconSize} aria-hidden="true" /></button> : null}
  </div>
);

function CheckList({ items, selected, onToggle, showSearch = true, mono = false, maxH = "max-h-[210px]" }: {
  items: TargetOption[]; selected: Set<string>; onToggle: (id: string) => void; showSearch?: boolean; mono?: boolean; maxH?: string;
}) {
  const { t } = useI18n();
  const [query, setQuery] = useState("");
  const kw = query.trim().toLowerCase();
  const filtered = kw ? items.filter((o) => o.name.toLowerCase().includes(kw) || o.id.toLowerCase().includes(kw)) : items;
  return (
    <div>
      {showSearch ? <div className={mono ? "mb-1" : "border-b border-line-soft px-2 py-1.5"}><Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t("monitoring.filter.search")} className={mono ? "h-6 bg-surface px-2 text-tiny" : "h-7 border-line-soft bg-surface-2 px-2 text-tiny"} /></div> : null}
      <div role="listbox" className={cn("overflow-y-auto", !mono && "p-1", maxH)}>
        {filtered.length === 0 ? <div className={cn("text-center text-tiny text-ink-4", mono ? "py-3" : "py-5")}>{t("monitoring.filter.empty")}</div> : filtered.map((item) => (
          <button key={item.id} type="button" role="option" aria-selected={selected.has(item.id)} onClick={() => onToggle(item.id)} className={cn("flex w-full items-center gap-2 text-left transition-colors", mono ? "rounded-md px-1.5 py-1 text-tiny hover:bg-surface" : "rounded-lg px-2 py-1.5 text-small hover:bg-surface-2")}><Checkbox checked={selected.has(item.id)} tabIndex={-1} aria-hidden="true" /><span className={cn("min-w-0 flex-1 truncate text-ink", mono && "font-mono")}>{item.name}</span></button>
        ))}
      </div>
    </div>
  );
}

function LabelFilterBody({ facets, labels, onChange }: { facets: MetricLabelFacet[]; labels?: Record<string, string[]>; onChange: (next: LabelsMap) => void }) {
  const { t } = useI18n();
  const [activeKey, setActiveKey] = useState(() => facets[0]?.key ?? "");
  const [expr, setExpr] = useState("");
  const allKeys = Array.from(new Set([...facets.map((f) => f.key), ...Object.keys(labels ?? {})]));
  const resolvedKey = activeKey && allKeys.includes(activeKey) ? activeKey : (allKeys[0] ?? "");
  const activeFacet = facets.find((f) => f.key === resolvedKey);
  const valueItems = Array.from(new Set([...(activeFacet?.values ?? []), ...(labels?.[resolvedKey] ?? [])])).map((v) => ({ id: v, name: v }));

  const commit = () => {
    const raw = expr.trim();
    if (!raw) return;
    const eq = raw.indexOf("=");
    if (eq > 0 && eq < raw.length - 1) { const [k, v] = [raw.slice(0, eq).trim(), raw.slice(eq + 1).trim()]; if (k && v) { onChange(toggleLabel(labels, k, v)); setActiveKey(k); setExpr(""); } }
    else if (resolvedKey) { onChange(toggleLabel(labels, resolvedKey, raw)); setExpr(""); }
  };

  return (
    <div className="flex flex-col gap-2 p-2">
      <div className="flex items-center gap-1.5">
        <Input value={expr} onChange={(e) => setExpr(e.target.value)} onKeyDown={(e) => { if (isImeComposing(e)) return; if (e.key === "Enter") { e.preventDefault(); commit(); } }} placeholder={t("monitoring.filter.labelPlaceholder")} className="h-7 flex-1 font-mono text-tiny" />
        <Button type="button" size="icon-xs" variant="outline" disabled={!expr.trim()} aria-label={t("monitoring.filter.addLabel")} onClick={commit}><Plus className="h-3 w-3" aria-hidden="true" /></Button>
      </div>
      {allKeys.length > 0 ? <>
        <PillButtons items={allKeys.slice(0, 12)} value={resolvedKey} onChange={setActiveKey} itemClass="inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-[11px] transition-colors duration-150" activeClass="border-brand bg-sage-100 text-brand-600" idleClass="border-line bg-surface-2 text-ink-3 hover:text-ink" getLabel={(k) => <>{k}{(labels?.[k]?.length ?? 0) > 0 ? <span className="font-semibold text-brand-600">·{labels![k]!.length}</span> : null}</>} />
        {resolvedKey ? <div className="rounded-lg border border-line-soft bg-surface-2/60 p-1.5"><CheckList items={valueItems} selected={new Set(labels?.[resolvedKey] ?? [])} onToggle={(v) => onChange(toggleLabel(labels, resolvedKey, v))} showSearch={(activeFacet?.values.length ?? 0) > 6} mono maxH="max-h-[140px]" /></div> : null}
      </> : null}
    </div>
  );
}

/** Shared row of resource multi-select pills and label filter chips. */
function FilterControlsRow({ defs, targets, selected, labels, facets, compact, onResource, onLabels }: SharedFilterProps & { defs: typeof RESOURCES; compact?: boolean }) {
  const { t } = useI18n();
  const labelEntries = Object.entries(labels ?? {}).flatMap(([key, vals]) => vals.map((value) => ({ key, value })));
  return (
    <>
      {defs.map((def) => {
        const Icon = def.icon;
        const [ids, options, label] = [selected[def.key], targets[def.catalogKey] ?? [], t(def.labelKey)];
        const active = ids.length > 0;
        const firstName = ids.length === 1 ? (options.find((o) => o.id === ids[0])?.name ?? ids[0]!.slice(0, 8)) : "";
        return (
          <FilterPopover
            key={def.key} widthClass="w-[248px]" count={ids.length} onClear={() => onResource(def.key, [])}
            trigger={
              <SplitTrigger active={active} ariaLabel={label} clearLabel={`${t("monitoring.filter.clear")} ${label}`} onClear={() => onResource(def.key, [])}
                buttonClass={cn("inline-flex items-center gap-1.5 border text-tiny font-medium transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring", compact ? "h-7 rounded-lg px-2" : "h-8 rounded-xl px-2.5", active ? "rounded-r-none border-r-0 border-brand/40 bg-sage-100/75 text-brand-600" : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink")}
                clearClass={cn("inline-flex items-center justify-center border border-brand/40 bg-sage-100/75 text-brand-600 transition-colors hover:bg-sage-100", compact ? "h-7 w-6 rounded-r-lg" : "h-8 w-7 rounded-r-xl")}>
                <Icon className={cn("h-3.5 w-3.5 flex-none", active ? "text-brand-600" : "text-ink-4")} aria-hidden="true" />
                <span className="max-w-[140px] truncate">{!active ? label : ids.length === 1 ? `${label}: ${firstName}` : `${label}: ${ids.length}`}</span>
                <ChevronDown className="h-3 w-3 opacity-60" aria-hidden="true" />
              </SplitTrigger>
            }
          >
            <CheckList items={options} selected={new Set(ids)} onToggle={(id) => onResource(def.key, toggleItem(ids, id))} />
          </FilterPopover>
        );
      })}
      <FilterPopover widthClass="w-[min(292px,calc(100vw-16px))]" trigger={<PopoverTrigger asChild><button type="button" className={cn("inline-flex items-center gap-1 border border-dashed border-line-2 bg-surface text-tiny font-medium text-ink-3 transition-colors duration-150 hover:border-brand/50 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring", compact ? "h-7 rounded-lg px-2" : "h-8 rounded-xl px-2.5")}><Tag className="h-3 w-3" aria-hidden="true" /><span>{t("monitoring.filter.addLabel")}</span></button></PopoverTrigger>}>
        <LabelFilterBody facets={facets} labels={labels} onChange={onLabels} />
      </FilterPopover>
      {labelEntries.map(({ key, value }) => (
        <Badge key={`${key}=${value}`} variant="brand" className="gap-1 pl-2 pr-1 font-mono text-[11px]"><span className="max-w-[160px] truncate">{key}={value}</span><button type="button" aria-label={`${key}=${value}`} onClick={() => onLabels(toggleLabel(labels, key, value))} className="rounded-full p-0.5 transition-colors hover:bg-brand-500/15"><X className="h-2.5 w-2.5" aria-hidden="true" /></button></Badge>
      ))}
    </>
  );
}

function TabbedFilterBody({ tabs, targets, facets, selected, labels, onResource, onLabels }: SharedFilterProps & { tabs: FilterTabKey[] }) {
  const { t } = useI18n();
  const [tab, setTab] = useState<FilterTabKey>(tabs[0] ?? "machine");
  const resolved = tabs.includes(tab) ? tab : (tabs[0] ?? "machine");
  const labelCount = Object.values(labels ?? {}).reduce((a, v) => a + v.length, 0);
  const activeDef = RESOURCES.find((d) => d.key === resolved);
  return (
    <>
      {tabs.length > 1 ? (
        <div className="flex items-center gap-1 overflow-x-auto border-b border-line-soft px-2 py-1.5 strip-scroll">
          {tabs.map((key) => { const def = RESOURCES.find((d) => d.key === key); const count = def ? selected[def.key].length : labelCount; return <button key={key} type="button" onClick={() => setTab(key)} className={cn("inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-[11px] font-medium transition-colors duration-150", resolved === key ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:bg-surface-2 hover:text-ink")}><span>{t(def ? def.labelKey : "monitoring.filter.labels")}</span>{count > 0 ? <span className={cn("font-mono text-[10px]", resolved === key ? "text-on-brand/90" : "text-brand-600")}>{count}</span> : null}</button>; })}
        </div>
      ) : null}
      {activeDef ? <CheckList items={targets[activeDef.catalogKey] ?? []} selected={new Set(selected[activeDef.key])} onToggle={(id) => onResource(activeDef.key, toggleItem(selected[activeDef.key], id))} /> : <LabelFilterBody facets={facets} labels={labels} onChange={onLabels} />}
    </>
  );
}

/** Grafana-style dashboard filter bar for clusters, environments, machines, apps, and labels. */
export function MonitoringFilterBar({ targets, value, onChange, labelFacets = [] }: { targets: TargetCatalog; value: MonitoringFilterState; onChange: (next: MonitoringFilterState) => void; labelFacets?: MetricLabelFacet[] }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] border border-line bg-surface px-3 py-2">
      <div className="flex min-w-0 flex-wrap items-center gap-1.5"><FilterControlsRow defs={activeResources(targets)} targets={targets} facets={labelFacets} {...stateHandlers(value, onChange, true)} /></div>
      {!isMonitoringFilterEmpty(value) ? <Button type="button" size="sm" variant="ghost" onClick={() => onChange({})} className="text-ink-3 hover:text-ink"><RotateCcw className="h-3 w-3" aria-hidden="true" />{t("monitoring.filter.clear")}</Button> : null}
    </div>
  );
}

/** Zone-level Grafana-style filter pill placed in the Console default Monitoring zone header. */
export function MonitoringZoneFilterPopover({ targets, value, onChange, labelFacets = [] }: { targets: TargetCatalog; value: MonitoringFilterState; onChange: (next: MonitoringFilterState) => void; labelFacets?: MetricLabelFacet[] }) {
  const { t } = useI18n();
  const count = countMonitoringFilters(value);
  const active = count > 0;
  return (
    <FilterPopover align="end" widthClass="w-[min(310px,calc(100vw-16px))]" count={count} onClear={() => onChange({})} trigger={
      <SplitTrigger active={active} ariaLabel={t("monitoring.filter.button")} clearLabel={t("monitoring.filter.clear")} onClear={() => onChange({})} iconSize="h-2.5 w-2.5"
        buttonClass={cn("console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium focus-visible:outline-none focus-visible:shadow-ring", active ? "rounded-r-none pr-1.5 text-brand-600" : "text-ink-2")}
        clearClass="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center justify-center rounded-r-pill pl-1 pr-1.5 text-brand-600 hover:text-ink">
        <Filter className={cn("h-3 w-3", active ? "text-brand-600" : "text-ink-4")} aria-hidden="true" />
        <span>{active ? `${t("monitoring.filter.button")} · ${count}` : t("monitoring.filter.button")}</span>
      </SplitTrigger>
    }>
      <TabbedFilterBody tabs={[...activeResources(targets).map((d) => d.key), "label"]} targets={targets} facets={labelFacets} {...stateHandlers(value, onChange)} />
    </FilterPopover>
  );
}

/** Inline quick-filter trigger embedded in MonitoringPanelCard headers. */
export function PanelFilterPopover({ panel, targets, labelFacets = [], onFilterChange, alwaysVisible = false }: {
  panel: Pick<MonitoringPanelConfig, "metric" | "targetKind" | "targetId" | "targetIds" | "labels">; targets: TargetCatalog; labelFacets?: MetricLabelFacet[]; onFilterChange: (patch: MonitoringPanelFilterPatch) => void; alwaysVisible?: boolean;
}) {
  const { t } = useI18n();
  const session = useOptionalSession();
  const ws = session?.config.workspaceId ?? "";
  const [open, setOpen] = useState(false);
  const metricFacets = useMonitoringLabels(session?.config ?? { baseUrl: "", token: "", workspaceId: "" }, ws, open && Boolean(ws && session?.can("infra.read") && panel.metric?.trim()), 0, { metric: panel.metric?.trim() || undefined, targetKind: panel.targetKind === "all" ? undefined : panel.targetKind });
  const [selectedIds, count] = [getPanelTargetIds(panel), countPanelFilters(panel)];
  const selected = useMemo(() => splitTargetIds(targets, panel.targetKind, selectedIds), [targets, panel.targetKind, selectedIds]);
  return (
    <FilterPopover open={open} onOpenChange={setOpen} align="end" widthClass="w-[min(300px,calc(100vw-16px))]" count={count} onClear={() => onFilterChange({ targetIds: undefined, labels: undefined })}
      trigger={<PopoverTrigger asChild><Button type="button" size="icon-xs" variant="ghost" aria-label={t("monitoring.filter.panel")} title={t("monitoring.filter.panel")} className={cn("transition-opacity duration-150", count > 0 ? "bg-sage-100 text-brand-600 opacity-100 hover:bg-sage-100/90" : alwaysVisible ? "text-ink-4 hover:text-ink" : "text-ink-4 opacity-0 hover:text-ink focus-visible:opacity-100 group-hover/panel:opacity-100 group-hover/widget:opacity-100 [@media(hover:none)]:opacity-100")}><Filter className="h-3 w-3" aria-hidden="true" /></Button></PopoverTrigger>}>
      <TabbedFilterBody tabs={[...resourcesFor(panel.targetKind, targets).map((d) => d.key), "label"]} targets={targets} facets={metricFacets.length > 0 ? metricFacets : labelFacets} selected={selected} labels={panel.labels} onResource={(k, ids) => onFilterChange({ targetIds: mergeGroup(panel.targetKind, selected, k, ids), labels: panel.labels })} onLabels={(labels) => onFilterChange({ targetIds: selectedIds, labels })} />
    </FilterPopover>
  );
}

/** Multi-select picker + label filter section embedded directly in MonitoringPanelSheet. */
export function PanelSheetTargetFilter({ targetKind, targetIds, labels, targets, labelFacets, onChangeTargets, onChangeLabels }: {
  targetKind: MonitoringTargetKind; targetIds: string[]; labels?: Record<string, string[]>; targets: TargetCatalog; labelFacets: MetricLabelFacet[]; onChangeTargets: (nextIds: string[]) => void; onChangeLabels: (nextLabels: LabelsMap) => void;
}) {
  const selected = useMemo(() => splitTargetIds(targets, targetKind, targetIds), [targets, targetKind, targetIds]);
  return <div className="flex flex-wrap items-center gap-1.5"><FilterControlsRow defs={resourcesFor(targetKind, targets)} targets={targets} selected={selected} labels={labels} facets={labelFacets} compact onResource={(k, ids) => onChangeTargets(mergeGroup(targetKind, selected, k, ids))} onLabels={onChangeLabels} /></div>;
}
