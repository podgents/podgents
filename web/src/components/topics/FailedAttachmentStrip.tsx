import { AlertCircle, RefreshCw, Upload, X } from "lucide-react";

import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

export interface FailedAttachmentStripProps {
  attachments: readonly DraftAttachment[];
  onRetry?: (id: string) => void | Promise<void>;
  onReselect?: (id: string) => void;
  onRemove: (id: string) => void;
  className?: string;
}

/** Compact inline recovery strip shown inside a composer when any attachment failed or expired after reload. */
export function FailedAttachmentStrip({
  attachments,
  onRetry,
  onReselect,
  onRemove,
  className,
}: FailedAttachmentStripProps) {
  const { t } = useI18n();
  const failed = attachments.filter((item) => item.status === "failed");
  if (failed.length === 0) return null;

  return (
    <div
      role="alert"
      data-slot="failed-attachment-strip"
      className={cn("flex flex-col gap-1 px-3 pb-1.5 pt-0.5", className)}
    >
      {failed.map((item) => {
        const canRetry = Boolean(!item.reselectRequired && item.file && onRetry);
        return (
          <div
            key={item.id}
            data-failed-attachment={item.id}
            className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-lg border border-err-line bg-err-bg px-2.5 py-1.5 text-tiny text-err"
          >
            <div className="flex min-w-0 flex-1 items-center gap-1.5">
              <AlertCircle className="size-3.5 flex-none" aria-hidden="true" />
              <span className="min-w-0 truncate font-medium">{item.name}</span>
              <span className="flex-none text-err/85">
                · {t(canRetry ? "chat.attachmentUploadFailed" : "chat.attachmentReselectNeeded")}
              </span>
            </div>
            <div className="ms-auto flex flex-none items-center gap-1">
              {canRetry ? (
                <button
                  type="button"
                  onClick={() => void onRetry?.(item.id)}
                  className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 text-tiny font-medium text-err transition-colors hover:bg-err/10 focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <RefreshCw className="size-3" aria-hidden="true" />
                  <span>{t("chat.attachmentRetry")}</span>
                </button>
              ) : onReselect ? (
                <button
                  type="button"
                  onClick={() => onReselect(item.id)}
                  className="inline-flex h-6 items-center gap-1 rounded-md px-1.5 text-tiny font-medium text-err transition-colors hover:bg-err/10 focus-visible:outline-none focus-visible:shadow-ring"
                >
                  <Upload className="size-3" aria-hidden="true" />
                  <span>{t("chat.attachmentReselect")}</span>
                </button>
              ) : null}
              <button
                type="button"
                onClick={() => onRemove(item.id)}
                aria-label={`${t("common.remove")} ${item.name}`}
                className="inline-flex h-6 items-center gap-0.5 rounded-md px-1.5 text-tiny font-medium text-err/85 transition-colors hover:bg-err/10 hover:text-err focus-visible:outline-none focus-visible:shadow-ring"
              >
                <X className="size-3" aria-hidden="true" />
                <span>{t("common.remove")}</span>
              </button>
            </div>
          </div>
        );
      })}
    </div>
  );
}
