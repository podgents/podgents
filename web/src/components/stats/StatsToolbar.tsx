import { Bot, CalendarClock, Clock, Folder, Layers, Package, Terminal } from "lucide-react";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Popover, PopoverAnchor, PopoverContent } from "@/components/ui/popover";
import { Segmented } from "@/components/ui/segmented";
import { useStatsT } from "@/lib/statsMessages";
import type { StatsFilters, StatsRangePreset } from "@/lib/stats";
import { cn } from "@/lib/cn";

export interface FilterOption {
  id: string;
  name: string;
}

export interface FilterCatalog {
  projects: FilterOption[];
  agents: FilterOption[];
  apps: FilterOption[];
  environments: FilterOption[];
}

const TOOLS: FilterOption[] = [
  { id: "claude-code", name: "Claude Code" },
  { id: "codex", name: "Codex" },
  { id: "pi", name: "Pi" },
  { id: "gemini", name: "Gemini CLI" },
  { id: "qoder", name: "Qoder CLI" },
  { id: "qoderclicn", name: "Qoder CN CLI" },
  { id: "cursor", name: "Cursor Agent" },
  { id: "codebuddy", name: "CodeBuddy Code" },
  { id: "qwen", name: "Qwen Code" },
  { id: "kimi", name: "Kimi Code CLI" },
  { id: "copilot", name: "GitHub Copilot CLI" },
  { id: "opencode", name: "OpenCode" },
  { id: "deveco", name: "DevEco Code" },
  { id: "codearts", name: "CodeArts Agent" },
  { id: "openclaw", name: "OpenClaw" },
  { id: "hermes", name: "Hermes" },
  { id: "reasonix", name: "Reasonix" },
  { id: "kiro", name: "Kiro CLI" },
  { id: "traecli", name: "TRAE CLI" },
  { id: "grok", name: "Grok Build CLI" },
  { id: "antigravity", name: "Antigravity" },
  { id: "qwenpaw", name: "QwenPaw" },
  { id: "mcode", name: "MiniMax Code" },
  { id: "dsh", name: "DSH" },
  { id: "dim", name: "DimCode" },
  { id: "zeroclaw", name: "ZeroClaw" },
  { id: "cline", name: "Cline CLI" },
  { id: "kilo", name: "Kilo Code CLI" },
  { id: "goose", name: "Goose" },
  { id: "command-code", name: "Command Code" },
  { id: "mistral-vibe", name: "Mistral Vibe" },
  { id: "openhands", name: "OpenHands" },
];

const PRESETS: { value: StatsRangePreset; labelKey: "stats.range.today" | "stats.range.7d" | "stats.range.30d" | "stats.range.custom" }[] = [
  { value: "today", labelKey: "stats.range.today" },
  { value: "7d", labelKey: "stats.range.7d" },
  { value: "30d", labelKey: "stats.range.30d" },
  { value: "custom", labelKey: "stats.range.custom" },
];

/**
 * Time range switch (top-right `.seg` in the prototype): today / last 7 days / last 30 days / custom.
 *
 * Custom ranges use calendar dates in the display time zone, converted to an absolute
 * half-open UTC interval before being sent to the server; cancelling restores the
 * previous range so there is no "custom selected but no range" empty state.
 */
export function StatsRangeSwitch({
  preset,
  custom,
  onPresetChange,
  onCustomChange,
}: {
  preset: StatsRangePreset;
  custom: { from: string; to: string } | null;
  onPresetChange: (preset: StatsRangePreset) => void;
  onCustomChange: (range: { from: string; to: string } | null) => void;
}) {
  const t = useStatsT();
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<{ from: string; to: string } | null>(custom);
  const [fallback, setFallback] = useState<StatsRangePreset>("7d");

  const openCustom = () => {
    if (preset !== "custom") setFallback(preset);
    setDraft(custom ?? draft);
    setOpen(true);
  };

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (!next) setDraft(custom);
      }}
    >
      <PopoverAnchor asChild>
        <div>
          <Segmented
            value={preset}
            label={t("stats.title")}
            options={PRESETS.map((entry) => ({
              value: entry.value,
              label:
                entry.value === "custom" ? (
                  <span className="inline-flex items-center gap-1.5">
                    <Clock className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t(entry.labelKey)}
                  </span>
                ) : (
                  t(entry.labelKey)
                ),
            }))}
            onValueChange={(next) => {
              if (next === "custom") {
                onPresetChange("custom");
                openCustom();
                return;
              }
              onPresetChange(next);
            }}
          />
        </div>
      </PopoverAnchor>
      <PopoverContent align="end" className="w-[min(304px,calc(100vw-16px))] p-3">
        <div className="mb-2.5 flex items-center gap-2 text-mini font-semibold text-ink">
          <CalendarClock className="ic h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
          {t("stats.range.customTitle")}
        </div>
        <div className="flex flex-col gap-2.5">
          <label className="flex flex-col gap-1 text-tiny text-ink-3">
            {t("stats.range.from")}
            <Input type="date" value={draft?.from ?? ""} onChange={(event) => setDraft((current) => ({ from: event.target.value, to: current?.to ?? event.target.value }))} />
          </label>
          <label className="flex flex-col gap-1 text-tiny text-ink-3">
            {t("stats.range.to")}
            <Input type="date" value={draft?.to ?? ""} onChange={(event) => setDraft((current) => ({ from: current?.from ?? event.target.value, to: event.target.value }))} />
          </label>
          {draft && draft.from && draft.to && draft.to < draft.from ? <div className="text-tiny text-err">{t("stats.range.invalid")}</div> : null}
        </div>
        <div className="mt-3 flex justify-end gap-2">
          <Button
            size="sm"
            onClick={() => {
              onPresetChange(fallback);
              setOpen(false);
            }}
          >
            {t("stats.range.cancel")}
          </Button>
          <Button
            size="sm"
            variant="primary"
            disabled={!draft?.from || !draft?.to || draft.to < draft.from}
            onClick={() => {
              if (!draft) return;
              onCustomChange(draft);
              onPresetChange("custom");
              setOpen(false);
            }}
          >
            {t("stats.range.apply")}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

