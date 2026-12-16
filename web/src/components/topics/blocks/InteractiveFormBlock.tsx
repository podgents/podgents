import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import { Check, CheckCircle2, Lock, SkipForward, Sparkles } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { FormBlock, FormField, MessageInteraction } from "@/lib/richBlocks";
import { useFormat } from "@/lib/useFormat";
import { useEntityOptions } from "./entityLoader";

function initialFormValues(fields: FormField[]): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const field of fields) {
    if (field.default !== undefined && field.default !== null) {
      out[field.name] = field.default;
      continue;
    }
    switch (field.type) {
      case "checkbox":
        out[field.name] = [];
        break;
      case "entity_select":
        out[field.name] = field.multiple ? [] : "";
        break;
      case "toggle":
        out[field.name] = false;
        break;
      case "slider":
        out[field.name] = field.min ?? 0;
        break;
      default:
        out[field.name] = "";
    }
  }
  return out;
}

function resolveFieldDisplayValue(
  field: FormField,
  raw: unknown,
  savedLabels: Record<string, string>,
): string | null {
  const disp = savedLabels[field.name];
  if (disp !== undefined && disp !== "") return disp;
  if (field.options && field.options.length > 0) {
    const labelByValue = new Map(field.options.map((opt) => [opt.value, opt.label]));
    if (Array.isArray(raw)) {
      if (raw.length === 0) return null;
      return raw.map((item) => labelByValue.get(String(item)) ?? String(item)).join(", ");
    }
    if (typeof raw === "string" && raw !== "") {
      return labelByValue.get(raw) ?? raw;
    }
  }
  if (Array.isArray(raw)) {
    return raw.length > 0 ? raw.join(", ") : null;
  }
  if (typeof raw === "boolean") {
    return raw ? "✓" : "—";
  }
  if (raw !== undefined && raw !== null && raw !== "") {
    if ((field.type === "number" || field.type === "slider") && field.unit) {
      return `${String(raw)}${field.unit}`;
    }
    return String(raw);
  }
  return null;
}

