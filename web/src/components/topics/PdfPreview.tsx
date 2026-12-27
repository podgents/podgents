import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronLeft, ChevronRight, ZoomIn, ZoomOut } from "lucide-react";
import { Document, Page, pdfjs } from "react-pdf";

import "react-pdf/dist/Page/AnnotationLayer.css";
import "react-pdf/dist/Page/TextLayer.css";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

pdfjs.GlobalWorkerOptions.workerSrc = new URL("pdfjs-dist/build/pdf.worker.min.mjs", import.meta.url).toString();

const MIN_ZOOM = 0.5;
const MAX_ZOOM = 2.5;
const ZOOM_STEP = 0.25;
const MAX_PAGE_WIDTH = 960;
const MIN_PAGE_WIDTH = 280;

/**
 * PDF preview backed by PDF.js: one page at a time with page navigation and fit-width zoom.
 * The viewer measures its own width so pages stay readable from narrow drawers to wide modals.
 */
export default function PdfPreview({ url, name }: { url: string; name: string }) {
  const { t } = useI18n();
  const [numPages, setNumPages] = useState(0);
  const [page, setPage] = useState(1);
  const [zoom, setZoom] = useState(1);
  const [failed, setFailed] = useState(false);
  const [baseWidth, setBaseWidth] = useState(MIN_PAGE_WIDTH);
  const frameRef = useRef<HTMLDivElement | null>(null);
  const canvasRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    setFailed(false);
    setNumPages(0);
    setPage(1);
    setZoom(1);
  }, [url]);

  useEffect(() => {
    const node = frameRef.current;
    if (!node) return;
    const measure = () => {
      const available = node.clientWidth - 32;
      setBaseWidth(Math.min(Math.max(available || MIN_PAGE_WIDTH, MIN_PAGE_WIDTH), MAX_PAGE_WIDTH));
    };
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    const node = canvasRef.current;
    if (node && typeof node.scrollTo === "function") node.scrollTo({ top: 0, left: 0 });
  }, [page]);

  const goTo = useCallback(
    (next: number) => {
      setPage(Math.min(Math.max(next, 1), numPages || 1));
    },
    [numPages],
  );

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "ArrowLeft") {
        event.preventDefault();
        setPage((current) => Math.max(current - 1, 1));
      } else if (event.key === "ArrowRight") {
        event.preventDefault();
        setPage((current) => Math.min(current + 1, numPages || 1));
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [numPages]);

  const zoomOut = () => setZoom((value) => Math.max(MIN_ZOOM, Number((value - ZOOM_STEP).toFixed(2))));
  const zoomIn = () => setZoom((value) => Math.min(MAX_ZOOM, Number((value + ZOOM_STEP).toFixed(2))));
  const pageWidth = Math.round(baseWidth * zoom);

  return (
    <div
      ref={frameRef}
      role="region"
      aria-label={t("chat.attachmentPreview", { name })}
      className="flex h-[min(64dvh,640px)] w-full flex-col overflow-hidden rounded-[10px] border border-line bg-surface"
    >
      <div className="flex flex-none items-center gap-0.5 border-b border-line-soft bg-surface px-2 py-1.5">
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("chat.viewer.previousPage")}
          title={t("chat.viewer.previousPage")}
          disabled={page <= 1}
          onClick={() => goTo(page - 1)}
        >
          <ChevronLeft className="ic" aria-hidden="true" />
        </Button>
        <span className="min-w-[52px] text-center text-tiny tabular-nums text-ink-2">
          {page} / {numPages || "—"}
        </span>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("chat.viewer.nextPage")}
          title={t("chat.viewer.nextPage")}
          disabled={numPages === 0 || page >= numPages}
          onClick={() => goTo(page + 1)}
        >
          <ChevronRight className="ic" aria-hidden="true" />
        </Button>

        <span className="mx-1.5 h-4 w-px bg-line" aria-hidden="true" />

        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("chat.viewer.zoomOut")}
          title={t("chat.viewer.zoomOut")}
          disabled={zoom <= MIN_ZOOM}
          onClick={zoomOut}
        >
          <ZoomOut className="ic" aria-hidden="true" />
        </Button>
        <span className="min-w-[44px] text-center text-tiny tabular-nums text-ink-2">{Math.round(zoom * 100)}%</span>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("chat.viewer.zoomIn")}
          title={t("chat.viewer.zoomIn")}
          disabled={zoom >= MAX_ZOOM}
          onClick={zoomIn}
        >
          <ZoomIn className="ic" aria-hidden="true" />
        </Button>
      </div>

      <div ref={canvasRef} className="flex min-h-0 flex-1 items-start justify-center overflow-auto bg-sunken p-4">
        {failed ? (
          <p className="m-auto text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>
        ) : (
          <Document
            key={url}
            file={url}
            onLoadSuccess={({ numPages: total }) => {
              setNumPages(total);
              setPage(1);
            }}
            onLoadError={() => setFailed(true)}
            loading={
              <div className="grid min-h-[280px] w-full place-items-center">
                <MosaicSpinner size={22} />
              </div>
            }
            error={null}
          >
            <Page
              pageNumber={page}
              width={pageWidth}
              className="shadow-lg"
              loading={
                <div className="grid min-h-[280px] w-full place-items-center">
                  <MosaicSpinner size={22} />
                </div>
              }
              error={<p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>}
            />
          </Document>
        )}
      </div>
    </div>
  );
}
