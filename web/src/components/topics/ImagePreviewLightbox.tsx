import { useCallback, useEffect, useMemo, useState } from "react";
import { Download, X } from "lucide-react";
import Lightbox from "yet-another-react-lightbox";
import Counter from "yet-another-react-lightbox/plugins/counter";
import Zoom from "yet-another-react-lightbox/plugins/zoom";
import "yet-another-react-lightbox/styles.css";
import "yet-another-react-lightbox/plugins/counter.css";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import type { ClientConfig } from "@/lib/api";
import type { MessageAttachment } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useReducedMotion } from "@/providers/preferences";
import { imageAttachmentsOf, useAttachmentUrls } from "./AttachmentPreview";
import { LightboxDialog } from "./LightboxDialog";
import { PreviewModal } from "./PreviewModal";

const LIGHTBOX_NO_SCROLL = { disabled: true } as const;
const LIGHTBOX_CONTROLLER = { closeOnEscape: false } as const;
const LIGHTBOX_PORTAL_CONTAINER = {
  role: "presentation",
  "aria-modal": undefined,
  "aria-label": undefined,
} as const;

export interface ImagePreviewLightboxProps {
  attachment: MessageAttachment;
  /** Images to page through (the same message or the whole topic); the viewer starts at `attachment`. */
  gallery?: MessageAttachment[];
  config?: ClientConfig;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
}

/**
 * Full-screen image viewer with zoom, pan, swipe and keyboard navigation.
 * Bytes come from the existing authenticated blob cache; the download action reuses
 * the conversation download path so the original file name is preserved.
 */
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
    const source = gallery && gallery.length > 0 ? gallery : [attachment];
    const list = imageAttachmentsOf(source);
    if (!list.some((item) => item.file_id === attachment.file_id)) list.unshift(attachment);
    return list;
  }, [attachment, gallery]);
  const fileIds = useMemo(() => images.map((item) => item.file_id), [images]);
  const { urls, failed } = useAttachmentUrls(config, fileIds);
  const clickedFailed = !config || Boolean(failed[attachment.file_id]);
  const settled = images.every((item) => urls[item.file_id] || failed[item.file_id]);
  const ready = Boolean(urls[attachment.file_id]) && settled;
  const visible = useMemo(() => images.filter((item) => urls[item.file_id]), [images, urls]);
  // The viewer syncs its state from the slides prop, so the array must keep one identity while
  // the viewer is open; rebuilding it per render would send every navigation back to the start.
  const slides = useMemo(
    () =>
      visible.flatMap((item) => {
        const src = urls[item.file_id];
        return src ? [{ src, alt: item.name }] : [];
      }),
    [visible, urls],
  );
  const startIndex = useMemo(
    () => Math.max(0, visible.findIndex((item) => item.file_id === attachment.file_id)),
    [visible, attachment.file_id],
  );
  const [current, setCurrent] = useState<number | null>(null);
  const [showLoading, setShowLoading] = useState(false);
  const [portalRoot, setPortalRoot] = useState<HTMLDivElement | null>(null);
  const activeIndex = current ?? startIndex;
  const currentAttachment = visible[activeIndex] ?? attachment;
  const onView = useCallback(({ index }: { index: number }) => setCurrent(index), []);
  const handlers = useMemo(() => ({ view: onView }), [onView]);
  const single = slides.length <= 1;
  const plugins = useMemo(() => (single ? [Zoom] : [Zoom, Counter]), [single]);
  // A one-image gallery has nowhere to page, so the arrows and the counter would only add noise.
  const render = useMemo(() => (single ? { buttonPrev: () => null, buttonNext: () => null } : undefined), [single]);
  const portal = useMemo(
    () => (portalRoot ? { root: portalRoot, container: LIGHTBOX_PORTAL_CONTAINER } : undefined),
    [portalRoot],
  );

  useEffect(() => {
    if (ready || clickedFailed) {
      setShowLoading(false);
      return;
    }
    const timer = window.setTimeout(() => setShowLoading(true), 120);
    return () => window.clearTimeout(timer);
  }, [ready, clickedFailed]);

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
        onClose={onClose}
        autoFocus={showLoading}
        className={showLoading ? "grid place-items-center bg-[rgba(11,32,27,0.94)] text-white/80" : undefined}
      >
        {showLoading ? (
          <>
            <MosaicSpinner size={26} />
            <button
              type="button"
              onClick={onClose}
              aria-label={t("common.close")}
              className="absolute right-3 top-3 grid size-10 place-items-center rounded-full text-white/70 transition-colors duration-150 hover:bg-white/10 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/40"
            >
              <X className="ic" aria-hidden="true" />
            </button>
          </>
        ) : null}
      </LightboxDialog>
    );
  }

  const downloadButton = (
    <button
      key="download"
      type="button"
      className="yarl__button"
      aria-label={t("chat.attachmentDownload", { name: currentAttachment.name })}
      title={t("chat.attachmentDownload", { name: currentAttachment.name })}
      onClick={() => onDownload(currentAttachment)}
    >
      <Download className="yarl__icon" aria-hidden="true" />
    </button>
  );

  return (
    <LightboxDialog onClose={onClose} autoFocus={false}>
      <div ref={setPortalRoot} className="h-full w-full" />
      {portal ? (
        <Lightbox
          open
          close={onClose}
          index={startIndex}
          slides={slides}
          plugins={plugins}
          render={render}
          className="attachment-lightbox"
          portal={portal}
          noScroll={LIGHTBOX_NO_SCROLL}
          controller={LIGHTBOX_CONTROLLER}
          labels={{
            Previous: t("chat.viewer.previous"),
            Next: t("chat.viewer.next"),
            Close: t("common.close"),
            Lightbox: t("chat.viewer.lightbox"),
            Slide: t("chat.viewer.slide"),
            "Photo gallery": t("chat.viewer.gallery"),
            "{index} of {total}": t("chat.viewer.imageIndex", { index: "{index}", total: "{total}" }),
            "Zoom in": t("chat.viewer.zoomIn"),
            "Zoom out": t("chat.viewer.zoomOut"),
          }}
          toolbar={{ buttons: [downloadButton, "close"] }}
          carousel={{ finite: single, padding: "16px", spacing: "24px", imageFit: "contain" }}
          animation={
            reducedMotion
              ? { fade: 0, swipe: 0, navigation: 0 }
              : { fade: 220, swipe: 320, navigation: 240 }
          }
          on={handlers}
        />
      ) : null}
    </LightboxDialog>
  );
}
