import { useMemo, useState, type ReactNode } from "react";
import { Boxes, ChevronDown, Filter, Layers, Package, Plus, RotateCcw, Server, Tag, X } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Command, CommandGroup, CommandItem, CommandList } from "@/components/ui/command";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { cn } from "@/lib/cn";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { useI18n } from "@/lib/i18n";
import type { MetricLabelFacet } from "@/lib/monitoring";
import { useOptionalSession } from "@/lib/session";
import {
  countMonitoringFilters,
  countPanelFilters,
  getPanelTargetIds,
  isMonitoringFilterEmpty,
  normalizeFilterIdList,
  normalizeFilterLabels,
  type MonitoringFilterState,
  type MonitoringPanelConfig,
  type MonitoringPanelFilterPatch,
  type MonitoringTargetKind,
} from "@/lib/monitoringPanels";

export interface FilterTargetOption {
  id: string;
  name: string;
}

export interface MonitoringTargetCatalog {
  machines: FilterTargetOption[];
  clusters: FilterTargetOption[];
  environments?: FilterTargetOption[];
  apps: FilterTargetOption[];
}

type FilterTabKey = "cluster" | "environment" | "machine" | "app" | "label";

function toggleInList(list: string[], id: string): string[] {
  return list.includes(id) ? list.filter((item) => item !== id) : [...list, id];
}

function toggleLabelValue(
  current: Record<string, string[]> | undefined,
  key: string,
  value: string,
): Record<string, string[]> | undefined {
  const k = key.trim();
  const v = value.trim();
  if (!k || !v) return current;
  const existing = current?.[k] ?? [];
  const nextVals = existing.includes(v) ? existing.filter((item) => item !== v) : [...existing, v];
  const next: Record<string, string[]> = { ...(current ?? {}) };
  if (nextVals.length > 0) {
    next[k] = nextVals;
  } else {
    delete next[k];
  }
  return Object.keys(next).length > 0 ? next : undefined;
}

/**
 * Searchable multi-select checklist used inside filter popovers and the panel configurator.
 */
function TargetChecklist({
  options,
  selectedIds,
  onChange,
  emptyLabel,
  searchPlaceholder,
}: {
  options: FilterTargetOption[];
  selectedIds: string[];
  onChange: (nextIds: string[]) => void;
  emptyLabel: string;
  searchPlaceholder: string;
}) {
  const selectedSet = useMemo(() => new Set(selectedIds), [selectedIds]);
  const [query, setQuery] = useState("");

  const filtered = useMemo(() => {
    const kw = query.trim().toLowerCase();
    if (!kw) return options;
    return options.filter((opt) => opt.name.toLowerCase().includes(kw) || opt.id.toLowerCase().includes(kw));
  }, [options, query]);

  return (
    <Command shouldFilter={false} className="bg-transparent">
      <div className="border-b border-line-soft px-2 py-1.5">
        <Input
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder={searchPlaceholder}
          className="h-7 border-line-soft bg-surface-2 px-2 text-tiny"
        />
      </div>
      <CommandList className="max-h-[210px] p-1">
        {filtered.length === 0 ? (
          <div className="py-5 text-center text-tiny text-ink-4">{emptyLabel}</div>
        ) : (
          <CommandGroup>
            {filtered.map((item) => {
              const checked = selectedSet.has(item.id);
              return (
                <CommandItem
                  key={item.id}
                  value={item.id}
                  onSelect={() => onChange(toggleInList(selectedIds, item.id))}
                  className="flex items-center gap-2 rounded-lg px-2 py-1.5 text-small"
                >
                  <Checkbox checked={checked} tabIndex={-1} aria-hidden="true" />
                  <span className="min-w-0 flex-1 truncate text-ink">{item.name}</span>
                </CommandItem>
              );
            })}
          </CommandGroup>
        )}
      </CommandList>
    </Command>
  );
}

/**
 * Compact searchable key/value label filter editor shared across filter bars, popovers, and the panel sheet.
 */
