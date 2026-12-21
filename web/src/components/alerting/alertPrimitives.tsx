import { memo, useCallback, useState, type Dispatch, type FormEvent, type ReactNode, type SetStateAction } from "react";
import { AlertTriangle, Archive, Bell, BellOff, BellRing, Check, CheckCircle2, ExternalLink, MessageSquare, Pencil, RotateCcw, Send, SlidersHorizontal, Sparkles, Trash2, TrendingUp, Zap } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ActionIcon, LabeledIconBtn, SimpleSelect, SpinnerBox, useAbortableData, useAsyncAction, type IconComp, type SelectOption } from "@/components/infra/uiKit";
import { formatMetricValue, MetricChart, type MetricUnit } from "@/components/monitoring/MetricChart";
import { AlertAgentStrip } from "@/components/ops/AlertAgentStrip";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Markdown } from "@/components/topics/Markdown";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { EntityLink } from "@/components/ui/entity-link";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Sheet, SheetContent, SheetFooter } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Timeline, TimelineContent, TimelineDate, TimelineHeader, TimelineIndicator, TimelineItem, TimelineSeparator, TimelineTitle } from "@/components/ui/timeline";
import { useToast } from "@/components/ui/toast";
import { batchAlertSubscriptions, deleteAlertRule, deleteAlertSubscription, expireAlertSilence, getAlertEventDetail, getAlertEventMetrics, toggleAlertRule, transitionAlertEvent, upsertAlertSubscription, type AlertDrilldownMetrics, type AlertEvent, type AlertEventDetail, type AlertRule, type AlertScopeKind, type AlertSeverity, type AlertSilence, type AlertSubscription } from "@/lib/alerting";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import type { EntityKind } from "@/lib/entityRoutes";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

export interface AlertTargetOption { id: string; name: string }
export interface AlertTargetsCatalog { machines: AlertTargetOption[]; clusters: AlertTargetOption[]; environments: AlertTargetOption[]; apps: AlertTargetOption[] }
export type AlertEventStatusFilter = "active" | "history" | "all";
export type AlertRuleSourceFilter = "all" | "builtin" | "custom";

export const SCOPE_KINDS: AlertScopeKind[] = ["machine", "cluster", "environment", "app", "system"];
export const SEVERITIES: AlertSeverity[] = ["critical", "warning", "info"];
export const SEV_TONE = { critical: "err", warning: "warn", info: "info" } as const;
export const STATE_TONE = { firing: "err", acknowledged: "warn", resolved: "ok", closed: "neutral" } as const;
export const INTERNAL_FAILURE = new ApiFailure({ code: "internal_error", message_key: "error.internal_error", retryable: false, schema_version: "v1", details: {} });

export const toOptions = (pairs: readonly (readonly [string, string])[]): SelectOption[] => pairs.map(([value, label]) => ({ value, label }));
export const i18nOptions = (t: (k: string) => string, prefix: string, keys: readonly string[], all?: string): SelectOption[] =>
  [...(all ? [{ value: "all", label: all }] : []), ...keys.map((v) => ({ value: v, label: t(`${prefix}.${v}`) }))];
export const guessUnit = (m: string): MetricUnit => {
  const s = (m || "").toLowerCase();
  if (s.includes("percent") || s.includes("usage_active") || s.includes("usage_idle")) return "percent";
  return s.includes("millicores") ? "millicores" : s.includes("bytes") || s.includes("mem_used") || s.includes("mem_total") ? "bytes" : "number";
};
export const getTargetChoices = (k: AlertScopeKind, t: AlertTargetsCatalog): AlertTargetOption[] =>
  ({ machine: t.machines, cluster: t.clusters, environment: t.environments, app: t.apps } as Partial<Record<AlertScopeKind, AlertTargetOption[]>>)[k] ?? [];
export async function toggleAlertSubscription(config: ClientConfig, ws: string, existing: AlertSubscription | null, payload: Parameters<typeof upsertAlertSubscription>[2]): Promise<AlertSubscription | null> {
  if (existing) { await deleteAlertSubscription(config, ws, existing.id); return null; }
  return upsertAlertSubscription(config, ws, payload);
}

export const RowAction = ({ icon, label, onClick, disabled, className, iconClass = "ic" }: { icon: IconComp; label: string; onClick: () => void; disabled?: boolean; className?: string; iconClass?: string }) =>
  <ActionIcon size="icon-sm" iconClass={iconClass} icon={icon} label={label} disabled={disabled} className={className} onClick={onClick} />;
export const SelectField = ({ label, value, options, disabled, onChange }: { label: string; value: string; options: readonly SelectOption[]; disabled?: boolean; onChange: (v: string) => void }) =>
  <Field><FieldLabel>{label}</FieldLabel><SimpleSelect value={value} options={options} disabled={disabled} onValueChange={onChange} /></Field>;
