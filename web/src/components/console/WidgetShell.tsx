import type { ReactNode } from "react";
import { Check, GripVertical, Minus, MoreHorizontal, MoveRight, Pin, Trash2, Unlink } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { cn } from "@/lib/cn";
import {
  allowedSizesFor,
  widgetDimensions,
  type DesktopWidget,
  type DesktopZone,
  type WidgetSize,
} from "@/lib/console";
import { useI18n } from "@/lib/i18n";

export interface WidgetShellProps {
  widget: DesktopWidget;
  zoneId: string;
  zones: DesktopZone[];
  label: string;
  editing: boolean;
  /** Locked widgets belong to non-editable preset zones and hide drag/resize/remove chrome. */
  locked?: boolean;
  /** Whether a preset-zone widget is already pinned in a custom zone. */
  pinned?: boolean;
  /** Optional one-click pin handler shown on hover for preset-zone widgets. */
  onPin?: () => void;
  extraMenu?: (close: () => void) => ReactNode;
  onResize: (size: WidgetSize) => void;
  onMoveToZone: (targetZoneId: string) => void;
  onRemove: () => void;
  className?: string;
  children: ReactNode;
}

/**
 * Shared widget card frame.
 *
 * Uses clean matte surfaces and non-intrusive hover controls anchored in the
 * top-right corner so card actions in the bottom bar never collide with desktop
 * manipulation controls.
 */
