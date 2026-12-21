import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { BellOff, ExternalLink, Plus } from "lucide-react";

import { AlertRuleSheet } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { AlertDetailSheet, AlertEventsTable, AlertRulesTable, AlertSilencesList, BatchSubscribeBar, toggleAlertSubscription, useAlertSubmit, useAlertWorkbench, type AlertTargetsCatalog } from "@/components/alerting/alertPrimitives";
import { ObjectSubscribeButton, notifyAlertSubscriptionChanged, subscribeAlertSubscriptionChanges } from "@/components/alerting/ObjectAlertControls";
import { ErrorNotice } from "@/components/ErrorNotice";
import { DeleteConfirmModal, LabeledIconBtn, SpinnerBox, useAbortableData } from "@/components/infra/uiKit";
import { SectionCard } from "@/components/shell/ModulePage";
import { Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { listAlertEvents, listAlertPresets, listAlertRules, listAlertSilences, listAlertSubscriptions, type AlertEvent, type AlertRule, type AlertRulePreset, type AlertScopeKind, type AlertSilence, type AlertSubscription, type upsertAlertSubscription } from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { listMonitoringMetrics, type MetricDescriptor } from "@/lib/monitoring";
import { navigate } from "@/lib/router";

type ObjectAlertTab = "rules" | "events" | "silences";
interface EmbeddedData { rules: AlertRule[]; events: AlertEvent[]; activeCount: number; presets: AlertRulePreset[]; silences: AlertSilence[]; subscriptions: AlertSubscription[]; metrics: MetricDescriptor[] }
const EMPTY: EmbeddedData = { rules: [], events: [], activeCount: 0, presets: [], silences: [], subscriptions: [], metrics: [] };

/** Shared embedded alerting and subscription workbench for App, Cluster, Machine, and Environment detail views. */
export function EmbeddedAlertingSection({ scopeKind, scopeId, scopeName, showObjectSubscribe = false, className }: {
  scopeKind: Exclude<AlertScopeKind, "system">; scopeId: string; scopeName: string; showObjectSubscribe?: boolean; className?: string;
}) {
  const { t, config, can, ws, busy: subBusy, submit } = useAlertSubmit();
  const canEdit = can("infra.alert.manage"), canRespond = can("infra.alert.respond");
  const [tab, setTab] = useState<ObjectAlertTab>("rules");
  const tabInitRef = useRef(false);
  const [eventStatus, setEventStatus] = useState<"active" | "history">("active");

  const { data, setData, loading, failure, setFailure, reload, retry } = useAbortableData(EMPTY, async (signal) => {
    const [rules, events, activeEvs, presets, silences, subscriptions, metrics] = await Promise.all([
      listAlertRules(config, ws, { scope_kind: scopeKind, scope_id: scopeId }, signal),
      listAlertEvents(config, ws, { status: eventStatus, scope_kind: scopeKind, scope_id: scopeId, limit: 50 }, signal),
      eventStatus === "active" ? Promise.resolve<AlertEvent[] | null>(null) : listAlertEvents(config, ws, { status: "active", scope_kind: scopeKind, scope_id: scopeId, limit: 50 }, signal),
      listAlertPresets(config, ws, signal), listAlertSilences(config, ws, false, signal), listAlertSubscriptions(config, ws, signal),
      listMonitoringMetrics(config, ws, { target_kind: scopeKind, target_id: scopeId }, signal).catch(() => []),
    ]);
    const scopedEvents = events ?? [], activeCount = eventStatus === "active" ? scopedEvents.length : (activeEvs ?? []).length;
    if (!tabInitRef.current) { setTab(activeCount > 0 ? "events" : "rules"); tabInitRef.current = true; }
    return { rules: rules ?? [], events: scopedEvents, activeCount, presets: presets ?? [], subscriptions: subscriptions ?? [], metrics: metrics ?? [], silences: (silences ?? []).filter((sl) => (!sl.scope_kind || sl.scope_kind === scopeKind) && (!sl.scope_id || sl.scope_id === scopeId)) };
  }, Boolean(ws && scopeId), `${ws}:${scopeKind}:${scopeId}:${eventStatus}`);

  const refresh = useCallback(() => reload(), [reload]);
  const notifyChanged = useCallback(() => notifyAlertSubscriptionChanged(scopeKind, scopeId), [scopeKind, scopeId]);
  const wb = useAlertWorkbench({ config, ws, setData, setFailure, reload: refresh, onEventChanged: notifyChanged });

  useEffect(() => { tabInitRef.current = false; wb.setSelectedRuleIds(new Set()); }, [scopeKind, scopeId, wb.setSelectedRuleIds]);
  useEffect(() => subscribeAlertSubscriptionChanges((d) => { if (d.scopeKind === scopeKind && d.scopeId === scopeId) refresh(); }), [scopeKind, scopeId, refresh]);

  const { objectSub, scopeSub, ruleSubMap, directSubIds, activeSilencesCount } = useMemo(() => {
    const enabled = data.subscriptions.filter((i) => i.enabled);
    const ruleSubMap = new Map(enabled.filter((i) => i.target_type === "rule" && i.rule_id).map((i) => [i.rule_id!, i]));
    return {
      objectSub: enabled.find((i) => i.target_type === "object" && i.scope_kind === scopeKind && i.scope_id === scopeId) ?? null,
      scopeSub: enabled.find((i) => i.target_type === "scope" && i.scope_kind === scopeKind) ?? null,
      ruleSubMap, directSubIds: new Set(ruleSubMap.keys()), activeSilencesCount: data.silences.filter((s) => s.status === "active" || s.status === "pending").length,
    };
  }, [data.subscriptions, data.silences, scopeKind, scopeId]);
  const locked = useMemo(() => ({ kind: scopeKind, id: scopeId, name: scopeName }), [scopeKind, scopeId, scopeName]);
  const lockedTargets = useMemo(() => ({ machines: [], clusters: [], environments: [], apps: [], [`${scopeKind}s`]: [{ id: scopeId, name: scopeName }] }) as AlertTargetsCatalog, [scopeKind, scopeId, scopeName]);

  const toggleSub = useCallback((existing: AlertSubscription | null, payload: Parameters<typeof upsertAlertSubscription>[2], onDone?: () => void) =>
    wb.mutate(() => toggleAlertSubscription(config, ws, existing, payload), t(existing ? "alerting.subs.removed" : "alerting.subs.saved"), () => { onDone?.(); refresh(); }),
  [wb.mutate, config, ws, t, refresh]);
  const toggleObjectSubscribe = () => { void submit((w) => toggleAlertSubscription(config, w, objectSub, { target_type: "object", scope_kind: scopeKind, scope_id: scopeId }), objectSub ? "alerting.subs.removed" : "alerting.subs.saved", () => { notifyChanged(); refresh(); }); };
  const toggleRuleSubscribe = useCallback((rule: AlertRule) => { if (ws) void toggleSub(ruleSubMap.get(rule.id) ?? null, { target_type: "rule", rule_id: rule.id }); }, [ws, ruleSubMap, toggleSub]);
  const tabLabel = (text: string, count: number, alertBadge = false) => <span className="inline-flex items-center gap-1.5"><span>{text}</span>{alertBadge && count > 0 ? <span className="rounded-pill bg-err px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">{count}</span> : <span className="font-mono text-micro text-ink-3">{count}</span>}</span>;
  const silenceEvent = wb.silenceModal !== "new" ? wb.silenceModal : null;

  return (
    <div id="object-alerting-section" className={cn("flex flex-col gap-4", className)}>
      {failure ? <ErrorNotice failure={failure} onRetry={retry} /> : null}
      <SectionCard title={t("alerting.title")} count={data.activeCount > 0 ? data.activeCount : data.rules.length} bodyClassName="p-0" action={
        <div className="flex flex-wrap items-center gap-2">
          {scopeSub && !objectSub ? <Tag>{t("alerting.subs.scopeSubscribed")}</Tag> : null}
          {showObjectSubscribe ? <ObjectSubscribeButton subscribed={Boolean(objectSub)} busy={subBusy} onClick={toggleObjectSubscribe} /> : null}
          {canEdit ? <LabeledIconBtn icon={BellOff} variant="ghost" label={t("alerting.action.silence")} onClick={() => wb.setSilenceModal("new")} /> : null}
          <LabeledIconBtn icon={ExternalLink} variant="ghost" label={t("alerting.openFull")} onClick={() => navigate("monitoring/alerts", { target_kind: scopeKind, target_id: scopeId })} />
          {canEdit ? <LabeledIconBtn icon={Plus} variant="primary" label={t("alerting.rules.add")} onClick={() => wb.setRuleModal("new")} /> : null}
        </div>
      }>
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line-soft px-[18px] py-2.5">
          <Segmented size="sm" value={tab} label={t("alerting.title")} onValueChange={(v) => setTab(v as ObjectAlertTab)} options={[
            { value: "rules", label: tabLabel(t("alerting.sub.rules"), data.rules.length) },
            { value: "events", label: tabLabel(t("alerting.sub.events"), data.activeCount, true) },
            { value: "silences", label: tabLabel(t("alerting.sub.silences"), activeSilencesCount) },
          ]} />
          {tab === "rules" ? <BatchSubscribeBar count={wb.selectedRuleIds.size} onBatchSubscribe={wb.handleBatchSubscribe} /> : tab === "events" ? <Segmented size="sm" value={eventStatus} label={t("alerting.sub.events")} onValueChange={(v) => setEventStatus(v as "active" | "history")} options={[{ value: "active", label: t("alerting.filter.active") }, { value: "history", label: t("alerting.filter.history") }]} /> : null}
        </div>
        {loading ? <SpinnerBox size={18} className="py-8" /> : tab === "rules" ? <AlertRulesTable rules={data.rules} wb={wb} showTarget={false} compactEmpty directSubRuleIds={directSubIds} canEdit={canEdit} onToggleRuleSubscribe={toggleRuleSubscribe} /> : tab === "events" ? <AlertEventsTable events={data.events} wb={wb} showTarget={false} compactEmpty canEdit={canEdit} canRespond={canRespond} /> : <AlertSilencesList silences={data.silences} showScope={false} compactEmpty canEdit={canEdit} onExpire={wb.handleExpireSilence} />}
      </SectionCard>
      <AlertRuleSheet open={wb.ruleModal !== null} editing={wb.ruleModal !== "new" ? wb.ruleModal : null} presets={data.presets} observedMetrics={data.metrics} targets={lockedTargets} lockedScope={locked} onClose={() => wb.setRuleModal(null)} onSaved={refresh} />
      <AlertDetailSheet eventId={wb.detailEventId} onClose={() => wb.setDetailEventId(null)} onChanged={() => { notifyChanged(); refresh(); }} onSilence={canEdit ? wb.setSilenceModal : undefined} />
      <AlertSilenceDialog open={wb.silenceModal !== null} event={silenceEvent} lockedScope={silenceEvent ? undefined : locked} onClose={() => wb.setSilenceModal(null)} onSaved={refresh} />
      <DeleteConfirmModal open={wb.deletingRule !== null} onClose={() => wb.setDeletingRule(null)} parent={scopeName} title={t("alerting.rules.deleteConfirm", { name: wb.deletingRule?.name ?? "" })} detail={wb.deletingRule?.compiled_promql} mono onConfirm={wb.handleDeleteRule} />
    </div>
  );
}
