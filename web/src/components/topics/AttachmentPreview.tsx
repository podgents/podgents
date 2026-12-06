import { useEffect, useRef, useState } from "react";
import { Download, Eye, FileQuestion, Paperclip } from "lucide-react";

import {
  Attachment,
  AttachmentAction,
  AttachmentActions,
  AttachmentContent,
  AttachmentDescription,
  AttachmentGroup,
  AttachmentMedia,
  AttachmentTitle,
  AttachmentTrigger,
} from "@/components/ui/attachment";

import type { ClientConfig } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { fetchFileBlob, type MessageAttachment } from "@/lib/conversation";
import { fileObjectUrl } from "@/lib/fileCache";
import { formatBytes } from "@/lib/conversationFormat";
import { cn } from "@/lib/cn";

/**
 * Attachment types the platform can render inline.
 *
 * - `image`: thumbnail plus full-size view;
 * - `pdf`: rendered by the browser's built-in reader;
 * - `text`: plain text/code/Markdown/CSV shown as-is.
 * Everything else (archives, Office documents, etc.) is download-only.
 */
type PreviewKind = "image" | "pdf" | "text";

const IMAGE_TYPES = new Set(["image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/bmp"]);
const IMAGE_EXT = /\.(png|jpe?g|gif|webp|avif|bmp)$/i;
const TEXT_TYPES = new Set([
  "application/json",
  "application/x-yaml",
  "application/yaml",
  "application/xml",
  "application/javascript",
  "application/sql",
]);
const TEXT_EXT = /\.(txt|md|markdown|json|jsonc|csv|tsv|log|ya?ml|toml|ini|conf|env|sql|sh|bash|zsh|go|py|ts|tsx|js|jsx|css|html|xml|svg)$/i;
const PDF_EXT = /\.pdf$/i;

export function previewKind(name: string, contentType?: string): PreviewKind | null {
  const type = (contentType ?? "").toLowerCase().split(";")[0]?.trim() ?? "";
  if (type) {
    if (IMAGE_TYPES.has(type)) return "image";
    if (type === "application/pdf") return "pdf";
    if (type.startsWith("text/") || TEXT_TYPES.has(type)) return "text";
    // Other binary types are not guessed from the file extension.
    if (type !== "application/octet-stream") return null;
  }
  if (IMAGE_EXT.test(name)) return "image";
  if (PDF_EXT.test(name)) return "pdf";
  if (TEXT_EXT.test(name)) return "text";
  return null;
}

export function isPreviewableImage(name: string, contentType?: string): boolean {
  return previewKind(name, contentType) === "image";
}

/** Image attachments in display order, without duplicates or unavailable files. */
export function imageAttachmentsOf(attachments: MessageAttachment[]): MessageAttachment[] {
  const seen = new Set<string>();
  return attachments.filter((attachment) => {
    if (attachment.status === "missing" || !isPreviewableImage(attachment.name, attachment.content_type)) return false;
    if (seen.has(attachment.file_id)) return false;
    seen.add(attachment.file_id);
    return true;
  });
}

/**
 * Markdown attachments render as documents; other text is shown as-is.
 * The extension wins over the MIME type: uploads often arrive as text/plain or
 * application/octet-stream even when the file is Markdown.
 */
export function isMarkdownFile(name: string, contentType?: string): boolean {
  if (/\.(md|markdown)$/i.test(name)) return true;
  const type = (contentType ?? "").toLowerCase().split(";")[0]?.trim() ?? "";
  return type === "text/markdown" || type === "text/x-markdown";
}

/** Text preview limit; larger files are download-only. */
export const TEXT_PREVIEW_LIMIT = 512 * 1024;

export function describeFile(contentType: string | undefined, name: string): string {
  const type = (contentType ?? "").split(";")[0]?.trim() ?? "";
  if (!type) return name.split(".").pop()?.toUpperCase() || "";
  const subtype = type.split("/")[1] ?? "";
  return subtype.toUpperCase();
}

/**
 * Returns a renderable URL for an attachment; skips the request when `enabled` is false (e.g. until scrolled into view).
 *
 * Bytes are read through the local file cache, so a file that has been shown before appears without
 * another download, and every mount of the same file shares one object URL.
 */
export function useAttachmentUrl(config: ClientConfig | undefined, fileId: string, enabled = true) {
  const baseUrl = config?.baseUrl ?? "";
  const workspaceId = config?.workspaceId ?? "";
  const token = config?.token ?? "";
  const ready = enabled && Boolean(workspaceId);
  const [url, setUrl] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    // Clear the previous URL when the attachment changes so a stale image never flashes.
    setUrl(null);
    setFailed(false);
    if (!ready || !config) return;
    let cancelled = false;
    fileObjectUrl(config, fileId, () => fetchFileBlob(config, fileId)).then((next) => {
      if (cancelled) return;
      if (next) setUrl(next);
      else setFailed(true);
    });
    return () => {
      cancelled = true;
    };
    // Compare config by field: the object is recreated on re-render, but the request should
    // only re-run when the target or token changes; depending on config itself would refetch every render.
  }, [ready, baseUrl, workspaceId, token, fileId]);

  return { url, failed };
}

