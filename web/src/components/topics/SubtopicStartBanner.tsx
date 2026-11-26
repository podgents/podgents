import { CornerDownRight } from "lucide-react";

import { Button } from "@/components/ui/button";
import { useI18n } from "@/lib/i18n";

/**
 * Dormant subtopic strip: the first message is already visible as context, but no agent has
 * been triggered. The button is the explicit start; without permission the strip waits.
 */
export function SubtopicStartBanner({
  canStart,
  starting,
  onStart,
}: {
  canStart: boolean;
  starting: boolean;
  onStart: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="mx-auto flex w-full max-w-[880px] items-center gap-2.5 px-6 pt-3 text-small text-ink-3 animate-rise" role="status">
      <span className="grid size-6 flex-none place-items-center rounded-full bg-sage-100 text-brand-500">
        <CornerDownRight className="ic" aria-hidden="true" />
      </span>
      <span className="font-medium text-ink-2">{t("subtopic.notStarted")}</span>
      <span className="ml-auto">
        {canStart ? (
          <Button size="sm" variant="primary" onClick={onStart} disabled={starting}>
            {t("subtopic.start")}
          </Button>
        ) : (
          <span className="text-tiny text-ink-4">{t("subtopic.waitingStart")}</span>
        )}
      </span>
    </div>
  );
}
