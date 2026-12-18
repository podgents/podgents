import { memo } from "react";

import { useI18n } from "@/lib/i18n";

export interface StreamStatusBannerProps {
  status: string;
  onRetry: () => void;
}

/** Shared connection-status banner for topic event streams. */
export const StreamStatusBanner = memo(function StreamStatusBanner({
  status,
  onRetry,
}: StreamStatusBannerProps) {
  const { t } = useI18n();

  if (status === "reconnecting") {
    return (
      <div
        className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-5 py-1.5 text-tiny text-warn"
        role="status"
      >
        <span className="sdot warn" aria-hidden="true" />
        {t("chat.stream.reconnecting")}
      </div>
    );
  }

  if (status === "error") {
    return (
      <div
        className="flex items-center gap-2 border-b border-err-line bg-err-bg px-5 py-1.5 text-tiny text-err"
        role="status"
      >
        <span className="sdot err" aria-hidden="true" />
        {t("chat.stream.offline")}
        <button type="button" className="ml-auto font-semibold underline" onClick={onRetry}>
          {t("common.refresh")}
        </button>
      </div>
    );
  }

  return null;
});
