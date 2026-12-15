import { useEffect, useState } from "react";
import { CalendarClock, ChevronDown, Clock3, Repeat2, Sparkles, Zap } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { listTimeZones } from "@/lib/format";
import { usePreferences } from "@/providers/preferences";
import { CRON_PRESETS, cronPresetKey, type WorkflowEvent, type WorkflowTrigger } from "@/lib/workflows";
import { cn } from "@/lib/cn";

type ScheduleMode = "manual" | "event" | "cron" | "at" | "interval";

const MODES: { value: ScheduleMode; icon: typeof Clock3 }[] = [
  { value: "manual", icon: Sparkles },
  { value: "event", icon: Zap },
  { value: "cron", icon: Repeat2 },
  { value: "at", icon: CalendarClock },
  { value: "interval", icon: Clock3 },
];

const EVENTS: WorkflowEvent[] = ["message.posted", "topic.created", "handoff.created"];

export function triggerMode(trigger: WorkflowTrigger): ScheduleMode {
  if (trigger.kind === "event") return "event";
  if (trigger.kind !== "schedule") return "manual";
  return trigger.mode ?? "cron";
}

export function triggerLabel(
  trigger: WorkflowTrigger,
  t: (key: string, params?: Record<string, string | number>) => string,
  dateTime: (value: string) => string,
): string {
  if (trigger.kind === "event") {
    return t(`automation.trigger.event.${trigger.event ?? "message.posted"}`);
  }
  if (trigger.kind !== "schedule") return t("automation.trigger.manual");
  if (trigger.mode === "at" && trigger.at) {
    return t("automation.trigger.at", { time: dateTime(trigger.at) });
  }
  if (trigger.mode === "interval") {
    return t("automation.trigger.interval", { count: intervalLabel(trigger.interval_minutes ?? 60, t) });
  }
  const preset = cronPresetKey(trigger.cron);
  if (preset) return t(preset);
  return t("automation.trigger.cron", { cron: trigger.cron ?? "0 9 * * *" });
}

function intervalLabel(minutes: number, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (minutes % 1440 === 0) {
    const days = minutes / 1440;
    return `${days} ${t(days === 1 ? "automation.unit.day" : "automation.unit.days")}`;
  }
  if (minutes % 60 === 0) {
    const hours = minutes / 60;
    return `${hours} ${t(hours === 1 ? "automation.unit.hour" : "automation.unit.hours")}`;
  }
  return `${minutes} ${t("automation.unit.minutes")}`;
}

/** Converts an ISO instant to the value shape a `datetime-local` input expects. */
function toLocalInput(value: string | undefined): string {
  if (!value) {
    const next = new Date(Date.now() + 60 * 60 * 1000);
    const offset = next.getTimezoneOffset() * 60000;
    return new Date(next.getTime() - offset).toISOString().slice(0, 16);
  }
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const offset = date.getTimezoneOffset() * 60000;
  return new Date(date.getTime() - offset).toISOString().slice(0, 16);
}

function fromLocalInput(value: string): string {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "" : date.toISOString();
}

export function triggerIcon(trigger: WorkflowTrigger) {
  const mode = triggerMode(trigger);
  if (mode === "manual") return Sparkles;
  if (mode === "event") return Zap;
  if (mode === "at") return CalendarClock;
  if (mode === "interval") return Clock3;
  return Repeat2;
}

/**
 * Shared trigger configuration controls used by both the inline Trigger Inspector
 * in the automation workbench and the compact TriggerPopover tray.
 */