/**
 * Resolves several attachments at once for a gallery. The local file cache keeps one
 * object URL per file, so thumbnails and the full-size viewer share the same bytes.
 */
export function useAttachmentUrls(config: ClientConfig | undefined, fileIds: string[]) {
  const baseUrl = config?.baseUrl ?? "";
  const workspaceId = config?.workspaceId ?? "";
  const token = config?.token ?? "";
  const key = fileIds.join("|");
  const [urls, setUrls] = useState<Record<string, string>>({});
  const [failed, setFailed] = useState<Record<string, boolean>>({});

  useEffect(() => {
    setUrls({});
    setFailed({});
    if (!config || !workspaceId || fileIds.length === 0) return;
    let cancelled = false;
    for (const fileId of fileIds) {
      fileObjectUrl(config, fileId, () => fetchFileBlob(config, fileId)).then((url) => {
        if (cancelled) return;
        if (url) setUrls((previous) => ({ ...previous, [fileId]: url }));
        else setFailed((previous) => ({ ...previous, [fileId]: true }));
      });
    }
    return () => {
      cancelled = true;
    };
    // `key` captures the file list; comparing the array itself would refetch on every render.
  }, [baseUrl, workspaceId, token, key]);

  return { urls, failed };
}

/** Reads text, falling back to FileReader when `Blob.text()` is unavailable. */
function blobText(blob: Blob): Promise<string> {
  if (typeof blob.text === "function") return blob.text();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ""));
    reader.onerror = () => reject(reader.error ?? new Error("read_failed"));
    reader.readAsText(blob);
  });
}

/** Raw text for text attachments; bytes come from the local file cache, so reopening does not download again. */
export function useAttachmentText(
  config: ClientConfig | undefined,
  fileId: string,
  sizeBytes: number | undefined,
  enabled: boolean,
) {
  const baseUrl = config?.baseUrl ?? "";
  const workspaceId = config?.workspaceId ?? "";
  const token = config?.token ?? "";
  const oversize = (sizeBytes ?? 0) > TEXT_PREVIEW_LIMIT;
  const ready = enabled && Boolean(workspaceId) && !oversize;
  const [text, setText] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    setText(null);
    setFailed(false);
    if (!ready || !config) return;
    let cancelled = false;
    fetchFileBlob(config, fileId)
      .then(blobText)
      .then((value) => {
        if (!cancelled) setText(value);
      })
      .catch(() => {
        if (!cancelled) setFailed(true);
      });
    return () => {
      cancelled = true;
    };
  }, [ready, baseUrl, workspaceId, token, fileId]);

  return { text, failed, oversize };
}

