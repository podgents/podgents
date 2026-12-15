import { KeyRound, Trash2 } from "lucide-react";

import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { cn } from "@/lib/cn";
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

/** Splits a shell-like command or argument string into tokens, respecting single/double quotes and backslash escapes. */
export function splitWords(raw: string): string[] {
  const tokens: string[] = [];
  let current = "";
  let quote: "'" | '"' | null = null;
  let hasToken = false;

  for (let i = 0; i < raw.length; i += 1) {
    const ch = raw[i]!;
    if (quote === "'") {
      if (ch === "'") {
        quote = null;
      } else {
        current += ch;
      }
      continue;
    }
    if (quote === '"') {
      if (ch === "\\") {
        const next = raw[i + 1];
        if (next === '"' || next === "\\" || next === "$" || next === "`") {
          current += next;
          i += 1;
        } else {
          current += ch;
        }
      } else if (ch === '"') {
        quote = null;
      } else {
        current += ch;
      }
      continue;
    }
    if (/\s/.test(ch)) {
      if (hasToken) {
        tokens.push(current);
        current = "";
        hasToken = false;
      }
      continue;
    }
    if (ch === "'" || ch === '"') {
      quote = ch;
      hasToken = true;
      continue;
    }
    if (ch === "\\" && i + 1 < raw.length) {
      current += raw[i + 1];
      i += 1;
      hasToken = true;
      continue;
    }
    current += ch;
    hasToken = true;
  }
  if (hasToken) {
    tokens.push(current);
  }
  return tokens;
}

/** Joins command or argument tokens into an editable string, quoting tokens that contain whitespace or quotes. */
export function joinWords(tokens?: string[]): string {
  if (!tokens || tokens.length === 0) return "";
  return tokens
    .map((token) => {
      if (token === "") return '""';
      if (!/[\s"'\\]/.test(token)) return token;
      return `"${token.replace(/\\/g, "\\\\").replace(/"/g, '\\"')}"`;
    })
    .join(" ");
}

/** Returns deduplicated trimmed variable keys that appear more than once across rows. */
export function findDuplicateVarKeys(rows: VarRow[]): string[] {
  const seen = new Set<string>();
  const duplicates: string[] = [];
  const added = new Set<string>();
  for (const row of rows) {
    const key = row.key.trim();
    if (!key) continue;
    if (seen.has(key)) {
      if (!added.has(key)) {
        added.add(key);
        duplicates.push(key);
      }
    } else {
      seen.add(key);
    }
  }
  return duplicates;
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
        existingSecret: true,
        rotating: true,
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
    command: joinWords(hc?.command),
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

  const gridCols = canEdit
    ? "desk:grid-cols-[minmax(0,34%)_minmax(0,1fr)_84px_40px]"
    : "desk:grid-cols-[minmax(0,34%)_minmax(0,1fr)_84px]";

  return (
    <div className="flex flex-col gap-2.5 p-3 desk:gap-0 desk:p-0">
      <div
        className={cn(
          "hidden items-center gap-3 border-b border-line py-2 text-left text-tiny font-medium text-ink-3 desk:grid",
          compact ? "px-3" : "px-5",
          gridCols,
        )}
      >
        <span>Key</span>
        <span>Value</span>
        <span className="text-center">{t("apps.config.sensitive")}</span>
        {canEdit ? <span /> : null}
      </div>

      {rows.map((row) => (
        <div
          key={row.id}
          className={cn(
            "group flex flex-col gap-2 rounded-lg border border-line bg-surface-2/60 p-3 transition-colors",
            "desk:grid desk:items-center desk:gap-3 desk:rounded-none desk:border-0 desk:border-b desk:border-line-soft desk:bg-transparent desk:py-2.5 desk:last:border-b-0 desk:hover:bg-surface-2/40",
            compact ? "desk:px-3" : "desk:px-5",
            gridCols,
          )}
        >
          <Input
            value={row.key}
            disabled={!canEdit || row.existingSecret}
            placeholder={t("apps.config.keyPlaceholder")}
            spellCheck={false}
            className="h-9 font-mono text-mini desk:h-8"
            onChange={(e) => updateRow(row.id, { key: e.target.value })}
          />
          {row.sensitive && row.existingSecret && !row.rotating ? (
            <div className="flex h-9 items-center justify-between gap-2 rounded-sm border border-line bg-surface px-2.5 desk:h-8 desk:bg-surface-2">
              <span className="inline-flex items-center gap-1.5 font-mono text-mini text-ink-3">
                <KeyRound className="h-3 w-3 text-ink-4" aria-hidden="true" />
                ••••••••
              </span>
              {canEdit ? (
                <Button
                  size="sm"
                  variant="ghost"
                  className="h-7 px-2 text-micro desk:h-6"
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
              className="h-9 font-mono text-mini desk:h-8"
              onChange={(e) => updateRow(row.id, { value: e.target.value })}
            />
          )}
          <div className="flex items-center justify-between gap-2 pt-0.5 desk:contents">
            <label className="inline-flex items-center gap-2 text-small text-ink-2 desk:justify-center">
              <Switch
                checked={row.sensitive}
                disabled={!canEdit || row.existingSecret}
                aria-label={t("apps.config.sensitive")}
                onCheckedChange={(checked) => updateRow(row.id, { sensitive: checked })}
              />
              <span className="desk:hidden">{t("apps.config.sensitive")}</span>
            </label>
            {canEdit ? (
              <div className="flex justify-end">
                <Button
                  size="icon-xs"
                  variant="ghost"
                  className="text-ink-4 opacity-70 transition-opacity hover:text-err group-hover:opacity-100"
                  onClick={() => removeRow(row.id)}
                  aria-label={t("common.delete")}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              </div>
            ) : null}
          </div>
        </div>
      ))}
    </div>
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
