import { RotateCcw, Save } from "lucide-react";

import { Gent } from "@/components/gent/Gent";
import { AgentNameConflictNotice } from "@/components/agents/AgentNameConflictNotice";
import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useI18n } from "@/lib/i18n";
import { isAgentNameConflict, type ApiFailure } from "@/lib/errors";

/**
 * Unsaved-changes bar (prototype `.save-bar`).
 *
 * Shown only for real changes; collapses once a save succeeds with the server's new version.
 * A failed save keeps the input and shows the error next to the save action without dismissing the form.
 */
export function AgentSaveBar({
  changes,
  saving,
  failure,
  blockedReason,
  hint,
  onSave,
  onDiscard,
}: {
  changes: number;
  saving: boolean;
  failure: ApiFailure | null;
  blockedReason?: string;
  hint?: string;
  onSave: () => void;
  onDiscard: () => void;
}) {
  const { t } = useI18n();
  // Minimum visible duration for the save spinner.
  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  if (changes === 0) return null;

  return (
    <div className="sticky bottom-3 z-[2] mt-4 flex flex-col gap-2">
      {failure?.code === "precondition_failed" ? (
        <div className="flex flex-wrap items-center gap-2 rounded-xl border border-warn-line bg-warn-bg px-3.5 py-2.5 text-mini text-ink-2">
          <span>{t("agent.save.conflict")}</span>
          <code className="rounded-xs bg-surface/70 px-1.5 py-0.5 text-micro text-warn">precondition_failed</code>
        </div>
      ) : isAgentNameConflict(failure) ? (
        <AgentNameConflictNotice failure={failure} />
      ) : failure ? (
        <ErrorNotice failure={failure} />
      ) : null}
      <div className="flex animate-rise flex-wrap items-center gap-3 rounded-[10px] border border-line bg-surface px-3.5 py-2.5 text-body shadow-DEFAULT">
        <span className="w-[30px] flex-none">
          <Gent expression="thinking" animation="thinking" />
        </span>
        <span className="min-w-0 flex-1">
          <b className="font-semibold text-ink">{t("agent.save.dirty", { count: changes })}</b>
          <span className="text-ink-3"> · </span>
          <span className="text-ink-3">
            {blockedReason ?? hint ?? t("agent.save.hint")}
          </span>
        </span>
        <div className="flex items-center gap-2">
          <Button size="sm" onClick={onDiscard} disabled={savingVisible}>
            <RotateCcw className="ic" aria-hidden="true" />
            {t("agent.save.discard")}
          </Button>
          <Button size="sm" variant="primary" onClick={onSave} disabled={savingVisible || Boolean(blockedReason)}>
            {savingVisible ? <MosaicSpinner size={14} /> : <Save className="ic" aria-hidden="true" />}
            {t("agent.save.save")}
          </Button>
        </div>
      </div>
    </div>
  );
}
