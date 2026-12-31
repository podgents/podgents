import { memo } from "react";
import { CornerUpLeft, Paperclip, RotateCw, X } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { cn } from "@/lib/cn";
import type { DraftQuote } from "@/lib/composerDraft";
import type { Message, MessageQuote } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";

const ATTACH_IMAGE_RE = /!\[([^\]]*)\]\(\s*attachment:[0-9a-fA-F-]{36}\s*\)/g;
const ATTACH_LINK_RE = /\[([^\]]*)\]\(\s*attachment:[0-9a-fA-F-]{36}\s*\)/g;
const ATTACH_RAW_RE = /attachment:[0-9a-fA-F-]{36}/g;
const FENCED_CODE_RE = /```[\s\S]*?```|~~~[\s\S]*?~~~/g;
const MD_LINK_RE = /!?\[([^\]]+)\]\([^)]+\)/g;
const MAX_EXCERPT = 140;

/** Extracts a single-line plain-text excerpt free of attachment URLs and markdown noise. */
export function deriveClientQuoteExcerpt(message: Message): string {
  if (message.body_format !== "attachment_only" && message.body) {
    const cleaned = message.body
      .replace(ATTACH_IMAGE_RE, "$1")
      .replace(ATTACH_LINK_RE, "$1")
      .replace(FENCED_CODE_RE, " ")
      .replace(MD_LINK_RE, "$1")
      .replace(ATTACH_RAW_RE, "")
      .replace(/^\s{0,3}#{1,6}\s+/gm, "")
      .replace(/[`*>]/g, " ")
      .replace(/\s+/g, " ")
      .trim();
    if (cleaned) {
      return cleaned.length <= MAX_EXCERPT ? cleaned : `${cleaned.slice(0, MAX_EXCERPT - 1).trimEnd()}…`;
    }
  }
  for (const blk of message.blocks ?? []) {
    const record = blk as unknown as Record<string, unknown>;
    const title = typeof record["title"] === "string" ? record["title"].trim() : "";
    if (title) return title.length <= MAX_EXCERPT ? title : `${title.slice(0, MAX_EXCERPT - 1).trimEnd()}…`;
  }
  return "";
}

/** Builds a lightweight composer quote locator from a live message without copying mentions or attachments. */
export function draftQuoteFromMessage(message: Message, authorName: string): DraftQuote {
  return {
    messageId: message.id,
    sequence: message.sequence,
    authorKind: message.author_kind,
    authorId: message.author_id,
    authorName,
    excerpt: deriveClientQuoteExcerpt(message),
    attachmentCount: message.attachments?.length || undefined,
    verified: true,
  };
}

export interface MessageQuoteCardProps {
  quote: MessageQuote;
  authorLabel?: string;
  mine?: boolean;
  onJump?: (quote: MessageQuote) => void;
}

/** Restrained quote reference displayed above a sent message body, clickable to jump to the original message. */
export const MessageQuoteCard = memo(function MessageQuoteCard({
  quote,
  authorLabel,
  mine = false,
  onJump,
}: MessageQuoteCardProps) {
  const { t } = useI18n();

  if (quote.withdrawn || quote.restricted) {
    return (
      <div
        data-slot="message-quote-card"
        data-state={quote.withdrawn ? "withdrawn" : "restricted"}
        className={cn(
          "mb-1.5 flex max-w-full items-center gap-1.5 rounded-lg border-s-2 border-line-2 px-2.5 py-1 text-tiny text-ink-4",
          mine ? "bg-surface/45" : "bg-surface-3/45",
        )}
      >
        <CornerUpLeft className="size-3 shrink-0 opacity-70" aria-hidden="true" />
        <span className="truncate">
          {t(quote.withdrawn ? "chat.quote.withdrawn" : "chat.quote.restricted")}
        </span>
      </div>
    );
  }

  const resolvedAuthor = quote.author_name || authorLabel || "";
  const attachmentFallback =
    !quote.excerpt && quote.attachment_count && quote.attachment_count > 0
      ? quote.attachment_count === 1
        ? t("chat.quote.attachmentOne")
        : t("chat.quote.attachments", { count: quote.attachment_count })
      : "";
  const preview = quote.excerpt || attachmentFallback;
  const sequence = quote.sequence ?? 0;
  const clickable = Boolean(onJump && (quote.message_id || sequence > 0));

  const inner = (
    <>
      <CornerUpLeft className="size-3 shrink-0 text-brand-500/80" aria-hidden="true" />
      {resolvedAuthor ? (
        <span className="max-w-[34%] shrink-0 truncate font-medium text-ink-2">{resolvedAuthor}</span>
      ) : null}
      {sequence > 0 ? (
        <span className="shrink-0 text-[11px] tabular-nums text-ink-4">#{sequence}</span>
      ) : null}
      {preview ? (
        <span className="min-w-0 flex-1 truncate text-ink-3">{preview}</span>
      ) : null}
      {quote.excerpt && quote.attachment_count && quote.attachment_count > 0 ? (
        <span className="inline-flex shrink-0 items-center gap-0.5 text-[11px] text-ink-4">
          <Paperclip className="size-2.5" aria-hidden="true" />
          <span className="tabular-nums">{quote.attachment_count}</span>
        </span>
      ) : null}
    </>
  );

  const baseCls = cn(
    "msg-quote-card mb-1.5 flex w-full max-w-full items-center gap-1.5 rounded-lg border-s-2 border-brand-500/45 px-2.5 py-1 text-left text-tiny",
    mine ? "bg-surface/55" : "bg-surface-3/50",
  );

  if (!clickable) {
    return (
      <div data-slot="message-quote-card" className={baseCls}>
        {inner}
      </div>
    );
  }

  return (
    <button
      type="button"
      data-slot="message-quote-card"
      data-quote-jump="true"
      aria-label={sequence > 0 ? t("chat.quote.jump", { sequence }) : t("chat.quote.reply")}
      onPointerDown={(event) => event.stopPropagation()}
      onClick={() => onJump?.(quote)}
      className={cn(
        baseCls,
        "cursor-pointer transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
        mine ? "hover:bg-surface/85" : "hover:bg-surface-3/85",
      )}
    >
      {inner}
    </button>
  );
});

export interface ComposerQuotePreviewProps {
  quote: DraftQuote;
  onClear: () => void;
  compact?: boolean;
  verifying?: boolean;
  verifyFailed?: boolean;
  onRetryVerify?: () => void;
}

/** Compact quote strip seated inside the composer card without altering typed text. */
export const ComposerQuotePreview = memo(function ComposerQuotePreview({
  quote,
  onClear,
  compact = false,
  verifying = false,
  verifyFailed = false,
  onRetryVerify,
}: ComposerQuotePreviewProps) {
  const { t } = useI18n();
  const isVerified = Boolean(quote.verified);
  const attachmentFallback =
    isVerified && !quote.excerpt && quote.attachmentCount && quote.attachmentCount > 0
      ? quote.attachmentCount === 1
        ? t("chat.quote.attachmentOne")
        : t("chat.quote.attachments", { count: quote.attachmentCount })
      : "";
  const preview = isVerified ? quote.excerpt || attachmentFallback : "";

  return (
    <div
      data-slot="composer-quote-preview"
      data-state={isVerified ? "verified" : verifyFailed ? "error" : "verifying"}
      className={cn(
        "flex items-center gap-2 border-b border-line-soft/80 text-tiny",
        compact ? "px-3 py-1.5" : "px-4 py-2 desk:pe-11",
      )}
    >
      <CornerUpLeft className="size-3.5 shrink-0 text-brand-500" aria-hidden="true" />
      <div className="flex min-w-0 flex-1 items-center gap-1.5">
        {isVerified && quote.authorName ? (
          <span className="max-w-[32%] shrink-0 truncate font-medium text-ink-2">{quote.authorName}</span>
        ) : null}
        {quote.sequence > 0 ? (
          <span className="shrink-0 text-[11px] tabular-nums text-ink-4">#{quote.sequence}</span>
        ) : null}
        {isVerified ? (
          preview ? <span className="min-w-0 flex-1 truncate text-ink-3">{preview}</span> : null
        ) : verifyFailed ? (
          onRetryVerify ? (
            <button
              type="button"
              data-slot="composer-quote-retry"
              onClick={onRetryVerify}
              className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-tiny font-medium text-brand-soft transition-colors hover:bg-surface-3 hover:text-ink"
            >
              <RotateCw className="size-3" aria-hidden="true" />
              <span>{t("error.retry")}</span>
            </button>
          ) : null
        ) : verifying ? (
          <span className="inline-flex items-center text-ink-4" aria-label={t("common.loading")}>
            <MosaicSpinner size={10} />
          </span>
        ) : null}
      </div>
      <button
        type="button"
        data-slot="composer-quote-clear"
        onClick={onClear}
        aria-label={t("chat.quote.clear")}
        title={t("chat.quote.clear")}
        className="inline-grid size-6 shrink-0 place-items-center rounded-md text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
      >
        <X className="size-3.5" aria-hidden="true" />
      </button>
    </div>
  );
});
