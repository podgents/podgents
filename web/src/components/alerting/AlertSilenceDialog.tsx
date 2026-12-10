import { useEffect, useState, type FormEvent } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import {
  createAlertSilence,
  type AlertEvent,
  type AlertScopeKind,
  type AlertSeverity,
  type AlertSilence,
} from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

const DURATION_PRESETS = [
  { value: "15", key: "alerting.silence.dur.15m" },
  { value: "60", key: "alerting.silence.dur.1h" },
  { value: "240", key: "alerting.silence.dur.4h" },
  { value: "1440", key: "alerting.silence.dur.24h" },
  { value: "10080", key: "alerting.silence.dur.7d" },
] as const;

function toLocalDateTimeInput(date: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function AlertSilenceDialog({
  open,
  event,
  lockedScope,
  onClose,
  onSaved,
}: {
  open: boolean;
  event?: AlertEvent | null;
  lockedScope?: { kind: AlertScopeKind; id?: string; name?: string };
  onClose: () => void;
  onSaved: (silence: AlertSilence) => void;
}) {
  const { t } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [name, setName] = useState("");
  const [scopeKind, setScopeKind] = useState<string>("all");
  const [severity, setSeverity] = useState<string>("all");
  const [scheduleMode, setScheduleMode] = useState<"duration" | "window">("duration");
  const [duration, setDuration] = useState("60");
  const [startsAt, setStartsAt] = useState("");
  const [endsAt, setEndsAt] = useState("");
  const [comment, setComment] = useState("");
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setComment("");
    setScheduleMode("duration");
    setDuration("60");
    const now = new Date();
    setStartsAt(toLocalDateTimeInput(now));
    setEndsAt(toLocalDateTimeInput(new Date(now.getTime() + 60 * 60 * 1000)));
    if (event) {
      setName(event.target_name ? `${event.rule_name} · ${event.target_name}` : event.rule_name);
      setScopeKind(event.scope_kind);
      setSeverity(event.severity);
    } else if (lockedScope) {
      setName(lockedScope.name ?? "");
      setScopeKind(lockedScope.kind);
      setSeverity("all");
    } else {
      setName("");
      setScopeKind("all");
      setSeverity("all");
    }
  }, [open, event, lockedScope]);

  const parsedStart = startsAt ? new Date(startsAt) : null;
  const parsedEnd = endsAt ? new Date(endsAt) : null;
  const windowValid =
    scheduleMode !== "window" ||
    Boolean(
      parsedStart &&
        parsedEnd &&
        Number.isFinite(parsedStart.getTime()) &&
        Number.isFinite(parsedEnd.getTime()) &&
        parsedEnd.getTime() > parsedStart.getTime() &&
        parsedEnd.getTime() > Date.now(),
    );

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || !ws || !windowValid) return;
    setSaving(true);
    setFailure(null);
    try {
      const timing =
        scheduleMode === "window" && parsedStart && parsedEnd
          ? { starts_at: parsedStart.toISOString(), ends_at: parsedEnd.toISOString() }
          : { duration_minutes: Number(duration) || 60 };
      const created = await createAlertSilence(config, ws, {
        name: name.trim() || undefined,
        comment: comment.trim(),
        event_id: event?.id,
        rule_id: event?.rule_id,
        scope_kind: event
          ? event.scope_kind
          : lockedScope
            ? lockedScope.kind
            : scopeKind === "all"
              ? ""
              : (scopeKind as AlertScopeKind),
        scope_id: event?.scope_id ?? lockedScope?.id,
        severity: event ? event.severity : severity === "all" ? "" : (severity as AlertSeverity),
        ...timing,
      });
      toast({ message: t("alerting.silences.created") });
      onSaved(created);
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={() => {
        if (!saving) onClose();
      }}
      parent={lockedScope?.name ?? t("alerting.title")}
      title={t("alerting.silences.add")}
      footer={
        <>
          <Button type="button" disabled={saving} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" form="alert-silence-form" variant="primary" disabled={saving || !windowValid}>
            {saving ? t("common.saving") : t("alerting.silences.confirm")}
          </Button>
        </>
      }
    >
      <form id="alert-silence-form" onSubmit={(e) => void handleSubmit(e)} className="flex flex-col gap-4">
        {failure ? <ErrorNotice failure={failure} /> : null}
        <FieldGroup className="gap-4">
          <Field>
            <FieldLabel htmlFor="silence-name">{t("alerting.silences.name")}</FieldLabel>
            <Input
              id="silence-name"
              value={name}
              disabled={saving}
              placeholder={t("alerting.silences.namePlaceholder")}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>

          <Field>
            <div className="flex items-center justify-between gap-2">
              <FieldLabel>
                {t(scheduleMode === "window" ? "alerting.silences.mode.window" : "alerting.silences.duration")}
              </FieldLabel>
              <Segmented
                size="sm"
                value={scheduleMode}
                label={t("alerting.silences.duration")}
                options={[
                  { value: "duration", label: t("alerting.silences.mode.duration") },
                  { value: "window", label: t("alerting.silences.mode.window") },
                ]}
                onValueChange={(v) => setScheduleMode(v as "duration" | "window")}
              />
            </div>
            {scheduleMode === "duration" ? (
              <Segmented
                size="sm"
                value={duration}
                label={t("alerting.silences.duration")}
                options={DURATION_PRESETS.map((p) => ({ value: p.value, label: t(p.key) }))}
                onValueChange={setDuration}
              />
            ) : (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="silence-starts-at">{t("alerting.silences.startsAt")}</FieldLabel>
                  <Input
                    id="silence-starts-at"
                    type="datetime-local"
                    value={startsAt}
                    disabled={saving}
                    onChange={(e) => setStartsAt(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="silence-ends-at">{t("alerting.silences.endsAt")}</FieldLabel>
                  <Input
                    id="silence-ends-at"
                    type="datetime-local"
                    value={endsAt}
                    disabled={saving}
                    onChange={(e) => setEndsAt(e.target.value)}
                  />
                </Field>
              </div>
            )}
          </Field>

          {!event ? (
            <div className={lockedScope ? "grid grid-cols-1 gap-3" : "grid grid-cols-1 gap-3 sm:grid-cols-2"}>
              {!lockedScope ? (
                <Field>
                  <FieldLabel>{t("alerting.rule.scope")}</FieldLabel>
                  <Select value={scopeKind} disabled={saving} onValueChange={setScopeKind}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="all">{t("monitoring.target.all")}</SelectItem>
                        <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                        <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                        <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                        <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                        <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}
              <Field>
                <FieldLabel>{t("alerting.rule.severity")}</FieldLabel>
                <Select value={severity} disabled={saving} onValueChange={setSeverity}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="all">{t("monitoring.target.all")}</SelectItem>
                      <SelectItem value="critical">{t("alerting.severity.critical")}</SelectItem>
                      <SelectItem value="warning">{t("alerting.severity.warning")}</SelectItem>
                      <SelectItem value="info">{t("alerting.severity.info")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </div>
          ) : null}

          <Field>
            <FieldLabel htmlFor="silence-comment">{t("alerting.silences.reason")}</FieldLabel>
            <Textarea
              id="silence-comment"
              rows={2}
              value={comment}
              disabled={saving}
              placeholder={t("alerting.silences.reasonPlaceholder")}
              onChange={(e) => setComment(e.target.value)}
            />
          </Field>
        </FieldGroup>
      </form>
    </Modal>
  );
}
