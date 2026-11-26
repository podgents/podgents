import { Download, Eye, FileWarning, Paperclip } from "lucide-react";

import type { ClientConfig } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatBytes } from "@/lib/conversationFormat";
import type { MessageAttachment } from "@/lib/conversation";
import { cn } from "@/lib/cn";
import { describeFile, previewKind, useAttachmentUrl } from "./AttachmentPreview";

/** Context for attachments referenced in the body; metadata comes from this message's own attachments. */
export interface MarkdownAttachmentContext {
  attachments: MessageAttachment[];
  config?: ClientConfig;
  onPreview?: (attachment: MessageAttachment) => void;
  onDownload?: (attachment: MessageAttachment) => void;
}

/**
 * An attachment in the body (`![name](attachment:<id>)` or `[name](attachment:<id>)`).
 *
 * Images render in place, other files render as a file chip; both open a preview or download.
 * Only inline phrasing elements (`img` / `button`) are rendered, so it is safe inside a paragraph;
 * a missing referenced file shows "file unavailable" instead of a broken image.
 */
export function InlineAttachment({
  fileId,
  variant,
  fallbackLabel,
  context,
}: {
  fileId: string;
  variant: "image" | "file";
  fallbackLabel?: string;
  context?: MarkdownAttachmentContext;
}) {
  const { t } = useI18n();
  const attachment = context?.attachments.find((item) => item.file_id === fileId);
  const missing = !attachment || attachment.status === "missing";
  const name = attachment?.name ?? fallbackLabel ?? "";
  const kind = attachment ? previewKind(attachment.name, attachment.content_type) : null;
  const opensPreview = Boolean(kind) && !missing;
  const { url, failed } = useAttachmentUrl(context?.config, fileId, variant === "image" && !missing);

  const open = () => {
    if (!attachment || missing) return;
    if (opensPreview) context?.onPreview?.(attachment);
    else context?.onDownload?.(attachment);
  };

  if (variant === "image" && !missing && !failed) {
    return (
      <button
        type="button"
        data-slot="md-attachment-image"
        aria-label={t("chat.attachmentPreview", { name })}
        title={name}
        onClick={open}
        className="md-attachment-img my-1 block w-fit max-w-full cursor-zoom-in rounded-md border border-line-soft bg-sunken p-0 outline-none transition-[border-color,transform] duration-200 ease-spring hover:border-line-2 focus-visible:shadow-ring"
      >
        {url ? (
          <img className="md-img" src={url} alt={name} loading="lazy" decoding="async" />
        ) : (
          <span className="flex h-24 w-40 items-center justify-center text-ink-4" aria-hidden="true">
            <Paperclip className="ic" />
          </span>
        )}
      </button>
    );
  }

  const unavailable = missing || failed;
  return (
    <button
      type="button"
      data-slot="md-attachment-file"
      disabled={unavailable}
      aria-label={
        unavailable
          ? t("chat.attachmentMissing")
          : opensPreview
            ? t("chat.attachmentPreview", { name })
            : t("chat.attachmentDownload", { name })
      }
      title={unavailable ? t("chat.attachmentMissing") : name}
      onClick={open}
      className={cn(
        "mx-0.5 inline-flex max-w-full items-center gap-1.5 rounded-md border border-line bg-surface-2 px-1.5 py-0.5 align-baseline text-tiny text-ink-2",
        "transition-colors duration-150",
        unavailable ? "text-ink-4" : "hover:border-line-2 hover:bg-surface-3 hover:text-ink",
      )}
    >
      <span className="flex size-3 flex-none items-center justify-center text-ink-4 [&_svg]:size-3" aria-hidden="true">
        {unavailable ? <FileWarning /> : <Paperclip />}
      </span>
      <span className="min-w-0 max-w-[220px] truncate font-medium">{name || t("chat.attachmentMissing")}</span>
      {unavailable ? null : (
        <span className="flex-none text-ink-4">
          {[attachment ? describeFile(attachment.content_type, attachment.name) : "", attachment?.size_bytes ? formatBytes(attachment.size_bytes) : ""]
            .filter(Boolean)
            .join(" · ")}
        </span>
      )}
      <span className="flex size-3 flex-none items-center justify-center text-ink-4 [&_svg]:size-3" aria-hidden="true">
        {unavailable ? null : opensPreview ? <Eye /> : <Download />}
      </span>
    </button>
  );
}

