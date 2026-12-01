import { KeyRound, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { AppHealthCheck, HealthCheckType, SecretRef, SecretWrite } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";

export interface VarRow {
  id: string;
  key: string;
  value: string;
  sensitive: boolean;
  /** True when backed by an existing secret whose plaintext is write-only on the server. */
  existingSecret: boolean;
  /** True when the user chose to rotate an existing secret's value. */
  rotating: boolean;
}

export interface HealthDraft {
  type: "" | HealthCheckType;
  path: string;
  port: string;
  command: string;
}

/** Splits whitespace-delimited command or argument strings into non-empty tokens. */
export function splitWords(raw: string): string[] {
  return raw
    .trim()
    .split(/\s+/)
    .filter(Boolean);
}

/** Builds editable variable rows from persisted plain env vars, secret refs, and pending secret ops. */
export function buildVarRows(
  env?: Record<string, string>,
  secrets?: SecretRef[],
  secretOps?: SecretWrite[],
): VarRow[] {
  const rows: VarRow[] = [];
  for (const [key, value] of Object.entries(env ?? {})) {
    rows.push({
      id: `env:${key}`,
      key,
      value,
      sensitive: false,
      existingSecret: false,
      rotating: false,
    });
  }
  const pendingByKey = new Map((secretOps ?? []).map((op) => [op.key, op]));
  const seenKeys = new Set<string>();
  for (const secret of secrets ?? []) {
    seenKeys.add(secret.key);
    const pending = pendingByKey.get(secret.key);
    if (pending?.operation === "clear") continue;
    if (pending?.operation === "set") {
      rows.push({
        id: `sec:${secret.key}`,
        key: secret.key,
        value: pending.value ?? "",
        sensitive: true,
        existingSecret: false,
        rotating: false,
      });
      continue;
    }
    rows.push({
      id: `sec:${secret.key}`,
      key: secret.key,
      value: "",
      sensitive: true,
      existingSecret: true,
      rotating: false,
    });
  }
  for (const op of secretOps ?? []) {
    if (seenKeys.has(op.key) || op.operation !== "set") continue;
    rows.push({
      id: `sec:${op.key}`,
      key: op.key,
      value: op.value ?? "",
      sensitive: true,
      existingSecret: false,
      rotating: false,
    });
  }
  rows.sort((a, b) => a.key.localeCompare(b.key));
  return rows;
}

/** Extracts an editable health-check draft from a saved config object. */
export function healthDraftFromConfig(hc?: AppHealthCheck): HealthDraft {
  const type: HealthDraft["type"] =
    hc?.type ?? (hc?.path ? "http" : hc?.command?.length ? "exec" : hc?.port ? "tcp" : "");
  return {
    type,
    path: hc?.path ?? "",
    port: hc?.port ? String(hc.port) : "",
    command: (hc?.command ?? []).join(" "),
  };
}

/** Converts a health-check draft back to the API schema while preserving timing thresholds. */
export function healthDraftToConfig(draft: HealthDraft, previous?: AppHealthCheck): AppHealthCheck {
  const timing: Partial<AppHealthCheck> = {};
  if (previous?.initial_delay_seconds) timing.initial_delay_seconds = previous.initial_delay_seconds;
  if (previous?.period_seconds) timing.period_seconds = previous.period_seconds;
  if (previous?.timeout_seconds) timing.timeout_seconds = previous.timeout_seconds;
  if (previous?.failure_threshold) timing.failure_threshold = previous.failure_threshold;

  if (!draft.type) {
    return {};
  }
  if (draft.type === "http") {
    // The form has no port field for HTTP probes; keep a saved override instead of dropping it.
    const keepPort = previous?.port && (previous.type === "http" || (!previous.type && previous.path));
    return { ...timing, type: "http", path: draft.path.trim(), ...(keepPort ? { port: previous.port } : {}) };
  }
  if (draft.type === "tcp") {
    const parsedPort = Number(draft.port.trim());
    return {
      ...timing,
      type: "tcp",
      ...(draft.port.trim() && Number.isFinite(parsedPort) && parsedPort > 0 ? { port: Math.round(parsedPort) } : {}),
    };
  }
  return { ...timing, type: "exec", command: splitWords(draft.command) };
}

/** Shared table for editing plain environment variables and write-only secrets. */
export function VarRowsTable({
  rows,
  canEdit,
  compact = false,
  onChange,
}: {
  rows: VarRow[];
  canEdit: boolean;
  compact?: boolean;
  onChange: (next: VarRow[]) => void;
}) {
  const { t } = useI18n();
  const updateRow = (id: string, patch: Partial<VarRow>) => {
    onChange(rows.map((row) => (row.id === id ? { ...row, ...patch } : row)));
  };
  const removeRow = (id: string) => {
    onChange(rows.filter((row) => row.id !== id));
  };

  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead className={compact ? "w-[36%]" : "w-[34%] pl-5"}>Key</TableHead>
          <TableHead>Value</TableHead>
          <TableHead className="w-[84px] text-center">{t("apps.config.sensitive")}</TableHead>
          {canEdit ? <TableHead className={compact ? "w-[44px]" : "w-[56px] pr-5"} /> : null}
        </TableRow>
      </TableHeader>
      <TableBody>
        {rows.map((row) => (
          <TableRow key={row.id} className="group transition-colors">
            <TableCell className={compact ? "align-middle" : "pl-5 align-middle"}>
              <Input
                value={row.key}
                disabled={!canEdit || row.existingSecret}
                placeholder={t("apps.config.keyPlaceholder")}
                spellCheck={false}
                className="h-8 font-mono text-mini"
                onChange={(e) => updateRow(row.id, { key: e.target.value })}
              />
            </TableCell>
            <TableCell className="align-middle">
              {row.sensitive && row.existingSecret && !row.rotating ? (
                <div className="flex h-8 items-center justify-between gap-2 rounded-sm border border-line bg-surface-2 px-2.5">
                  <span className="inline-flex items-center gap-1.5 font-mono text-mini text-ink-3">
                    <KeyRound className="h-3 w-3 text-ink-4" aria-hidden="true" />
                    ••••••••
                  </span>
                  {canEdit ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      className="h-6 px-2 text-micro"
                      onClick={() => updateRow(row.id, { rotating: true, value: "" })}
                    >
                      {t("common.edit")}
                    </Button>
                  ) : null}
                </div>
              ) : (
                <Input
                  type={row.sensitive ? "password" : "text"}
                  value={row.value}
                  disabled={!canEdit}
                  placeholder={row.sensitive ? t("apps.config.secretPlaceholder") : t("apps.config.valuePlaceholder")}
                  spellCheck={false}
                  autoComplete="off"
                  className="h-8 font-mono text-mini"
                  onChange={(e) => updateRow(row.id, { value: e.target.value })}
                />
              )}
            </TableCell>
            <TableCell className="text-center align-middle">
              <div className="flex justify-center">
                <Switch
                  checked={row.sensitive}
                  disabled={!canEdit || row.existingSecret}
                  aria-label={t("apps.config.sensitive")}
                  onCheckedChange={(checked) => updateRow(row.id, { sensitive: checked })}
                />
              </div>
            </TableCell>
            {canEdit ? (
              <TableCell className={compact ? "text-right align-middle" : "pr-5 text-right align-middle"}>
                <Button
                  size="icon-xs"
                  variant="ghost"
                  className="text-ink-4 opacity-70 transition-opacity hover:text-err group-hover:opacity-100"
                  onClick={() => removeRow(row.id)}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </TableCell>
            ) : null}
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

/** Shared HTTP/TCP/Exec readiness probe controls. */
export function HealthCheckFields({
  idPrefix,
  value,
  defaultPort,
  canEdit,
  onChange,
}: {
  idPrefix: string;
  value: HealthDraft;
  defaultPort?: number;
  canEdit: boolean;
  onChange: (next: HealthDraft) => void;
}) {
  const { t } = useI18n();
  const selectValue = value.type || "none";

  return (
    <div className="grid gap-3 sm:grid-cols-[160px_1fr]">
      <FormField label={t("apps.config.healthType")} htmlFor={`${idPrefix}-type`}>
        <Select
          value={selectValue}
          disabled={!canEdit}
          onValueChange={(next) =>
            onChange({
              ...value,
              type: next === "none" ? "" : (next as HealthCheckType),
            })
          }
        >
          <SelectTrigger id={`${idPrefix}-type`}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="none">{t("apps.config.healthType.none")}</SelectItem>
              <SelectItem value="http">{t("apps.config.healthType.http")}</SelectItem>
              <SelectItem value="tcp">{t("apps.config.healthType.tcp")}</SelectItem>
              <SelectItem value="exec">{t("apps.config.healthType.exec")}</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
      </FormField>

      {value.type === "http" ? (
        <FormField label={t("apps.config.healthPath")} htmlFor={`${idPrefix}-path`}>
          <Input
            id={`${idPrefix}-path`}
            disabled={!canEdit}
            placeholder="/readyz"
            spellCheck={false}
            className="font-mono text-mini"
            value={value.path}
            onChange={(e) => onChange({ ...value, path: e.target.value })}
          />
        </FormField>
      ) : null}

      {value.type === "tcp" ? (
        <FormField label={t("apps.config.healthPort")} htmlFor={`${idPrefix}-port`}>
          <Input
            id={`${idPrefix}-port`}
            type="number"
            min={1}
            max={65535}
            disabled={!canEdit}
            placeholder={defaultPort ? String(defaultPort) : "5432"}
            className="font-mono text-mini"
            value={value.port}
            onChange={(e) => onChange({ ...value, port: e.target.value })}
          />
        </FormField>
      ) : null}

      {value.type === "exec" ? (
        <FormField label={t("apps.config.healthCommand")} htmlFor={`${idPrefix}-cmd`}>
          <Input
            id={`${idPrefix}-cmd`}
            disabled={!canEdit}
            placeholder="pg_isready -U postgres"
            spellCheck={false}
            className="font-mono text-mini"
            value={value.command}
            onChange={(e) => onChange({ ...value, command: e.target.value })}
          />
        </FormField>
      ) : null}
    </div>
  );
}