function LabelFilterBody({
  facets,
  labels,
  onChange,
}: {
  facets: MetricLabelFacet[];
  labels?: Record<string, string[]>;
  onChange: (next: Record<string, string[]> | undefined) => void;
}) {
  const { t } = useI18n();
  const [activeKey, setActiveKey] = useState<string>(() => facets[0]?.key ?? "");
  const [expr, setExpr] = useState("");
  const [valQuery, setValQuery] = useState("");

  const allKeys = useMemo(() => {
    const set = new Set<string>();
    for (const f of facets) set.add(f.key);
    for (const k of Object.keys(labels ?? {})) set.add(k);
    return Array.from(set);
  }, [facets, labels]);

  const resolvedKey = activeKey && allKeys.includes(activeKey) ? activeKey : allKeys[0] ?? "";
  const activeFacet = facets.find((f) => f.key === resolvedKey);
  const valueChoices = useMemo(() => {
    const set = new Set<string>(activeFacet?.values ?? []);
    for (const v of labels?.[resolvedKey] ?? []) set.add(v);
    const list = Array.from(set);
    const kw = valQuery.trim().toLowerCase();
    if (!kw) return list;
    return list.filter((v) => v.toLowerCase().includes(kw));
  }, [activeFacet, labels, resolvedKey, valQuery]);

  const commitExpression = () => {
    const raw = expr.trim();
    if (!raw) return;
    const eq = raw.indexOf("=");
    if (eq > 0 && eq < raw.length - 1) {
      const k = raw.slice(0, eq).trim();
      const v = raw.slice(eq + 1).trim();
      if (k && v) {
        onChange(toggleLabelValue(labels, k, v));
        setActiveKey(k);
        setExpr("");
      }
      return;
    }
    if (resolvedKey) {
      onChange(toggleLabelValue(labels, resolvedKey, raw));
      setExpr("");
    }
  };

  const selectedSet = new Set(labels?.[resolvedKey] ?? []);

  return (
    <div className="flex flex-col gap-2 p-2">
      <div className="flex items-center gap-1.5">
        <Input
          value={expr}
          onChange={(e) => setExpr(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              commitExpression();
            }
          }}
          placeholder={t("monitoring.filter.labelPlaceholder")}
          className="h-7 flex-1 font-mono text-tiny"
        />
        <Button
          type="button"
          size="icon-xs"
          variant="outline"
          disabled={!expr.trim()}
          aria-label={t("monitoring.filter.addLabel")}
          onClick={commitExpression}
        >
          <Plus className="h-3 w-3" aria-hidden="true" />
        </Button>
      </div>

      {allKeys.length > 0 ? (
        <>
          <div className="flex flex-wrap gap-1">
            {allKeys.slice(0, 12).map((key) => {
              const count = labels?.[key]?.length ?? 0;
              const active = key === resolvedKey;
              return (
                <button
                  key={key}
                  type="button"
                  onClick={() => setActiveKey(key)}
                  className={cn(
                    "inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-[11px] transition-colors duration-150",
                    active
                      ? "border-brand bg-sage-100 text-brand-600"
                      : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                  )}
                >
                  <span>{key}</span>
                  {count > 0 ? <span className="font-semibold text-brand-600">·{count}</span> : null}
                </button>
              );
            })}
          </div>

          {resolvedKey ? (
            <div className="flex flex-col gap-1 rounded-lg border border-line-soft bg-surface-2/60 p-1.5">
              {(activeFacet?.values.length ?? 0) > 6 ? (
                <Input
                  value={valQuery}
                  onChange={(e) => setValQuery(e.target.value)}
                  placeholder={t("monitoring.filter.search")}
                  className="h-6 bg-surface px-2 text-tiny"
                />
              ) : null}
              <div className="max-h-[140px] overflow-y-auto">
                {valueChoices.length === 0 ? (
                  <div className="py-3 text-center text-tiny text-ink-4">{t("monitoring.filter.empty")}</div>
                ) : (
                  valueChoices.map((val) => {
                    const checked = selectedSet.has(val);
                    return (
                      <button
                        key={val}
                        type="button"
                        onClick={() => onChange(toggleLabelValue(labels, resolvedKey, val))}
                        className="flex w-full items-center gap-2 rounded-md px-1.5 py-1 text-left text-tiny transition-colors hover:bg-surface"
                      >
                        <Checkbox checked={checked} tabIndex={-1} aria-hidden="true" />
                        <span className="min-w-0 flex-1 truncate font-mono text-ink">{val}</span>
                      </button>
                    );
                  })
                )}
              </div>
            </div>
          ) : null}
        </>
      ) : null}
    </div>
  );
}

/**
 * Multi-select resource pill (Cluster / Machine / App) used in Grafana-style filter bars.
 */
