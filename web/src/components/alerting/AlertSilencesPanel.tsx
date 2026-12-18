import { memo } from "react";
import { BellOff } from "lucide-react";

import { severityTone } from "@/components/alerting/alertViewHelpers";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, Tag } from "@/components/ui/pill";
import type { AlertSeverity, AlertSilence } from "@/lib/alerting";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";

/** Renders active and pending alert silences with expiration actions. */
export const AlertSilencesPanel = memo(function AlertSilencesPanel({
  silences,
  canEdit,
  onExpireSilence,
}: {
  silences: AlertSilence[];
  canEdit: boolean;
  onExpireSilence: (silenceId: string) => void;
}) {
  const { t } = useI18n();

  return (
    <SectionCard title={t("alerting.sub.silences")} count={silences.length} bodyClassName="p-0">
      {silences.length === 0 ? (
        <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center">
          <BellOff className="size-5 text-ink-4" aria-hidden="true" />
          <div className="text-body text-ink-3">{t("alerting.silences.empty")}</div>
        </div>
      ) : (
        <div className="flex flex-col">
          {silences.map((sl) => (
            <AlertSilenceRow
              key={sl.id}
              silence={sl}
              canEdit={canEdit}
              onExpire={onExpireSilence}
            />
          ))}
        </div>
      )}
    </SectionCard>
  );
});

const AlertSilenceRow = memo(function AlertSilenceRow({
  silence: sl,
  canEdit,
  onExpire,
}: {
  silence: AlertSilence;
  canEdit: boolean;
  onExpire: (silenceId: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();

  return (
    <div className="flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3.5 last:border-b-0 transition-colors hover:bg-surface-2/60">
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Pill tone={sl.status === "active" ? "warn" : "neutral"} size="sm">
          {t(`alerting.silence.status.${sl.status}`)}
        </Pill>
        <span className="truncate font-medium text-ink">{sl.name}</span>
        {sl.scope_kind ? <Tag>{t(`alerting.scope.${sl.scope_kind}`)}</Tag> : null}
        {sl.target_name ? (
          sl.scope_kind && sl.scope_kind !== "system" && sl.scope_id ? (
            <EntityLink kind={sl.scope_kind as EntityKind} id={sl.scope_id} name={sl.target_name} variant="chip" />
          ) : (
            <Tag>{sl.target_name}</Tag>
          )
        ) : null}
        {sl.severity ? (
          <Pill tone={severityTone(sl.severity as AlertSeverity)} size="sm">
            {t(`alerting.severity.${sl.severity}`)}
          </Pill>
        ) : null}
        {sl.comment ? <span className="truncate text-small text-ink-3">{sl.comment}</span> : null}
      </div>
      <div className="flex items-center gap-3">
        <span className="font-mono text-micro text-ink-4">
          {format.relative(sl.ends_at)}
        </span>
        {canEdit && (sl.status === "active" || sl.status === "pending") ? (
          <Button size="sm" variant="ghost" onClick={() => onExpire(sl.id)}>
            {t("alerting.silences.expire")}
          </Button>
        ) : null}
      </div>
    </div>
  );
});
