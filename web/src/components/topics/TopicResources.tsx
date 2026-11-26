import { useMemo } from "react";
import { ArrowUpRight, ChevronRight, CircleDot, Download, Eye, GitCommit, GitPullRequest, Link2, Paperclip } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import {
  Attachment,
  AttachmentActions,
  AttachmentContent,
  AttachmentDescription,
  AttachmentMedia,
  AttachmentTitle,
  AttachmentTrigger,
} from "@/components/ui/attachment";
import type { ClientConfig } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { formatBytes } from "@/lib/conversationFormat";
import type { MessageAttachment, TopicResource } from "@/lib/conversation";
import { cn } from "@/lib/cn";
import type { TopicResourcesState } from "@/hooks/useTopicResources";
import { describeFile, previewKind, useAttachmentUrl } from "./AttachmentPreview";
import { describeResourceLink, resourceGallery, resourceKey, type ResourceLinkKind } from "./resourceDisplay";

/** How many resources the detail column shows before handing the rest to the resource dialog. */
export const RESOURCE_PREVIEW_LIMIT = 5;

/**
 * Files and links the topic produced.
 *
 * The column keeps the newest few in one quiet list and lets the dialog take over the rest;
 * images get thumbnails, other files show their type and size, and links name the pull request,
 * issue or commit they point at. The section is hidden when the topic produced nothing.
 */
export function TopicResources({
  state,
  config,
  onPreview,
  onDownload,
  onOpenAll,
}: {
  state?: TopicResourcesState;
  config?: ClientConfig;
  onPreview: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownload: (attachment: MessageAttachment) => void;
  onOpenAll?: () => void;
}) {
  const { t } = useI18n();
  const items = useMemo(() => usableResources(state?.items), [state?.items]);
  const gallery = useMemo(() => resourceGallery(items), [items]);
  if (!state) return null;
  if (!state.loading && !state.failed && items.length === 0) return null;

  const visible = items.slice(0, RESOURCE_PREVIEW_LIMIT);
  const truncated = items.length > visible.length;

  return (
    <section className="detail-sec" data-slot="topic-resources" aria-label={t("detail.resources")} aria-busy={state.loading || undefined}>
      <h4>
        {t("detail.resources")}
        {truncated && onOpenAll ? (
          <span className="right">
            <button type="button" className="detail-link" onClick={onOpenAll}>
              {t("detail.resources.viewAll")}
              <ChevronRight className="h-3 w-3" aria-hidden="true" />
            </button>
          </span>
        ) : null}
      </h4>

      {state.failed ? (
        <button type="button" className="w-fit text-left text-small text-err hover:underline" onClick={state.reload}>
          {t("detail.resources.loadFailed")}
        </button>
      ) : state.loading && items.length === 0 ? (
        <div role="status" aria-label={t("common.loading")} data-slot="topic-resources-loading">
          <div className="flex flex-col gap-2" aria-hidden="true">
            {[0, 1, 2].map((index) => (
              <div key={index} className="flex items-center gap-2.5">
                <span className="size-8 flex-none animate-pulse-soft rounded-md bg-surface-3" />
                <span className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <span className="h-2.5 w-2/3 animate-pulse-soft rounded-xs bg-surface-3" />
                  <span className="h-2 w-1/3 animate-pulse-soft rounded-xs bg-surface-3" />
                </span>
              </div>
            ))}
          </div>
        </div>
      ) : (
        <div className="flex flex-col gap-1">
          {visible.map((resource) => (
            <ResourceRow
              key={resourceKey(resource)}
              resource={resource}
              gallery={gallery}
              config={config}
              onPreview={onPreview}
              onDownload={onDownload}
            />
          ))}
        </div>
      )}
    </section>
  );
}

/** One resource row, shared by the column and the dialog so both read the same. */
export function ResourceRow({
  resource,
  gallery,
  config,
  onPreview,
  onDownload,
}: {
  resource: TopicResource;
  gallery: MessageAttachment[];
  config?: ClientConfig;
  onPreview: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownload: (attachment: MessageAttachment) => void;
}) {
  return resource.kind === "link" && resource.link ? (
    <ResourceLinkRow resource={resource} />
  ) : (
    <ResourceFileRow resource={resource} gallery={gallery} config={config} onPreview={onPreview} onDownload={onDownload} />
  );
}