export function ResourceMultiSelect({
  label,
  icon,
  options,
  selectedIds,
  onChange,
  compact = false,
}: {
  label: string;
  icon: ReactNode;
  options: FilterTargetOption[];
  selectedIds: string[];
  onChange: (nextIds: string[]) => void;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const selectedOptions = useMemo(() => {
    const byId = new Map(options.map((o) => [o.id, o.name]));
    return selectedIds.map((id) => byId.get(id) ?? id.slice(0, 8));
  }, [options, selectedIds]);

  const active = selectedIds.length > 0;
  const summaryText =
    selectedOptions.length === 0
      ? label
      : selectedOptions.length === 1
        ? `${label}: ${selectedOptions[0]}`
        : `${label}: ${selectedOptions.length}`;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <div className="inline-flex items-center">
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label={label}
            className={cn(
              "inline-flex items-center gap-1.5 border text-tiny font-medium transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
              compact ? "h-7 rounded-lg px-2" : "h-8 rounded-xl px-2.5",
              active
                ? "border-brand/40 bg-sage-100/75 text-brand-600"
                : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
              active && "rounded-r-none border-r-0",
            )}
          >
            <span className={cn("flex-none", active ? "text-brand-600" : "text-ink-4")}>{icon}</span>
            <span className="max-w-[140px] truncate">{summaryText}</span>
            <ChevronDown className="h-3 w-3 opacity-60" aria-hidden="true" />
          </button>
        </PopoverTrigger>
        {active ? (
          <button
            type="button"
            aria-label={`${t("monitoring.filter.clear")} ${label}`}
            onClick={() => onChange([])}
            className={cn(
              "inline-flex items-center justify-center border border-brand/40 bg-sage-100/75 text-brand-600 transition-colors hover:bg-sage-100",
              compact ? "h-7 w-6 rounded-r-lg" : "h-8 w-7 rounded-r-xl",
            )}
          >
            <X className="h-3 w-3" aria-hidden="true" />
          </button>
        ) : null}
      </div>

      <PopoverContent align="start" className="w-[248px] p-0">
        <TargetChecklist
          options={options}
          selectedIds={selectedIds}
          onChange={onChange}
          emptyLabel={t("monitoring.filter.empty")}
          searchPlaceholder={t("monitoring.filter.search")}
        />
        {active ? (
          <div className="flex items-center justify-between border-t border-line-soft px-2.5 py-1.5">
            <span className="text-micro text-ink-3">
              {t("monitoring.filter.selectedCount", { count: selectedIds.length })}
            </span>
            <button
              type="button"
              onClick={() => onChange([])}
              className="text-micro font-medium text-brand-600 hover:underline"
            >
              {t("monitoring.filter.clear")}
            </button>
          </div>
        ) : null}
      </PopoverContent>
    </Popover>
  );
}

/**
 * Renders active key=value label filter chips cleanly with inline removal.
 */
export function ActiveLabelChips({
  labels,
  onRemove,
}: {
  labels?: Record<string, string[]>;
  onRemove: (key: string, value: string) => void;
}) {
  const entries = useMemo(() => {
    if (!labels) return [];
    const list: { key: string; value: string }[] = [];
    for (const [key, vals] of Object.entries(labels)) {
      for (const value of vals) {
        list.push({ key, value });
      }
    }
    return list;
  }, [labels]);

  if (entries.length === 0) return null;

  return (
    <>
      {entries.map(({ key, value }) => (
        <Badge key={`${key}=${value}`} variant="brand" className="gap-1 pl-2 pr-1 font-mono text-[11px]">
          <span className="max-w-[160px] truncate">
            {key}={value}
          </span>
          <button
            type="button"
            aria-label={`${key}=${value}`}
            onClick={() => onRemove(key, value)}
            className="rounded-full p-0.5 transition-colors hover:bg-brand-500/15"
          >
            <X className="h-2.5 w-2.5" aria-hidden="true" />
          </button>
        </Badge>
      ))}
    </>
  );
}

/**
 * Grafana-style dashboard filter bar providing workspace-wide filtering over
 * clusters, machines, apps, and arbitrary metric labels.
 */
