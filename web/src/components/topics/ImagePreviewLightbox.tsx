import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type MouseEvent, type PointerEvent, type WheelEvent } from "react";
import { ChevronLeft, ChevronRight, Download, X, ZoomIn, ZoomOut } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import type { MessageAttachment } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";
import { imageAttachmentsOf, useAttachmentUrls } from "./AttachmentPreview";
import { LightboxDialog } from "./LightboxDialog";
import { PreviewModal } from "./PreviewModal";

export interface ImagePreviewLightboxProps {
  attachment: MessageAttachment;
  gallery?: MessageAttachment[];
  config?: ClientConfig;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
}

const BTN =
  "grid size-10 place-items-center rounded-full text-[var(--yarl__color_button,rgba(245,246,242,0.78))] transition-colors duration-150 hover:bg-white/10 hover:text-[var(--yarl__color_button_active,#f5f6f2)] disabled:pointer-events-none disabled:text-[var(--yarl__color_button_disabled,rgba(245,246,242,0.32))] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/40";

/** Zero-dependency full-screen image viewer with zoom, pan, swipe, and keyboard navigation. */
export default function ImagePreviewLightbox({
  attachment,
  gallery,
  config,
  onClose,
  onDownload,
}: ImagePreviewLightboxProps) {
  const { t } = useI18n();
  const reducedMotion = useReducedMotion();

  const images = useMemo(() => {
    const list = imageAttachmentsOf(gallery?.length ? gallery : [attachment]);
    if (!list.some((item) => item.file_id === attachment.file_id)) list.unshift(attachment);
    return list;
  }, [attachment, gallery]);

  const fileIds = useMemo(() => images.map((item) => item.file_id), [images]);
  const { urls, failed } = useAttachmentUrls(config, fileIds);
  const clickedFailed = !config || Boolean(failed[attachment.file_id]);
  const ready = Boolean(urls[attachment.file_id]) && images.every((item) => urls[item.file_id] || failed[item.file_id]);
  const visible = useMemo(() => images.filter((item) => urls[item.file_id]), [images, urls]);
  const startIndex = useMemo(
    () => Math.max(0, visible.findIndex((item) => item.file_id === attachment.file_id)),
    [visible, attachment.file_id],
  );

  const [current, setCurrent] = useState<number | null>(null);
  const [showLoading, setShowLoading] = useState(false);
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{ id: number; sx: number; sy: number; ox: number; oy: number; pan: boolean } | null>(null);
  const suppressClickRef = useRef(false);
  const closedRef = useRef(false);
  const closeOnce = useCallback(() => {
    if (closedRef.current) return;
    closedRef.current = true;
    onClose();
  }, [onClose]);

  const total = visible.length;
  const single = total <= 1;
  const activeIndex = total > 0 ? Math.min(current ?? startIndex, total - 1) : 0;
  const active = visible[activeIndex] ?? attachment;

  const reset = useCallback(() => {
    setZoom(1);
    setPan({ x: 0, y: 0 });
  }, []);

  const setScale = useCallback((next: number) => {
    const clamped = Math.max(1, Math.min(4, Math.round(next * 100) / 100));
    setZoom(clamped);
    if (clamped <= 1) setPan({ x: 0, y: 0 });
  }, []);

  const step = useCallback(
    (delta: number) => {
      if (total <= 1) return;
      setCurrent((prev) => ((prev ?? startIndex) + delta + total) % total);
      reset();
    },
    [total, startIndex, reset],
  );

  useEffect(() => {
    if (ready || clickedFailed) return setShowLoading(false);
    const id = window.setTimeout(() => setShowLoading(true), 120);
    return () => window.clearTimeout(id);
  }, [ready, clickedFailed]);

  // Capture Escape synchronously during the pending-blob window so underlying sheets never dismiss.
  useLayoutEffect(() => {
    if (ready || clickedFailed) return;
    const onEscape = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      e.preventDefault();
      e.stopImmediatePropagation();
      closeOnce();
    };
    document.addEventListener("keydown", onEscape, true);
    return () => document.removeEventListener("keydown", onEscape, true);
  }, [ready, clickedFailed, closeOnce]);

  useEffect(() => {
    if (!ready || clickedFailed) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "ArrowLeft") step(-1);
      else if (e.key === "ArrowRight") step(1);
      else if (e.key === "+" || e.key === "=") setScale(zoom + 0.5);
      else if (e.key === "-") setScale(zoom - 0.5);
      else if (e.key === "0") reset();
      else return;
      e.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [ready, clickedFailed, step, setScale, reset, zoom]);

  const onWheel = (e: WheelEvent<HTMLDivElement>) => {
    e.preventDefault();
    setScale(zoom + (e.deltaY < 0 ? 0.25 : -0.25));
  };

  const onDown = (e: PointerEvent<HTMLDivElement>) => {
    suppressClickRef.current = false;
    if ((typeof e.button === "number" && e.button !== 0) || (zoom <= 1 && single)) return;
    if (zoom > 1) {
      e.currentTarget.setPointerCapture?.(e.pointerId);
      setDragging(true);
    }
    drag.current = { id: e.pointerId, sx: e.clientX, sy: e.clientY, ox: pan.x, oy: pan.y, pan: zoom > 1 };
  };

  const onMove = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    const dx = e.clientX - d.sx;
    const dy = e.clientY - d.sy;
    if (Math.abs(dx) > 4 || Math.abs(dy) > 4) suppressClickRef.current = true;
    if (d.pan) setPan({ x: d.ox + dx, y: d.oy + dy });
  };

  const onUp = (e: PointerEvent<HTMLDivElement>) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    drag.current = null;
    setDragging(false);
    if (!d.pan) {
      const dx = e.clientX - d.sx;
      if (Math.abs(dx) >= 48 && Math.abs(dx) > Math.abs(e.clientY - d.sy)) {
        suppressClickRef.current = true;
        step(dx < 0 ? 1 : -1);
      }
    }
  };

  const onBackdropClick = (e: MouseEvent<HTMLDivElement>) => {
    if (suppressClickRef.current) {
      suppressClickRef.current = false;
      return;
    }
    if (e.target === e.currentTarget) closeOnce();
  };

  if (clickedFailed) {
    return (
      <PreviewModal attachment={attachment} onClose={onClose} onDownload={onDownload}>
        <p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>
      </PreviewModal>
    );
  }

  if (!ready) {
    return (
      <LightboxDialog
        onClose={closeOnce}
        autoFocus={showLoading}
        className={showLoading ? "grid place-items-center bg-[rgba(11,32,27,0.94)] text-white/80" : undefined}
      >
        {showLoading ? (
          <>
            <MosaicSpinner size={26} />
            <button type="button" onClick={closeOnce} aria-label={t("common.close")} className={cn(BTN, "absolute right-3 top-3")}>
              <X className="ic" aria-hidden="true" />
            </button>
          </>
        ) : null}
      </LightboxDialog>
    );
  }

  const dlLabel = t("chat.attachmentDownload", { name: active.name });

  return (
    <LightboxDialog onClose={closeOnce} autoFocus>
      <div
        className="attachment-lightbox relative flex h-full w-full select-none flex-col overflow-hidden bg-[var(--yarl__color_backdrop,rgba(11,32,27,0.94))]"
        role="region"
        aria-label={t("chat.viewer.gallery")}
      >
        <div className="pointer-events-none absolute inset-x-0 top-0 z-20 flex items-center justify-between p-3">
          {!single ? (
            <div className="yarl__counter pointer-events-auto px-2 py-1 text-small font-medium tabular-nums text-[var(--yarl__counter_color,rgba(245,246,242,0.72))]" aria-live="polite">
              {`${activeIndex + 1} / ${total}`}
            </div>
          ) : (
            <span />
          )}
          <div className="pointer-events-auto flex items-center gap-1">
            <button type="button" className={BTN} aria-label={t("chat.viewer.zoomOut")} disabled={zoom <= 1} onClick={() => setScale(zoom - 0.5)}>
              <ZoomOut className="size-5" aria-hidden="true" />
            </button>
            <button type="button" className={BTN} aria-label={t("chat.viewer.zoomIn")} disabled={zoom >= 4} onClick={() => setScale(zoom + 0.5)}>
              <ZoomIn className="size-5" aria-hidden="true" />
            </button>
            <button type="button" className={BTN} aria-label={dlLabel} title={dlLabel} onClick={() => onDownload(active)}>
              <Download className="size-5" aria-hidden="true" />
            </button>
            <button type="button" className={BTN} aria-label={t("common.close")} onClick={onClose}>
              <X className="size-5" aria-hidden="true" />
            </button>
          </div>
        </div>

        <div
          className={cn("relative flex h-full w-full items-center overflow-hidden", zoom > 1 ? (dragging ? "cursor-grabbing" : "cursor-grab") : "")}
          onWheel={onWheel}
          onPointerDown={onDown}
          onPointerMove={onMove}
          onPointerUp={onUp}
          onPointerCancel={onUp}
          onClick={onBackdropClick}
        >
          <div
            className="flex h-full w-full"
            style={{
              transform: `translate3d(-${activeIndex * 100}%,0,0)`,
              transition: reducedMotion ? "none" : "transform 240ms cubic-bezier(.2,.8,.2,1)",
            }}
          >
            {visible.map((item, idx) => {
              const isActive = idx === activeIndex;
              return (
                <div
                  key={item.file_id}
                  aria-hidden={!isActive}
                  aria-label={t("chat.viewer.slide")}
                  className="flex h-full w-full flex-none items-center justify-center p-4 sm:p-8"
                  onClick={onBackdropClick}
                >
                  <img
                    src={urls[item.file_id]}
                    alt={item.name}
                    draggable={false}
                    onDoubleClick={isActive ? () => (zoom > 1 ? reset() : setScale(2)) : undefined}
                    className="max-h-full max-w-full object-contain"
                    style={
                      isActive
                        ? {
                            transform: `translate3d(${pan.x}px, ${pan.y}px, 0) scale(${zoom})`,
                            transition: dragging || reducedMotion ? "none" : "transform 180ms cubic-bezier(.2,.8,.2,1)",
                          }
                        : undefined
                    }
                  />
                </div>
              );
            })}
          </div>
        </div>

        {!single ? (
          <>
            <button type="button" aria-label={t("chat.viewer.previous")} onClick={() => step(-1)} className={cn(BTN, "absolute left-3 top-1/2 z-20 size-11 -translate-y-1/2 bg-black/25 hover:bg-black/45")}>
              <ChevronLeft className="size-6" aria-hidden="true" />
            </button>
            <button type="button" aria-label={t("chat.viewer.next")} onClick={() => step(1)} className={cn(BTN, "absolute right-3 top-1/2 z-20 size-11 -translate-y-1/2 bg-black/25 hover:bg-black/45")}>
              <ChevronRight className="size-6" aria-hidden="true" />
            </button>
          </>
        ) : null}
      </div>
    </LightboxDialog>
  );
}