/**
 * Filter chips.
 *
 * Chip values are stable ids (UUID / tool code); names are display-only. Selected values
 * are used directly as query parameters, and the page caches no secondary filter results.
 * Time range, time zone display and export live in the page header toolbar.
 */
export function StatsFilterBar({
  filters,
  onFiltersChange,
  catalog,
}: {
  filters: StatsFilters;
  onFiltersChange: (next: StatsFilters) => void;
  catalog: FilterCatalog;
}) {
  const t = useStatsT();
  const setName = (list: FilterOption[], id: string | undefined) => list.find((entry) => entry.id === id)?.name;

  return (
    <>
      <FilterChip
        icon={<Folder className="ic" />}
        label={t("stats.filter.project")}
        options={catalog.projects}
        value={filters.projectId}
        valueName={setName(catalog.projects, filters.projectId)}
        onChange={(id) => onFiltersChange({ ...filters, projectId: id })}
      />
      <FilterChip
        icon={<Bot className="ic" />}
        label={t("stats.filter.agent")}
        options={catalog.agents}
        value={filters.agentId}
        valueName={setName(catalog.agents, filters.agentId)}
        onChange={(id) => onFiltersChange({ ...filters, agentId: id })}
      />
      <FilterChip
        icon={<Terminal className="ic" />}
        label={t("stats.filter.tool")}
        options={TOOLS}
        value={filters.tool}
        valueName={setName(TOOLS, filters.tool)}
        onChange={(id) => onFiltersChange({ ...filters, tool: id })}
      />
      <FilterChip
        icon={<Package className="ic" />}
        label={t("stats.filter.app")}
        options={catalog.apps}
        value={filters.appId}
        valueName={setName(catalog.apps, filters.appId)}
        onChange={(id) => onFiltersChange({ ...filters, appId: id })}
      />
      <FilterChip
        icon={<Layers className="ic" />}
        label={t("stats.filter.environment")}
        options={catalog.environments}
        value={filters.environmentId}
        valueName={setName(catalog.environments, filters.environmentId)}
        onChange={(id) => onFiltersChange({ ...filters, environmentId: id })}
      />

    </>
  );
}

function FilterChip({
  icon,
  label,
  options,
  value,
  valueName,
  onChange,
}: {
  icon: React.ReactNode;
  label: string;
  options: FilterOption[];
  value: string | undefined;
  valueName: string | undefined;
  onChange: (id: string | undefined) => void;
}) {
  const t = useStatsT();
  const current = value ? valueName ?? value : t("stats.filter.all");
  return (
    <Menu
      trigger={({ open }) => (
        <button
          type="button"
          className={cn(
            "inline-flex h-[30px] flex-none items-center gap-1.5 whitespace-nowrap rounded-pill border bg-surface px-3 text-mini text-ink-2 transition-colors duration-150",
            value ? "border-brand-400 text-ink" : "border-line",
            open ? "border-line-2 text-ink" : "hover:border-line-2 hover:text-ink",
          )}
        >
          <span className="text-ink-3 [&_svg]:h-3.5 [&_svg]:w-3.5">{icon}</span>
          {t("stats.filter.chip", { label, value: current })}
        </button>
      )}
    >
      {({ close }) => (
        <>
          <MenuLabel>{label}</MenuLabel>
          <MenuItem active={!value} onSelect={() => { onChange(undefined); close(); }}>
            {t("stats.filter.all")}
          </MenuItem>
          {options.length > 0 ? <MenuSeparator /> : null}
          <div className="max-h-[260px] overflow-y-auto">
            {options.map((option) => (
              <MenuItem key={option.id} active={value === option.id} onSelect={() => { onChange(option.id); close(); }}>
                {option.name}
              </MenuItem>
            ))}
          </div>
        </>
      )}
    </Menu>
  );
}