export const TextField = ({ id, label, value, onChange, disabled, placeholder, type, step, list, required, className }: { id: string; label: ReactNode; value: string; onChange: (v: string) => void; disabled?: boolean; placeholder?: string; type?: string; step?: string; list?: string; required?: boolean; className?: string }) =>
  <Field><FieldLabel htmlFor={id}>{label}</FieldLabel><Input id={id} type={type} step={step} list={list} value={value} required={required} disabled={disabled} placeholder={placeholder} className={className} onChange={(e) => onChange(e.target.value)} /></Field>;
export const SwitchField = ({ id, label, checked, disabled, onChange }: { id: string; label: string; checked: boolean; disabled?: boolean; onChange: (v: boolean) => void }) =>
  <Field orientation="horizontal"><FieldLabel htmlFor={id}>{label}</FieldLabel><Switch id={id} checked={checked} disabled={disabled} onCheckedChange={onChange} /></Field>;
const EmptyState = ({ icon, label, compact }: { icon: ReactNode; label: string; compact?: boolean }) =>
  <div className={cn("flex flex-col items-center justify-center gap-2 px-6 text-center", compact ? "py-10" : "py-12")}>{icon}<div className={compact ? "text-small text-ink-4" : "text-body text-ink-3"}>{label}</div></div>;
export function ScopeTarget({ scopeKind, scopeId, targetName, fallback, textClass = "text-ink-2" }: { scopeKind: AlertScopeKind; scopeId?: string; targetName?: string; fallback: string; textClass?: string }) {
  const { t } = useI18n();
  return <div className="flex items-center gap-1.5"><Tag>{t(`alerting.scope.${scopeKind}`)}</Tag>{scopeKind !== "system" && scopeId ? <EntityLink kind={scopeKind as EntityKind} id={scopeId} name={targetName || scopeId.slice(0, 8)} className={cn("truncate text-small", textClass)} /> : <span className={cn("truncate text-small", textClass)}>{targetName || fallback}</span>}</div>;
}
export function BatchSubscribeBar({ count, onBatchSubscribe }: { count: number; onBatchSubscribe: (a: "subscribe" | "unsubscribe") => void }) {
  const { t } = useI18n();
  return !count ? null : (
    <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-brand/40 bg-brand/5 px-2.5 py-1">
      <span className="font-mono text-tiny font-medium text-ink">{count}</span>
      <LabeledIconBtn icon={BellRing} variant="primary" label={t("alerting.subs.batchSubscribe")} onClick={() => onBatchSubscribe("subscribe")} />
      <Button size="sm" variant="ghost" onClick={() => onBatchSubscribe("unsubscribe")}>{t("alerting.subs.batchUnsubscribe")}</Button>
    </div>
  );
}

/** Shared slide-over sheet shell for alert rule editing and event detail drawers. */
export function AlertSheet({ width, parent, title, onClose, failure, onRetry, onSubmit, footer, children }: {
  width: string; parent: string; title: string; onClose: () => void; failure?: ApiFailure | null;
  onRetry?: () => void; onSubmit?: (e: FormEvent) => void; footer?: ReactNode; children: ReactNode;
}) {
  const body = <div className={cn("flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 desk:px-5 desk:py-5", !footer && "pb-[calc(1.25rem+var(--safe-bottom))]")}>{failure ? <ErrorNotice failure={failure} onRetry={onRetry} /> : null}{children}</div>;
  return (
    <Sheet open onOpenChange={(o) => { if (!o) onClose(); }}>
      <SheetContent className={width} aria-describedby={undefined}>
        <EditorSheetHeader parent={parent} title={title} />
        {onSubmit ? <form className="flex min-h-0 flex-1 flex-col" onSubmit={onSubmit}>{body}{footer ? <SheetFooter className="flex-row flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">{footer}</SheetFooter> : null}</form> : body}
      </SheetContent>
    </Sheet>
  );
}

/** Shared modal shell for alert channel and silence dialogs. */
export function AlertModal({ open, onClose, parent, title, formId, saving, disabled, submitLabel, failure, spinner, onSubmit, children }: {
  open: boolean; onClose: () => void; parent: string; title: string; formId?: string; saving: boolean; disabled?: boolean;
  submitLabel: string; failure?: ApiFailure | null; spinner?: boolean; onSubmit: (e?: FormEvent) => void; children: ReactNode;
}) {
  const { t } = useI18n();
  const content = <>{failure ? <ErrorNotice failure={failure} /> : null}{children}</>;
  return (
    <Modal open={open} onClose={() => { if (!saving) onClose(); }} parent={parent} title={title} footer={<><Button type="button" disabled={saving} onClick={onClose}>{t("common.cancel")}</Button><Button type={formId ? "submit" : "button"} form={formId} variant="primary" disabled={saving || disabled} onClick={formId ? undefined : () => onSubmit()}>{spinner && saving ? <MosaicSpinner size={12} /> : null}{submitLabel}</Button></>}>
      {formId ? <form id={formId} onSubmit={onSubmit} className="flex flex-col gap-4">{content}</form> : content}
    </Modal>
  );
}

