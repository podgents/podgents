import {
  ArrowUpDown,
  Bot,
  Filter,
  MessageSquare,
  Minus,
  Package,
  Plus,
  RotateCcw,
  Server,
  SlidersHorizontal,
  Sparkles,
} from "lucide-react";
import type { ComponentType } from "react";

import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { MonitoringZoneFilterPopover } from "@/components/monitoring/MonitoringFilterControls";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem } from "@/components/ui/menu";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Switch } from "@/components/ui/switch";
import { cn } from "@/lib/cn";
import {
  FOCUS_CATEGORY_KEYS,
  defaultPresetSettings,
  type FocusCategoryKey,
  type FocusFilter,
  type FocusSort,
  type InfraZoneFilter,
  type InfraZoneSort,
  type MonitoringZoneCategory,
  type OverviewZoneRange,
  type PresetZoneId,
  type PresetZoneSettings,
} from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import type { MessageKey } from "@/lib/messages";
import { isMonitoringFilterEmpty, type MonitoringRangePreset } from "@/lib/monitoringPanels";

const FOCUS_CATEGORY_META: Record<
  FocusCategoryKey,
  { labelKey: MessageKey; icon: ComponentType<{ className?: string }> }
> = {
  topics: { labelKey: "console.kind.topic", icon: MessageSquare },
  agents: { labelKey: "console.kind.agent", icon: Bot },
  apps: { labelKey: "console.kind.app", icon: Package },
  automations: { labelKey: "console.kind.automation", icon: Sparkles },
  infra: { labelKey: "console.module.infra", icon: Server },
};

const FOCUS_FILTERS: { value: FocusFilter; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "console.filter.all" },
  { value: "mine", labelKey: "console.filter.mine" },
  { value: "active", labelKey: "console.focus.filter.active" },
];

const FOCUS_SORTS: { value: FocusSort; labelKey: MessageKey }[] = [
  { value: "smart", labelKey: "console.focus.sort.smart" },
  { value: "recent", labelKey: "console.sort.recent" },
  { value: "status", labelKey: "console.sort.status" },
];

const MONITORING_CATEGORIES: { value: MonitoringZoneCategory; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "console.filter.all" },
  { value: "host", labelKey: "console.monitoring.cat.host" },
  { value: "cluster", labelKey: "console.monitoring.cat.cluster" },
  { value: "app", labelKey: "console.monitoring.cat.app" },
  { value: "probe", labelKey: "console.monitoring.cat.probe" },
];

const MONITORING_RANGES: readonly MonitoringRangePreset[] = ["15m", "1h", "6h", "24h", "7d"];

const INFRA_FILTERS: { value: InfraZoneFilter; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "console.filter.all" },
  { value: "attention", labelKey: "console.filter.attention" },
  { value: "apps", labelKey: "console.module.apps" },
  { value: "clusters", labelKey: "console.filter.clusters" },
  { value: "machines", labelKey: "console.filter.machines" },
];

const INFRA_SORTS: { value: InfraZoneSort; labelKey: MessageKey }[] = [
  { value: "health", labelKey: "console.sort.health" },
  { value: "name", labelKey: "console.sort.name" },
];

const OVERVIEW_RANGES: { value: OverviewZoneRange; labelKey: MessageKey }[] = [
  { value: "today", labelKey: "console.filter.today" },
  { value: "7d", labelKey: "console.filter.7d" },
  { value: "30d", labelKey: "console.filter.30d" },
];

/**
 * Compact header controls tailored to each non-editable preset zone.
 * Exposes lightweight filter, sort, range, and policy controls directly in place.
 */