export function MonitoringFilterBar({
  targets,
  value,
  onChange,
  labelFacets = [],
}: {
  targets: MonitoringTargetCatalog;
  value: MonitoringFilterState;
  onChange: (next: MonitoringFilterState) => void;
  labelFacets?: MetricLabelFacet[];
}) {
  const { t } = useI18n();
  const [labelPopoverOpen, setLabelPopoverOpen] = useState(false);
  const empty = isMonitoringFilterEmpty(value);

  const update = (patch: Partial<MonitoringFilterState>) => {
    const next: MonitoringFilterState = { ...value, ...patch };
    onChange({
      clusterIds: next.clusterIds?.length ? normalizeFilterIdList(next.clusterIds) : undefined,
      environmentIds: next.environmentIds?.length ? normalizeFilterIdList(next.environmentIds) : undefined,
      machineIds: next.machineIds?.length ? normalizeFilterIdList(next.machineIds) : undefined,
      appIds: next.appIds?.length ? normalizeFilterIdList(next.appIds) : undefined,
      labels: normalizeFilterLabels(next.labels),
    });
  };

  return (
    <div className="flex flex-wrap items-center justify-between gap-2 rounded-[14px] border border-line bg-surface px-3 py-2">
      <div className="flex min-w-0 flex-wrap items-center gap-1.5">
        <ResourceMultiSelect
          label={t("monitoring.filter.clusters")}
          icon={<Layers className="h-3.5 w-3.5" aria-hidden="true" />}
          options={targets.clusters}
          selectedIds={value.clusterIds ?? []}
          onChange={(clusterIds) => update({ clusterIds })}
        />
        {targets.environments ? (
          <ResourceMultiSelect
            label={t("monitoring.filter.environments")}
            icon={<Boxes className="h-3.5 w-3.5" aria-hidden="true" />}
            options={targets.environments}
            selectedIds={value.environmentIds ?? []}
            onChange={(environmentIds) => update({ environmentIds })}
          />
        ) : null}
        <ResourceMultiSelect
          label={t("monitoring.filter.machines")}
          icon={<Server className="h-3.5 w-3.5" aria-hidden="true" />}
          options={targets.machines}
          selectedIds={value.machineIds ?? []}
          onChange={(machineIds) => update({ machineIds })}
        />
        <ResourceMultiSelect
          label={t("monitoring.filter.apps")}
          icon={<Package className="h-3.5 w-3.5" aria-hidden="true" />}
          options={targets.apps}
          selectedIds={value.appIds ?? []}
          onChange={(appIds) => update({ appIds })}
        />

        <Popover open={labelPopoverOpen} onOpenChange={setLabelPopoverOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="inline-flex h-8 items-center gap-1 rounded-xl border border-dashed border-line-2 bg-surface px-2.5 text-tiny font-medium text-ink-3 transition-colors duration-150 hover:border-brand/50 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
            >
              <Tag className="h-3 w-3" aria-hidden="true" />
              <span>{t("monitoring.filter.addLabel")}</span>
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" className="w-[min(292px,calc(100vw-16px))] p-0">
            <LabelFilterBody
              facets={labelFacets}
              labels={value.labels}
              onChange={(labels) => update({ labels })}
            />
          </PopoverContent>
        </Popover>

        <ActiveLabelChips
          labels={value.labels}
          onRemove={(k, v) => update({ labels: toggleLabelValue(value.labels, k, v) })}
        />
      </div>

      <div className="flex flex-none items-center gap-1.5">
        {!empty ? (
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => onChange({})}
            className="text-ink-3 hover:text-ink"
          >
            <RotateCcw className="h-3 w-3" aria-hidden="true" />
            {t("monitoring.filter.clear")}
          </Button>
        ) : null}
      </div>
    </div>
  );
}

/**
 * Compact popover filter shared by individual monitoring cards and the default Console Monitoring zone.
 */
