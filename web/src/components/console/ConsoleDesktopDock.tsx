import { Check, Layers, LayoutGrid, MoreHorizontal, Plus, RefreshCw, RotateCcw, SquarePen } from "lucide-react";

import { TopbarBotDock } from "@/components/shell/BotDock";
import { TopbarLiveStagePill } from "@/components/shell/DesktopLiveStageHost";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem } from "@/components/ui/menu";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Switch } from "@/components/ui/switch";
import { cn } from "@/lib/cn";
import type { DesktopZone, PresetZoneId, ZoneAccent } from "@/lib/console";
import { useI18n } from "@/lib/i18n";

export const ZONE_ACCENT_COLOR: Record<ZoneAccent, string> = {
  brand: "var(--brand-500)",
  terra: "var(--terra)",
  sky: "var(--sky)",
  amber: "var(--amber)",
  plum: "var(--plum)",
  jade: "var(--jade)",
};

export type ZonePulseTone = "run" | "err" | "unread";

const ZONE_PULSE_COLOR: Record<ZonePulseTone, string> = {
  run: "var(--terra)",
  err: "var(--err)",
  unread: "var(--jade)",
};

/**
 * Floating frosted-glass bottom dock for the console desktop.
 * Provides instant zone jumping with live activity pulses, preset visibility toggles,
 * quick topic creation, new-zone creation, widget gallery access, arrange-mode toggling and live refresh.
 */
