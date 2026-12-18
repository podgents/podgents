import { useState } from "react";
import { ChevronDown, ChevronRight, Plus, Trash2 } from "lucide-react";

import { SelectField } from "@/components/monitoring/monitoringShared";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { useI18n } from "@/lib/i18n";
import type { PluginFieldSchema, PluginSchema } from "@/lib/monitoring";

/** Editable key/value row list shared by plugin schemas and collector labels. */
export function KeyValueRows({ rows, disabled, addLabel, onChange, onAdd }: {
  rows: [string, string][]; disabled?: boolean; addLabel?: string; onChange: (next: [string, string][]) => void; onAdd?: () => void;
}) {
  const { t } = useI18n();
  const set = (idx: number, col: 0 | 1, val: string) => onChange(rows.map((r, i) => (i === idx ? (col === 0 ? [val, r[1]] : [r[0], val]) : r)));
  return (
    <div className="flex flex-col gap-2">
      {rows.map(([k, v], idx) => (
        <div key={idx} className="flex items-center gap-2">
          <Input value={k} placeholder={t("monitoring.config.labelKey")} disabled={disabled} onChange={(e) => set(idx, 0, e.target.value)} />
          <Input value={v} placeholder={t("monitoring.config.labelValue")} disabled={disabled} onChange={(e) => set(idx, 1, e.target.value)} />
          <Button type="button" size="icon" variant="ghost" disabled={disabled} onClick={() => onChange(rows.filter((_, i) => i !== idx))}><Trash2 className="ic" aria-hidden="true" /></Button>
        </div>
      ))}
      {onAdd && addLabel ? <Button type="button" size="sm" variant="ghost" className="self-start" disabled={disabled} onClick={onAdd}><Plus className="ic" aria-hidden="true" />{addLabel}</Button> : null}
    </div>
  );
}

/** Universal schema-driven form adapter for any Categraf input plugin. */
export function DynamicPluginForm({ schema, values, disabled, onChange }: {
  schema: PluginSchema; values: Record<string, unknown>; disabled?: boolean; onChange: (next: Record<string, unknown>) => void;
}) {
  const { t, locale } = useI18n();
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [primary, advanced] = [schema.fields.filter((f) => !f.advanced), schema.fields.filter((f) => f.advanced)];
  const setField = (key: string, val: unknown) => onChange({ ...values, [key]: val });

  const renderField = (field: PluginFieldSchema) => {
    const label = field.label[locale] ?? field.label.en ?? field.key;
    const value = values[field.key] ?? field.default;
    const id = `cg-${field.key}`;
    const req = field.required ? <span className="ml-0.5 text-err">*</span> : null;

    if (field.type === "boolean") return <Field key={field.key} orientation="horizontal"><FieldLabel htmlFor={id}>{label}</FieldLabel><Switch id={id} checked={Boolean(value)} disabled={disabled} onCheckedChange={(c) => setField(field.key, c)} /></Field>;
    if (field.type === "select") {
      const opts = field.options ?? [];
      return <SelectField key={field.key} id={id} label={label} required={field.required} disabled={disabled} value={String(value ?? opts[0] ?? "")} placeholder={field.placeholder} options={opts} onValueChange={(next) => setField(field.key, next)} />;
    }
    if (field.type === "string_list") {
      const list = Array.isArray(value) ? value.map(String) : typeof value === "string" && value ? [value] : [];
      const rows = list.length ? list : [""];
      return (
        <Field key={field.key}>
          <FieldLabel>{label}{req}</FieldLabel>
          <div className="flex flex-col gap-2">
            {rows.map((item, idx) => (
              <div key={idx} className="flex items-center gap-2">
                <Input value={item} placeholder={field.placeholder} disabled={disabled} onChange={(e) => { const next = rows.map((r, i) => (i === idx ? e.target.value : r)); setField(field.key, next.filter((x, i) => x.trim() !== "" || i === next.length - 1)); }} />
                {rows.length > 1 ? <Button type="button" size="icon" variant="ghost" disabled={disabled} aria-label={t("common.delete")} onClick={() => setField(field.key, rows.filter((_, i) => i !== idx))}><Trash2 className="ic" aria-hidden="true" /></Button> : null}
              </div>
            ))}
            <Button type="button" size="sm" variant="ghost" className="self-start" disabled={disabled} onClick={() => setField(field.key, [...rows, ""])}><Plus className="ic" aria-hidden="true" />{t("monitoring.config.addItem")}</Button>
          </div>
        </Field>
      );
    }
    if (field.type === "key_value") {
      const obj = value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, string>) : {};
      const entries = Object.entries(obj) as [string, string][];
      return <Field key={field.key}><FieldLabel>{label}</FieldLabel><KeyValueRows rows={entries} disabled={disabled} addLabel={t("monitoring.config.addItem")} onAdd={() => setField(field.key, { ...obj, [`header_${entries.length + 1}`]: "" })} onChange={(next) => setField(field.key, Object.fromEntries(next.filter(([k]) => k.trim())))} /></Field>;
    }
    return <Field key={field.key}><FieldLabel htmlFor={id}>{label}{req}</FieldLabel><Input id={id} required={field.required} disabled={disabled} placeholder={field.placeholder} type={field.type === "number" ? "number" : field.type === "secret" ? "password" : "text"} value={value == null ? "" : String(value)} onChange={(e) => setField(field.key, field.type === "number" ? (e.target.value === "" ? "" : Number(e.target.value)) : e.target.value)} /></Field>;
  };

  return (
    <FieldGroup className="gap-4">
      {primary.map(renderField)}
      {advanced.length > 0 ? (
        <div className="border-t border-line-soft pt-3">
          <button type="button" onClick={() => setShowAdvanced((v) => !v)} className="flex items-center gap-1.5 text-small font-medium text-ink-3 transition-colors hover:text-ink">
            {showAdvanced ? <ChevronDown className="size-3.5" aria-hidden="true" /> : <ChevronRight className="size-3.5" aria-hidden="true" />}{t("monitoring.config.advanced")}
          </button>
          {showAdvanced ? <div className="mt-3 flex flex-col gap-4 animate-rise motion-reduce:animate-none">{advanced.map(renderField)}</div> : null}
        </div>
      ) : null}
    </FieldGroup>
  );
}