function TabbedFilterPopoverContent({
  allowedTabs,
  targets,
  labelFacets,
  clusterIds,
  environmentIds,
  machineIds,
  appIds,
  labels,
  onChangeClusters,
  onChangeEnvironments,
  onChangeMachines,
  onChangeApps,
  onChangeLabels,
  onClearAll,
  totalCount,
}: {
  allowedTabs: FilterTabKey[];
  targets: MonitoringTargetCatalog;
  labelFacets: MetricLabelFacet[];
  clusterIds: string[];
  environmentIds: string[];
  machineIds: string[];
  appIds: string[];
  labels?: Record<string, string[]>;
  onChangeClusters: (ids: string[]) => void;
  onChangeEnvironments: (ids: string[]) => void;
  onChangeMachines: (ids: string[]) => void;
  onChangeApps: (ids: string[]) => void;
  onChangeLabels: (next: Record<string, string[]> | undefined) => void;
  onClearAll: () => void;
  totalCount: number;
}) {
  const { t } = useI18n();
  const [tab, setTab] = useState<FilterTabKey>(allowedTabs[0] ?? "machine");

  const resolvedTab = allowedTabs.includes(tab) ? tab : allowedTabs[0] ?? "machine";
  const labelCount = Object.values(labels ?? {}).reduce((acc, vals) => acc + vals.length, 0);

  const tabMeta: Record<FilterTabKey, { label: string; count: number }> = {
    cluster: { label: t("monitoring.filter.clusters"), count: clusterIds.length },
    environment: { label: t("monitoring.filter.environments"), count: environmentIds.length },
    machine: { label: t("monitoring.filter.machines"), count: machineIds.length },
    app: { label: t("monitoring.filter.apps"), count: appIds.length },
    label: { label: t("monitoring.filter.labels"), count: labelCount },
  };

  return (
    <div className="flex flex-col">
      {allowedTabs.length > 1 ? (
        <div className="flex items-center gap-1 overflow-x-auto border-b border-line-soft px-2 py-1.5 strip-scroll">
          {allowedTabs.map((key) => {
            const active = resolvedTab === key;
            const meta = tabMeta[key];
            return (
              <button
                key={key}
                type="button"
                onClick={() => setTab(key)}
                className={cn(
                  "inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1 text-[11px] font-medium transition-colors duration-150",
                  active ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:bg-surface-2 hover:text-ink",
                )}
              >
                <span>{meta.label}</span>
                {meta.count > 0 ? (
                  <span className={cn("font-mono text-[10px]", active ? "text-on-brand/90" : "text-brand-600")}>
                    {meta.count}
                  </span>
                ) : null}
              </button>
            );
          })}
        </div>
      ) : null}

      {resolvedTab === "cluster" ? (
        <TargetChecklist
          options={targets.clusters}
          selectedIds={clusterIds}
          onChange={onChangeClusters}
          emptyLabel={t("monitoring.filter.empty")}
          searchPlaceholder={t("monitoring.filter.search")}
        />
      ) : resolvedTab === "environment" ? (
        <TargetChecklist
          options={targets.environments ?? []}
          selectedIds={environmentIds}
          onChange={onChangeEnvironments}
          emptyLabel={t("monitoring.filter.empty")}
          searchPlaceholder={t("monitoring.filter.search")}
        />
      ) : resolvedTab === "machine" ? (
        <TargetChecklist
          options={targets.machines}
          selectedIds={machineIds}
          onChange={onChangeMachines}
          emptyLabel={t("monitoring.filter.empty")}
          searchPlaceholder={t("monitoring.filter.search")}
        />
      ) : resolvedTab === "app" ? (
        <TargetChecklist
          options={targets.apps}
          selectedIds={appIds}
          onChange={onChangeApps}
          emptyLabel={t("monitoring.filter.empty")}
          searchPlaceholder={t("monitoring.filter.search")}
        />
      ) : (
        <LabelFilterBody facets={labelFacets} labels={labels} onChange={onChangeLabels} />
      )}

      {totalCount > 0 ? (
        <div className="flex items-center justify-between border-t border-line-soft px-2.5 py-1.5">
          <span className="text-micro text-ink-3">
            {t("monitoring.filter.selectedCount", { count: totalCount })}
          </span>
          <button
            type="button"
            onClick={onClearAll}
            className="text-micro font-medium text-brand-600 hover:underline"
          >
            {t("monitoring.filter.clear")}
          </button>
        </div>
      ) : null}
    </div>
  );
}

/**
 * Zone-level Grafana-style filter pill placed in the Console default Monitoring zone header.
 */
