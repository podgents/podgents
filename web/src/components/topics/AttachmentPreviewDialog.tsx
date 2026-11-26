import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from "react";
import { RotateCcw, X } from "lucide-react";

import { ErrorBoundary } from "@/components/ErrorBoundary";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import type { ClientConfig } from "@/lib/api";
import type { MessageAttachment } from "@/lib/conversation";
import { formatBytes } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import {
  TEXT_PREVIEW_LIMIT,
  isMarkdownFile,
  previewKind,
  useAttachmentText,
  useAttachmentUrl,
} from "./AttachmentPreview";
import { Markdown } from "./Markdown";
import { PreviewModal } from "./PreviewModal";

export interface AttachmentPreviewDialogProps {
  /** Null closes the dialog; otherwise previews this attachment. */
  attachment: MessageAttachment | null;
  /** Images to page through (the same message or the whole topic); the viewer starts at `attachment`. */
  gallery?: MessageAttachment[];
  config?: ClientConfig;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
}

/**
 * Routes previewable attachments to the matching viewer: images open a full-screen
 * lightbox, PDFs use the in-app reader, and text/Markdown render in a dialog.
 * Both viewers are loaded on demand so their bundles stay out of the first paint.
 */
export function AttachmentPreviewDialog({
  attachment,
  gallery,
  config,
  onClose,
  onDownload,
}: AttachmentPreviewDialogProps) {
  if (!attachment) return null;
  const kind = previewKind(attachment.name, attachment.content_type);
  if (kind === "image") {
    return (
      <ImageLightbox
        key={attachment.file_id}
        attachment={attachment}
        gallery={gallery}
        config={config}
        onClose={onClose}
        onDownload={onDownload}
      />
    );
  }
  return (
    <FilePreviewDialog
      key={attachment.file_id}
      attachment={attachment}
      config={config}
      onClose={onClose}
      onDownload={onDownload}
    />
  );
}

function ViewerLoading({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();

  // A chunk that never arrives must not trap the page: the overlay is closable like the viewer.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-[9999] grid place-items-center bg-[rgba(11,32,27,0.94)] text-white/80"
      role="dialog"
      aria-modal="true"
      aria-label={t("chat.viewer.lightbox")}
    >
      <MosaicSpinner size={26} />
      <button
        type="button"
        onClick={onClose}
        aria-label={t("common.close")}
        className="absolute right-3 top-3 grid size-10 place-items-center rounded-full text-white/70 transition-colors duration-150 hover:bg-white/10 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-white/40"
      >
        <X className="ic" aria-hidden="true" />
      </button>
    </div>
  );
}

/**
 * Image viewer loaded on demand; a failed load leaves the preview dialog in place with
 * retry and download instead of taking the page down.
 */
function ImageLightbox({
  attachment,
  gallery,
  config,
  onClose,
  onDownload,
}: {
  attachment: MessageAttachment;
  gallery?: MessageAttachment[];
  config?: ClientConfig;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
}) {
  const [attempt, setAttempt] = useState(0);
  const retry = useCallback(() => setAttempt((value) => value + 1), []);
  // A new lazy component per attempt: the failed import runs again.
  const Viewer = useMemo(() => lazy(() => import("./ImagePreviewLightbox")), [attempt]);

  return (
    <ErrorBoundary
      resetKey={attempt}
      fallback={
        <PreviewModal attachment={attachment} onClose={onClose} onDownload={onDownload}>
          <PreviewFailed onRetry={retry} />
        </PreviewModal>
      }
    >
      <Suspense fallback={<ViewerLoading onClose={onClose} />}>
        <Viewer
          attachment={attachment}
          gallery={gallery}
          config={config}
          onClose={onClose}
          onDownload={onDownload}
        />
      </Suspense>
    </ErrorBoundary>
  );
}

/** Fallback body shared by the viewers when the viewer itself cannot load. */
function PreviewFailed({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col items-start gap-3 py-1">
      <p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>
      <Button size="sm" onClick={onRetry}>
        <RotateCcw className="ic" aria-hidden="true" />
        {t("error.retry")}
      </Button>
    </div>
  );
}

function FilePreviewDialog({
  attachment,
  config,
  onClose,
  onDownload,
}: {
  attachment: MessageAttachment;
  config?: ClientConfig;
  onClose: () => void;
  onDownload: (attachment: MessageAttachment) => void;
}) {
  const { t } = useI18n();
  const kind = previewKind(attachment.name, attachment.content_type);
  const missing = attachment.status === "missing";
  const markdown = kind === "text" && isMarkdownFile(attachment.name, attachment.content_type);
  const [markdownView, setMarkdownView] = useState<"rendered" | "source">("rendered");
  const [pdfAttempt, setPdfAttempt] = useState(0);
  const retryPdf = useCallback(() => setPdfAttempt((value) => value + 1), []);
  // A new lazy component per attempt: the failed import runs again.
  const PdfViewer = useMemo(() => lazy(() => import("./PdfPreview")), [pdfAttempt]);
  const { url, failed } = useAttachmentUrl(config, attachment.file_id, Boolean(config && kind === "pdf" && !missing));
  const text = useAttachmentText(
    config,
    attachment.file_id,
    attachment.size_bytes,
    Boolean(config && kind === "text" && !missing),
  );

  const body = () => {
    if (!kind) return <p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>;
    if (missing) return <p className="m-0 text-small text-ink-3">{t("chat.attachmentMissing")}</p>;
    if (kind === "text") {
      if (text.oversize) {
        return <p className="m-0 text-small text-ink-3">{t("chat.attachmentTooLarge", { size: formatBytes(TEXT_PREVIEW_LIMIT) })}</p>;
      }
      if (text.failed) return <p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>;
      if (text.text === null) return <MosaicSpinner size={22} />;
      if (markdown) {
        if (markdownView === "source") return <pre className="attach-text">{text.text}</pre>;
        return (
          <div className="attach-markdown">
            <Markdown source={text.text} variant="doc" />
          </div>
        );
      }
      return <pre className="attach-text">{text.text}</pre>;
    }
    if (failed) return <p className="m-0 text-small text-ink-3">{t("chat.attachmentPreviewFailed")}</p>;
    if (!url) return <MosaicSpinner size={22} />;
    return (
      <ErrorBoundary resetKey={pdfAttempt} fallback={<PreviewFailed onRetry={retryPdf} />}>
        <Suspense
          fallback={
            <div className="grid min-h-[280px] w-full place-items-center">
              <MosaicSpinner size={22} />
            </div>
          }
        >
          <PdfViewer url={url} name={attachment.name} />
        </Suspense>
      </ErrorBoundary>
    );
  };

  // The view switch is only useful once the Markdown text is available.
  const headerAction =
    markdown && text.text !== null && !text.failed && !text.oversize ? (
      <Segmented
        size="sm"
        value={markdownView}
        onValueChange={setMarkdownView}
        label={t("chat.attachmentView")}
        options={[
          { value: "rendered", label: t("chat.attachmentViewRendered") },
          { value: "source", label: t("chat.attachmentViewSource") },
        ]}
      />
    ) : undefined;

  return (
    <PreviewModal
      attachment={attachment}
      onClose={onClose}
      onDownload={onDownload}
      headerAction={headerAction}
    >
      <div className="attach-preview" data-kind={kind ?? "none"}>
        {body()}
      </div>
    </PreviewModal>
  );
}
