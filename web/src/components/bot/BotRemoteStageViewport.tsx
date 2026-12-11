import { useCallback, useEffect, useRef } from "react";
import { RefreshCw } from "lucide-react";

import type { RemoteStageController } from "@/hooks/useBot";
import {
  compactUrlLabel,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  type BotStageFrame,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

function base64ToBlob(base64: string, mime: string): Blob {
  const binary = atob(base64);
  const len = binary.length;
  const bytes = new Uint8Array(len);
  for (let i = 0; i < len; i += 1) {
    bytes[i] = binary.charCodeAt(i);
  }
  return new Blob([bytes], { type: mime });
}

function releaseCanvasBackingStore(canvas: HTMLCanvasElement | null): void {
  if (!canvas) return;
  if (canvas.width !== 0 || canvas.height !== 0) {
    canvas.width = 0;
    canvas.height = 0;
  }
}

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
  /** Flush mode removes outer border radius when hosted edge-to-edge inside an obsidian stage chassis. */
  flush?: boolean;
  onExpand?: () => void;
  className?: string;
}

/**
 * Shared obsidian-glass remote browser/desktop viewport used across embedded preview cards,
 * floating PiP mini-windows, and the expanded focus studio modal.
 */
export function BotRemoteStageViewport({
  stage,
  interactive = true,
  compact = false,
  flush = false,
  onExpand,
  className,
}: BotRemoteStageViewportProps) {
  const { t } = useI18n();
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const lastMoveRef = useRef(0);
  const canSendInput = interactive && stage.youAreController && stage.connectionState === "open";
  const hasFrame = stage.hasFrame ?? Boolean(stage.frame?.data);
  const isVirtual = isVirtualDesktopStageSession(stage.sessionName);
  const isHostDesktop = isHostDesktopStageSession(stage.sessionName);
  const accentColor = canSendInput
    ? "#24d1a0"
    : isVirtual
      ? "#9584ff"
      : isHostDesktop
        ? "#55b5ff"
        : "#24d1a0";

  // Decode and draw frames off the React render path with single-flight latest-frame coalescing.
  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;

    let disposed = false;
    let decoding = false;
    let pending: BotStageFrame | null = null;
    let activeImg: HTMLImageElement | null = null;

    const paintSource = (source: CanvasImageSource, w: number, h: number) => {
      const ctx = canvas.getContext("2d", { alpha: false });
      if (!ctx) return;
      if (canvas.width !== w || canvas.height !== h) {
        canvas.width = w;
        canvas.height = h;
      }
      ctx.drawImage(source, 0, 0, w, h);
    };

    const decodeFrame = async (frame: BotStageFrame) => {
      const mime = frame.content_type || "image/jpeg";
      if (typeof createImageBitmap === "function" && typeof Blob !== "undefined" && typeof atob === "function") {
        const blob = base64ToBlob(frame.data, mime);
        const bitmap = await createImageBitmap(blob);
        try {
          if (disposed) return;
          const w = bitmap.width || frame.width || 1280;
          const h = bitmap.height || frame.height || 720;
          paintSource(bitmap, w, h);
        } finally {
          bitmap.close();
        }
        return;
      }

      await new Promise<void>((resolve) => {
        const img = new Image();
        activeImg = img;
        const finish = () => {
          img.onload = null;
          img.onerror = null;
          if (activeImg === img) activeImg = null;
          resolve();
        };
        img.onload = () => {
          if (!disposed) {
            const w = img.naturalWidth || frame.width || 1280;
            const h = img.naturalHeight || frame.height || 720;
            paintSource(img, w, h);
          }
          finish();
        };
        img.onerror = finish;
        img.src = `data:${mime};base64,${frame.data}`;
      });
    };

    const drain = () => {
      if (disposed || decoding) return;
      const next = pending;
      if (!next) return;
      pending = null;
      decoding = true;
      void decodeFrame(next)
        .catch(() => undefined)
        .finally(() => {
          decoding = false;
          if (!disposed && pending) drain();
        });
    };

    const enqueue = (frame: BotStageFrame | null) => {
      if (disposed) return;
      if (!frame?.data) {
        pending = null;
        releaseCanvasBackingStore(canvas);
        return;
      }
      pending = frame;
      drain();
    };

    const initial = stage.getLatestFrame?.() ?? stage.frame;
    if (initial?.data) {
      enqueue(initial);
    }

    const unsubscribe = stage.subscribeFrame?.(enqueue);

    return () => {
      disposed = true;
      pending = null;
      unsubscribe?.();
      if (activeImg) {
        activeImg.onload = null;
        activeImg.onerror = null;
        activeImg.src = "";
        activeImg = null;
      }
      releaseCanvasBackingStore(canvas);
    };
  }, [stage.subscribeFrame, stage.getLatestFrame, stage.frame]);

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
      : stage.unsupportedReason === "vdesktop_not_leased"
        ? t("bot.desktop.virtualWaiting")
        : t("bot.desktop.offline")
    : stage.connectionState === "connecting"
      ? t("bot.desktop.connecting")
      : stage.connectionState === "error" || stage.streamState === "error"
        ? stage.errorReason === "machine_offline"
          ? t("bot.desktop.offline")
          : stage.errorReason === "vdesktop_not_leased"
            ? t("bot.desktop.virtualWaiting")
            : stage.errorReason === "screen_recording_required"
              ? t("bot.desktop.screenRecordingRequired")
              : stage.errorReason === "desktop_unavailable"
                ? t("bot.desktop.desktopUnavailable")
                : t("bot.desktop.disconnected")
        : stage.streamState === "waiting_daemon"
          ? t("bot.desktop.waitingDaemon")
          : isVirtual
            ? t("bot.desktop.virtualWaiting")
            : isHostDesktop
              ? t("bot.desktop.desktopWaiting")
              : t("bot.desktop.waitingSession");

  const showRetry = stage.supported && (stage.connectionState === "error" || stage.streamState === "error");
  const isConnecting =
    !showRetry && (stage.connectionState === "connecting" || stage.streamState === "waiting_daemon");

  return (
    <div
      data-stage-viewport={compact ? "compact" : "expanded"}
      data-controlling={canSendInput ? "true" : "false"}
      className={cn(
        "relative flex min-h-0 min-w-0 items-center justify-center overflow-hidden bg-[#060c0a] select-none transition-[border-color,box-shadow] duration-200",
        !flush && "rounded-[12px] border",
        !flush && (canSendInput ? "border-[#24d1a0]/70 ring-2 ring-[#24d1a0]/25" : "border-white/10"),
        compact && !canSendInput && onExpand && "cursor-pointer",
        className,
      )}
      style={{
        backgroundImage: `radial-gradient(65% 60% at 50% 45%, ${accentColor}14, transparent 72%)`,
      }}
      onClick={() => {
        if (compact && !canSendInput && onExpand && stage.supported) {
          onExpand();
        }
      }}
    >
      {/* Subtle architectural mesh behind empty/loading viewport */}
      {!hasFrame ? (
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0 opacity-60"
          style={{
            backgroundImage:
              "linear-gradient(rgba(160, 210, 192, 0.045) 1px, transparent 1px), linear-gradient(90deg, rgba(160, 210, 192, 0.045) 1px, transparent 1px)",
            backgroundSize: "26px 26px",
            maskImage: "radial-gradient(ellipse 74% 74% at 50% 50%, #000 25%, transparent 100%)",
            WebkitMaskImage: "radial-gradient(ellipse 74% 74% at 50% 50%, #000 25%, transparent 100%)",
          }}
        />
      ) : null}

      {/* Optical corner viewfinder reticles illuminate when the user holds live control */}
      {canSendInput ? (
        <div aria-hidden="true" className="pointer-events-none absolute inset-2 z-[3]">
          <span className="absolute left-0 top-0 size-3 rounded-tl-[4px] border-l-2 border-t-2 border-[#5ff0c6] drop-shadow-[0_0_6px_rgba(36,209,160,0.65)]" />
          <span className="absolute right-0 top-0 size-3 rounded-tr-[4px] border-r-2 border-t-2 border-[#5ff0c6] drop-shadow-[0_0_6px_rgba(36,209,160,0.65)]" />
          <span className="absolute bottom-0 left-0 size-3 rounded-bl-[4px] border-b-2 border-l-2 border-[#5ff0c6] drop-shadow-[0_0_6px_rgba(36,209,160,0.65)]" />
          <span className="absolute bottom-0 right-0 size-3 rounded-br-[4px] border-b-2 border-r-2 border-[#5ff0c6] drop-shadow-[0_0_6px_rgba(36,209,160,0.65)]" />
        </div>
      ) : null}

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
          <div className="relative grid size-8 place-items-center" aria-hidden="true">
            <span
              className="absolute inset-0 rounded-full border-[1.5px]"
              style={{ borderColor: showRetry ? "rgba(242,109,102,0.28)" : `${accentColor}30` }}
            />
            <span
              className={cn(
                "absolute inset-0 rounded-full border-[1.5px] border-transparent",
                isConnecting && "animate-spin motion-reduce:animate-none",
              )}
              style={{
                borderTopColor: showRetry ? "#f26d66" : isConnecting ? "#f2b84b" : accentColor,
              }}
            />
            <span
              className="size-1.5 rounded-full"
              style={{
                backgroundColor: showRetry ? "#f26d66" : isConnecting ? "#f2b84b" : accentColor,
                boxShadow: `0 0 8px ${showRetry ? "#f26d66" : accentColor}`,
              }}
            />
          </div>

          <span className="inline-flex items-center gap-1.5 rounded-full border border-white/10 bg-[#0c1613]/92 px-3 py-1 text-[11.5px] font-medium text-[#e4f2ec]">
            <span>{statusText}</span>
          </span>

          {showRetry ? (
            <button
              type="button"
              onClick={(event) => {
                event.stopPropagation();
                stage.reconnect();
              }}
              className="inline-flex items-center gap-1.5 rounded-full border border-[#24d1a0]/45 bg-[#24d1a0]/18 px-3 py-1 text-[11.5px] font-medium text-[#d8faf0] transition-colors hover:bg-[#24d1a0]/32"
            >
              <RefreshCw className="h-3 w-3" aria-hidden="true" />
              {t("bot.desktop.retry")}
            </button>
          ) : null}
        </div>
      ) : null}

      {compact && hasFrame && stage.frameUrl ? (
        <div className="pointer-events-none absolute inset-x-2.5 bottom-2.5 z-[2] flex items-center justify-between gap-2">
          <span className="max-w-[85%] truncate rounded-full border border-white/10 bg-[#060c0a]/88 px-2.5 py-0.5 font-mono text-[10.5px] text-[#e4f2ec]">
            {compactUrlLabel(stage.frameUrl)}
          </span>
        </div>
      ) : null}
    </div>
  );
}