export function MonitoringZoneFilterPopover({
  targets,
  value,
  onChange,
  labelFacets = [],
}: {
  targets: MonitoringTargetCatalog;
  value: MonitoringFilterState;
  onChange: (next: MonitoringFilterState) => void;
  labelFacets?: MetricLabelFacet[];
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const count = countMonitoringFilters(value);
  const active = count > 0;

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <div className="inline-flex items-center">
        <PopoverTrigger asChild>
          <button
            type="button"
            aria-label={t("monitoring.filter.button")}
            className={cn(
              "console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium focus-visible:outline-none focus-visible:shadow-ring",
              active ? "text-brand-600" : "text-ink-2",
              active && "rounded-r-none pr-1.5",
            )}
          >
            <Filter className={cn("h-3 w-3", active ? "text-brand-600" : "text-ink-4")} aria-hidden="true" />
            <span>{active ? `${t("monitoring.filter.button")} · ${count}` : t("monitoring.filter.button")}</span>
          </button>
        </PopoverTrigger>
        {active ? (
          <button
            type="button"
            aria-label={t("monitoring.filter.clear")}
            onClick={() => onChange({})}
            className="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center justify-center rounded-r-pill pl-1 pr-1.5 text-brand-600 hover:text-ink"
          >
            <X className="h-2.5 w-2.5" aria-hidden="true" />
          </button>
        ) : null}
      </div>

      <PopoverContent align="end" className="w-[min(310px,calc(100vw-16px))] p-0">
        <TabbedFilterPopoverContent
          allowedTabs={targets.environments ? ["cluster", "environment", "machine", "app", "label"] : ["cluster", "machine", "app", "label"]}
          targets={targets}
          labelFacets={labelFacets}
          clusterIds={value.clusterIds ?? []}
          environmentIds={value.environmentIds ?? []}
          machineIds={value.machineIds ?? []}
          appIds={value.appIds ?? []}
          labels={value.labels}
          onChangeClusters={(clusterIds) => onChange({ ...value, clusterIds })}
          onChangeEnvironments={(environmentIds) => onChange({ ...value, environmentIds })}
          onChangeMachines={(machineIds) => onChange({ ...value, machineIds })}
          onChangeApps={(appIds) => onChange({ ...value, appIds })}
          onChangeLabels={(labels) => onChange({ ...value, labels })}
          onClearAll={() => onChange({})}
          totalCount={count}
        />
      </PopoverContent>
    </Popover>
  );
}

/**
 * Inline quick-filter trigger embedded in MonitoringPanelCard headers so every card can be
 * filtered in place by target resources and labels.
 */
