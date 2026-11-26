import { isAgentNameConflict, type ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";

/**
 * A name already used by another Agent is an input problem, not a failed save: say it next to the
 * save action so the operator knows which field to change.
 */
export function AgentNameConflictNotice({ failure }: { failure: ApiFailure | null }) {
  const { t } = useI18n();
  if (!isAgentNameConflict(failure)) return null;
  return (
    <div className="rounded-xl border border-warn-line bg-warn-bg px-3.5 py-2.5 text-mini text-ink-2">
      {t("agent.save.nameTaken")}
    </div>
  );
}
