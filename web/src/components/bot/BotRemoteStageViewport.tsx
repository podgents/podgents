import { useCallback, useEffect, useRef } from "react";
import { RefreshCw } from "lucide-react";

import type { RemoteStageController } from "@/hooks/useBot";
import { compactUrlLabel, VIRTUAL_DESKTOP_STAGE_SESSION } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

function mapCanvasPoint(
  canvas: HTMLCanvasElement,
  clientX: number,
  clientY: number,
  deviceWidth: number,
  deviceHeight: number,
): { x: number; y: number } | null {
  const rect = canvas.getBoundingClientRect();
  const cw = canvas.width || deviceWidth || 1280;
  const ch = canvas.height || deviceHeight || 720;
  const dw = deviceWidth || cw;
  const dh = deviceHeight || ch;
  if (!rect.width || !rect.height || !cw || !ch) return null;
  const scale = Math.min(rect.width / cw, rect.height / ch);
  const drawW = cw * scale;
  const drawH = ch * scale;
  const offsetX = rect.left + (rect.width - drawW) / 2;
  const offsetY = rect.top + (rect.height - drawH) / 2;
  const relX = (clientX - offsetX) / drawW;
  const relY = (clientY - offsetY) / drawH;
  if (relX < 0 || relX > 1 || relY < 0 || relY > 1) return null;
  return {
    x: Math.round(relX * dw),
    y: Math.round(relY * dh),
  };
}

function mouseButtonName(button: number): "left" | "middle" | "right" {
  if (button === 1) return "middle";
  if (button === 2) return "right";
  return "left";
}

function modifierMask(event: { altKey: boolean; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean }): number {
  let mask = 0;
  if (event.altKey) mask |= 1;
  if (event.ctrlKey) mask |= 2;
  if (event.metaKey) mask |= 4;
  if (event.shiftKey) mask |= 8;
  return mask;
}

export interface BotRemoteStageViewportProps {
  stage: RemoteStageController;
  /** Allow forwarding mouse/keyboard events when `stage.youAreController` is true. */
  interactive?: boolean;
  /** Compact mode overlays the URL pill in the bottom-left and allows clicking to expand when read-only. */
  compact?: boolean;
  onExpand?: () => void;
  className?: string;
}

/**
 * Shared remote browser/desktop canvas used in both the right-hand Desktop tab preview
 * and the full-window expanded modal.
 */