export function PresetZoneControls({
  presetId,
  settings,
  onUpdateSettings,
  onOverviewRangeChange,
}: {
  presetId: PresetZoneId;
  settings: PresetZoneSettings;
  onUpdateSettings: (updater: (curr: PresetZoneSettings) => PresetZoneSettings) => void;
  onOverviewRangeChange?: (range: OverviewZoneRange) => void;
}) {
  const { t } = useI18n();
  const { machines, clusters, environments, apps, monitoringLabelFacets } = useConsoleData();

  if (presetId === "focus") {
    const focus = settings.focus;
    const activeSort = FOCUS_SORTS.find((s) => s.value === focus.sort) ?? FOCUS_SORTS[0]!;

    return (
      <div className="flex flex-wrap items-center gap-1">
        <div
          role="group"
          aria-label={t("console.filter")}
          className="console-inset-tile flex items-center gap-0.5 rounded-pill p-0.5"
        >
          {FOCUS_FILTERS.map((opt) => (
            <button
              key={opt.value}
              type="button"
              aria-pressed={focus.filter === opt.value}
              onClick={() =>
                onUpdateSettings((curr) => ({
                  ...curr,
                  focus: { ...curr.focus, filter: opt.value },
                }))
              }
              className={cn(
                "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
                focus.filter === opt.value ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {t(opt.labelKey)}
            </button>
          ))}
        </div>

        <Menu
          align="end"
          trigger={() => (
            <button
              type="button"
              aria-label={t("console.sort")}
              className="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
            >
              <ArrowUpDown className="h-3 w-3 text-ink-4" aria-hidden="true" />
              <span>{t(activeSort.labelKey)}</span>
            </button>
          )}
        >
          {({ close }) => (
            <>
              {FOCUS_SORTS.map((opt) => (
                <MenuItem
                  key={opt.value}
                  active={focus.sort === opt.value}
                  onSelect={() => {
                    onUpdateSettings((curr) => ({
                      ...curr,
                      focus: { ...curr.focus, sort: opt.value },
                    }));
                    close();
                  }}
                >
                  {t(opt.labelKey)}
                </MenuItem>
              ))}
            </>
          )}
        </Menu>

        <FocusPolicyPopover settings={settings} onUpdateSettings={onUpdateSettings} />
      </div>
    );
  }

  if (presetId === "monitoring") {
    const mon = settings.monitoring;
    const activeCat = MONITORING_CATEGORIES.find((c) => c.value === mon.category) ?? MONITORING_CATEGORIES[0]!;

    return (
      <div className="flex flex-wrap items-center gap-1">
        <Menu
          align="end"
          trigger={() => (
            <button
              type="button"
              aria-label={t("console.filter")}
              className="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
            >
              <Filter className="h-3 w-3 text-ink-4" aria-hidden="true" />
              <span>{t(activeCat.labelKey)}</span>
            </button>
          )}
        >
          {({ close }) => (
            <>
              {MONITORING_CATEGORIES.map((cat) => (
                <MenuItem
                  key={cat.value}
                  active={mon.category === cat.value}
                  onSelect={() => {
                    onUpdateSettings((curr) => ({
                      ...curr,
                      monitoring: { ...curr.monitoring, category: cat.value },
                    }));
                    close();
                  }}
                >
                  {t(cat.labelKey)}
                </MenuItem>
              ))}
            </>
          )}
        </Menu>

        <div
          role="group"
          aria-label={t("monitoring.panel.range")}
          className="console-inset-tile flex items-center gap-0.5 rounded-pill p-0.5"
        >
          {MONITORING_RANGES.map((r) => (
            <button
              key={r}
              type="button"
              aria-pressed={mon.range === r}
              onClick={() =>
                onUpdateSettings((curr) => ({
                  ...curr,
                  monitoring: { ...curr.monitoring, range: r },
                }))
              }
              className={cn(
                "h-5 rounded-pill px-1.5 font-mono text-[10px] font-medium transition-colors duration-150",
                mon.range === r ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
              )}
            >
              {r}
            </button>
          ))}
        </div>

        <MonitoringZoneFilterPopover
          targets={{
            machines: machines.map((m) => ({ id: m.id, name: m.name })),
            clusters: clusters.map((c) => ({ id: c.id, name: c.name })),
            environments: environments.map((e) => ({ id: e.id, name: e.name })),
            apps: apps.map((a) => ({ id: a.id, name: a.name })),
          }}
          value={mon.filters ?? {}}
          labelFacets={monitoringLabelFacets ?? []}
          onChange={(filters) =>
            onUpdateSettings((curr) => ({
              ...curr,
              monitoring: { ...curr.monitoring, filters: isMonitoringFilterEmpty(filters) ? undefined : filters },
            }))
          }
        />
      </div>
    );
  }

  if (presetId === "infra") {
    const infra = settings.infra;
    const activeFilter = INFRA_FILTERS.find((f) => f.value === infra.filter) ?? INFRA_FILTERS[0]!;
    const activeSort = INFRA_SORTS.find((s) => s.value === infra.sort) ?? INFRA_SORTS[0]!;

    return (
      <div className="flex flex-wrap items-center gap-1">
        <Menu
          align="end"
          trigger={() => (
            <button
              type="button"
              aria-label={t("console.filter")}
              className="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
            >
              <Filter className="h-3 w-3 text-ink-4" aria-hidden="true" />
              <span>{t(activeFilter.labelKey)}</span>
            </button>
          )}
        >
          {({ close }) => (
            <>
              {INFRA_FILTERS.map((opt) => (
                <MenuItem
                  key={opt.value}
                  active={infra.filter === opt.value}
                  onSelect={() => {
                    onUpdateSettings((curr) => ({
                      ...curr,
                      infra: { ...curr.infra, filter: opt.value },
                    }));
                    close();
                  }}
                >
                  {t(opt.labelKey)}
                </MenuItem>
              ))}
            </>
          )}
        </Menu>

        <Menu
          align="end"
          trigger={() => (
            <button
              type="button"
              aria-label={t("console.sort")}
              className="console-inset-tile console-inset-tile-interactive inline-flex h-6 items-center gap-1 rounded-pill px-2 text-[11px] font-medium text-ink-2 focus-visible:outline-none focus-visible:shadow-ring"
            >
              <ArrowUpDown className="h-3 w-3 text-ink-4" aria-hidden="true" />
              <span>{t(activeSort.labelKey)}</span>
            </button>
          )}
        >
          {({ close }) => (
            <>
              {INFRA_SORTS.map((opt) => (
                <MenuItem
                  key={opt.value}
                  active={infra.sort === opt.value}
                  onSelect={() => {
                    onUpdateSettings((curr) => ({
                      ...curr,
                      infra: { ...curr.infra, sort: opt.value },
                    }));
                    close();
                  }}
                >
                  {t(opt.labelKey)}
                </MenuItem>
              ))}
            </>
          )}
        </Menu>
      </div>
    );
  }

  const overview = settings.overview;
  return (
    <div
      role="group"
      aria-label={t("monitoring.panel.range")}
      className="console-inset-tile flex items-center gap-0.5 rounded-pill p-0.5"
    >
      {OVERVIEW_RANGES.map((opt) => (
        <button
          key={opt.value}
          type="button"
          aria-pressed={overview.range === opt.value}
          onClick={() => {
            onUpdateSettings((curr) => ({
              ...curr,
              overview: { ...curr.overview, range: opt.value },
            }));
            onOverviewRangeChange?.(opt.value);
          }}
          className={cn(
            "h-5 rounded-pill px-2 text-[11px] font-medium transition-colors duration-150",
            overview.range === opt.value ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:text-ink",
          )}
        >
          {t(opt.labelKey)}
        </button>
      ))}
    </div>
  );
}

/**
 * Popover allowing users to choose which object types appear in the Focus zone
 * and how many items of each type are surfaced.
 */
export function FocusPolicyPopover({
  settings,
  onUpdateSettings,
}: {
  settings: PresetZoneSettings;
  onUpdateSettings: (updater: (curr: PresetZoneSettings) => PresetZoneSettings) => void;
}) {
  const { t } = useI18n();
  const policy = settings.focus.policy;

  const toggleCategory = (key: FocusCategoryKey, enabled: boolean) => {
    onUpdateSettings((curr) => ({
      ...curr,
      focus: {
        ...curr.focus,
        policy: {
          ...curr.focus.policy,
          [key]: { ...curr.focus.policy[key], enabled },
        },
      },
    }));
  };

  const adjustLimit = (key: FocusCategoryKey, delta: -1 | 1) => {
    onUpdateSettings((curr) => {
      const nextLimit = Math.min(6, Math.max(1, curr.focus.policy[key].limit + delta));
      return {
        ...curr,
        focus: {
          ...curr.focus,
          policy: {
            ...curr.focus.policy,
            [key]: { ...curr.focus.policy[key], enabled: true, limit: nextLimit },
          },
        },
      };
    });
  };

  const resetPolicy = () => {
    const defaults = defaultPresetSettings().focus;
    onUpdateSettings((curr) => ({
      ...curr,
      focus: {
        ...curr.focus,
        policy: defaults.policy,
      },
    }));
  };

  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label={t("console.focus.policy")}
          title={t("console.focus.policy")}
          className="console-inset-tile console-inset-tile-interactive size-6 rounded-full text-ink-3 hover:text-ink"
        >
          <SlidersHorizontal className="h-3 w-3" aria-hidden="true" />
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-[268px] p-3">
        <div className="mb-2 flex items-center justify-between gap-2">
          <span className="text-small font-semibold text-ink">{t("console.focus.policy")}</span>
          <button
            type="button"
            onClick={resetPolicy}
            className="inline-flex items-center gap-1 rounded-pill px-2 py-0.5 text-micro font-medium text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
          >
            <RotateCcw className="h-2.5 w-2.5" aria-hidden="true" />
            <span>{t("console.focus.policyReset")}</span>
          </button>
        </div>

        <div className="flex flex-col gap-1.5">
          {FOCUS_CATEGORY_KEYS.map((key) => {
            const meta = FOCUS_CATEGORY_META[key];
            const Icon = meta.icon;
            const rule = policy[key];
            const label = t(meta.labelKey);

            return (
              <div
                key={key}
                className="flex items-center justify-between gap-2 rounded-xl bg-surface-2 px-2.5 py-1.5"
              >
                <div className="flex min-w-0 items-center gap-2">
                  <Switch
                    checked={rule.enabled}
                    aria-label={label}
                    onCheckedChange={(checked) => toggleCategory(key, checked)}
                  />
                  <Icon className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
                  <span className={cn("truncate text-small font-medium", rule.enabled ? "text-ink" : "text-ink-4")}>
                    {label}
                  </span>
                </div>

                <div className="flex flex-none items-center gap-1">
                  <button
                    type="button"
                    aria-label={`${label} -`}
                    disabled={!rule.enabled || rule.limit <= 1}
                    onClick={() => adjustLimit(key, -1)}
                    className="grid size-5 place-items-center rounded-md border border-line bg-surface text-ink-2 transition-colors duration-150 hover:border-line-2 hover:text-ink disabled:pointer-events-none disabled:opacity-40"
                  >
                    <Minus className="h-2.5 w-2.5" aria-hidden="true" />
                  </button>
                  <span
                    className={cn(
                      "w-4 text-center font-mono text-tiny font-semibold tabular-nums",
                      rule.enabled ? "text-ink" : "text-ink-4",
                    )}
                  >
                    {rule.limit}
                  </span>
                  <button
                    type="button"
                    aria-label={`${label} +`}
                    disabled={!rule.enabled || rule.limit >= 6}
                    onClick={() => adjustLimit(key, 1)}
                    className="grid size-5 place-items-center rounded-md border border-line bg-surface text-ink-2 transition-colors duration-150 hover:border-line-2 hover:text-ink disabled:pointer-events-none disabled:opacity-40"
                  >
                    <Plus className="h-2.5 w-2.5" aria-hidden="true" />
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      </PopoverContent>
    </Popover>
  );
}
