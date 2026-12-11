import { useCallback, useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { ChevronUp, Hand, Maximize2, Minus, PanelRight, X } from "lucide-react";

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotRemoteStageViewport } from "@/components/bot/BotRemoteStageViewport";
import type { RemoteStageController } from "@/hooks/useBot";
import type { BotTakeover } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

const MARGIN = 18;
const SNAP_THRESHOLD = 28;
const COMPACT_SIZE = { width: 388, height: 256 };
const COLLAPSED_SIZE = { width: 224, height: 40 };

export interface BotFloatingStageWindowProps {
  open: boolean;
  agentName: string;
  stage: RemoteStageController;
  virtualDesktopEnabled?: boolean;
  stageSurfaces?: BotStageSurface[];
  stageSurface?: BotStageSurface;
  onStageSurfaceChange?: (surface: BotStageSurface) => void;
  activeTakeover: BotTakeover | null;
  collapsed?: boolean;
  onCollapsedChange?: (collapsed: boolean) => void;
  onDock: () => void;
  onExpand: () => void;
  onClose: () => void;
}

function clampPos(x: number, y: number, width: number, height: number): { x: number; y: number } {
  if (typeof window === "undefined") return { x, y };
  const maxX = Math.max(MARGIN, window.innerWidth - width - MARGIN);
  const maxY = Math.max(MARGIN, window.innerHeight - height - MARGIN);
  return {
    x: Math.round(Math.min(maxX, Math.max(MARGIN, x))),
    y: Math.round(Math.min(maxY, Math.max(MARGIN, y))),
  };
}

function snapPos(x: number, y: number, width: number, height: number): { x: number; y: number } {
  if (typeof window === "undefined") return { x, y };
  const clamped = clampPos(x, y, width, height);
  const rightEdge = Math.max(MARGIN, window.innerWidth - width - MARGIN);
  const bottomEdge = Math.max(MARGIN, window.innerHeight - height - MARGIN);
  let nextX = clamped.x;
  let nextY = clamped.y;
  if (Math.abs(nextX - MARGIN) <= SNAP_THRESHOLD) nextX = MARGIN;
  else if (Math.abs(nextX - rightEdge) <= SNAP_THRESHOLD) nextX = rightEdge;
  if (Math.abs(nextY - MARGIN) <= SNAP_THRESHOLD) nextY = MARGIN;
  else if (Math.abs(nextY - bottomEdge) <= SNAP_THRESHOLD) nextY = bottomEdge;
  return { x: nextX, y: nextY };
}

/**
 * Draggable, magnetically corner-snapping obsidian-glass PiP mini-window for remote Bot stages.
 * Supports collapsing into a Dynamic-Island capsule, one-click docking back to embedded mode,
 * live surface switching, and interactive takeover.
 */
