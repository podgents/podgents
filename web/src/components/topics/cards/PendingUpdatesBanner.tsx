import { memo } from "react";
import { ArrowUp, PanelRight, X } from "lucide-react";

import { useI18n } from "@/lib/i18n";
import type { PendingCardUpdate } from "./cardsGridTypes";

export interface PendingUpdatesBannerProps {
  pendingUpdates: PendingCardUpdate[];
  onJump: () => void;
  onOpenDetail: (topicId: string) => void;
  onDismiss: () => void;
}

/** Floating reminder bar shown when off-screen topic cards receive new messages. */
export const PendingUpdatesBanner = memo(function PendingUpdatesBanner({
  pendingUpdates,
  onJump,
  onOpenDetail,
  onDismiss,
}: PendingUpdatesBannerProps) {
  const { t } = useI18n();
  if (pendingUpdates.length === 0) return null;

  return (
    <div className="tc-new-updates-wrap">
      <div className="tc-new-updates-bar" role="status" aria-live="polite">
        <span className="tc-unread-dot" aria-hidden="true" />
        <span className="tc-new-updates-label">
          {pendingUpdates.length === 1
            ? t("topics.cards.newUpdateSingle", { title: pendingUpdates[0]!.title })
            : t("topics.cards.newUpdateMulti", { count: pendingUpdates.length })}
        </span>
        <div className="tc-new-updates-actions">
          <button type="button" className="tc-new-updates-btn is-primary" onClick={onJump}>
            <ArrowUp className="h-3 w-3 flex-none" aria-hidden="true" />
            <span>{t("topics.cards.jumpToUpdate")}</span>
          </button>
          <button
            type="button"
            className="tc-new-updates-btn hidden desk:inline-flex"
            onClick={() => onOpenDetail(pendingUpdates[0]!.id)}
          >
            <PanelRight className="h-3 w-3 flex-none" aria-hidden="true" />
            <span>{t("topics.cards.openDetail")}</span>
          </button>
          <button
            type="button"
            className="tc-new-updates-close"
            aria-label={t("common.close")}
            onClick={onDismiss}
          >
            <X className="h-3 w-3" aria-hidden="true" />
          </button>
        </div>
      </div>
    </div>
  );
});