export function WidgetShell({
  widget,
  zoneId,
  zones,
  label,
  editing,
  locked = false,
  pinned = false,
  onPin,
  extraMenu,
  onResize,
  onMoveToZone,
  onRemove,
  className,
  children,
}: WidgetShellProps) {
  const { t } = useI18n();
  const sizes = allowedSizesFor(widget.kind);
  const otherZones = zones.filter((zone) => zone.id !== zoneId && !zone.presetId && !zone.hidden);
  const isEditing = editing && !locked;

  return (
    <article
      data-widget-id={widget.id}
      data-widget-kind={widget.kind}
      data-widget-size={widget.size}
      className={cn(
        "console-widget-card group/widget relative flex h-full w-full min-w-0 flex-col overflow-hidden rounded-[20px]",
        isEditing && "console-widget-editing ring-1 ring-brand-400 desk:cursor-grab desk:active:cursor-grabbing",
        className,
      )}
    >
      <div className={cn("relative flex h-full min-h-0 min-w-0 flex-1 flex-col", isEditing && "pointer-events-none select-none")}>
        {children}
      </div>

      {isEditing ? (
        <>
          <div
            data-widget-drag=""
            role="button"
            tabIndex={0}
            aria-label={t("console.widget.move", { name: label })}
            className="absolute inset-0 z-20 touch-none rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring desk:cursor-grab desk:active:cursor-grabbing"
          />
          <button
            type="button"
            aria-label={t("console.widget.remove")}
            title={t("console.widget.remove")}
            onClick={(event) => {
              event.stopPropagation();
              onRemove();
            }}
            className="absolute left-2 top-2 z-30 grid size-7 place-items-center rounded-full bg-surface-3/95 text-ink-2 shadow-sm transition-[transform,background-color,color] duration-150 hover:scale-110 hover:bg-err hover:text-white focus-visible:outline-none focus-visible:shadow-ring desk:size-5"
          >
            <Minus className="h-3.5 w-3.5 stroke-[2.5] desk:h-3 desk:w-3" aria-hidden="true" />
          </button>
          {sizes.length > 1 ? (
            <div className="absolute inset-x-2 bottom-2 z-30 flex justify-center">
              <div className="console-dock-glass inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-pill p-0.5 backdrop-blur-md">
                {sizes.map((size) => {
                  const active = size === widget.size;
                  return (
                    <button
                      key={size}
                      type="button"
                      onClick={(event) => {
                        event.stopPropagation();
                        onResize(size);
                      }}
                      className={cn(
                        "h-7 rounded-pill px-2 font-mono text-[11px] font-medium transition-colors duration-150 desk:h-5 desk:px-1.5 desk:text-[10px]",
                        active ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:bg-surface-3 hover:text-ink",
                      )}
                    >
                      {size}
                    </button>
                  );
                })}
              </div>
            </div>
          ) : null}
        </>
      ) : !locked ? (
        <div className="console-dock-glass pointer-events-none absolute right-2 top-2 z-30 flex items-center gap-0.5 rounded-pill p-0.5 opacity-0 backdrop-blur-md transition-opacity duration-150 focus-within:pointer-events-auto focus-within:opacity-100 group-hover/widget:pointer-events-auto group-hover/widget:opacity-100 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:opacity-95 motion-reduce:transition-none">
          <button
            type="button"
            data-widget-drag=""
            aria-label={t("console.widget.move", { name: label })}
            title={t("console.widget.move", { name: label })}
            className="hidden size-5 cursor-grab touch-none place-items-center rounded-full text-ink-4 transition-colors duration-150 hover:bg-surface-3/80 hover:text-ink active:cursor-grabbing desk:grid [@media(hover:none)]:size-7 focus-visible:outline-none focus-visible:shadow-ring"
          >
            <GripVertical className="h-3 w-3" aria-hidden="true" />
          </button>

          <Menu
            align="end"
            trigger={() => (
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t("console.widget.menu", { name: label })}
                title={t("console.widget.menu", { name: label })}
                className="size-7 rounded-full text-ink-4 hover:text-ink desk:size-5"
              >
                <MoreHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            )}
          >
            {({ close }) => (
              <>
                {sizes.length > 1 ? (
                  <>
                    <MenuLabel>{t("console.widget.size")}</MenuLabel>
                    <div className="flex flex-wrap gap-1 px-2 pb-1.5 pt-0.5">
                      {sizes.map((size) => {
                        const active = widget.size === size;
                        return (
                          <button
                            key={size}
                            type="button"
                            aria-pressed={active}
                            onClick={() => {
                              onResize(size);
                              close();
                            }}
                            className={cn(
                              "inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-[11px] transition-colors duration-150",
                              active
                                ? "border-brand bg-brand-solid text-on-brand"
                                : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2",
                            )}
                          >
                            <SizeGlyph size={size} active={active} />
                            {size}
                          </button>
                        );
                      })}
                    </div>
                  </>
                ) : null}

                {extraMenu ? (
                  <>
                    {sizes.length > 1 ? <MenuSeparator /> : null}
                    {extraMenu(close)}
                  </>
                ) : null}

                {otherZones.length > 0 ? (
                  <>
                    <MenuSeparator />
                    <MenuLabel>{t("console.widget.moveToZone")}</MenuLabel>
                    {otherZones.map((zone) => (
                      <MenuItem
                        key={zone.id}
                        icon={<MoveRight className="h-3.5 w-3.5" />}
                        onSelect={() => {
                          close();
                          onMoveToZone(zone.id);
                        }}
                      >
                        {zone.name}
                      </MenuItem>
                    ))}
                  </>
                ) : null}

                <MenuSeparator />
                <MenuItem
                  icon={<Trash2 className="h-3.5 w-3.5 text-err" />}
                  onSelect={() => {
                    close();
                    onRemove();
                  }}
                >
                  <span className="text-err">{t("console.widget.remove")}</span>
                </MenuItem>
              </>
            )}
          </Menu>
        </div>
      ) : onPin ? (
        <div
          className={cn(
            "console-dock-glass absolute right-2 top-2 z-30 flex items-center rounded-pill p-0.5 backdrop-blur-md transition-opacity duration-150 focus-within:pointer-events-auto focus-within:opacity-100 group-hover/widget:pointer-events-auto group-hover/widget:opacity-100 motion-reduce:transition-none",
            pinned
              ? "pointer-events-auto opacity-100"
              : "pointer-events-none opacity-0 [@media(hover:none)]:pointer-events-auto [@media(hover:none)]:opacity-95",
          )}
        >
          <button
            type="button"
            aria-pressed={pinned}
            aria-label={pinned ? t("console.widget.pinned") : t("console.widget.pin", { name: label })}
            title={pinned ? t("console.widget.pinned") : t("console.widget.pin", { name: label })}
            onClick={(event) => {
              event.stopPropagation();
              onPin();
            }}
            className={cn(
              "grid size-5 place-items-center rounded-full transition-colors duration-150 hover:bg-surface-3/80 focus-visible:outline-none focus-visible:shadow-ring",
              pinned ? "text-brand-500" : "text-ink-4 hover:text-brand-500",
            )}
          >
            {pinned ? <Check className="h-3 w-3" aria-hidden="true" /> : <Pin className="h-3 w-3" aria-hidden="true" />}
          </button>
        </div>
      ) : null}
    </article>
  );
}

/** Tiny proportional rectangle glyph visualizing a widget's grid dimensions. */
export function SizeGlyph({ size, active = false }: { size: WidgetSize; active?: boolean }) {
  const { w, h } = widgetDimensions(size);
  return (
    <span
      aria-hidden="true"
      className={cn(
        "inline-block rounded-[2px] border",
        active ? "border-on-brand/70 bg-on-brand/25" : "border-ink-4/70 bg-surface-3",
      )}
      style={{
        width: Math.max(6, Math.min(18, w * 3 + 2)),
        height: Math.max(6, Math.min(14, h * 3 + 2)),
      }}
    />
  );
}

/** Graceful fallback rendered when a pinned object was deleted or archived. */
export function UnavailableWidgetBody({ onRemove }: { onRemove: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex h-full flex-col items-center justify-center gap-2 p-3 text-center">
      <Unlink className="h-4 w-4 text-ink-4" aria-hidden="true" />
      <span className="text-tiny text-ink-3">{t("console.widget.unavailable")}</span>
      <Button size="sm" variant="ghost" onClick={onRemove}>
        {t("console.widget.remove")}
      </Button>
    </div>
  );
}