export function BotRemoteStageViewport({
  stage,
  interactive = true,
  compact = false,
  onExpand,
  className,
}: BotRemoteStageViewportProps) {
  const { t } = useI18n();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const lastMoveRef = useRef(0);
  const canSendInput = interactive && stage.youAreController && stage.connectionState === "open";
  const hasFrame = Boolean(stage.frame?.data);

  useEffect(() => {
    const canvas = canvasRef.current;
    const frame = stage.frame;
    if (!canvas || !frame?.data) return;
    let active = true;
    const img = new Image();
    img.onload = () => {
      if (!active) return;
      const ctx = canvas.getContext("2d");
      if (!ctx) return;
      const w = img.naturalWidth || frame.width || 1280;
      const h = img.naturalHeight || frame.height || 720;
      if (canvas.width !== w || canvas.height !== h) {
        canvas.width = w;
        canvas.height = h;
      }
      ctx.drawImage(img, 0, 0, w, h);
    };
    const mime = frame.content_type || "image/jpeg";
    img.src = `data:${mime};base64,${frame.data}`;
    return () => {
      active = false;
    };
  }, [stage.frame]);

  useEffect(() => {
    if (canSendInput && !compact) {
      canvasRef.current?.focus();
    }
  }, [canSendInput, compact]);

  const toPoint = useCallback(
    (clientX: number, clientY: number) => {
      const canvas = canvasRef.current;
      if (!canvas) return null;
      return mapCanvasPoint(canvas, clientX, clientY, stage.frameWidth, stage.frameHeight);
    },
    [stage.frameWidth, stage.frameHeight],
  );

  // Use a non-passive native wheel listener so scrolling over the remote viewport does not scroll the page.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || !canSendInput) return;
    const handleWheel = (event: WheelEvent) => {
      event.preventDefault();
      const pt = toPoint(event.clientX, event.clientY);
      if (!pt) return;
      stage.sendInput({
        type: "input_mouse",
        event_type: "mouseWheel",
        x: pt.x,
        y: pt.y,
        delta_x: Math.round(event.deltaX),
        delta_y: Math.round(event.deltaY),
        modifiers: modifierMask(event),
      });
    };
    canvas.addEventListener("wheel", handleWheel, { passive: false });
    return () => canvas.removeEventListener("wheel", handleWheel);
  }, [canSendInput, toPoint, stage.sendInput]);

  const statusText = !stage.supported
    ? stage.unsupportedReason === "official_runtime_host"
      ? t("bot.desktop.officialUnsupported")
      : t("bot.desktop.offline")
    : stage.connectionState === "connecting"
      ? t("bot.desktop.connecting")
      : stage.connectionState === "error" || stage.streamState === "error"
        ? stage.errorReason === "machine_offline"
          ? t("bot.desktop.offline")
          : t("bot.desktop.disconnected")
        : stage.streamState === "waiting_daemon"
          ? t("bot.desktop.waitingDaemon")
          : stage.sessionName === VIRTUAL_DESKTOP_STAGE_SESSION
            ? t("bot.desktop.virtualWaiting")
            : t("bot.desktop.waitingSession");

  const showRetry = stage.supported && (stage.connectionState === "error" || stage.streamState === "error");

  return (
    <div
      data-stage-viewport={compact ? "compact" : "expanded"}
      data-controlling={canSendInput ? "true" : "false"}
      className={cn(
        "relative flex min-h-0 min-w-0 items-center justify-center overflow-hidden rounded-[9px] border bg-[#08110e] select-none",
        canSendInput
          ? "border-[#23b58e] ring-2 ring-[#23b58e]/30"
          : "border-[#91c4b2]/20",
        compact && !canSendInput && onExpand && "cursor-pointer",
        className,
      )}
      style={{
        backgroundImage: "radial-gradient(rgba(145, 196, 178, 0.14) 1px, transparent 1px)",
        backgroundSize: "18px 18px",
      }}
      onClick={() => {
        if (compact && !canSendInput && onExpand && stage.supported) {
          onExpand();
        }
      }}
    >
      <canvas
        ref={canvasRef}
        tabIndex={canSendInput ? 0 : -1}
        aria-label={stage.frameTitle || stage.sessionName || t("bot.desktop.remoteTitle")}
        data-visible={hasFrame ? "true" : "false"}
        className={cn(
          "relative z-[1] block h-full w-full min-h-0 min-w-0 object-contain outline-none",
          !hasFrame && "hidden",
          canSendInput && "cursor-crosshair",
        )}
        onContextMenu={(event) => {
          if (canSendInput) event.preventDefault();
        }}
        onMouseDown={(event) => {
          if (!canSendInput) return;
          event.stopPropagation();
          canvasRef.current?.focus();
          const pt = toPoint(event.clientX, event.clientY);
          if (!pt) return;
          stage.sendInput({
            type: "input_mouse",
            event_type: "mousePressed",
            x: pt.x,
            y: pt.y,
            button: mouseButtonName(event.button),
            click_count: event.detail || 1,
            modifiers: modifierMask(event),
          });
        }}
        onMouseUp={(event) => {
          if (!canSendInput) return;
          const pt = toPoint(event.clientX, event.clientY);
          if (!pt) return;
          stage.sendInput({
            type: "input_mouse",
            event_type: "mouseReleased",
            x: pt.x,
            y: pt.y,
            button: mouseButtonName(event.button),
            click_count: event.detail || 1,
            modifiers: modifierMask(event),
          });
        }}
        onMouseMove={(event) => {
          if (!canSendInput) return;
          const now = performance.now();
          if (now - lastMoveRef.current < 32) return;
          lastMoveRef.current = now;
          const pt = toPoint(event.clientX, event.clientY);
          if (!pt) return;
          stage.sendInput({
            type: "input_mouse",
            event_type: "mouseMoved",
            x: pt.x,
            y: pt.y,
            modifiers: modifierMask(event),
          });
        }}
        onKeyDown={(event) => {
          if (!canSendInput) return;
          if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "v") {
            return;
          }
          event.preventDefault();
          event.stopPropagation();
          stage.sendInput({
            type: "input_keyboard",
            event_type: "keyDown",
            key: event.key,
            code: event.code,
            text: event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey ? event.key : undefined,
            modifiers: modifierMask(event),
          });
        }}
        onKeyUp={(event) => {
          if (!canSendInput) return;
          event.preventDefault();
          event.stopPropagation();
          stage.sendInput({
            type: "input_keyboard",
            event_type: "keyUp",
            key: event.key,
            code: event.code,
            modifiers: modifierMask(event),
          });
        }}
        onPaste={(event) => {
          if (!canSendInput) return;
          const pasted = event.clipboardData.getData("text");
          if (!pasted) return;
          event.preventDefault();
          event.stopPropagation();
          for (let offset = 0; offset < pasted.length; offset += 200) {
            stage.sendInput({
              type: "input_keyboard",
              event_type: "char",
              text: pasted.slice(offset, offset + 200),
            });
          }
        }}
      />

      {!hasFrame ? (
        <div className="relative z-[2] flex flex-col items-center gap-2.5 px-4 text-center">
          <span className="inline-flex items-center gap-2 rounded-full border border-[#72baa0]/25 bg-[#10201a]/90 px-3 py-1.5 text-[12px] font-medium text-[#d6e7e0]">
            <span
              className={cn(
                "size-1.5 rounded-full",
                showRetry
                  ? "bg-[#ec6d66]"
                  : stage.connectionState === "connecting" || stage.streamState === "waiting_daemon"
                    ? "animate-pulse bg-[#e6ac3a]"
                    : "bg-[#788c83]",
              )}
              aria-hidden="true"
            />
            <span>{statusText}</span>
          </span>
          {showRetry ? (
            <button
              type="button"
              onClick={(event) => {
                event.stopPropagation();
                stage.reconnect();
              }}
              className="inline-flex items-center gap-1.5 rounded-lg border border-[#23b58e]/45 bg-[#1fa07e]/20 px-2.5 py-1 text-[11.5px] font-medium text-[#d8faf0] transition-colors hover:bg-[#1fa07e]/35"
            >
              <RefreshCw className="h-3 w-3" aria-hidden="true" />
              {t("bot.desktop.retry")}
            </button>
          ) : null}
        </div>
      ) : null}

      {compact && hasFrame && stage.frameUrl ? (
        <div className="pointer-events-none absolute inset-x-2 bottom-2 z-[2] flex items-center justify-between gap-2">
          <span className="max-w-[85%] truncate rounded-full border border-white/10 bg-[#070e0c]/80 px-2.5 py-0.5 font-mono text-[10.5px] text-[#dcebe4] backdrop-blur-sm">
            {compactUrlLabel(stage.frameUrl)}
          </span>
        </div>
      ) : null}
    </div>
  );
}