export function PanelFilterPopover({
  panel,
  targets,
  labelFacets = [],
  onFilterChange,
  alwaysVisible = false,
}: {
  panel: Pick<MonitoringPanelConfig, "metric" | "targetKind" | "targetId" | "targetIds" | "labels">;
  targets: MonitoringTargetCatalog;
  labelFacets?: MetricLabelFacet[];
  onFilterChange: (patch: MonitoringPanelFilterPatch) => void;
  alwaysVisible?: boolean;
}) {
  const { t } = useI18n();
  const session = useOptionalSession();
  const ws = session?.config.workspaceId ?? "";
  const canRead = session?.can("infra.read") ?? false;
  const [open, setOpen] = useState(false);

  const metricFacets = useMonitoringLabels(
    session?.config ?? { baseUrl: "", token: "", workspaceId: "" },
    ws,
    open && Boolean(ws && canRead && panel.metric?.trim()),
    0,
    {
      metric: panel.metric?.trim() || undefined,
      targetKind: panel.targetKind === "all" ? undefined : panel.targetKind,
    },
  );
  const effectiveLabelFacets = metricFacets.length > 0 ? metricFacets : labelFacets;

  const selectedIds = getPanelTargetIds(panel);
  const count = countPanelFilters(panel);
  const active = count > 0;

  const allowedTabs: FilterTabKey[] = useMemo(() => {
    if (panel.targetKind === "machine") return ["machine", "label"];
    if (panel.targetKind === "cluster") return ["cluster", "label"];
    if (panel.targetKind === "environment") return ["environment", "label"];
    if (panel.targetKind === "app" || panel.targetKind === "container") return ["app", "label"];
    if (panel.targetKind === "system") return ["label"];
    return targets.environments
      ? ["cluster", "environment", "machine", "app", "label"]
      : ["cluster", "machine", "app", "label"];
  }, [panel.targetKind, targets.environments]);

  const clusterSet = useMemo(() => new Set(targets.clusters.map((c) => c.id)), [targets.clusters]);
  const environmentSet = useMemo(
    () => new Set((targets.environments ?? []).map((e) => e.id)),
    [targets.environments],
  );
  const machineSet = useMemo(() => new Set(targets.machines.map((m) => m.id)), [targets.machines]);
  const appSet = useMemo(() => new Set(targets.apps.map((a) => a.id)), [targets.apps]);

  const clusterIds = panel.targetKind === "cluster" ? selectedIds : panel.targetKind === "all" ? selectedIds.filter((id) => clusterSet.has(id)) : [];
  const environmentIds =
    panel.targetKind === "environment"
      ? selectedIds
      : panel.targetKind === "all"
        ? selectedIds.filter((id) => environmentSet.has(id))
        : [];
  const machineIds = panel.targetKind === "machine" ? selectedIds : panel.targetKind === "all" ? selectedIds.filter((id) => machineSet.has(id)) : [];
  const appIds =
    panel.targetKind === "app" || panel.targetKind === "container"
      ? selectedIds
      : panel.targetKind === "all"
        ? selectedIds.filter((id) => appSet.has(id))
        : [];

  const updateTargetGroup = (kind: "cluster" | "environment" | "machine" | "app", nextGroupIds: string[]) => {
    if (panel.targetKind !== "all") {
      onFilterChange({ targetIds: nextGroupIds, labels: panel.labels });
      return;
    }
    const nextClusters = kind === "cluster" ? nextGroupIds : clusterIds;
    const nextEnvironments = kind === "environment" ? nextGroupIds : environmentIds;
    const nextMachines = kind === "machine" ? nextGroupIds : machineIds;
    const nextApps = kind === "app" ? nextGroupIds : appIds;
    onFilterChange({
      targetIds: normalizeFilterIdList([...nextClusters, ...nextEnvironments, ...nextMachines, ...nextApps]),
      labels: panel.labels,
    });
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          aria-label={t("monitoring.filter.panel")}
          title={t("monitoring.filter.panel")}
          className={cn(
            "transition-opacity duration-150",
            active
              ? "bg-sage-100 text-brand-600 opacity-100 hover:bg-sage-100/90"
              : alwaysVisible
                ? "text-ink-4 hover:text-ink"
                : "text-ink-4 opacity-0 hover:text-ink focus-visible:opacity-100 group-hover/panel:opacity-100 group-hover/widget:opacity-100 [@media(hover:none)]:opacity-100",
          )}
        >
          <Filter className="h-3 w-3" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[min(300px,calc(100vw-16px))] p-0">
        <TabbedFilterPopoverContent
          allowedTabs={allowedTabs}
          targets={targets}
          labelFacets={effectiveLabelFacets}
          clusterIds={clusterIds}
          environmentIds={environmentIds}
          machineIds={machineIds}
          appIds={appIds}
          labels={panel.labels}
          onChangeClusters={(ids) => updateTargetGroup("cluster", ids)}
          onChangeEnvironments={(ids) => updateTargetGroup("environment", ids)}
          onChangeMachines={(ids) => updateTargetGroup("machine", ids)}
          onChangeApps={(ids) => updateTargetGroup("app", ids)}
          onChangeLabels={(labels) => onFilterChange({ targetIds: selectedIds, labels })}
          onClearAll={() => onFilterChange({ targetIds: undefined, labels: undefined })}
          totalCount={count}
        />
      </PopoverContent>
    </Popover>
  );
}

/**
 * Multi-select picker + label filter section embedded directly in MonitoringPanelSheet.
 */
