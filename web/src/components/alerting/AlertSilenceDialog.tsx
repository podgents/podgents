import { useEffect, useState, type FormEvent } from "react";

import { AlertModal, SCOPE_KINDS, SEVERITIES, SelectField, TextField, i18nOptions, useAlertSubmit } from "@/components/alerting/alertPrimitives";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Segmented } from "@/components/ui/segmented";
import { Textarea } from "@/components/ui/textarea";
import { createAlertSilence, type AlertEvent, type AlertScopeKind, type AlertSeverity, type AlertSilence } from "@/lib/alerting";

const DURATION_PRESETS = [["15", "alerting.silence.dur.15m"], ["60", "alerting.silence.dur.1h"], ["240", "alerting.silence.dur.4h"], ["1440", "alerting.silence.dur.24h"], ["10080", "alerting.silence.dur.7d"]] as const;
const toLocalDT = (d: Date) => new Date(d.getTime() - d.getTimezoneOffset() * 60_000).toISOString().slice(0, 16);
const initSilenceForm = (event?: AlertEvent | null, locked?: { kind: AlertScopeKind; name?: string }) => {
  const now = new Date();
  return {
    name: event ? (event.target_name ? `${event.rule_name} · ${event.target_name}` : event.rule_name) : (locked?.name ?? ""),
    scopeKind: event?.scope_kind ?? locked?.kind ?? "all", severity: event?.severity ?? "all",
    mode: "duration" as "duration" | "window", duration: "60", startsAt: toLocalDT(now), endsAt: toLocalDT(new Date(now.getTime() + 3600_000)), comment: "",
  };
};

/** Modal dialog for creating duration-based or custom-window alert silences. */
export function AlertSilenceDialog({ open, event, lockedScope, onClose, onSaved }: {
  open: boolean; event?: AlertEvent | null; lockedScope?: { kind: AlertScopeKind; id?: string; name?: string }; onClose: () => void; onSaved: (silence: AlertSilence) => void;
}) {
  const { t, config, busy: saving, failure, setFailure, submit } = useAlertSubmit();
  const [form, setForm] = useState(() => initSilenceForm(event, lockedScope));
  const patch = (next: Partial<typeof form>) => setForm((f) => ({ ...f, ...next }));

  useEffect(() => { if (open) { setFailure(null); setForm(initSilenceForm(event, lockedScope)); } }, [open, event, lockedScope, setFailure]);

  const sDate = form.startsAt ? new Date(form.startsAt) : null, eDate = form.endsAt ? new Date(form.endsAt) : null;
  const windowValid = form.mode !== "window" || Boolean(sDate && eDate && Number.isFinite(sDate.getTime()) && Number.isFinite(eDate.getTime()) && eDate.getTime() > sDate.getTime() && eDate.getTime() > Date.now());

  const handleSubmit = (e?: FormEvent) => {
    e?.preventDefault();
    if (!windowValid) return;
    const timing = form.mode === "window" && sDate && eDate ? { starts_at: sDate.toISOString(), ends_at: eDate.toISOString() } : { duration_minutes: Number(form.duration) || 60 };
    void submit((ws) => createAlertSilence(config, ws, {
      name: form.name.trim() || undefined, comment: form.comment.trim(), event_id: event?.id, rule_id: event?.rule_id,
      scope_kind: event?.scope_kind ?? lockedScope?.kind ?? (form.scopeKind === "all" ? "" : (form.scopeKind as AlertScopeKind)),
      scope_id: event?.scope_id ?? lockedScope?.id, severity: event?.severity ?? (form.severity === "all" ? "" : (form.severity as AlertSeverity)), ...timing,
    }), "alerting.silences.created", (created) => { onSaved(created); onClose(); });
  };

  return (
    <AlertModal open={open} onClose={onClose} parent={lockedScope?.name ?? t("alerting.title")} title={t("alerting.silences.add")} formId="alert-silence-form" saving={saving} disabled={!windowValid} submitLabel={saving ? t("common.saving") : t("alerting.silences.confirm")} failure={failure} onSubmit={handleSubmit}>
      <FieldGroup className="gap-4">
        <TextField id="silence-name" label={t("alerting.silences.name")} value={form.name} disabled={saving} placeholder={t("alerting.silences.namePlaceholder")} onChange={(name) => patch({ name })} />
        <Field>
          <div className="flex items-center justify-between gap-2">
            <FieldLabel>{t(form.mode === "window" ? "alerting.silences.mode.window" : "alerting.silences.duration")}</FieldLabel>
            <Segmented size="sm" value={form.mode} label={t("alerting.silences.duration")} onValueChange={(v) => patch({ mode: v as "duration" | "window" })} options={[{ value: "duration", label: t("alerting.silences.mode.duration") }, { value: "window", label: t("alerting.silences.mode.window") }]} />
          </div>
          {form.mode === "duration" ? <Segmented size="sm" value={form.duration} label={t("alerting.silences.duration")} options={DURATION_PRESETS.map(([value, key]) => ({ value, label: t(key) }))} onValueChange={(duration) => patch({ duration })} /> : (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <TextField id="silence-starts-at" type="datetime-local" label={t("alerting.silences.startsAt")} value={form.startsAt} disabled={saving} onChange={(startsAt) => patch({ startsAt })} />
              <TextField id="silence-ends-at" type="datetime-local" label={t("alerting.silences.endsAt")} value={form.endsAt} disabled={saving} onChange={(endsAt) => patch({ endsAt })} />
            </div>
          )}
        </Field>
        {!event ? (
          <div className={lockedScope ? "grid grid-cols-1 gap-3" : "grid grid-cols-1 gap-3 sm:grid-cols-2"}>
            {!lockedScope ? <SelectField label={t("alerting.rule.scope")} value={form.scopeKind} disabled={saving} options={i18nOptions(t, "alerting.scope", SCOPE_KINDS, t("monitoring.target.all"))} onChange={(scopeKind) => patch({ scopeKind })} /> : null}
            <SelectField label={t("alerting.rule.severity")} value={form.severity} disabled={saving} options={i18nOptions(t, "alerting.severity", SEVERITIES, t("monitoring.target.all"))} onChange={(severity) => patch({ severity })} />
          </div>
        ) : null}
        <Field><FieldLabel htmlFor="silence-comment">{t("alerting.silences.reason")}</FieldLabel><Textarea id="silence-comment" rows={2} value={form.comment} disabled={saving} placeholder={t("alerting.silences.reasonPlaceholder")} onChange={(e) => patch({ comment: e.target.value })} /></Field>
      </FieldGroup>
    </AlertModal>
  );
}