/** Interactive custom form card embedded in a message; locks into a compact receipt once submitted. */
export function InteractiveFormBlock({
  block,
  interaction,
  config,
  isOwner,
  compactLayout = false,
  onSubmit,
}: {
  block: FormBlock;
  interaction?: MessageInteraction;
  config?: ClientConfig;
  isOwner: boolean;
  compactLayout?: boolean;
  onSubmit?: (payload: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const [values, setValues] = useState<Record<string, unknown>>(() => initialFormValues(block.fields));
  const [entityLabels, setEntityLabels] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const lockedForViewer = block.respondent === "owner" && !isOwner;

  const setField = (name: string, next: unknown) => {
    setValues((prev) => ({ ...prev, [name]: next }));
    setError(null);
  };

  const handleEntityLabel = useCallback((name: string, label: string) => {
    setEntityLabels((prev) => (prev[name] === label ? prev : { ...prev, [name]: label }));
  }, []);

  if (interaction) {
    const cancelled = interaction.payload["cancelled"] === true;
    const savedValues = (interaction.payload["values"] ?? {}) as Record<string, unknown>;
    const savedLabels = (interaction.payload["labels"] ?? {}) as Record<string, string>;
    const entries = cancelled
      ? []
      : block.fields.flatMap((field) => {
          const shown = resolveFieldDisplayValue(field, savedValues[field.name], savedLabels);
          return shown === null ? [] : [{ field, shown }];
        });

    return (
      <div
        data-rich-block="form"
        data-state={cancelled ? "skipped" : "submitted"}
        className={cn(
          "rich-block-container min-w-0 max-w-full overflow-hidden rounded-[18px] border border-line-soft bg-surface-2",
          compactLayout ? "px-3 py-2.5" : "px-4 py-3",
        )}
      >
        <div className="flex min-w-0 items-center gap-2">
          {cancelled ? (
            <SkipForward className="h-4 w-4 flex-none text-ink-4" aria-hidden="true" />
          ) : (
            <CheckCircle2 className="h-4 w-4 flex-none text-ok" aria-hidden="true" />
          )}
          <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink" title={block.title}>
            {block.title}
          </b>
          <span className="max-w-[45%] flex-none truncate text-micro tabular-nums text-ink-4">
            {interaction.actor_name ? `${interaction.actor_name} · ` : ""}
            {format.time(interaction.created_at)}
          </span>
        </div>

        {entries.length > 0 ? (
          <dl
            className={cn(
              "m-0 mt-2.5 gap-2",
              entries.length > 1 ? "rich-kv-grid" : "grid grid-cols-1",
            )}
          >
            {entries.map(({ field, shown }) => (
              <div
                key={field.name}
                className="console-inset-tile flex min-w-0 flex-col gap-0.5 rounded-xl px-3 py-2"
              >
                <dt className="min-w-0 [overflow-wrap:anywhere] text-micro leading-snug text-ink-3">
                  {field.label}
                </dt>
                <dd className="m-0 min-w-0 whitespace-pre-wrap [overflow-wrap:anywhere] text-tiny font-medium leading-snug text-ink">
                  {shown}
                </dd>
              </div>
            ))}
          </dl>
        ) : null}
      </div>
    );
  }

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (!onSubmit || busy || lockedForViewer) return;
    for (const field of block.fields) {
      if (!field.required) continue;
      const v = values[field.name];
      const empty =
        v === undefined ||
        v === null ||
        v === "" ||
        (Array.isArray(v) && v.length === 0);
      if (empty) {
        setError(t("chat.blocks.required", { label: field.label }));
        return;
      }
    }
    const normalizedValues: Record<string, unknown> = {};
    const resolvedLabels: Record<string, string> = {};
    for (const field of block.fields) {
      const v = values[field.name];
      if (field.type === "number" || field.type === "slider") {
        if (v === "" || v === undefined || v === null) continue;
        const parsed = Number(v);
        if (!Number.isFinite(parsed)) {
          setError(t("chat.blocks.invalidNumber", { label: field.label }));
          return;
        }
        if ((field.min !== undefined && parsed < field.min) || (field.max !== undefined && parsed > field.max)) {
          setError(t("chat.blocks.outOfRange", { label: field.label }));
          return;
        }
        normalizedValues[field.name] = parsed;
      } else {
        normalizedValues[field.name] = v;
      }
      const display = resolveFieldDisplayValue(field, normalizedValues[field.name], entityLabels);
      if (display !== null && field.type !== "toggle") {
        resolvedLabels[field.name] = display;
      }
    }

    setBusy(true);
    setError(null);
    try {
      await onSubmit({ values: normalizedValues, labels: resolvedLabels });
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      setError(failure ? t(failure.messageKey) || t("chat.blocks.submitFailed") : t("chat.blocks.submitFailed"));
    } finally {
      setBusy(false);
    }
  };

  const handleSkip = async () => {
    if (!onSubmit || busy || lockedForViewer) return;
    setBusy(true);
    setError(null);
    try {
      await onSubmit({ cancelled: true });
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      setError(failure ? t(failure.messageKey) || t("chat.blocks.submitFailed") : t("chat.blocks.submitFailed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <form
      noValidate
      onSubmit={(e) => void handleSubmit(e)}
      data-rich-block="form"
      data-state="open"
      className={cn(
        "console-widget-card rich-block-container flex min-w-0 max-w-full flex-col overflow-hidden rounded-[18px]",
        compactLayout ? "gap-3 p-3" : "gap-3.5 p-4",
      )}
    >
      <div className="flex min-w-0 items-start justify-between gap-2">
        <div className="min-w-0 flex-1">
          <h4 className="m-0 [overflow-wrap:anywhere] text-body font-semibold text-ink">{block.title}</h4>
          {block.description ? (
            <p className="m-0 mt-0.5 [overflow-wrap:anywhere] text-tiny text-ink-3">{block.description}</p>
          ) : null}
        </div>
        {lockedForViewer ? (
          <span className="inline-flex flex-none items-center gap-1 rounded-pill bg-surface-3 px-2 py-0.5 text-micro text-ink-3">
            <Lock className="h-3 w-3" aria-hidden="true" />
            {t("chat.blocks.ownerOnly")}
          </span>
        ) : null}
      </div>

      <div className="flex flex-col gap-3">
        {block.fields.map((field) => (
          <FormFieldControl
            key={field.name}
            field={field}
            value={values[field.name]}
            disabled={busy || lockedForViewer}
            config={config}
            onChange={(next, displayLabel) => {
              setField(field.name, next);
              if (displayLabel !== undefined) {
                handleEntityLabel(field.name, displayLabel);
              }
            }}
            onResolveLabel={(label) => handleEntityLabel(field.name, label)}
          />
        ))}
      </div>

      {error ? (
        <p className="m-0 text-tiny text-err" role="alert">
          {error}
        </p>
      ) : null}

      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line-soft pt-3">
        {block.allow_cancel ? (
          <Button type="button" size="sm" variant="ghost" disabled={busy || lockedForViewer} onClick={() => void handleSkip()}>
            {block.cancel_label || t("chat.blocks.skip")}
          </Button>
        ) : null}
        <Button type="submit" size="sm" variant="primary" disabled={busy || lockedForViewer || !onSubmit}>
          {busy ? <MosaicSpinner size={14} /> : <Check className="h-3.5 w-3.5" aria-hidden="true" />}
          {busy ? t("chat.blocks.submitting") : block.submit_label || t("chat.blocks.submit")}
        </Button>
      </div>
    </form>
  );
}

function FormFieldControl({
  field,
  value,
  disabled,
  config,
  onChange,
  onResolveLabel,
}: {
  field: FormField;
  value: unknown;
  disabled: boolean;
  config?: ClientConfig;
  onChange: (next: unknown, displayLabel?: string) => void;
  onResolveLabel?: (label: string) => void;
}) {
  const { t } = useI18n();

  if (field.type === "toggle") {
    const checked = Boolean(value);
    return (
      <label className="console-inset-tile flex min-w-0 cursor-pointer items-center justify-between gap-3 rounded-xl px-3 py-2">
        <span className="min-w-0 flex-1 [overflow-wrap:anywhere] text-small font-medium text-ink">
          {field.label}
          {field.required ? <span className="ml-0.5 text-err">*</span> : null}
        </span>
        <Switch checked={checked} disabled={disabled} onCheckedChange={(next) => onChange(next)} />
      </label>
    );
  }

  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 items-baseline justify-between gap-2">
        <label className="min-w-0 [overflow-wrap:anywhere] text-tiny font-medium text-ink-2">
          {field.label}
          {field.required ? <span className="ml-0.5 text-err">*</span> : null}
        </label>
        {field.type === "slider" ? (
          <span className="flex-none font-mono text-tiny font-semibold tabular-nums text-brand-500">
            {String(value ?? field.min ?? 0)}
            {field.unit ?? ""}
          </span>
        ) : null}
      </div>

      {field.type === "radio" ? (
        <div className="flex flex-wrap gap-1.5" role="radiogroup" aria-label={field.label}>
          {(field.options ?? []).map((opt) => {
            const active = value === opt.value;
            return (
              <button
                key={opt.value}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={disabled}
                onClick={() => onChange(opt.value)}
                className={cn(
                  "inline-flex max-w-full items-center gap-1.5 rounded-2xl border px-3 py-1.5 text-left text-tiny font-medium leading-snug transition-all",
                  active
                    ? "border-brand bg-brand-solid text-on-brand shadow-xs"
                    : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:text-ink",
                  disabled && "opacity-55",
                )}
              >
                <span className="min-w-0 [overflow-wrap:anywhere]">{opt.label}</span>
                {opt.recommended ? (
                  <Sparkles className={cn("h-3 w-3 flex-none", active ? "text-on-brand" : "text-brand-500")} aria-hidden="true" />
                ) : null}
              </button>
            );
          })}
        </div>
      ) : field.type === "option_cards" ? (
        <div
          className={cn(
            "gap-2",
            (field.options?.length ?? 0) >= 3 ? "rich-option-grid-3" : "rich-option-grid-2",
          )}
          role="radiogroup"
          aria-label={field.label}
        >
          {(field.options ?? []).map((opt) => {
            const active = value === opt.value;
            return (
              <button
                key={opt.value}
                type="button"
                role="radio"
                aria-checked={active}
                disabled={disabled}
                onClick={() => onChange(opt.value)}
                className={cn(
                  "flex min-w-0 flex-col gap-1 rounded-xl border p-3 text-left transition-all",
                  active
                    ? "border-brand-500 bg-sage-50"
                    : "border-line bg-surface-2 hover:border-line-2 hover:bg-surface-3",
                  disabled && "opacity-55",
                )}
              >
                <div className="flex min-w-0 items-center justify-between gap-1.5">
                  <b className="min-w-0 [overflow-wrap:anywhere] text-small font-semibold text-ink">{opt.label}</b>
                  {opt.recommended ? (
                    <span className="flex-none rounded-pill bg-sage-100 px-1.5 py-0.5 text-[10px] font-semibold text-brand-soft">
                      {t("chat.blocks.recommended")}
                    </span>
                  ) : null}
                </div>
                {opt.description ? (
                  <span className="min-w-0 [overflow-wrap:anywhere] text-micro leading-snug text-ink-3">
                    {opt.description}
                  </span>
                ) : null}
              </button>
            );
          })}
        </div>
      ) : field.type === "checkbox" ? (
        <div className="flex flex-wrap gap-1.5">
          {(field.options ?? []).map((opt) => {
            const selected = Array.isArray(value) ? (value as string[]) : [];
            const active = selected.includes(opt.value);
            return (
              <button
                key={opt.value}
                type="button"
                aria-pressed={active}
                disabled={disabled}
                onClick={() => {
                  const next = active ? selected.filter((v) => v !== opt.value) : [...selected, opt.value];
                  onChange(next);
                }}
                className={cn(
                  "inline-flex max-w-full items-center gap-1.5 rounded-2xl border px-3 py-1.5 text-left text-tiny font-medium leading-snug transition-all",
                  active
                    ? "border-brand bg-brand-solid text-on-brand"
                    : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:text-ink",
                  disabled && "opacity-55",
                )}
              >
                {active ? <Check className="h-3 w-3 flex-none" aria-hidden="true" /> : null}
                <span className="min-w-0 [overflow-wrap:anywhere]">{opt.label}</span>
              </button>
            );
          })}
        </div>
      ) : field.type === "select" ? (
        <select
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
          className="h-9 w-full min-w-0 rounded-xl border border-line bg-surface px-3 text-small text-ink focus-visible:border-brand focus-visible:outline-none"
        >
          <option value="">{field.placeholder || t("chat.blocks.selectPlaceholder")}</option>
          {(field.options ?? []).map((opt) => (
            <option key={opt.value} value={opt.value}>
              {opt.label}
            </option>
          ))}
        </select>
      ) : field.type === "textarea" ? (
        <Textarea
          rows={3}
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          placeholder={field.placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      ) : field.type === "number" ? (
        <div className="flex items-center gap-2">
          <Input
            type="number"
            value={value === undefined || value === null ? "" : String(value)}
            min={field.min}
            max={field.max}
            step={field.step}
            disabled={disabled}
            placeholder={field.placeholder}
            onChange={(e) => onChange(e.target.value)}
            className="w-full max-w-[200px] font-mono"
          />
          {field.unit ? <span className="text-tiny text-ink-3">{field.unit}</span> : null}
        </div>
      ) : field.type === "slider" ? (
        <div className="flex items-center gap-3">
          <span className="font-mono text-micro text-ink-4">{field.min ?? 0}</span>
          <input
            type="range"
            min={field.min ?? 0}
            max={field.max ?? 100}
            step={field.step ?? 1}
            value={Number(value ?? field.min ?? 0)}
            disabled={disabled}
            onChange={(e) => onChange(Number(e.target.value))}
            className="h-1.5 flex-1 cursor-pointer accent-brand-500"
          />
          <span className="font-mono text-micro text-ink-4">{field.max ?? 100}</span>
        </div>
      ) : field.type === "date" ? (
        <Input
          type="date"
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
          className="w-full max-w-[220px] font-mono"
        />
      ) : field.type === "entity_select" ? (
        <EntitySelectControl
          field={field}
          value={value}
          disabled={disabled}
          config={config}
          onChange={onChange}
          onResolveLabel={onResolveLabel}
        />
      ) : (
        <Input
          type="text"
          value={typeof value === "string" ? value : ""}
          disabled={disabled}
          placeholder={field.placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
      )}
    </div>
  );
}

function EntitySelectControl({
  field,
  value,
  disabled,
  config,
  onChange,
  onResolveLabel,
}: {
  field: FormField;
  value: unknown;
  disabled: boolean;
  config?: ClientConfig;
  onChange: (next: unknown, displayLabel?: string) => void;
  onResolveLabel?: (label: string) => void;
}) {
  const { t } = useI18n();
  const { items, loading } = useEntityOptions(config, field.entity_kind);
  const labelsById = useMemo(() => new Map(items.map((i) => [i.id, i.label])), [items]);

  // Populate human-readable label for pre-filled default entity IDs once options load.
  useEffect(() => {
    if (!onResolveLabel || items.length === 0) return;
    if (Array.isArray(value)) {
      if (value.length === 0) return;
      onResolveLabel(value.map((id) => labelsById.get(String(id)) ?? String(id)).join(", "));
    } else if (typeof value === "string" && value !== "") {
      const label = labelsById.get(value);
      if (label) onResolveLabel(label);
    }
  }, [items, labelsById, onResolveLabel, value]);

  if (loading) {
    return <div className="h-9 w-full animate-pulse-soft rounded-xl bg-surface-3" />;
  }

  if (field.multiple) {
    const selected = Array.isArray(value) ? (value as string[]) : [];
    return (
      <div className="flex flex-wrap gap-1.5">
        {items.map((item) => {
          const active = selected.includes(item.id);
          return (
            <button
              key={item.id}
              type="button"
              aria-pressed={active}
              disabled={disabled}
              onClick={() => {
                const next = active ? selected.filter((id) => id !== item.id) : [...selected, item.id];
                const labelText = next.map((id) => labelsById.get(id) ?? id).join(", ");
                onChange(next, labelText);
              }}
              className={cn(
                "inline-flex max-w-full items-center gap-1.5 rounded-2xl border px-2.5 py-1 text-left text-tiny font-medium leading-snug transition-all",
                active
                  ? "border-brand bg-brand-solid text-on-brand"
                  : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:text-ink",
              )}
            >
              {active ? <Check className="h-3 w-3 flex-none" aria-hidden="true" /> : null}
              <span className="min-w-0 [overflow-wrap:anywhere]">{item.label}</span>
            </button>
          );
        })}
      </div>
    );
  }

  return (
    <select
      value={typeof value === "string" ? value : ""}
      disabled={disabled}
      onChange={(e) => {
        const nextId = e.target.value;
        onChange(nextId, labelsById.get(nextId) ?? nextId);
      }}
      className="h-9 w-full min-w-0 rounded-xl border border-line bg-surface px-3 text-small text-ink focus-visible:border-brand focus-visible:outline-none"
    >
      <option value="">{field.placeholder || t("chat.blocks.selectPlaceholder")}</option>
      {items.map((item) => (
        <option key={item.id} value={item.id}>
          {item.label}
          {item.subtitle ? ` — ${item.subtitle}` : ""}
        </option>
      ))}
    </select>
  );
}