export function ConsoleDesktopDock({
  zones,
  presetZones,
  activeZoneId,
  zonePulseById,
  editing,
  refreshing,
  hasEditableZones,
  onSelectZone,
  onAddZone,
  onTogglePresetZone,
  onOpenGallery,
  onNewTopic,
  onToggleEdit,
  onRefresh,
  onReset,
}: {
  zones: DesktopZone[];
  presetZones: DesktopZone[];
  activeZoneId: string;
  zonePulseById?: Map<string, ZonePulseTone>;
  editing: boolean;
  refreshing: boolean;
  hasEditableZones: boolean;
  onSelectZone: (zoneId: string) => void;
  onAddZone: () => void;
  onTogglePresetZone: (presetId: PresetZoneId, hidden: boolean) => void;
  onOpenGallery: () => void;
  onNewTopic?: () => void;
  onToggleEdit: () => void;
  onRefresh: () => void;
  onReset: () => void;
}) {
  const { t } = useI18n();
  const hasHiddenPresets = presetZones.some((zone) => zone.hidden);

  return (
    <nav
      data-guide="console-dock"
      aria-label={t("console.desktop.pan")}
      className="console-dock-glass pointer-events-auto flex w-full max-w-[calc(100vw-20px)] animate-fade items-center gap-1 rounded-pill px-2 py-1.5 backdrop-blur-md transition-[box-shadow,transform] duration-200 hover:-translate-y-0.5 motion-reduce:transition-none motion-reduce:hover:translate-y-0 desk:w-auto desk:max-w-[calc(100vw-24px)] desk:gap-1.5"
    >
      {/* Zone switcher pills */}
      <div className="console-scroll flex min-w-0 flex-1 items-center gap-1 overflow-x-auto px-0.5 desk:flex-initial desk:max-w-[44vw]">
        {zones.map((zone) => {
          const active = zone.id === activeZoneId;
          const pulse = zonePulseById?.get(zone.id);
          return (
            <button
              key={zone.id}
              type="button"
              aria-current={active ? "true" : undefined}
              data-zone-pulse={pulse ?? undefined}
              onClick={() => onSelectZone(zone.id)}
              className={cn(
                "inline-flex h-7 flex-none items-center gap-1.5 rounded-pill px-2.5 text-tiny font-medium transition-all duration-150 focus-visible:outline-none focus-visible:shadow-ring",
                active
                  ? "bg-brand-solid text-on-brand shadow-xs"
                  : "text-ink-2 hover:bg-surface-3 hover:text-ink",
              )}
            >
              <span
                aria-hidden="true"
                className={cn(
                  "size-1.5 flex-none rounded-full",
                  pulse === "run" && "console-dock-pulse",
                )}
                style={{
                  background: pulse
                    ? active && pulse === "unread"
                      ? "currentColor"
                      : ZONE_PULSE_COLOR[pulse]
                    : active
                      ? "currentColor"
                      : ZONE_ACCENT_COLOR[zone.accent],
                }}
              />
              <span className="max-w-[96px] truncate">{zone.name}</span>
              <span className={cn("font-mono text-[10px] tabular-nums", active ? "opacity-80" : "text-ink-4")}>
                {zone.widgets.length}
              </span>
            </button>
          );
        })}
      </div>

      <Button
        size="icon-xs"
        variant="ghost"
        aria-label={t("console.zone.new")}
        title={t("console.zone.new")}
        onClick={onAddZone}
        className="hidden flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink desk:inline-flex"
      >
        <Plus className="h-3.5 w-3.5" aria-hidden="true" />
      </Button>

      {presetZones.length > 0 ? (
        <Popover>
          <PopoverTrigger asChild>
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("console.zone.presets")}
              title={t("console.zone.presets")}
              className="relative flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
            >
              <Layers className="h-3.5 w-3.5" aria-hidden="true" />
              {hasHiddenPresets ? (
                <span aria-hidden="true" className="absolute right-1 top-1 size-1.5 rounded-full bg-brand-500" />
              ) : null}
            </Button>
          </PopoverTrigger>
          <PopoverContent align="center" side="top" className="w-[224px] p-2.5">
            <div className="mb-1.5 px-1 text-tiny font-semibold text-ink-2">{t("console.zone.presets")}</div>
            <div className="flex flex-col gap-1">
              {presetZones.map((zone) => {
                const visible = !zone.hidden;
                return (
                  <div
                    key={zone.id}
                    className="flex items-center justify-between gap-2 rounded-xl px-2 py-1.5 transition-colors duration-150 hover:bg-surface-2"
                  >
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        aria-hidden="true"
                        className="size-2 flex-none rounded-full"
                        style={{ background: ZONE_ACCENT_COLOR[zone.accent] }}
                      />
                      <span className="truncate text-small font-medium text-ink">{zone.name}</span>
                    </div>
                    <Switch
                      checked={visible}
                      aria-label={zone.name}
                      onCheckedChange={(checked) => {
                        if (zone.presetId) onTogglePresetZone(zone.presetId, !checked);
                      }}
                    />
                  </div>
                );
              })}
            </div>
          </PopoverContent>
        </Popover>
      ) : null}

      <span aria-hidden="true" className="h-4 w-px flex-none bg-line-soft" />

      <TopbarLiveStagePill compact />
      <TopbarBotDock compact className="size-7 rounded-full" />

      {onNewTopic ? (
        <Button
          size="icon-xs"
          variant="ghost"
          aria-label={t("topics.new")}
          title={t("topics.new")}
          onClick={onNewTopic}
          className="flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
        >
          <SquarePen className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      ) : null}

      <Button
        size="sm"
        variant="ghost"
        data-guide="console-gallery"
        aria-label={t("console.widget.add")}
        title={t("console.widget.add")}
        onClick={onOpenGallery}
        className="console-action-pill h-7 flex-none gap-1 rounded-pill px-2 text-tiny font-medium desk:px-2.5"
      >
        <Plus className="h-3.5 w-3.5" aria-hidden="true" />
        <span className="hidden desk:inline">{t("console.widget.add")}</span>
      </Button>

      {hasEditableZones ? (
        <Button
          size="sm"
          variant={editing ? "primary" : "ghost"}
          aria-label={editing ? t("console.desktop.done") : t("console.customize")}
          title={editing ? t("console.desktop.done") : t("console.customize")}
          onClick={onToggleEdit}
          aria-pressed={editing}
          className="h-7 flex-none gap-1 rounded-pill px-2 text-tiny font-medium desk:px-2.5"
        >
          {editing ? (
            <>
              <Check className="h-3.5 w-3.5" aria-hidden="true" />
              <span className="hidden sm:inline">{t("console.desktop.done")}</span>
            </>
          ) : (
            <>
              <LayoutGrid className="h-3.5 w-3.5" aria-hidden="true" />
              <span className="hidden desk:inline">{t("console.customize")}</span>
            </>
          )}
        </Button>
      ) : null}

      <Button
        size="icon-xs"
        variant="ghost"
        aria-label={t("console.refresh")}
        title={t("console.refresh")}
        onClick={onRefresh}
        className="hidden flex-none rounded-full desk:inline-flex"
      >
        <RefreshCw className={cn("h-3.5 w-3.5", refreshing && "animate-spin motion-reduce:animate-none")} aria-hidden="true" />
      </Button>

      <Menu
        align="end"
        trigger={() => (
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("console.desktop.more")}
            title={t("console.desktop.more")}
            className="flex-none rounded-full text-ink-3"
          >
            <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        )}
      >
        {({ close }) => (
          <>
            <MenuItem
              className="desk:hidden"
              icon={<Plus className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onAddZone();
              }}
            >
              {t("console.zone.new")}
            </MenuItem>
            <MenuItem
              className="desk:hidden"
              icon={<RefreshCw className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onRefresh();
              }}
            >
              {t("console.refresh")}
            </MenuItem>
            <MenuItem
              icon={<RotateCcw className="h-3.5 w-3.5" />}
              onSelect={() => {
                close();
                onReset();
              }}
            >
              {t("console.desktop.reset")}
            </MenuItem>
          </>
        )}
      </Menu>
    </nav>
  );
}