/** Bundles alerting session, i18n, toast, and async form submission with error tracking. */
export function useAlertSubmit() {
  const { t, locale } = useI18n();
  const { config, can } = useSession();
  const { toast } = useToast();
  const action = useAsyncAction();
  const ws = config.workspaceId ?? "";
  const submit = useCallback(async <T,>(fn: (ws: string) => Promise<T>, toastKey: string, after?: (res: T) => void, fallback?: ApiFailure) => {
    if (!ws || action.busy) return undefined;
    const res = await action.run(() => fn(ws), fallback);
    if (res !== undefined) { toast({ message: t(toastKey) }); after?.(res); }
    return res;
  }, [ws, action.busy, action.run, toast, t]);
  return { ...action, t, locale, config, can, ws, toast, submit };
}

/** Shared workbench state and mutation handlers for workspace and embedded alert views. */
export function useAlertWorkbench<D extends { rules: AlertRule[] }>({ config, ws, initialEventId, setData, setFailure, reload, onEventChanged }: {
  config: ClientConfig; ws: string; initialEventId?: string; setData: Dispatch<SetStateAction<D>>;
  setFailure: (err: ApiFailure | null) => void; reload: () => void; onEventChanged?: () => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [detailEventId, setDetailEventId] = useState<string | null>(initialEventId ?? null);
  const [ruleModal, setRuleModal] = useState<AlertRule | "new" | null>(null);
  const [deletingRule, setDeletingRule] = useState<AlertRule | null>(null);
  const [silenceModal, setSilenceModal] = useState<AlertEvent | "new" | null>(null);
  const [selectedRuleIds, setSelectedRuleIds] = useState<Set<string>>(new Set());

  const mutate = useCallback(async <T,>(fn: () => Promise<T>, message: string, after?: (res: T) => void) => {
    try { const res = await fn(); after?.(res); toast({ message }); } catch (err) { if (err instanceof ApiFailure) setFailure(err); }
  }, [setFailure, toast]);
  const runEvent = useCallback((ev: AlertEvent, action: "ack" | "resolve") => { void mutate(() => transitionAlertEvent(config, ws, ev.id, action), t(`alerting.action.${action}Done`), () => { onEventChanged?.(); reload(); }); }, [config, ws, t, onEventChanged, reload, mutate]);
  const handleToggleRule = useCallback((rule: AlertRule, next: boolean) => { void mutate(() => toggleAlertRule(config, ws, rule.id, next), t("alerting.rules.saved"), (u) => setData((d) => ({ ...d, rules: d.rules.map((r) => (r.id === u.id ? { ...u, target_name: r.target_name, subscribed: r.subscribed } : r)) }))); }, [config, ws, setData, t, mutate]);
  const handleDeleteRule = useCallback(() => { if (deletingRule) void mutate(() => deleteAlertRule(config, ws, deletingRule.id), t("alerting.rules.deleted"), () => { setData((d) => ({ ...d, rules: d.rules.filter((r) => r.id !== deletingRule.id) })); setDeletingRule(null); }); }, [config, ws, deletingRule, setData, t, mutate]);
  const handleBatchSubscribe = useCallback((action: "subscribe" | "unsubscribe") => {
    const ids = Array.from(selectedRuleIds);
    if (ids.length) void mutate(() => batchAlertSubscriptions(config, ws, action, ids.map((rule_id) => ({ target_type: "rule", rule_id }))), action === "subscribe" ? t("alerting.subs.batchSubscribed", { count: ids.length }) : t("alerting.subs.removed"), () => { setSelectedRuleIds(new Set()); reload(); });
  }, [config, ws, selectedRuleIds, t, reload, mutate]);
  const handleExpireSilence = useCallback((id: string) => { void mutate(() => expireAlertSilence(config, ws, id), t("alerting.silences.expired"), reload); }, [config, ws, t, reload, mutate]);
  const toggleSelectRule = useCallback((id: string, checked: boolean) => { setSelectedRuleIds((p) => { const n = new Set(p); if (checked) n.add(id); else n.delete(id); return n; }); }, []);

  return { detailEventId, setDetailEventId, ruleModal, setRuleModal, deletingRule, setDeletingRule, silenceModal, setSilenceModal, selectedRuleIds, setSelectedRuleIds, toggleSelectRule, mutate, runEvent, handleToggleRule, handleDeleteRule, handleBatchSubscribe, handleExpireSilence };
}
export type AlertWorkbench = ReturnType<typeof useAlertWorkbench>;

function AlertDataTable({ empty, emptyIcon, emptyLabel, compactEmpty, headers, firstColNarrow, children }: {
  empty: boolean; emptyIcon: ReactNode; emptyLabel: string; compactEmpty?: boolean; headers: (ReactNode | false | null)[]; firstColNarrow?: boolean; children: ReactNode;
}) {
  if (empty) return <EmptyState icon={emptyIcon} label={emptyLabel} compact={compactEmpty} />;
  const cols = headers.filter((h): h is ReactNode => Boolean(h));
  return <div className="overflow-x-auto"><Table><TableHeader><TableRow>{cols.map((h, i) => <TableHead key={i} className={i === 0 && firstColNarrow ? "w-10" : i === cols.length - 1 ? "text-right" : undefined}>{h}</TableHead>)}</TableRow></TableHeader><TableBody>{children}</TableBody></Table></div>;
}

/** Alert events table shared by workspace and embedded object alerting views. */
export const AlertEventsTable = memo(function AlertEventsTable({ events, wb, showTarget = true, compactEmpty = false, canEdit, canRespond }: {
  events: AlertEvent[]; wb: AlertWorkbench; showTarget?: boolean; compactEmpty?: boolean; canEdit: boolean; canRespond: boolean;
}) {
  const { t } = useI18n();
  return (
    <AlertDataTable empty={!events.length} emptyIcon={<CheckCircle2 className="size-5 text-ok" aria-hidden="true" />} emptyLabel={t("alerting.events.empty")} compactEmpty={compactEmpty}
      headers={[t("alerting.col.alert"), showTarget && t("alerting.col.target"), t("alerting.col.value"), t("alerting.col.state"), t("alerting.col.started"), t("alerting.col.actions")]}>
      {events.map((ev) => <AlertEventRow key={ev.id} ev={ev} showTarget={showTarget} canEdit={canEdit} canRespond={canRespond} onSelect={wb.setDetailEventId} onAction={wb.runEvent} onSilence={wb.setSilenceModal} />)}
    </AlertDataTable>
  );
});

const AlertEventRow = memo(function AlertEventRow({ ev, showTarget, canEdit, canRespond, onSelect, onAction, onSilence }: {
  ev: AlertEvent; showTarget: boolean; canEdit: boolean; canRespond: boolean; onSelect: (id: string) => void; onAction: (ev: AlertEvent, a: "ack" | "resolve") => void; onSilence: (ev: AlertEvent) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const unit = guessUnit(ev.metric_name), active = ev.state === "firing" || ev.state === "acknowledged";
  const btns: [boolean, IconComp, string, () => void][] = [
    [canRespond && ev.state === "firing", Check, "ack", () => onAction(ev, "ack")],
    [active && canEdit, BellOff, "silence", () => onSilence(ev)],
    [active && canRespond, CheckCircle2, "resolve", () => onAction(ev, "resolve")],
  ];
  return (
    <TableRow className="cursor-pointer transition-colors hover:bg-surface-2/60" onClick={() => onSelect(ev.id)}>
      <TableCell><div className="flex min-w-0 items-center gap-2"><Pill tone={SEV_TONE[ev.severity]} size="sm">{t(`alerting.severity.${ev.severity}`)}</Pill><span className="truncate font-medium text-ink">{ev.rule_name}</span>{ev.silenced ? <Tag><BellOff className="mr-1 size-3" aria-hidden="true" />{t("alerting.state.silenced")}</Tag> : null}</div></TableCell>
      {showTarget ? <TableCell><ScopeTarget scopeKind={ev.scope_kind} scopeId={ev.scope_id} targetName={ev.target_name} fallback="PodGents" /></TableCell> : null}
      <TableCell className="font-mono text-small">{formatMetricValue(ev.trigger_value, unit)} {ev.operator} {formatMetricValue(ev.threshold, unit)}</TableCell>
      <TableCell><Pill tone={STATE_TONE[ev.state]} size="sm">{t(`alerting.state.${ev.state}`)}</Pill></TableCell>
      <TableCell className="text-tiny text-ink-4">{format.relative(ev.started_at)}</TableCell>
      <TableCell className="text-right" onClick={(e) => e.stopPropagation()}><div className="inline-flex items-center justify-end gap-1">{btns.filter(([s]) => s).map(([, icon, k, fn]) => <RowAction key={k} icon={icon} label={t(`alerting.action.${k}`)} onClick={fn} />)}</div></TableCell>
    </TableRow>
  );
});

/** Alert rules table with selection checkboxes and per-rule controls. */
export const AlertRulesTable = memo(function AlertRulesTable({ rules, wb, showTarget = true, compactEmpty = false, directSubRuleIds, canEdit, onToggleRuleSubscribe }: {
  rules: AlertRule[]; wb: AlertWorkbench; showTarget?: boolean; compactEmpty?: boolean; directSubRuleIds?: Set<string>; canEdit: boolean; onToggleRuleSubscribe?: (r: AlertRule) => void;
}) {
  const { t } = useI18n();
  const allSelected = rules.length > 0 && rules.every((r) => wb.selectedRuleIds.has(r.id));
  const toggleAll = useCallback((c: boolean) => wb.setSelectedRuleIds(c ? new Set(rules.map((r) => r.id)) : new Set()), [rules, wb.setSelectedRuleIds]);
  return (
    <AlertDataTable empty={!rules.length} emptyIcon={<SlidersHorizontal className="size-5 text-ink-4" aria-hidden="true" />} emptyLabel={t("alerting.rules.empty")} compactEmpty={compactEmpty} firstColNarrow
      headers={[<Checkbox checked={allSelected} aria-label={t("alerting.subs.selectAll")} onCheckedChange={(v) => toggleAll(Boolean(v))} />, t("alerting.rule.name"), showTarget && t("alerting.col.target"), t("alerting.col.condition"), t("alerting.rule.severity"), t("alerting.col.actions")]}>
      {rules.map((rule) => <AlertRuleRow key={rule.id} rule={rule} selected={wb.selectedRuleIds.has(rule.id)} showTarget={showTarget} directSub={Boolean(directSubRuleIds?.has(rule.id))} canEdit={canEdit} onToggleSelect={wb.toggleSelectRule} onToggleRuleSubscribe={onToggleRuleSubscribe} onToggleRule={wb.handleToggleRule} onEdit={wb.setRuleModal} onDelete={wb.setDeletingRule} />)}
    </AlertDataTable>
  );
});

const AlertRuleRow = memo(function AlertRuleRow({ rule, selected, showTarget, directSub, canEdit, onToggleSelect, onToggleRuleSubscribe, onToggleRule, onEdit, onDelete }: {
  rule: AlertRule; selected: boolean; showTarget: boolean; directSub: boolean; canEdit: boolean; onToggleSelect: (id: string, c: boolean) => void; onToggleRuleSubscribe?: (r: AlertRule) => void; onToggleRule: (r: AlertRule, e: boolean) => void; onEdit: (r: AlertRule) => void; onDelete: (r: AlertRule) => void;
}) {
  const { t } = useI18n();
  return (
    <TableRow className="transition-colors hover:bg-surface-2/60">
      <TableCell><Checkbox checked={selected} aria-label={rule.name} onCheckedChange={(v) => onToggleSelect(rule.id, Boolean(v))} /></TableCell>
      <TableCell><div className="flex min-w-0 items-center gap-2"><StatusDot tone={rule.enabled ? (rule.active_alert_count > 0 ? "err" : "ok") : "off"} /><span className="truncate font-medium text-ink">{rule.name}</span>{rule.is_builtin ? <Tag>{t("alerting.rule.builtin")}</Tag> : null}{showTarget && rule.subscribed ? <BellRing className="size-3.5 flex-none text-brand" aria-label={t("alerting.subs.subscribed")} /> : null}{!showTarget && rule.active_alert_count > 0 ? <Pill tone="err" size="sm">{rule.active_alert_count}</Pill> : null}</div></TableCell>
      {showTarget ? <TableCell><ScopeTarget scopeKind={rule.scope_kind} scopeId={rule.scope_id} targetName={rule.target_name} fallback={rule.scope_kind === "system" ? "PodGents" : t("alerting.rule.allTargets")} /></TableCell> : null}
      <TableCell><span className={cn("block truncate font-mono text-tiny text-ink-2", showTarget ? "max-w-[280px]" : "max-w-[440px]")} title={rule.compiled_promql}>{rule.compiled_promql}</span></TableCell>
      <TableCell><Pill tone={SEV_TONE[rule.severity]} size="sm">{t(`alerting.severity.${rule.severity}`)}</Pill></TableCell>
      <TableCell className="text-right">
        <div className="inline-flex items-center justify-end gap-1.5">
          {onToggleRuleSubscribe ? <RowAction icon={directSub ? BellRing : Bell} className={cn(directSub && "text-brand")} label={t(directSub ? "alerting.subs.ruleUnsubscribe" : "alerting.subs.ruleSubscribe")} onClick={() => onToggleRuleSubscribe(rule)} /> : null}
          {canEdit ? (<><Switch checked={rule.enabled} aria-label={rule.name} onCheckedChange={(v) => onToggleRule(rule, v)} /><RowAction icon={Pencil} label={t("alerting.rules.edit")} onClick={() => onEdit(rule)} />{!rule.is_builtin ? <RowAction icon={Trash2} label={t("common.delete")} onClick={() => onDelete(rule)} /> : <span className="inline-block size-7 flex-none" aria-hidden="true" />}</>) : null}
        </div>
      </TableCell>
    </TableRow>
  );
});

/** Renders active and pending alert silences list. */
export const AlertSilencesList = memo(function AlertSilencesList({ silences, showScope = true, compactEmpty = false, canEdit, onExpire }: {
  silences: AlertSilence[]; showScope?: boolean; compactEmpty?: boolean; canEdit: boolean; onExpire: (id: string) => void;
}) {
  const { t } = useI18n();
  if (!silences.length) return <EmptyState icon={<BellOff className="size-5 text-ink-4" aria-hidden="true" />} label={t("alerting.silences.empty")} compact={compactEmpty} />;
  return <div className="flex flex-col">{silences.map((sl) => <AlertSilenceRow key={sl.id} silence={sl} showScope={showScope} canEdit={canEdit} onExpire={onExpire} />)}</div>;
});

const AlertSilenceRow = memo(function AlertSilenceRow({ silence: sl, showScope, canEdit, onExpire }: { silence: AlertSilence; showScope: boolean; canEdit: boolean; onExpire: (id: string) => void }) {
  const { t } = useI18n();
  const format = useFormat();
  return (
    <div className={cn("flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] last:border-b-0 transition-colors hover:bg-surface-2/60", showScope ? "py-3.5" : "py-3")}>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Pill tone={sl.status === "active" ? "warn" : "neutral"} size="sm">{t(`alerting.silence.status.${sl.status}`)}</Pill>
        <span className="truncate font-medium text-ink">{sl.name}</span>
        {showScope && sl.scope_kind ? <Tag>{t(`alerting.scope.${sl.scope_kind}`)}</Tag> : null}
        {showScope && sl.target_name ? (sl.scope_kind && sl.scope_kind !== "system" && sl.scope_id ? <EntityLink kind={sl.scope_kind as EntityKind} id={sl.scope_id} name={sl.target_name} variant="chip" /> : <Tag>{sl.target_name}</Tag>) : null}
        {sl.severity ? <Pill tone={SEV_TONE[sl.severity as AlertSeverity]} size="sm">{t(`alerting.severity.${sl.severity}`)}</Pill> : null}
        {sl.comment ? <span className="truncate text-small text-ink-3">{sl.comment}</span> : null}
      </div>
      <div className="flex items-center gap-3">
        <span className="font-mono text-micro text-ink-4">{format.relative(sl.ends_at)}</span>
        {canEdit && (sl.status === "active" || sl.status === "pending") ? <Button size="sm" variant="ghost" onClick={() => onExpire(sl.id)}>{t("alerting.silences.expire")}</Button> : null}
      </div>
    </div>
  );
});

const ACT_TONE = { err: "border-err-line bg-err-bg/85 text-err", ok: "border-ok-line bg-ok-bg/85 text-ok", warn: "border-warn-line bg-warn-bg/85 text-warn", info: "border-info-line bg-info-bg/85 text-info", muted: "border-line-2 bg-surface text-ink-3" } as const;
const ACT_META: Record<string, [keyof typeof ACT_TONE, IconComp]> = {
  triggered: ["err", AlertTriangle], reopened: ["err", RotateCcw], resolved: ["ok", Check], agent_resolved: ["ok", Check],
  acknowledged: ["warn", Check], silenced: ["warn", BellOff], notified: ["info", Bell], agent_dispatched: ["info", Sparkles],
  agent_acted: ["info", Zap], commented: ["muted", MessageSquare], closed: ["muted", Archive], unacknowledged: ["muted", RotateCcw],
};
const TARGET_ROUTE: Record<string, (id: string) => string> = { machine: (id) => `infra/machines/${id}`, cluster: (id) => `infra/clusters/${id}`, environment: (id) => `infra/environments/${id}`, app: (id) => `apps/${id}/alerts` };
const PAD_OPTS = toOptions([["15", "±15m"], ["30", "±30m"], ["120", "±2h"], ["360", "±6h"]]);

/** Slide-over detail drawer for inspecting an alert event, metric drilldown, and activity timeline. */
export function AlertDetailSheet({ eventId, onClose, onChanged, onSilence }: { eventId: string | null; onClose: () => void; onChanged: () => void; onSilence?: (ev: AlertEvent) => void }) {
  const { t, config, can, ws, busy: acting, failure: actFailure, submit } = useAlertSubmit();
  const format = useFormat();
  const canRespond = can("infra.alert.respond"), enabled = Boolean(eventId && ws);
  const [padMinutes, setPadMinutes] = useState("30");
  const [comment, setComment] = useState("");
  const { data: detail, setData: setDetail, loading, failure: loadFailure, retry } = useAbortableData<AlertEventDetail | null>(null, (sig) => getAlertEventDetail(config, ws, eventId!, sig), enabled, `${ws}:${eventId}`, { resetWhenDisabled: true });
  const { data: drilldown, loading: metricsLoading } = useAbortableData<AlertDrilldownMetrics | null>(null, (sig) => getAlertEventMetrics(config, ws, eventId!, Number(padMinutes) || 30, sig), enabled, `${ws}:${eventId}:${padMinutes}`, { resetWhenDisabled: true, swallowError: true });

  const runAction = (action: "ack" | "unack" | "resolve" | "close" | "comment", note?: string) => {
    if (eventId) void submit((w) => transitionAlertEvent(config, w, eventId, action, note), `alerting.action.${action}Done`, (updated) => { setDetail(updated); if (action === "comment") setComment(""); onChanged(); });
  };
  if (!eventId) return null;
  const ev = detail?.event ?? null, activities = detail?.activities ?? [], active = ev?.state === "firing" || ev?.state === "acknowledged";
  const targetRoute = ev?.scope_id ? TARGET_ROUTE[ev.scope_kind] : undefined;
  const actions: [boolean, string, IconComp, () => void, "primary" | "ghost"][] = ev ? [
    [canRespond && ev.state === "firing", "ack", Check, () => runAction("ack"), "primary"],
    [canRespond && ev.state === "acknowledged", "unack", RotateCcw, () => runAction("unack"), "ghost"],
    [Boolean(active && onSilence), "silence", BellOff, () => onSilence?.(ev), "ghost"],
    [Boolean(active && canRespond), "resolve", CheckCircle2, () => runAction("resolve"), "ghost"],
    [canRespond && ev.state === "resolved", "close", Archive, () => runAction("close"), "ghost"],
  ] : [];
  const facts: [string, ReactNode, boolean?][] = ev ? [
    [t("alerting.detail.startedAt"), format.relative(ev.started_at)], [t("alerting.detail.resolvedAt"), ev.resolved_at ? format.relative(ev.resolved_at) : "—"],
    [t("alerting.detail.notifyCount"), String(ev.notify_count), true],
    [t("alerting.rule.target"), ev.scope_id && targetRoute ? <button type="button" onClick={() => { onClose(); navigate(targetRoute(ev.scope_id!)); }} className="mt-1 inline-flex items-center gap-1 truncate text-left text-small font-medium text-brand hover:underline"><span className="truncate">{ev.target_name || ev.scope_id.slice(0, 8)}</span><ExternalLink className="size-3 flex-none" aria-hidden="true" /></button> : (ev.target_name || "PodGents")],
  ] : [];
  const openExplorer = (item: AlertEvent) => { onClose(); navigate("monitoring/explorer", Object.fromEntries(([["metric", item.metric_name], ["target_kind", item.scope_kind], ["target_id", item.scope_id], ["from", drilldown?.from], ["to", drilldown?.to]] as [string, string | undefined][]).filter((p): p is [string, string] => Boolean(p[1])))); };

  return (
    <AlertSheet width="w-full desk:w-[min(94vw,680px)]" parent={ev ? `${t(`alerting.scope.${ev.scope_kind}`)}${ev.target_name ? ` · ${ev.target_name}` : ""}` : t("alerting.title")} title={ev?.rule_name ?? t("common.loading")} onClose={onClose} failure={actFailure ?? loadFailure} onRetry={retry}>
      {loading && !ev ? <SpinnerBox /> : ev ? (
        <>
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-surface-2/60 px-4 py-3">
            <div className="flex flex-wrap items-center gap-2">
              <Pill tone={SEV_TONE[ev.severity]} size="sm">{t(`alerting.severity.${ev.severity}`)}</Pill>
              <Pill tone={STATE_TONE[ev.state]} size="sm">{t(`alerting.state.${ev.state}`)}</Pill>
              {ev.silenced ? <Pill tone="neutral" size="sm"><BellOff className="size-3" aria-hidden="true" />{t("alerting.state.silenced")}</Pill> : null}
              <span className="font-mono text-small font-semibold text-ink">{formatMetricValue(ev.trigger_value, guessUnit(ev.metric_name))} {ev.operator} {formatMetricValue(ev.threshold, guessUnit(ev.metric_name))}</span>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">{actions.filter(([show]) => show).map(([, k, icon, onClick, variant]) => <LabeledIconBtn key={k} icon={icon} label={t(`alerting.action.${k}`)} variant={variant} disabled={acting} onClick={onClick} />)}</div>
          </div>
          <AlertAgentStrip event={ev} />
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">{facts.map(([label, val, mono]) => <div key={label} className="flex flex-col justify-between rounded-lg border border-line bg-surface px-3 py-2.5"><span className="text-micro text-ink-4">{label}</span>{typeof val === "string" ? <span className={cn("mt-1 truncate text-small font-medium text-ink", mono && "font-mono")}>{val}</span> : val}</div>)}</div>
          <div className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-small font-medium text-ink"><TrendingUp className="size-4 text-ink-3" aria-hidden="true" /><span>{t("alerting.detail.drilldown")}</span></div>
              <div className="flex flex-wrap items-center gap-2"><Segmented size="sm" value={padMinutes} label={t("alerting.detail.drilldown")} options={PAD_OPTS} onValueChange={setPadMinutes} /><LabeledIconBtn icon={ExternalLink} variant="ghost" label={t("alerting.detail.openExplorer")} onClick={() => openExplorer(ev)} /></div>
            </div>
            <MetricChart title={drilldown?.primary?.metric_name || ev.metric_name || ev.rule_name} series={drilldown?.primary?.series ?? []} unit={guessUnit(drilldown?.primary?.metric_name || ev.metric_name)} loading={metricsLoading} height={drilldown?.primary ? 176 : 140} />
            {drilldown?.companions.length ? <div className={cn("grid grid-cols-1 gap-3", drilldown.companions.length > 1 && "sm:grid-cols-2")}>{drilldown.companions.slice(0, 2).map((c) => <MetricChart key={c.metric_name} title={c.metric_name} series={c.series} unit={guessUnit(c.metric_name)} loading={metricsLoading} height={136} />)}</div> : null}
          </div>
          <div className="flex flex-col gap-2 rounded-lg border border-line bg-surface px-3.5 py-3">
            <div className="font-mono text-tiny text-ink-2 break-all">{ev.trigger_expr || ev.metric_name}</div>
            {Object.keys(ev.labels).length > 0 ? <div className="flex flex-wrap gap-1 pt-1">{Object.entries(ev.labels).map(([k, v]) => <Tag key={k} className="font-mono">{k}={v}</Tag>)}</div> : null}
          </div>
          <div className="flex flex-none flex-col gap-3">
            <div className="flex items-center justify-between"><span className="text-small font-semibold text-ink">{t("alerting.detail.timeline")}</span>{activities.length > 0 ? <span className="font-mono text-micro tabular-nums text-ink-3">{activities.length}</span> : null}</div>
            {activities.length > 0 ? (
              <div className="rounded-xl border border-line bg-surface px-4 py-1.5">
                <Timeline defaultValue={0}>
                  {activities.map((act, index) => {
                    const meta = ACT_META[act.action], Icon = meta?.[1];
                    return (
                      <TimelineItem key={act.id} step={index + 1} className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5">
                        <TimelineHeader>
                          <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.5rem)] group-data-[orientation=vertical]/timeline:translate-y-5.5" />
                          <TimelineIndicator className={cn("flex size-5 items-center justify-center border [&_svg]:size-[11px] [&_svg]:stroke-[2.2] group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px]", meta ? ACT_TONE[meta[0]] : "border-line-2 bg-surface")}>{Icon ? <Icon aria-hidden="true" /> : null}</TimelineIndicator>
                          <div className="flex items-baseline justify-between gap-3">
                            <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 text-small"><TimelineTitle>{t(`alerting.activity.${act.action}`)}</TimelineTitle>{act.actor_name ? <span className="text-micro text-ink-3">{act.actor_name}</span> : null}</div>
                            <TimelineDate dateTime={act.created_at} title={format.dateTime(act.created_at)} className="mb-0 flex-none font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto">{format.relative(act.created_at)}</TimelineDate>
                          </div>
                        </TimelineHeader>
                        {act.message ? <TimelineContent className={cn("mt-1 text-small leading-relaxed text-ink-2", act.actor_kind === "agent" ? "ops-prose" : "whitespace-pre-wrap break-words")}>{act.actor_kind === "agent" ? <Markdown source={act.message} /> : act.message}</TimelineContent> : null}
                      </TimelineItem>
                    );
                  })}
                </Timeline>
              </div>
            ) : null}
            {canRespond ? <form onSubmit={(e) => { e.preventDefault(); if (comment.trim()) runAction("comment", comment.trim()); }} className="flex items-center gap-2 pt-1"><Input value={comment} disabled={acting} placeholder={t("alerting.detail.commentPlaceholder")} onChange={(e) => setComment(e.target.value)} /><Button type="submit" size="sm" variant="ghost" disabled={acting || !comment.trim()}><Send className="ic" aria-hidden="true" />{t("alerting.detail.send")}</Button></form> : null}
          </div>
        </>
      ) : null}
    </AlertSheet>
  );
}