/** Requests bytes only after entering the viewport; loads immediately when IntersectionObserver is unavailable. */
function useInView(enabled: boolean) {
  const ref = useRef<HTMLDivElement | null>(null);
  const [seen, setSeen] = useState(!enabled);

  useEffect(() => {
    if (!enabled) {
      setSeen(true);
      return;
    }
    const node = ref.current;
    if (!node) return;
    if (typeof IntersectionObserver === "undefined") {
      setSeen(true);
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          setSeen(true);
          observer.disconnect();
        }
      },
      { rootMargin: "320px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [enabled]);

  return { ref, seen };
}

export interface AttachmentThumbProps {
  config?: ClientConfig;
  fileId: string;
  name: string;
  sizeBytes?: number;
  missing?: boolean;
  onOpen: () => void;
  onDownload: () => void;
  /** Compact thumbnail for the composer: image only, no name or size. */
  compact?: boolean;
  className?: string;
}

/**
 * Thumbnail for image attachments.
 *
 * Bytes load once the thumbnail scrolls into view and a click opens the full image.
 * When the content is unavailable (revoked permission, deleted file), fall back to a
 * downloadable file row instead of a broken image.
 */
function AttachmentThumb({
  config,
  fileId,
  name,
  sizeBytes,
  missing,
  onOpen,
  onDownload,
  compact = false,
  className,
}: AttachmentThumbProps) {
  const { t } = useI18n();
  const { ref, seen } = useInView(true);
  const { url, failed } = useAttachmentUrl(config, fileId, seen && !missing && Boolean(config));

  if (missing || failed) {
    return (
      <div ref={ref} className={cn("inline-flex max-w-full", className)}>
        <Attachment state="error" size="sm" className="mt-2 min-w-[min(240px,100%)] max-w-full">
          <AttachmentMedia>
            {missing ? <FileQuestion className="ic" /> : <Paperclip className="ic" />}
          </AttachmentMedia>
          <AttachmentContent>
            <AttachmentTitle>{name}</AttachmentTitle>
            <AttachmentDescription>
              {missing ? t("chat.attachmentMissing") : t("chat.attachmentPreviewFailed")}
            </AttachmentDescription>
          </AttachmentContent>
          <AttachmentActions>
            <AttachmentAction
              aria-label={t("chat.attachmentDownload", { name })}
              title={t("chat.attachmentDownload", { name })}
              onClick={onDownload}
            >
              <Download className="ic" aria-hidden="true" />
            </AttachmentAction>
          </AttachmentActions>
        </Attachment>
      </div>
    );
  }

  return (
    <div ref={ref} className={cn("inline-flex max-w-full", className)}>
      <Attachment
        orientation="vertical"
        size={compact ? "xs" : "sm"}
        className={cn("mt-2 gap-0 overflow-hidden p-0", compact ? "w-24" : "w-44")}
        data-kind="image"
      >
        <AttachmentMedia
          variant="image"
          className={cn("!w-full rounded-none", compact ? "!aspect-[3/2]" : "!aspect-[11/8]")}
        >
          {url ? (
            <img src={url} alt={name} loading="lazy" decoding="async" />
          ) : (
            <span className="grid size-full place-items-center" aria-hidden="true">
              <Paperclip className="ic" />
            </span>
          )}
        </AttachmentMedia>
        {compact ? null : (
          <AttachmentContent className="px-2 py-1.5">
            <AttachmentTitle>{name}</AttachmentTitle>
            {sizeBytes ? <AttachmentDescription className="mono">{formatBytes(sizeBytes)}</AttachmentDescription> : null}
          </AttachmentContent>
        )}
        <AttachmentTrigger aria-label={t("chat.attachmentPreview", { name })} title={name} onClick={onOpen} />
      </Attachment>
    </div>
  );
}

export interface MessageAttachmentsProps {
  attachments: MessageAttachment[];
  /** All images in the message, so the viewer can page through them. */
  gallery?: MessageAttachment[];
  config?: ClientConfig;
  onPreview: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownload: (attachment: MessageAttachment) => void;
}

export function MessageAttachments({ attachments, gallery, config, onPreview, onDownload }: MessageAttachmentsProps) {
  const { t } = useI18n();
  return (
    <AttachmentGroup className="mt-1">
      {attachments.map((attachment) => {
        const kind = previewKind(attachment.name, attachment.content_type);
        const usable = attachment.status !== "missing";
        if (kind === "image" && usable) {
          return (
            <AttachmentThumb
              key={attachment.file_id}
              config={config}
              fileId={attachment.file_id}
              name={attachment.name}
              sizeBytes={attachment.size_bytes}
              onOpen={() => (gallery ? onPreview(attachment, gallery) : onPreview(attachment))}
              onDownload={() => onDownload(attachment)}
            />
          );
        }
        // PDFs and text open a preview; archives and Office files still download on click.
        const opensPreview = Boolean(kind) && usable;
        return (
          <Attachment
            key={attachment.file_id}
            state={usable ? "done" : "error"}
            size="sm"
            className="mt-2 min-w-[min(240px,100%)] max-w-full"
            data-kind={kind ?? "file"}
          >
            <AttachmentMedia className={opensPreview ? "bg-sage-100 text-brand-500" : "bg-terra-50 text-terra"}>
              <Paperclip className="ic" />
            </AttachmentMedia>
            <AttachmentContent>
              <AttachmentTitle>{attachment.name}</AttachmentTitle>
              <AttachmentDescription>
                {!usable
                  ? t("chat.attachmentMissing")
                  : `${describeFile(attachment.content_type, attachment.name)}${
                      attachment.size_bytes ? ` · ${formatBytes(attachment.size_bytes)}` : ""
                    }`}
              </AttachmentDescription>
            </AttachmentContent>
            <AttachmentActions>
              {opensPreview ? <Eye className="ic text-ink-4" aria-hidden="true" /> : <Download className="ic text-ink-4" aria-hidden="true" />}
            </AttachmentActions>
            <AttachmentTrigger
              aria-label={
                opensPreview ? t("chat.attachmentPreview", { name: attachment.name }) : t("chat.attachmentDownload", { name: attachment.name })
              }
              title={!usable ? t("chat.attachmentMissing") : attachment.name}
              disabled={!usable && !kind}
              onClick={() => (opensPreview ? onPreview(attachment) : onDownload(attachment))}
            />
          </Attachment>
        );
      })}
    </AttachmentGroup>
  );
}
