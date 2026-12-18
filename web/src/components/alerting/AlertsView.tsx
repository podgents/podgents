import { memo, useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { AlertTriangle, Bell, BellOff, Clock, Inbox, Pencil, Plus, Send, ShieldAlert, SlidersHorizontal, Trash2 } from "lucide-react";

import { AlertChannelDialog } from "@/components/alerting/AlertChannelDialog";
import { AlertRuleSheet } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import {
  AlertDetailSheet, AlertEventsTable, AlertRulesTable, AlertSilencesList, BatchSubscribeBar, RowAction,
  SCOPE_KINDS, SEVERITIES, ScopeTarget, getTargetChoices, i18nOptions, useAlertSubmit, useAlertWorkbench,
  type AlertEventStatusFilter, type AlertRuleSourceFilter, type AlertTargetsCatalog,
} from "@/components/alerting/alertPrimitives";
import { ErrorNotice } from "@/components/ErrorNotice";
import { DeleteConfirmModal, LabeledIconBtn, SearchInput, SimpleSelect, useAbortableData, type IconComp } from "@/components/infra/uiKit";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { SectionCard } from "@/components/shell/ModulePage";
import { Card, CardContent } from "@/components/ui/card";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { LoadingPanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import {
  deleteAlertChannel, deleteAlertSubscription, getAlertSummary, listAlertChannels, listAlertEvents, listAlertPresets,
  listAlertRules, listAlertSilences, listAlertSubscriptions, testAlertChannel, updateAlertChannel, upsertAlertSubscription,
  type AlertChannel, type AlertChannelDescriptor, type AlertEvent, type AlertRule, type AlertRulePreset,
  type AlertScopeKind, type AlertSilence, type AlertSubscription, type AlertSummary,
} from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { MetricDescriptor } from "@/lib/monitoring";
import { replaceHash } from "@/lib/router";

type AlertSubView = "events" | "rules" | "silences" | "subscriptions";
interface AlertsData { summary: AlertSummary | null; events: AlertEvent[]; rules: AlertRule[]; presets: AlertRulePreset[]; silences: AlertSilence[]; subscriptions: AlertSubscription[]; channels: AlertChannel[]; catalog: AlertChannelDescriptor[] }
const EMPTY_DATA: AlertsData = { summary: null, events: [], rules: [], presets: [], silences: [], subscriptions: [], channels: [], catalog: [] };
const KPI_TONE = { err: ["border-err-line bg-err-bg/30", "text-err"], warn: ["border-warn-line bg-warn-bg/30", "text-warn"] } as const;

const matchFilter = (sk: string, sid: string | undefined, scope: string, tid: string, fields: (string | undefined)[], q: string) =>
  (scope === "all" || sk === scope) && (!tid || sid === tid) && (!q.trim() || fields.some((s) => (s ?? "").toLowerCase().includes(q.trim().toLowerCase())));
const FilteredSection = ({ left, right, title, count, children }: { left: ReactNode; right: ReactNode; title: string; count: number; children: ReactNode }) => (
  <div className="flex flex-col gap-3">
    <div className="flex flex-wrap items-center justify-between gap-2.5"><div className="flex flex-wrap items-center gap-2">{left}</div>{right}</div>
    <SectionCard title={title} count={count} bodyClassName="p-0">{children}</SectionCard>
  </div>
);

/** Manages workspace alert events, rules, silences, subscriptions, and channels. */
export function AlertsView({ initialEventId, initialScopeKind, initialScopeId, refreshTick, canEdit, targets, observedMetrics, onSummaryChange }: {
  initialEventId?: string; initialScopeKind?: string; initialScopeId?: string; refreshTick: number;
  canEdit: boolean; targets: AlertTargetsCatalog; observedMetrics: MetricDescriptor[]; onSummaryChange?: (summary: AlertSummary) => void;
}) {
  const { t, locale, config, can, ws, toast } = useAlertSubmit();
  const canRespond = can("infra.alert.respond");
  const [subView, setSubView] = useState<AlertSubView>("events");
  const [f, setF] = useState({ eventStatus: "active" as AlertEventStatusFilter, eventSeverity: "all", eventScope: initialScopeKind || "all", eventSearch: "", ruleScope: initialScopeKind || "all", ruleSource: "all" as AlertRuleSourceFilter, ruleSearch: "", targetId: initialScopeId ?? "", subScopeKind: "app" as AlertScopeKind, subScopeId: "" });
  const patchF = (next: Partial<typeof f>) => setF((p) => ({ ...p, ...next }));
  const [channelDialog, setChannelDialog] = useState<{ open: boolean; editing: AlertChannel | null; desc: AlertChannelDescriptor | null }>({ open: false, editing: null, desc: null });
  const [deletingChannel, setDeletingChannel] = useState<AlertChannel | null>(null);
  const [testingChannelId, setTestingChannelId] = useState<string | null>(null);

  const { data, setData, loading, failure, setFailure, reload, retry } = useAbortableData(EMPTY_DATA, async (signal) => {
    const [summary, evs, rls, prs, sils, subs, chResp] = await Promise.all([
      getAlertSummary(config, ws, signal), listAlertEvents(config, ws, { status: f.eventStatus, limit: 150 }, signal),
      listAlertRules(config, ws, undefined, signal), listAlertPresets(config, ws, signal),
      listAlertSilences(config, ws, false, signal), listAlertSubscriptions(config, ws, signal), listAlertChannels(config, ws, signal),
    ]);
    onSummaryChange?.(summary);
    return { summary, events: evs ?? [], rules: rls ?? [], presets: prs ?? [], silences: sils ?? [], subscriptions: subs ?? [], channels: chResp.channels ?? [], catalog: chResp.catalog ?? [] };
  }, Boolean(ws), `${ws}:${f.eventStatus}:${refreshTick}`);

  const refresh = useCallback(() => reload(), [reload]);
  const wb = useAlertWorkbench({ config, ws, initialEventId, setData, setFailure, reload: refresh });

  useEffect(() => { if (initialEventId) wb.setDetailEventId(initialEventId); }, [initialEventId, wb.setDetailEventId]);
  useEffect(() => {
    if (initialScopeKind || initialScopeId !== undefined) setF((p) => ({ ...p, ...(initialScopeKind ? { eventScope: initialScopeKind, ruleScope: initialScopeKind } : {}), ...(initialScopeId !== undefined ? { targetId: initialScopeId } : {}) }));
  }, [initialScopeKind, initialScopeId]);

  const filteredEvents = useMemo(() => data.events.filter((e) => (f.eventSeverity === "all" || e.severity === f.eventSeverity) && matchFilter(e.scope_kind, e.scope_id, f.eventScope, f.targetId, [e.rule_name, e.target_name, e.metric_name], f.eventSearch)), [data.events, f.eventSeverity, f.eventScope, f.targetId, f.eventSearch]);
  const filteredRules = useMemo(() => data.rules.filter((r) => (f.ruleSource === "all" || (f.ruleSource === "builtin" ? r.is_builtin : !r.is_builtin)) && matchFilter(r.scope_kind, r.scope_id, f.ruleScope, f.targetId, [r.name, r.target_name, r.metric_name, r.compiled_promql], f.ruleSearch)), [data.rules, f.ruleScope, f.targetId, f.ruleSource, f.ruleSearch]);
  const catalogByType = useMemo(() => new Map(data.catalog.map((d) => [d.type, d])), [data.catalog]);
  const subTargetOpts = [{ value: "__scope__", label: t("alerting.rule.allTargets") }, ...getTargetChoices(f.subScopeKind, targets).map((o) => ({ value: o.id, label: o.name }))];

  const handleAddSub = () => {
    if (!ws) return;
    const payload = f.subScopeKind === "system" || !f.subScopeId || f.subScopeId === "__scope__" ? { target_type: "scope" as const, scope_kind: f.subScopeKind } : { target_type: "object" as const, scope_kind: f.subScopeKind, scope_id: f.subScopeId };
    void wb.mutate(() => upsertAlertSubscription(config, ws, payload), t("alerting.subs.saved"), refresh);
  };
  const handleToggleChannel = useCallback((ch: AlertChannel, enabled: boolean) => {
    void wb.mutate(() => updateAlertChannel(config, ws, ch.id, { name: ch.name, enabled, config: ch.config, secret_operation: "keep" }), t("alerting.channels.saved"), (u) => setData((d) => ({ ...d, channels: d.channels.map((c) => (c.id === u.id ? u : c)) })));
  }, [wb.mutate, config, ws, t, setData]);
  const handleTestChannel = useCallback(async (ch: AlertChannel) => {
    if (testingChannelId) return;
    setTestingChannelId(ch.id);
    try { await testAlertChannel(config, ws, ch.id); toast({ message: t("alerting.channels.testSent") }); }
    catch (err) { toast({ message: err instanceof ApiFailure ? t(err.messageKey) : t("error.unavailable"), tone: "error" }); }
    finally { setTestingChannelId(null); }
  }, [config, ws, testingChannelId, toast, t]);
  const handleDeleteChannel = () => {
    if (deletingChannel) void wb.mutate(() => deleteAlertChannel(config, ws, deletingChannel.id), t("alerting.channels.deleted"), () => { setData((d) => ({ ...d, channels: d.channels.filter((c) => c.id !== deletingChannel.id) })); setDeletingChannel(null); });
  };

  return (
    <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
      {failure ? <ErrorNotice failure={failure} onRetry={retry} /> : null}
      <AlertKpiStrip summary={data.summary} />
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented size="sm" value={subView} label={t("alerting.title")} onValueChange={(v) => setSubView(v as AlertSubView)} options={i18nOptions(t, "alerting.sub", ["events", "rules", "silences", "subscriptions"])} />
        {canEdit ? <LabeledIconBtn icon={Plus} variant="primary" label={t(subView === "silences" ? "alerting.silences.add" : "alerting.rules.add")} onClick={() => (subView === "silences" ? wb.setSilenceModal("new") : wb.setRuleModal("new"))} /> : null}
      </div>

      {loading && !data.summary ? <LoadingPanel label={t("common.loading")} className="min-h-[300px]" /> : subView === "events" ? (
        <FilteredSection title={t("alerting.sub.events")} count={filteredEvents.length}
          left={<>
            <Segmented size="sm" value={f.eventStatus} label={t("alerting.sub.events")} onValueChange={(v) => patchF({ eventStatus: v as AlertEventStatusFilter })} options={[{ value: "active", label: t("alerting.filter.active") }, { value: "history", label: t("alerting.filter.history") }, { value: "all", label: t("monitoring.target.all") }]} />
            <SimpleSelect value={f.eventSeverity} options={i18nOptions(t, "alerting.severity", SEVERITIES, t("alerting.filter.allSeverities"))} onValueChange={(eventSeverity) => patchF({ eventSeverity })} className="h-8 w-[124px]" />
            <SimpleSelect value={f.eventScope} options={i18nOptions(t, "alerting.scope", SCOPE_KINDS, t("alerting.filter.allScopes"))} onValueChange={(eventScope) => patchF({ eventScope, targetId: "" })} className="h-8 w-[124px]" />
          </>}
          right={<SearchInput value={f.eventSearch} placeholder={t("alerting.events.search")} onChange={(eventSearch) => patchF({ eventSearch })} className="w-full sm:w-60" inputClassName="h-8 pl-8" />}>
          <AlertEventsTable events={filteredEvents} wb={wb} canEdit={canEdit} canRespond={canRespond} />
        </FilteredSection>
      ) : subView === "rules" ? (
        <FilteredSection title={t("alerting.sub.rules")} count={filteredRules.length}
          left={<>
            <Segmented size="sm" value={f.ruleScope} label={t("alerting.rule.scope")} options={i18nOptions(t, "alerting.scope", SCOPE_KINDS, t("monitoring.target.all"))} onValueChange={(ruleScope) => patchF({ ruleScope, targetId: "" })} />
            <Segmented size="sm" value={f.ruleSource} label={t("alerting.rule.source")} onValueChange={(v) => patchF({ ruleSource: v as AlertRuleSourceFilter })} options={[{ value: "all", label: t("monitoring.target.all") }, { value: "builtin", label: t("alerting.rule.builtin") }, { value: "custom", label: t("alerting.rule.custom") }]} />
          </>}
          right={<div className="flex flex-wrap items-center gap-2"><BatchSubscribeBar count={wb.selectedRuleIds.size} onBatchSubscribe={wb.handleBatchSubscribe} /><SearchInput value={f.ruleSearch} placeholder={t("alerting.rules.search")} onChange={(ruleSearch) => patchF({ ruleSearch })} className="w-full sm:w-56" inputClassName="h-8 pl-8" /></div>}>
          <AlertRulesTable rules={filteredRules} wb={wb} canEdit={canEdit} />
        </FilteredSection>
      ) : subView === "silences" ? (
        <SectionCard title={t("alerting.sub.silences")} count={data.silences.length} bodyClassName="p-0"><AlertSilencesList silences={data.silences} canEdit={canEdit} onExpire={wb.handleExpireSilence} /></SectionCard>
      ) : (
        <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
          <SectionCard title={t("alerting.subs.title")} count={data.subscriptions.length} bodyClassName="flex flex-col gap-3 p-4">
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface-2/60 p-2.5">
              <SimpleSelect value={f.subScopeKind} options={i18nOptions(t, "alerting.scope", SCOPE_KINDS)} onValueChange={(v) => patchF({ subScopeKind: v as AlertScopeKind, subScopeId: "" })} className="h-8 w-[112px]" />
              {f.subScopeKind !== "system" ? <SimpleSelect value={f.subScopeId || "__scope__"} options={subTargetOpts} onValueChange={(subScopeId) => patchF({ subScopeId })} className="h-8 min-w-[148px] flex-1" /> : <span className="flex-1 px-2 text-small text-ink-3">PodGents</span>}
              <LabeledIconBtn icon={Bell} variant="primary" label={t("alerting.subs.subscribe")} onClick={handleAddSub} />
            </div>
            {!data.subscriptions.length ? <div className="py-8 text-center text-small text-ink-4">{t("alerting.subs.empty")}</div> : (
              <div className="flex flex-col divide-y divide-line-soft rounded-lg border border-line">
                {data.subscriptions.map((sub) => (
                  <div key={sub.id} className="flex items-center justify-between gap-2 px-3 py-2.5">
                    <div className="flex min-w-0 items-center gap-2">
                      <Tag>{t(`alerting.subType.${sub.target_type}`)}</Tag>
                      {sub.scope_kind && sub.target_type !== "rule"
                        ? <ScopeTarget scopeKind={sub.scope_kind} scopeId={sub.target_type === "object" ? sub.scope_id : undefined} targetName={sub.target_name} fallback={sub.target_type === "object" ? (sub.scope_id?.slice(0, 8) ?? "") : t("alerting.rule.allTargets")} textClass="font-medium text-ink" />
                        : <span className="truncate text-small font-medium text-ink">{sub.rule_name || sub.rule_id?.slice(0, 8) || t("alerting.rule.allTargets")}</span>}
                    </div>
                    <RowAction icon={Trash2} label={t("common.delete")} onClick={() => void wb.mutate(() => deleteAlertSubscription(config, ws, sub.id), t("alerting.subs.removed"), () => setData((d) => ({ ...d, subscriptions: d.subscriptions.filter((s) => s.id !== sub.id) })))} />
                  </div>
                ))}
              </div>
            )}
          </SectionCard>
          <SectionCard title={t("alerting.channels.title")} count={data.channels.filter((c) => c.enabled).length} bodyClassName="flex flex-col gap-3 p-4">
            <div className="flex flex-col gap-2">{data.channels.map((ch) => <AlertChannelRow key={ch.id} ch={ch} desc={catalogByType.get(ch.channel_type) ?? null} canEdit={canEdit} testing={testingChannelId === ch.id} onTest={handleTestChannel} onEdit={(c, d) => setChannelDialog({ open: true, editing: c, desc: d })} onDelete={setDeletingChannel} onToggle={handleToggleChannel} />)}</div>
            <div className="grid grid-cols-1 gap-2 pt-1 sm:grid-cols-2 desk:grid-cols-3">
              {data.catalog.filter((d) => !d.built_in).map((desc) => desc.available ? (
                <button key={desc.type} type="button" disabled={!canEdit} onClick={() => setChannelDialog({ open: true, editing: null, desc })} className="flex items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2.5 text-left transition-colors hover:border-line-2 hover:bg-surface-2/60 disabled:cursor-not-allowed disabled:opacity-60">
                  <span className="flex min-w-0 items-center gap-2"><ProviderMark provider={desc.type} size="sm" /><span className="truncate text-small font-medium text-ink">{desc.name[locale] ?? desc.name.en}</span></span>
                  <span className="inline-flex flex-none items-center gap-0.5 text-tiny font-medium text-ink-2"><Plus className="size-3.5" aria-hidden="true" />{t("alerting.channels.add")}</span>
                </button>
              ) : <div key={desc.type} className="flex items-center justify-between gap-2 rounded-lg border border-dashed border-line bg-surface-2/40 px-3 py-2.5"><span className="truncate text-small font-medium text-ink-2">{desc.name[locale] ?? desc.name.en}</span><Tag>{t("alerting.channels.comingSoon")}</Tag></div>)}
            </div>
          </SectionCard>
        </div>
      )}

      <AlertRuleSheet open={wb.ruleModal !== null} editing={wb.ruleModal !== "new" ? wb.ruleModal : null} presets={data.presets} observedMetrics={observedMetrics} targets={targets} onClose={() => wb.setRuleModal(null)} onSaved={refresh} />
      <AlertDetailSheet eventId={wb.detailEventId} onClose={() => { wb.setDetailEventId(null); if (initialEventId) replaceHash("monitoring/alerts"); }} onChanged={refresh} onSilence={canEdit ? wb.setSilenceModal : undefined} />
      <AlertSilenceDialog open={wb.silenceModal !== null} event={wb.silenceModal !== "new" ? wb.silenceModal : null} onClose={() => wb.setSilenceModal(null)} onSaved={refresh} />
      <AlertChannelDialog open={channelDialog.open} editing={channelDialog.editing} channelDescriptor={channelDialog.desc} onClose={() => setChannelDialog({ open: false, editing: null, desc: null })} onSaved={refresh} />
      <DeleteConfirmModal open={wb.deletingRule !== null} onClose={() => wb.setDeletingRule(null)} parent={t("alerting.title")} title={t("alerting.rules.deleteConfirm", { name: wb.deletingRule?.name ?? "" })} detail={wb.deletingRule?.compiled_promql} mono onConfirm={wb.handleDeleteRule} />
      <DeleteConfirmModal open={deletingChannel !== null} onClose={() => setDeletingChannel(null)} parent={t("alerting.channels.title")} title={t("alerting.channels.deleteConfirm", { name: deletingChannel?.name ?? "" })} detail={deletingChannel?.name} onConfirm={handleDeleteChannel} />
    </div>
  );
}

const AlertKpiStrip = memo(function AlertKpiStrip({ summary }: { summary: AlertSummary | null }) {
  const { t } = useI18n();
  const crit = summary?.firing_critical ?? 0, warn = summary?.firing_warning ?? 0;
  const cards: [string, number, IconComp, ("err" | "warn")?][] = [
    ["critical", crit, ShieldAlert, crit > 0 ? "err" : undefined], ["warning", warn, AlertTriangle, warn > 0 ? "warn" : undefined],
    ["acknowledged", summary?.acknowledged ?? 0, Clock], ["silences", summary?.active_silences ?? 0, BellOff], ["rules", summary?.enabled_rules ?? 0, SlidersHorizontal],
  ];
  return (
    <div className="grid grid-cols-2 gap-3 desk:grid-cols-5">
      {cards.map(([key, value, Icon, tone]) => (
        <Card key={key} className={cn("transition-colors hover:border-line-2", tone && KPI_TONE[tone][0])}>
          <CardContent className="flex items-center justify-between gap-3 px-4 py-3.5">
            <div className="min-w-0"><div className="truncate text-micro text-ink-4">{t(`alerting.kpi.${key}`)}</div><div className={cn("mt-0.5 font-mono text-heading-sm font-semibold tabular-nums", tone ? KPI_TONE[tone][1] : "text-ink")}>{value}</div></div>
            <span className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2"><Icon className={cn("size-4", tone ? KPI_TONE[tone][1] : "text-ink-3")} /></span>
          </CardContent>
        </Card>
      ))}
    </div>
  );
});

const AlertChannelRow = memo(function AlertChannelRow({ ch, desc, canEdit, testing, onTest, onEdit, onDelete, onToggle }: {
  ch: AlertChannel; desc: AlertChannelDescriptor | null; canEdit: boolean; testing: boolean;
  onTest: (ch: AlertChannel) => void; onEdit: (ch: AlertChannel, d: AlertChannelDescriptor | null) => void; onDelete: (ch: AlertChannel) => void; onToggle: (ch: AlertChannel, enabled: boolean) => void;
}) {
  const { t, locale } = useI18n();
  const isExt = ch.channel_type !== "in_app";
  const tag = ch.channel_type === "feishu" ? t(ch.config?.mode === "app" ? "alerting.channels.mode.app" : "alerting.channels.mode.webhook") : (desc?.name[locale] ?? desc?.name.en ?? ch.channel_type);
  const actions: [IconComp, string, () => void, boolean?][] = [[Send, t("alerting.channels.test"), () => onTest(ch), testing], [Pencil, t("alerting.channels.edit"), () => onEdit(ch, desc)], [Trash2, t("common.delete"), () => onDelete(ch)]];
  return (
    <div className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface px-3.5 py-3">
      <div className="flex min-w-0 items-center gap-2.5">
        {isExt ? <ProviderMark provider={ch.channel_type} size="md" /> : <span className="grid size-8 flex-none place-items-center rounded-lg bg-brand/10 text-brand"><Inbox className="size-4" aria-hidden="true" /></span>}
        <div className="flex min-w-0 flex-wrap items-center gap-2"><span className="truncate font-medium text-ink">{ch.name}</span>{ch.is_default ? <Pill tone="ok" size="sm">{t("alerting.channels.default")}</Pill> : null}{isExt ? <Tag>{tag}</Tag> : null}</div>
      </div>
      <div className="flex flex-none items-center gap-1">
        {canEdit && isExt ? actions.map(([icon, label, onClick, disabled]) => <RowAction key={label} icon={icon} iconClass="ic h-3.5 w-3.5" disabled={disabled} label={label} onClick={onClick} />) : null}
        {canEdit ? <Switch checked={ch.enabled} aria-label={ch.name} onCheckedChange={(v) => onToggle(ch, v)} className="ml-1" /> : <StatusDot tone={ch.enabled ? "ok" : "off"} />}
      </div>
    </div>
  );
});