function ResourceFileRow({
  resource,
  gallery,
  config,
  onPreview,
  onDownload,
}: {
  resource: TopicResource;
  gallery: MessageAttachment[];
  config?: ClientConfig;
  onPreview: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  onDownload: (attachment: MessageAttachment) => void;
}) {
  const { t } = useI18n();
  const attachment = resource.file;
  if (!attachment) return null;
  const kind = previewKind(attachment.name, attachment.content_type);
  const usable = attachment.status !== "missing";
  const opensPreview = Boolean(kind) && usable;
  const { url, failed: imageFailed } = useAttachmentUrl(config, attachment.file_id, kind === "image" && usable);
  // Image metadata arrives before the bytes; show the attachment's own processing state instead of a blank thumbnail.
  const imageLoading = kind === "image" && usable && Boolean(config) && !url && !imageFailed;

  return (
    <Attachment
      size="sm"
      state={!usable ? "error" : imageLoading ? "processing" : "done"}
      className="w-full min-w-0"
      data-kind={kind ?? "file"}
      aria-busy={imageLoading || undefined}
    >
      <AttachmentMedia
        variant={kind === "image" ? "image" : "icon"}
        className={cn(kind !== "image" && (opensPreview ? "bg-sage-100 text-brand-500" : "bg-terra-50 text-terra"))}
      >
        {kind === "image" && url ? (
          <img src={url} alt="" loading="lazy" decoding="async" />
        ) : imageLoading ? (
          <MosaicSpinner size={12} />
        ) : (
          <Paperclip className="ic" />
        )}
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
        {!usable ? null : opensPreview ? (
          <Eye className="ic text-ink-4" aria-hidden="true" />
        ) : (
          <Download className="ic text-ink-4" aria-hidden="true" />
        )}
      </AttachmentActions>
      <AttachmentTrigger
        aria-label={
          !usable
            ? t("chat.attachmentMissing")
            : opensPreview
              ? t("chat.attachmentPreview", { name: attachment.name })
              : t("chat.attachmentDownload", { name: attachment.name })
        }
        title={usable ? attachment.name : t("chat.attachmentMissing")}
        // A missing file has nothing to preview or download; the row stays as a record of what was shared.
        disabled={!usable}
        className="disabled:cursor-default"
        onClick={() => (opensPreview ? onPreview(attachment, gallery) : onDownload(attachment))}
      />
    </Attachment>
  );
}

function ResourceLinkRow({ resource }: { resource: TopicResource }) {
  const { t } = useI18n();
  const link = resource.link;
  if (!link) return null;
  const view = describeResourceLink(link);
  const Icon = linkIcon(view.kind);
  // A titled link keeps its message text as the title and its identifier underneath, so `owner/repo#12` stays readable in the narrow column.
  const detail = view.reference && view.reference !== view.title ? view.reference : view.host;

  return (
    <Attachment size="sm" state="done" className="w-full min-w-0" data-kind="link" data-link-kind={view.kind}>
      <AttachmentMedia variant="icon" className="bg-surface-3 text-ink-3">
        <Icon className="ic" aria-hidden="true" />
      </AttachmentMedia>
      <AttachmentContent>
        <AttachmentTitle>{view.title}</AttachmentTitle>
        <AttachmentDescription>{detail}</AttachmentDescription>
      </AttachmentContent>
      <AttachmentActions>
        <ArrowUpRight className="ic text-ink-4" aria-hidden="true" />
      </AttachmentActions>
      <a
        data-slot="attachment-trigger"
        href={view.href}
        target="_blank"
        rel="noreferrer noopener"
        aria-label={t("detail.resources.open", { title: view.title })}
        title={view.href}
        className="absolute inset-0 z-10 cursor-pointer outline-none focus-visible:shadow-ring"
      />
    </Attachment>
  );
}

/** Icon per link kind, so a pull request stays recognisable at a glance. */
export function linkIcon(kind: ResourceLinkKind) {
  switch (kind) {
    case "pull_request":
      return GitPullRequest;
    case "issue":
      return CircleDot;
    case "commit":
      return GitCommit;
    default:
      return Link2;
  }
}

/** Rows without a payload (unknown kind or a link without a URL) are ignored instead of rendering blank. */
export function usableResources(items: TopicResource[] | undefined): TopicResource[] {
  return (items ?? []).filter((item) =>
    item.kind === "file" ? Boolean(item.file) : item.kind === "link" ? Boolean(item.link?.url) : false,
  );
}