export function TriggerEditorBody({
  trigger,
  onChange,
  disabled,
  groupScoped,
}: {
  trigger: WorkflowTrigger;
  onChange: (next: WorkflowTrigger) => void;
  disabled?: boolean;
  groupScoped?: boolean;
}) {
  const { t } = useI18n();
  const { timeZone: profileZone } = usePreferences();
  const mode = triggerMode(trigger);
  const zones = listTimeZones(trigger.timezone ?? profileZone);
  const [atValue, setAtValue] = useState(() => toLocalInput(trigger.at));

  useEffect(() => {
    setAtValue(toLocalInput(trigger.at));
  }, [trigger.at]);

  const changeMode = (next: ScheduleMode) => {
    if (disabled) return;
    if (next === "manual") {
      onChange({ kind: "manual" });
      return;
    }
    if (next === "event") {
      onChange({ kind: "event", event: trigger.event ?? "message.posted" });
      return;
    }
    const timezone = trigger.timezone || profileZone || "UTC";
    if (next === "cron") {
      onChange({ kind: "schedule", mode: "cron", cron: trigger.cron || "0 9 * * *", timezone });
    } else if (next === "at") {
      const at = trigger.at || fromLocalInput(toLocalInput(undefined));
      setAtValue(toLocalInput(at));
      onChange({ kind: "schedule", mode: "at", at, timezone });
    } else {
      onChange({
        kind: "schedule",
        mode: "interval",
        interval_minutes: trigger.interval_minutes || 60,
        timezone,
      });
    }
  };

  return (
    <div>
      <div className="flex flex-wrap gap-1.5">
        {MODES.filter((item) => item.value !== "event" || groupScoped || mode === "event").map((item) => {
          const Icon = item.icon;
          const active = mode === item.value;
          return (
            <button
              key={item.value}
              type="button"
              disabled={disabled}
              onClick={() => changeMode(item.value)}
              className={cn(
                "inline-flex items-center gap-1.5 rounded-pill px-2.5 py-1 text-small transition-colors duration-150 disabled:pointer-events-none disabled:opacity-50",
                active
                  ? "bg-brand-solid text-on-brand"
                  : "bg-surface-2 text-ink-2 hover:bg-surface-3 hover:text-ink",
              )}
            >
              <Icon className="h-3.5 w-3.5" aria-hidden="true" />
              {t(`automation.schedule.${item.value}`)}
            </button>
          );
        })}
      </div>

      <div className="mt-3 border-t border-line-soft pt-3">
        {mode === "manual" ? (
          <p className="m-0 text-small leading-relaxed text-ink-3">{t("automation.trigger.manualHelp")}</p>
        ) : null}
        {mode === "event" ? (
          <div className="flex flex-col gap-2">
            <Select
              value={trigger.event ?? "message.posted"}
              disabled={disabled}
              onValueChange={(event) => onChange({ kind: "event", event: event as WorkflowEvent })}
            >
              <SelectTrigger className="h-9 text-small" aria-label={t("automation.trigger.eventLabel")}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {EVENTS.map((event) => (
                  <SelectItem key={event} value={event}>
                    {t(`automation.trigger.event.${event}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="m-0 text-small leading-relaxed text-ink-3">{t("automation.trigger.eventHelp")}</p>
          </div>
        ) : null}
        {mode === "cron" ? (
          <div className="flex flex-col gap-2.5">
            <div className="flex flex-wrap gap-1.5">
              {CRON_PRESETS.map((preset) => (
                <button
                  key={preset.cron}
                  type="button"
                  disabled={disabled}
                  onClick={() =>
                    onChange({ ...trigger, kind: "schedule", mode: "cron", cron: preset.cron })
                  }
                  className={cn(
                    "rounded-[8px] border px-2.5 py-1 text-tiny transition-colors duration-150 disabled:pointer-events-none disabled:opacity-50",
                    trigger.cron === preset.cron
                      ? "border-brand-400 bg-sage-50 text-brand-soft"
                      : "border-line bg-surface text-ink-2 hover:border-line-2",
                  )}
                >
                  {t(preset.key)}
                </button>
              ))}
            </div>
            <label className="flex flex-col gap-1">
              <span className="text-tiny text-ink-3">{t("automation.schedule.custom")}</span>
              <Input
                value={trigger.cron ?? ""}
                disabled={disabled}
                onChange={(event) =>
                  onChange({ ...trigger, kind: "schedule", mode: "cron", cron: event.target.value })
                }
                placeholder={t("automation.schedule.cronPlaceholder")}
                className="font-mono text-small"
                aria-label={t("automation.schedule.custom")}
              />
            </label>
          </div>
        ) : null}
        {mode === "at" ? (
          <label className="flex flex-col gap-1">
            <span className="text-tiny text-ink-3">{t("automation.schedule.atLabel")}</span>
            <Input
              type="datetime-local"
              value={atValue}
              disabled={disabled}
              onChange={(event) => {
                setAtValue(event.target.value);
                const at = fromLocalInput(event.target.value);
                if (at) onChange({ ...trigger, kind: "schedule", mode: "at", at });
              }}
              aria-label={t("automation.schedule.atLabel")}
            />
          </label>
        ) : null}
        {mode === "interval" ? (
          <div className="flex flex-col gap-2.5">
            <label className="flex flex-col gap-1">
              <span className="text-tiny text-ink-3">{t("automation.schedule.intervalLabel")}</span>
              <Input
                type="number"
                min={1}
                max={525600}
                disabled={disabled}
                value={trigger.interval_minutes ?? 60}
                onChange={(event) =>
                  onChange({
                    ...trigger,
                    kind: "schedule",
                    mode: "interval",
                    interval_minutes: Math.max(1, Number(event.target.value) || 1),
                  })
                }
                aria-label={t("automation.schedule.intervalLabel")}
              />
            </label>
            <div className="flex flex-wrap gap-1.5">
              {[15, 60, 360, 1440].map((minutes) => (
                <button
                  key={minutes}
                  type="button"
                  disabled={disabled}
                  onClick={() =>
                    onChange({ ...trigger, kind: "schedule", mode: "interval", interval_minutes: minutes })
                  }
                  className={cn(
                    "rounded-[8px] border px-2.5 py-1 text-tiny transition-colors duration-150 disabled:pointer-events-none disabled:opacity-50",
                    trigger.interval_minutes === minutes
                      ? "border-brand-400 bg-sage-50 text-brand-soft"
                      : "border-line bg-surface text-ink-2 hover:border-line-2",
                  )}
                >
                  {intervalLabel(minutes, t)}
                </button>
              ))}
            </div>
          </div>
        ) : null}
        {mode !== "manual" && mode !== "event" ? (
          <div className="mt-3 grid grid-cols-[auto_minmax(0,1fr)] items-center gap-2">
            <span className="text-tiny text-ink-3">{t("automation.schedule.timezone")}</span>
            <Select
              value={trigger.timezone ?? profileZone}
              disabled={disabled}
              onValueChange={(timezone) => onChange({ ...trigger, timezone })}
            >
              <SelectTrigger className="h-8 flex-1 text-small">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {zones.map((zone) => (
                  <SelectItem key={zone} value={zone}>
                    {zone}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        ) : null}
      </div>
    </div>
  );
}

/**
 * The trigger capsule: one line that says when this recipe starts, opening a small scheduling
 * tray. Presets are the common cases; the cron expression stays editable for everything else.
 */
export function TriggerPopover({
  trigger,
  onChange,
  nextRunAt,
  disabled,
  groupScoped,
  compact = false,
}: {
  trigger: WorkflowTrigger;
  onChange: (next: WorkflowTrigger) => void;
  nextRunAt?: string;
  disabled?: boolean;
  groupScoped?: boolean;
  compact?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const [open, setOpen] = useState(false);
  const mode = triggerMode(trigger);
  const ModeIcon = triggerIcon(trigger);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        {compact ? (
          <button
            type="button"
            disabled={disabled}
            className="inline-flex h-8 max-w-full items-center gap-1.5 rounded-[9px] border border-line bg-surface-2 px-2.5 text-small text-ink transition-colors duration-150 hover:border-line-2 hover:bg-surface focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-60"
          >
            <ModeIcon className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
            <span className="truncate font-medium">{triggerLabel(trigger, t, format.dateTime)}</span>
            {mode !== "manual" && mode !== "event" && trigger.timezone ? (
              <span className="hidden truncate text-micro text-ink-4 sm:inline">· {trigger.timezone}</span>
            ) : null}
            <ChevronDown className="ml-0.5 h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
          </button>
        ) : (
          <Button
            variant="default"
            className="group h-auto min-h-11 w-full justify-start gap-3 rounded-[12px] border-line bg-surface px-3.5 py-2.5 text-left hover:border-ink-4"
            disabled={disabled}
          >
            <span className="grid size-8 flex-none place-items-center rounded-[9px] bg-surface-3 text-ink-2 transition-colors duration-200 group-hover:bg-sage-100 group-hover:text-brand-500">
              <ModeIcon className="ic" aria-hidden="true" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block truncate text-body font-semibold text-ink">
                {triggerLabel(trigger, t, format.dateTime)}
              </span>
              <span className="block truncate text-tiny text-ink-3">
                {nextRunAt
                  ? t("automation.trigger.next", { time: format.dateTime(nextRunAt) })
                  : mode === "manual"
                    ? t("automation.trigger.manualHelp")
                    : t("automation.trigger.help")}
              </span>
            </span>
          </Button>
        )}
      </PopoverTrigger>
      <PopoverContent className="w-[min(360px,calc(100vw-24px))] p-3" align="start">
        <TriggerEditorBody
          trigger={trigger}
          onChange={onChange}
          disabled={disabled}
          groupScoped={groupScoped}
        />
      </PopoverContent>
    </Popover>
  );
}

export function TriggerSummary({ trigger }: { trigger: WorkflowTrigger }) {
  const { t } = useI18n();
  const format = useFormat();
  const Icon = triggerIcon(trigger);
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5 text-small text-ink-3">
      <Icon className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
      <span className="truncate">{triggerLabel(trigger, t, format.dateTime)}</span>
    </span>
  );
}
