import { memo } from "react";
import { BellRing, Pencil, Search, SlidersHorizontal, Trash2 } from "lucide-react";

import { severityTone } from "@/components/alerting/alertViewHelpers";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { AlertRule } from "@/lib/alerting";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";

export type AlertRuleSourceFilter = "all" | "builtin" | "custom";

interface AlertRulesPanelProps {
  rules: AlertRule[];
  ruleScope: string;
  ruleSource: AlertRuleSourceFilter;
  ruleSearch: string;
  selectedRuleIds: Set<string>;
  allFilteredRulesSelected: boolean;
  canEdit: boolean;
  onScopeChange: (scope: string) => void;
  onSourceChange: (source: AlertRuleSourceFilter) => void;
  onSearchChange: (search: string) => void;
  onToggleSelectAll: (checked: boolean) => void;
  onToggleSelectRule: (ruleId: string, checked: boolean) => void;
  onBatchSubscribe: (action: "subscribe" | "unsubscribe") => void;
  onToggleRule: (rule: AlertRule, enabled: boolean) => void;
  onEditRule: (rule: AlertRule) => void;
  onDeleteRule: (rule: AlertRule) => void;
}

/** Renders the alert rules filter bar, batch subscription controls, and rules table. */
export const AlertRulesPanel = memo(function AlertRulesPanel({
  rules,
  ruleScope,
  ruleSource,
  ruleSearch,
  selectedRuleIds,
  allFilteredRulesSelected,
  canEdit,
  onScopeChange,
  onSourceChange,
  onSearchChange,
  onToggleSelectAll,
  onToggleSelectRule,
  onBatchSubscribe,
  onToggleRule,
  onEditRule,
  onDeleteRule,
}: AlertRulesPanelProps) {
  const { t } = useI18n();

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <Segmented
            size="sm"
            value={ruleScope}
            label={t("alerting.rule.scope")}
            options={[
              { value: "all", label: t("monitoring.target.all") },
              { value: "machine", label: t("alerting.scope.machine") },
              { value: "cluster", label: t("alerting.scope.cluster") },
              { value: "environment", label: t("alerting.scope.environment") },
              { value: "app", label: t("alerting.scope.app") },
              { value: "system", label: t("alerting.scope.system") },
            ]}
            onValueChange={onScopeChange}
          />
          <Segmented
            size="sm"
            value={ruleSource}
            label={t("alerting.rule.source")}
            options={[
              { value: "all", label: t("monitoring.target.all") },
              { value: "builtin", label: t("alerting.rule.builtin") },
              { value: "custom", label: t("alerting.rule.custom") },
            ]}
            onValueChange={(v) => onSourceChange(v as AlertRuleSourceFilter)}
          />
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {selectedRuleIds.size > 0 ? (
            <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-brand/40 bg-brand/5 px-2.5 py-1">
              <span className="font-mono text-tiny font-medium text-ink">{selectedRuleIds.size}</span>
              <Button size="sm" variant="primary" onClick={() => onBatchSubscribe("subscribe")}>
                <BellRing className="ic" aria-hidden="true" />
                {t("alerting.subs.batchSubscribe")}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => onBatchSubscribe("unsubscribe")}>
                {t("alerting.subs.batchUnsubscribe")}
              </Button>
            </div>
          ) : null}
          <div className="relative w-full sm:w-56">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
            <Input
              value={ruleSearch}
              placeholder={t("alerting.rules.search")}
              className="h-8 pl-8"
              onChange={(e) => onSearchChange(e.target.value)}
            />
          </div>
        </div>
      </div>

      <SectionCard title={t("alerting.sub.rules")} count={rules.length} bodyClassName="p-0">
        {rules.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center">
            <SlidersHorizontal className="size-5 text-ink-4" aria-hidden="true" />
            <div className="text-body text-ink-3">{t("alerting.rules.empty")}</div>
          </div>
        ) : (
          <div className="overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-10">
                    <Checkbox
                      checked={allFilteredRulesSelected}
                      aria-label={t("alerting.subs.selectAll")}
                      onCheckedChange={(v) => onToggleSelectAll(Boolean(v))}
                    />
                  </TableHead>
                  <TableHead>{t("alerting.rule.name")}</TableHead>
                  <TableHead>{t("alerting.col.target")}</TableHead>
                  <TableHead>{t("alerting.col.condition")}</TableHead>
                  <TableHead>{t("alerting.rule.severity")}</TableHead>
                  <TableHead className="text-right">{t("alerting.col.actions")}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rules.map((rule) => (
                  <AlertRuleRow
                    key={rule.id}
                    rule={rule}
                    selected={selectedRuleIds.has(rule.id)}
                    canEdit={canEdit}
                    onToggleSelect={onToggleSelectRule}
                    onToggleRule={onToggleRule}
                    onEdit={onEditRule}
                    onDelete={onDeleteRule}
                  />
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </SectionCard>
    </div>
  );
});

const AlertRuleRow = memo(function AlertRuleRow({
  rule,
  selected,
  canEdit,
  onToggleSelect,
  onToggleRule,
  onEdit,
  onDelete,
}: {
  rule: AlertRule;
  selected: boolean;
  canEdit: boolean;
  onToggleSelect: (ruleId: string, checked: boolean) => void;
  onToggleRule: (rule: AlertRule, enabled: boolean) => void;
  onEdit: (rule: AlertRule) => void;
  onDelete: (rule: AlertRule) => void;
}) {
  const { t } = useI18n();

  return (
    <TableRow className="transition-colors hover:bg-surface-2/60">
      <TableCell>
        <Checkbox
          checked={selected}
          aria-label={rule.name}
          onCheckedChange={(v) => onToggleSelect(rule.id, Boolean(v))}
        />
      </TableCell>
      <TableCell>
        <div className="flex min-w-0 items-center gap-2">
          <StatusDot tone={rule.enabled ? (rule.active_alert_count > 0 ? "err" : "ok") : "off"} />
          <span className="truncate font-medium text-ink">{rule.name}</span>
          {rule.is_builtin ? <Tag>{t("alerting.rule.builtin")}</Tag> : null}
          {rule.subscribed ? (
            <BellRing className="size-3.5 flex-none text-brand" aria-label={t("alerting.subs.subscribed")} />
          ) : null}
        </div>
      </TableCell>
      <TableCell>
        <div className="flex items-center gap-1.5">
          <Tag>{t(`alerting.scope.${rule.scope_kind}`)}</Tag>
          {rule.scope_kind !== "system" && rule.scope_id ? (
            <EntityLink
              kind={rule.scope_kind as EntityKind}
              id={rule.scope_id}
              name={rule.target_name || rule.scope_id.slice(0, 8)}
              className="truncate text-small text-ink-2"
            />
          ) : (
            <span className="truncate text-small text-ink-2">
              {rule.target_name || (rule.scope_kind === "system" ? "PodGents" : t("alerting.rule.allTargets"))}
            </span>
          )}
        </div>
      </TableCell>
      <TableCell>
        <span className="block max-w-[280px] truncate font-mono text-tiny text-ink-2" title={rule.compiled_promql}>
          {rule.compiled_promql}
        </span>
      </TableCell>
      <TableCell>
        <Pill tone={severityTone(rule.severity)} size="sm">
          {t(`alerting.severity.${rule.severity}`)}
        </Pill>
      </TableCell>
      <TableCell className="text-right">
        <div className="inline-flex items-center justify-end gap-1.5">
          {canEdit ? (
            <>
              <Switch
                checked={rule.enabled}
                aria-label={rule.name}
                onCheckedChange={(checked) => onToggleRule(rule, checked)}
              />
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t("alerting.rules.edit")}
                onClick={() => onEdit(rule)}
              >
                <Pencil className="ic" aria-hidden="true" />
              </Button>
              {!rule.is_builtin ? (
                <Button
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t("common.delete")}
                  onClick={() => onDelete(rule)}
                >
                  <Trash2 className="ic" aria-hidden="true" />
                </Button>
              ) : (
                <span className="inline-block size-7 flex-none" aria-hidden="true" />
              )}
            </>
          ) : null}
        </div>
      </TableCell>
    </TableRow>
  );
});
