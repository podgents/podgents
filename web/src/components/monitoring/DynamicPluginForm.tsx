import { useState } from "react";
import { ChevronDown, ChevronRight, Plus, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useI18n } from "@/lib/i18n";
import type { PluginFieldSchema, PluginSchema } from "@/lib/monitoring";

/**
 * Universal schema-driven form adapter for any Categraf input plugin.
 */
export function DynamicPluginForm({
  schema,
  values,
  disabled,
  onChange,
}: {
  schema: PluginSchema;
  values: Record<string, unknown>;
  disabled?: boolean;
  onChange: (next: Record<string, unknown>) => void;
}) {
  const { t, locale } = useI18n();
  const [showAdvanced, setShowAdvanced] = useState(false);

  const primaryFields = schema.fields.filter((f) => !f.advanced);
  const advancedFields = schema.fields.filter((f) => f.advanced);

  const setField = (key: string, val: unknown) => {
    onChange({ ...values, [key]: val });
  };

  const renderField = (field: PluginFieldSchema) => {
    const label = field.label[locale] ?? field.label.en ?? field.key;
    const value = values[field.key] ?? field.default;

    if (field.type === "boolean") {
      return (
        <Field key={field.key} orientation="horizontal">
          <FieldLabel htmlFor={`cg-${field.key}`}>{label}</FieldLabel>
          <Switch
            id={`cg-${field.key}`}
            checked={Boolean(value)}
            disabled={disabled}
            onCheckedChange={(checked) => setField(field.key, checked)}
          />
        </Field>
      );
    }

    if (field.type === "select") {
      const options = field.options ?? [];
      return (
        <Field key={field.key}>
          <FieldLabel htmlFor={`cg-${field.key}`}>
            {label}
            {field.required ? <span className="ml-0.5 text-err">*</span> : null}
          </FieldLabel>
          <Select
            value={String(value ?? options[0] ?? "")}
            disabled={disabled}
            onValueChange={(next) => setField(field.key, next)}
          >
            <SelectTrigger id={`cg-${field.key}`}>
              <SelectValue placeholder={field.placeholder} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {options.map((opt) => (
                  <SelectItem key={opt} value={opt}>
                    {opt}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </Field>
      );
    }

    if (field.type === "string_list") {
      const list = Array.isArray(value)
        ? value.map((v) => String(v))
        : typeof value === "string" && value
          ? [value]
          : [];
      const rows = list.length > 0 ? list : [""];
      return (
        <Field key={field.key}>
          <FieldLabel>
            {label}
            {field.required ? <span className="ml-0.5 text-err">*</span> : null}
          </FieldLabel>
          <div className="flex flex-col gap-2">
            {rows.map((item, idx) => (
              <div key={idx} className="flex items-center gap-2">
                <Input
                  value={item}
                  placeholder={field.placeholder}
                  disabled={disabled}
                  onChange={(e) => {
                    const next = [...rows];
                    next[idx] = e.target.value;
                    setField(
                      field.key,
                      next.filter((entry, i) => entry.trim() !== "" || i === next.length - 1),
                    );
                  }}
                />
                {rows.length > 1 ? (
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    disabled={disabled}
                    aria-label={t("common.delete")}
                    onClick={() => {
                      const next = rows.filter((_, i) => i !== idx);
                      setField(field.key, next);
                    }}
                  >
                    <Trash2 className="ic" aria-hidden="true" />
                  </Button>
                ) : null}
              </div>
            ))}
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="self-start"
              disabled={disabled}
              onClick={() => setField(field.key, [...rows, ""])}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("monitoring.config.addItem")}
            </Button>
          </div>
        </Field>
      );
    }

    if (field.type === "key_value") {
      const obj =
        value && typeof value === "object" && !Array.isArray(value)
          ? (value as Record<string, string>)
          : {};
      const entries = Object.entries(obj);
      const updateEntries = (nextEntries: [string, string][]) => {
        const nextObj: Record<string, string> = {};
        for (const [k, v] of nextEntries) {
          if (k.trim()) nextObj[k] = v;
        }
        setField(field.key, nextObj);
      };
      return (
        <Field key={field.key}>
          <FieldLabel>{label}</FieldLabel>
          <div className="flex flex-col gap-2">
            {entries.map(([k, v], idx) => (
              <div key={idx} className="flex items-center gap-2">
                <Input
                  value={k}
                  placeholder={t("monitoring.config.labelKey")}
                  disabled={disabled}
                  onChange={(e) => {
                    const next = [...entries] as [string, string][];
                    next[idx] = [e.target.value, v];
                    updateEntries(next);
                  }}
                />
                <Input
                  value={v}
                  placeholder={t("monitoring.config.labelValue")}
                  disabled={disabled}
                  onChange={(e) => {
                    const next = [...entries] as [string, string][];
                    next[idx] = [k, e.target.value];
                    updateEntries(next);
                  }}
                />
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  disabled={disabled}
                  onClick={() => updateEntries(entries.filter((_, i) => i !== idx) as [string, string][])}
                >
                  <Trash2 className="ic" aria-hidden="true" />
                </Button>
              </div>
            ))}
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="self-start"
              disabled={disabled}
              onClick={() => setField(field.key, { ...obj, [`header_${entries.length + 1}`]: "" })}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("monitoring.config.addItem")}
            </Button>
          </div>
        </Field>
      );
    }

    return (
      <Field key={field.key}>
        <FieldLabel htmlFor={`cg-${field.key}`}>
          {label}
          {field.required ? <span className="ml-0.5 text-err">*</span> : null}
        </FieldLabel>
        <Input
          id={`cg-${field.key}`}
          type={field.type === "number" ? "number" : field.type === "secret" ? "password" : "text"}
          value={value === undefined || value === null ? "" : String(value)}
          placeholder={field.placeholder}
          required={field.required}
          disabled={disabled}
          onChange={(e) =>
            setField(
              field.key,
              field.type === "number"
                ? e.target.value === ""
                  ? ""
                  : Number(e.target.value)
                : e.target.value,
            )
          }
        />
      </Field>
    );
  };

  return (
    <FieldGroup className="gap-4">
      {primaryFields.map(renderField)}
      {advancedFields.length > 0 ? (
        <div className="border-t border-line-soft pt-3">
          <button
            type="button"
            onClick={() => setShowAdvanced((v) => !v)}
            className="flex items-center gap-1.5 text-small font-medium text-ink-3 transition-colors hover:text-ink"
          >
            {showAdvanced ? (
              <ChevronDown className="size-3.5" aria-hidden="true" />
            ) : (
              <ChevronRight className="size-3.5" aria-hidden="true" />
            )}
            {t("monitoring.config.advanced")}
          </button>
          {showAdvanced ? (
            <div className="mt-3 flex flex-col gap-4 animate-rise motion-reduce:animate-none">
              {advancedFields.map(renderField)}
            </div>
          ) : null}
        </div>
      ) : null}
    </FieldGroup>
  );
}