export function BotFloatingStageWindow({
  open,
  agentName,
  stage,
  virtualDesktopEnabled = false,
  stageSurfaces,
  stageSurface = "browser",
  onStageSurfaceChange,
  activeTakeover,
  collapsed: controlledCollapsed,
  onCollapsedChange,
  onDock,
  onExpand,
  onClose,
}: BotFloatingStageWindowProps) {
  const { t } = useI18n();
  const [uncontrolledCollapsed, setUncontrolledCollapsed] = useState(false);
  const collapsed = controlledCollapsed ?? uncontrolledCollapsed;
  const setCollapsed = useCallback(
    (next: boolean) => {
      if (controlledCollapsed === undefined) setUncontrolledCollapsed(next);
      onCollapsedChange?.(next);
    },
    [controlledCollapsed, onCollapsedChange],
  );
  const [dragging, setDragging] = useState(false);
  const [pos, setPos] = useState<{ x: number; y: number }>(() => {
    if (typeof window === "undefined") return { x: 24, y: 24 };
    return {
      x: Math.max(MARGIN, window.innerWidth - COMPACT_SIZE.width - MARGIN),
      y: Math.max(MARGIN, window.innerHeight - COMPACT_SIZE.height - MARGIN),
    };
  });
  const dragRef = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    originX: number;
    originY: number;
  } | null>(null);

  const size = collapsed ? COLLAPSED_SIZE : COMPACT_SIZE;

  const ensureInViewport = useCallback(() => {
    setPos((curr) => clampPos(curr.x, curr.y, size.width, size.height));
  }, [size.height, size.width]);

  useEffect(() => {
    if (!open) return;
    ensureInViewport();
    window.addEventListener("resize", ensureInViewport);
    return () => window.removeEventListener("resize", ensureInViewport);
  }, [open, ensureInViewport]);

  const startDrag = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    const target = event.target as HTMLElement | null;
    if (target?.closest("button, a, input")) return;
    event.preventDefault();
    dragRef.current = {
      pointerId: event.pointerId,
      startX: event.clientX,
      startY: event.clientY,
      originX: pos.x,
      originY: pos.y,
    };
    setDragging(true);

    const onMove = (moveEvent: PointerEvent) => {
      const curr = dragRef.current;
      if (!curr || moveEvent.pointerId !== curr.pointerId) return;
      const next = clampPos(
        curr.originX + (moveEvent.clientX - curr.startX),
        curr.originY + (moveEvent.clientY - curr.startY),
        size.width,
        size.height,
      );
      setPos(next);
    };

    const onEnd = (endEvent: PointerEvent) => {
      const curr = dragRef.current;
      if (!curr || endEvent.pointerId !== curr.pointerId) return;
      dragRef.current = null;
      setDragging(false);
      setPos((latest) => snapPos(latest.x, latest.y, size.width, size.height));
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", onEnd);
      window.removeEventListener("pointercancel", onEnd);
    };

    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", onEnd);
    window.addEventListener("pointercancel", onEnd);
  };

  if (!open) return null;

  const surfaces: BotStageSurface[] = stageSurfaces ?? (virtualDesktopEnabled ? ["browser", "virtual"] : ["browser"]);
  const isLive = stage.streamState === "live";
  const accentColor = stage.youAreController
    ? "#24d1a0"
    : activeTakeover
      ? "#f2b84b"
      : stageSurface === "virtual"
        ? "#9584ff"
        : stageSurface === "desktop"
          ? "#55b5ff"
          : "#24d1a0";
  const occupiedByOther = Boolean(stage.controller && !stage.youAreController);

  return (
    <div
      data-bot-floating-stage=""
      data-collapsed={collapsed ? "true" : "false"}
      style={{
        left: pos.x,
        top: pos.y,
        width: size.width,
        height: size.height,
      }}
      className={cn(
        "fixed z-40 overflow-hidden bg-[#070d0b]/[0.97] text-[#eef7f3] select-none",
        collapsed ? "rounded-full" : "rounded-[16px]",
        stage.youAreController
          ? "border border-[#24d1a0]/65 shadow-[0_18px_42px_-10px_rgba(2,14,10,0.72),0_0_0_1px_rgba(36,209,160,0.28)]"
          : activeTakeover
            ? "border border-[#f2b84b]/55 shadow-[0_18px_42px_-10px_rgba(2,7,5,0.68)]"
            : "border border-white/12 shadow-[0_18px_42px_-10px_rgba(2,7,5,0.68),inset_0_1px_0_rgba(255,255,255,0.16)]",
        !dragging && "transition-[left,top,width,height,border-radius] duration-200 ease-ease motion-reduce:transition-none",
      )}
    >
      {/* Top living edge energy hairline */}
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 z-10 h-[1.5px]"
        style={{
          background: `linear-gradient(90deg, transparent 0%, ${accentColor}75 24%, ${accentColor} 50%, ${accentColor}75 76%, transparent 100%)`,
          opacity: isLive || stage.youAreController || Boolean(activeTakeover) ? 1 : 0.35,
        }}
      />

      {collapsed ? (
        <div
          onPointerDown={startDrag}
          onDoubleClick={() => setCollapsed(false)}
          className="flex h-full cursor-grab items-center gap-2 pl-3 pr-1.5 active:cursor-grabbing"
        >
          <span className="relative flex size-2 flex-none items-center justify-center" aria-hidden="true">
            {isLive || activeTakeover ? (
              <span
                className="absolute inset-0 animate-ping rounded-full opacity-55 motion-reduce:animate-none"
                style={{ backgroundColor: accentColor }}
              />
            ) : null}
            <span
              className="relative size-2 rounded-full"
              style={{ backgroundColor: accentColor, boxShadow: `0 0 8px ${accentColor}` }}
            />
          </span>
          <span className="min-w-0 flex-1 truncate text-[12px] font-medium text-[#eef7f3]">{agentName}</span>
          <div className="flex flex-none items-center gap-0.5">
            <button
              type="button"
              aria-label={t("bot.desktop.restoreMini")}
              title={t("bot.desktop.restoreMini")}
              onClick={() => setCollapsed(false)}
              className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
            >
              <ChevronUp className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
            <button
              type="button"
              aria-label={t("bot.desktop.dockIn")}
              title={t("bot.desktop.dockIn")}
              onClick={onDock}
              className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
            >
              <PanelRight className="h-3 w-3" aria-hidden="true" />
            </button>
            <button
              type="button"
              aria-label={t("bot.desktop.hide")}
              title={t("bot.desktop.hide")}
              onClick={onClose}
              className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
            >
              <X className="h-3 w-3" aria-hidden="true" />
            </button>
          </div>
        </div>
      ) : (
        <div className="relative flex h-full w-full flex-col">
          <div
            onPointerDown={startDrag}
            className="flex h-9 flex-none cursor-grab items-center gap-1.5 border-b border-white/[0.06] bg-[#0b1512]/90 px-2.5 active:cursor-grabbing"
          >
            <span className="relative flex size-2 flex-none items-center justify-center" aria-hidden="true">
              {isLive || activeTakeover ? (
                <span
                  className="absolute inset-0 animate-ping rounded-full opacity-55 motion-reduce:animate-none"
                  style={{ backgroundColor: accentColor }}
                />
              ) : null}
              <span
                className="relative size-2 rounded-full"
                style={{ backgroundColor: accentColor, boxShadow: `0 0 8px ${accentColor}` }}
              />
            </span>

            <span className="min-w-0 flex-1 truncate text-[12px] font-medium text-[#eef7f3]">{agentName}</span>

            {surfaces.length > 1 && onStageSurfaceChange ? (
              <div
                role="tablist"
                aria-label={t("bot.desktop.remoteTitle")}
                className="inline-flex flex-none items-center rounded-full bg-white/[0.06] p-0.5"
              >
                {surfaces.map((surface) => {
                  const selected = stageSurface === surface;
                  return (
                    <button
                      key={surface}
                      type="button"
                      role="tab"
                      aria-selected={selected}
                      onClick={() => onStageSurfaceChange(surface)}
                      className={cn(
                        "rounded-full px-1.5 py-0.5 text-[10.5px] font-medium transition-colors whitespace-nowrap",
                        selected ? "bg-white/14 text-white" : "text-[#a9bfb5] hover:text-white",
                      )}
                    >
                      {t(`bot.desktop.surface.${surface}`)}
                    </button>
                  );
                })}
              </div>
            ) : null}

            <div className="flex flex-none items-center gap-0.5">
              <button
                type="button"
                disabled={
                  !stage.supported ||
                  stage.connectionState !== "open" ||
                  stage.controlBusy ||
                  (!stage.youAreController && occupiedByOther)
                }
                aria-label={stage.youAreController ? t("bot.desktop.releaseControl") : t("bot.desktop.takeControl")}
                title={stage.youAreController ? t("bot.desktop.releaseControl") : t("bot.desktop.takeControl")}
                onClick={() =>
                  stage.youAreController ? stage.releaseControl() : stage.acquireControl(activeTakeover?.id)
                }
                className={cn(
                  "inline-flex h-6 items-center gap-1 rounded-full border px-2 text-[10.5px] font-medium transition-colors disabled:opacity-40",
                  stage.youAreController
                    ? "border-[#24d1a0]/70 bg-[#24d1a0]/20 text-[#5ff0c6]"
                    : "border-white/12 bg-white/[0.06] text-[#d6e7e0] hover:bg-white/12 hover:text-white",
                )}
              >
                <Hand className="h-3 w-3" aria-hidden="true" />
                <span>{stage.youAreController ? t("bot.desktop.inControl") : t("bot.desktop.takeControl")}</span>
              </button>

              <button
                type="button"
                aria-label={t("bot.desktop.dockIn")}
                title={t("bot.desktop.dockIn")}
                onClick={onDock}
                className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
              >
                <PanelRight className="h-3.5 w-3.5" aria-hidden="true" />
              </button>

              <button
                type="button"
                aria-label={t("bot.desktop.expand")}
                title={t("bot.desktop.expand")}
                onClick={onExpand}
                className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
              >
                <Maximize2 className="h-3 w-3" aria-hidden="true" />
              </button>

              <button
                type="button"
                aria-label={t("bot.desktop.collapseMini")}
                title={t("bot.desktop.collapseMini")}
                onClick={() => setCollapsed(true)}
                className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
              >
                <Minus className="h-3.5 w-3.5" aria-hidden="true" />
              </button>

              <button
                type="button"
                aria-label={t("bot.desktop.hide")}
                title={t("bot.desktop.hide")}
                onClick={onClose}
                className="grid size-6 place-items-center rounded-full text-[#a9bfb5] transition-colors hover:bg-white/12 hover:text-white"
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            </div>
          </div>

          <div className="min-h-0 flex-1 bg-[#060c0a]">
            <BotRemoteStageViewport
              stage={stage}
              interactive
              compact
              flush
              onExpand={onExpand}
              className="h-full w-full"
            />
          </div>
        </div>
      )}
    </div>
  );
}
