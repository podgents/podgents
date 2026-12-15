import { Plus, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useI18n } from "@/lib/i18n";
import type { ConfirmBlock, FormBlock } from "@/lib/richBlocks";

type Gate = ConfirmBlock | FormBlock;

export function GateEditor({ gate, onChange, disabled }: {
  gate: Gate;
  onChange: (value: Gate) => void;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const changeType = (type: string) => {
    if (type === gate.type) return;
    const { id, title, description, respondent } = gate;
    const common = { id, title, description, respondent };
    onChange(type === "form"
      ? { ...common, type, fields: [{ name: "answer", label: "", type: "textarea", required: true }] }
      : { ...common, type: "confirm" });
  };

  return (
    <>
      <div className="grid min-w-0 grid-cols-2 gap-2">
        <Select value={gate.type} onValueChange={changeType} disabled={disabled}>
          <SelectTrigger className="min-w-0" aria-label={t("automation.gate.type")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="confirm">{t("automation.gate.confirm")}</SelectItem>
            <SelectItem value="form">{t("automation.gate.form")}</SelectItem>
          </SelectContent>
        </Select>
        <Select value={gate.respondent ?? "owner"} disabled={disabled}
          onValueChange={(value) => onChange({ ...gate, respondent: value === "owner" ? "owner" : "anyone" })}>
          <SelectTrigger className="min-w-0" aria-label={t("automation.gate.respondent")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="owner">{t("automation.gate.owner")}</SelectItem>
            <SelectItem value="anyone">{t("automation.gate.anyone")}</SelectItem>
          </SelectContent>
        </Select>
      </div>
      <Input value={gate.title} maxLength={160} disabled={disabled} aria-label={t("automation.gate.question")}
        placeholder={t("automation.gate.question")} onChange={(e) => onChange({ ...gate, title: e.target.value })} />
      <Textarea value={gate.description ?? ""} maxLength={400} disabled={disabled} rows={4}
        aria-label={t("automation.gate.details")} placeholder={t("automation.gate.details")}
        onChange={(e) => onChange({ ...gate, description: e.target.value })} />
      {gate.type === "confirm" ? (
        <div className="grid grid-cols-2 gap-2">
          <Input value={gate.confirm_label ?? ""} maxLength={48} disabled={disabled}
            aria-label={t("automation.gate.yes")} placeholder={t("automation.gate.yes")}
            onChange={(e) => onChange({ ...gate, confirm_label: e.target.value })} />
          <Input value={gate.cancel_label ?? ""} maxLength={48} disabled={disabled}
            aria-label={t("automation.gate.no")} placeholder={t("automation.gate.no")}
            onChange={(e) => onChange({ ...gate, cancel_label: e.target.value })} />
        </div>
      ) : (
        <div className="flex flex-col gap-2">
          {gate.fields.map((field, i) => (
            <div key={field.name} className="flex items-center gap-2">
              <Input value={field.label} maxLength={120} disabled={disabled} aria-label={t("automation.gate.field")}
                placeholder={t("automation.gate.field")} onChange={(e) => onChange({
                  ...gate, fields: gate.fields.map((f, j) => i === j ? { ...f, label: e.target.value } : f),
                })} />
              {gate.fields.length > 1 ? (
                <Button size="icon-xs" variant="ghost" disabled={disabled} aria-label={t("automation.gate.remove")}
                  onClick={() => onChange({ ...gate, fields: gate.fields.filter((_, j) => i !== j) })}>
                  <Trash2 className="size-3.5" />
                </Button>
              ) : null}
            </div>
          ))}
          {gate.fields.length < 15 ? (
            <Button variant="ghost" size="sm" className="self-start" disabled={disabled} onClick={() => {
              let n = gate.fields.length + 1;
              while (gate.fields.some((field) => field.name === `answer${n}`)) n++;
              onChange({ ...gate, fields: [...gate.fields, { name: `answer${n}`, label: "", type: "textarea", required: true }] });
            }}>
              <Plus className="size-3.5" />{t("automation.gate.add")}
            </Button>
          ) : null}
        </div>
      )}
    </>
  );
}