export function PanelSheetTargetFilter({
  targetKind,
  targetIds,
  labels,
  targets,
  labelFacets,
  onChangeTargets,
  onChangeLabels,
}: {
  targetKind: MonitoringTargetKind;
  targetIds: string[];
  labels?: Record<string, string[]>;
  targets: MonitoringTargetCatalog;
  labelFacets: MetricLabelFacet[];
  onChangeTargets: (nextIds: string[]) => void;
  onChangeLabels: (nextLabels: Record<string, string[]> | undefined) => void;
}) {
  const { t } = useI18n();
  const [labelOpen, setLabelOpen] = useState(false);

  const clusterSet = useMemo(() => new Set(targets.clusters.map((c) => c.id)), [targets.clusters]);
  const environmentSet = useMemo(
    () => new Set((targets.environments ?? []).map((e) => e.id)),
    [targets.environments],
  );
  const machineSet = useMemo(() => new Set(targets.machines.map((m) => m.id)), [targets.machines]);
  const appSet = useMemo(() => new Set(targets.apps.map((a) => a.id)), [targets.apps]);

  const singleOptions = useMemo(() => {
    if (targetKind === "machine") return targets.machines;
    if (targetKind === "cluster") return targets.clusters;
    if (targetKind === "environment") return targets.environments ?? [];
    if (targetKind === "app" || targetKind === "container") return targets.apps;
    return [];
  }, [targetKind, targets]);

  const singleLabel =
    targetKind === "machine"
      ? t("monitoring.filter.machines")
      : targetKind === "cluster"
        ? t("monitoring.filter.clusters")
        : targetKind === "environment"
          ? t("monitoring.filter.environments")
          : t("monitoring.filter.apps");

  return (
    <div className="flex flex-col gap-2">
      {targetKind === "all" ? (
        <div className="flex flex-wrap items-center gap-1.5">
          <ResourceMultiSelect
            label={t("monitoring.filter.clusters")}
            icon={<Layers className="h-3.5 w-3.5" aria-hidden="true" />}
            options={targets.clusters}
            selectedIds={targetIds.filter((id) => clusterSet.has(id))}
            onChange={(nextC) =>
              onChangeTargets(
                normalizeFilterIdList([
                  ...nextC,
                  ...targetIds.filter((id) => environmentSet.has(id)),
                  ...targetIds.filter((id) => machineSet.has(id)),
                  ...targetIds.filter((id) => appSet.has(id)),
                ]),
              )
            }
            compact
          />
          {targets.environments ? (
            <ResourceMultiSelect
              label={t("monitoring.filter.environments")}
              icon={<Boxes className="h-3.5 w-3.5" aria-hidden="true" />}
              options={targets.environments}
              selectedIds={targetIds.filter((id) => environmentSet.has(id))}
              onChange={(nextE) =>
                onChangeTargets(
                  normalizeFilterIdList([
                    ...targetIds.filter((id) => clusterSet.has(id)),
                    ...nextE,
                    ...targetIds.filter((id) => machineSet.has(id)),
                    ...targetIds.filter((id) => appSet.has(id)),
                  ]),
                )
              }
              compact
            />
          ) : null}
          <ResourceMultiSelect
            label={t("monitoring.filter.machines")}
            icon={<Server className="h-3.5 w-3.5" aria-hidden="true" />}
            options={targets.machines}
            selectedIds={targetIds.filter((id) => machineSet.has(id))}
            onChange={(nextM) =>
              onChangeTargets(
                normalizeFilterIdList([
                  ...targetIds.filter((id) => clusterSet.has(id)),
                  ...targetIds.filter((id) => environmentSet.has(id)),
                  ...nextM,
                  ...targetIds.filter((id) => appSet.has(id)),
                ]),
              )
            }
            compact
          />
          <ResourceMultiSelect
            label={t("monitoring.filter.apps")}
            icon={<Package className="h-3.5 w-3.5" aria-hidden="true" />}
            options={targets.apps}
            selectedIds={targetIds.filter((id) => appSet.has(id))}
            onChange={(nextA) =>
              onChangeTargets(
                normalizeFilterIdList([
                  ...targetIds.filter((id) => clusterSet.has(id)),
                  ...targetIds.filter((id) => environmentSet.has(id)),
                  ...targetIds.filter((id) => machineSet.has(id)),
                  ...nextA,
                ]),
              )
            }
            compact
          />
        </div>
      ) : targetKind === "system" ? null : (
        <div className="flex flex-wrap items-center gap-1.5">
          <ResourceMultiSelect
            label={singleLabel}
            icon={
              targetKind === "cluster" ? (
                <Layers className="h-3.5 w-3.5" aria-hidden="true" />
              ) : targetKind === "environment" ? (
                <Boxes className="h-3.5 w-3.5" aria-hidden="true" />
              ) : targetKind === "machine" ? (
                <Server className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <Package className="h-3.5 w-3.5" aria-hidden="true" />
              )
            }
            options={singleOptions}
            selectedIds={targetIds}
            onChange={onChangeTargets}
            compact
          />
        </div>
      )}

      <div className="flex flex-wrap items-center gap-1.5">
        <Popover open={labelOpen} onOpenChange={setLabelOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              className="inline-flex h-7 items-center gap-1 rounded-lg border border-dashed border-line-2 bg-surface px-2 text-tiny font-medium text-ink-3 transition-colors hover:border-brand/50 hover:text-ink"
            >
              <Tag className="h-3 w-3" aria-hidden="true" />
              <span>{t("monitoring.filter.addLabel")}</span>
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" className="w-[min(292px,calc(100vw-16px))] p-0">
            <LabelFilterBody facets={labelFacets} labels={labels} onChange={onChangeLabels} />
          </PopoverContent>
        </Popover>
        <ActiveLabelChips
          labels={labels}
          onRemove={(k, v) => onChangeLabels(toggleLabelValue(labels, k, v))}
        />
      </div>
    </div>
  );
}
