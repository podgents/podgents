import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Bell,
  BellOff,
  BellRing,
  Check,
  CheckCircle2,
  ExternalLink,
  Pencil,
  Plus,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";

import { AlertDetailSheet } from "@/components/alerting/AlertDetailSheet";
import { AlertRuleSheet } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { notifyAlertSubscriptionChanged, subscribeAlertSubscriptionChanges } from "@/components/alerting/ObjectAlertControls";
import { ErrorNotice } from "@/components/ErrorNotice";
import { formatMetricValue } from "@/components/monitoring/MetricChart";
import { SectionCard } from "@/components/shell/ModulePage";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import {
  batchAlertSubscriptions,
  deleteAlertRule,
  deleteAlertSubscription,
  expireAlertSilence,
  listAlertEvents,
  listAlertPresets,
  listAlertRules,
  listAlertSilences,
  listAlertSubscriptions,
  toggleAlertRule,
  transitionAlertEvent,
  upsertAlertSubscription,
  type AlertEvent,
  type AlertRule,
  type AlertRulePreset,
  type AlertScopeKind,
  type AlertSeverity,
  type AlertSilence,
  type AlertSubscription,
} from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { listMonitoringMetrics, type MetricDescriptor } from "@/lib/monitoring";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

type ObjectAlertTab = "rules" | "events" | "silences";

/**
 * Shared embedded alerting and subscription workbench for App, Cluster, Machine, and Environment detail views.
 */
export function EmbeddedAlertingSection({
  scopeKind,
  scopeId,
  scopeName,
  showObjectSubscribe = false,
  className,
}: {
  scopeKind: Exclude<AlertScopeKind, "system">;
  scopeId: string;
  scopeName: string;
  showObjectSubscribe?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config, can } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const canEdit = can("infra.alert.manage");
  const canRespond = can("infra.alert.respond");

  const [tab, setTab] = useState<ObjectAlertTab>("rules");
  const tabInitializedRef = useRef(false);
  const [eventStatus, setEventStatus] = useState<"active" | "history">("active");

  const [rules, setRules] = useState<AlertRule[]>([]);
  const [events, setEvents] = useState<AlertEvent[]>([]);
  const [activeEventCount, setActiveEventCount] = useState(0);
  const [presets, setPresets] = useState<AlertRulePreset[]>([]);
  const [silences, setSilences] = useState<AlertSilence[]>([]);
  const [subscriptions, setSubscriptions] = useState<AlertSubscription[]>([]);
  const [observedMetrics, setObservedMetrics] = useState<MetricDescriptor[]>([]);

  const [loading, setLoading] = useState(true);
  const [subBusy, setSubBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [selectedRuleIds, setSelectedRuleIds] = useState<Set<string>>(new Set());

  const [detailEventId, setDetailEventId] = useState<string | null>(null);
  const [ruleSheetOpen, setRuleSheetOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AlertRule | null>(null);
  const [deletingRule, setDeletingRule] = useState<AlertRule | null>(null);
  const [silenceOpen, setSilenceOpen] = useState(false);
  const [silencingEvent, setSilencingEvent] = useState<AlertEvent | null>(null);

  const load = useCallback(
    async (silent = false, signal?: AbortSignal) => {
      if (!ws || !scopeId) return;
      if (!silent) setLoading(true);
      setFailure(null);
      try {
        const [ruleList, evList, activeEvs, presetList, silenceList, subList, metricList] = await Promise.all([
          listAlertRules(config, ws, { scope_kind: scopeKind, scope_id: scopeId }, signal),
          listAlertEvents(config, ws, { status: eventStatus, scope_kind: scopeKind, scope_id: scopeId, limit: 50 }, signal),
          eventStatus === "active"
            ? Promise.resolve<AlertEvent[] | null>(null)
            : listAlertEvents(config, ws, { status: "active", scope_kind: scopeKind, scope_id: scopeId, limit: 50 }, signal),
          listAlertPresets(config, ws, signal),
          listAlertSilences(config, ws, false, signal),
          listAlertSubscriptions(config, ws, signal),
          listMonitoringMetrics(config, ws, { target_kind: scopeKind, target_id: scopeId }, signal).catch(() => []),
        ]);
        if (signal?.aborted) return;

        const scopedEvents = evList ?? [];
        const activeCount = eventStatus === "active" ? scopedEvents.length : (activeEvs ?? []).length;

        setRules(ruleList ?? []);
        setEvents(scopedEvents);
        setActiveEventCount(activeCount);
        setPresets(presetList ?? []);
        setSilences(
          (silenceList ?? []).filter(
            (sl) =>
              (!sl.scope_kind || sl.scope_kind === scopeKind) &&
              (!sl.scope_id || sl.scope_id === scopeId),
          ),
        );
        setSubscriptions(subList ?? []);
        setObservedMetrics(metricList ?? []);

        if (!tabInitializedRef.current) {
          setTab(activeCount > 0 ? "events" : "rules");
          tabInitializedRef.current = true;
        }
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, scopeKind, scopeId, eventStatus],
  );

  useEffect(() => {
    tabInitializedRef.current = false;
    setSelectedRuleIds(new Set());
  }, [scopeKind, scopeId]);

  useEffect(() => {
    const controller = new AbortController();
    void load(false, controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    return subscribeAlertSubscriptionChanges((detail) => {
      if (detail.scopeKind === scopeKind && detail.scopeId === scopeId) {
        void load(true);
      }
    });
  }, [scopeKind, scopeId, load]);

  const objectSub = useMemo(
    () =>
      subscriptions.find(
        (item) =>
          item.target_type === "object" &&
          item.scope_kind === scopeKind &&
          item.scope_id === scopeId &&
          item.enabled,
      ) ?? null,
    [subscriptions, scopeKind, scopeId],
  );

  const scopeSub = useMemo(
    () =>
      subscriptions.find(
        (item) => item.target_type === "scope" && item.scope_kind === scopeKind && item.enabled,
      ) ?? null,
    [subscriptions, scopeKind],
  );

  const ruleSubByRuleId = useMemo(() => {
    const map = new Map<string, AlertSubscription>();
    for (const item of subscriptions) {
      if (item.target_type === "rule" && item.rule_id && item.enabled) {
        map.set(item.rule_id, item);
      }
    }
    return map;
  }, [subscriptions]);

  const activeSilencesCount = useMemo(
    () => silences.filter((sl) => sl.status === "active" || sl.status === "pending").length,
    [silences],
  );

  const lockedTargets = useMemo(() => {
    const option = [{ id: scopeId, name: scopeName }];
    return {
      machines: scopeKind === "machine" ? option : [],
      clusters: scopeKind === "cluster" ? option : [],
      environments: scopeKind === "environment" ? option : [],
      apps: scopeKind === "app" ? option : [],
    };
  }, [scopeKind, scopeId, scopeName]);

  const toggleObjectSubscribe = async () => {
    if (!ws || subBusy) return;
    setSubBusy(true);
    try {
      if (objectSub) {
        await deleteAlertSubscription(config, ws, objectSub.id);
        toast({ message: t("alerting.subs.removed") });
      } else {
        await upsertAlertSubscription(config, ws, {
          target_type: "object",
          scope_kind: scopeKind,
          scope_id: scopeId,
        });
        toast({ message: t("alerting.subs.saved") });
      }
      notifyAlertSubscriptionChanged(scopeKind, scopeId);
      void load(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSubBusy(false);
    }
  };

  const toggleRuleSubscribe = async (rule: AlertRule) => {
    if (!ws) return;
    const directSub = ruleSubByRuleId.get(rule.id);
    try {
      if (directSub) {
        await deleteAlertSubscription(config, ws, directSub.id);
        toast({ message: t("alerting.subs.removed") });
      } else {
        await upsertAlertSubscription(config, ws, { target_type: "rule", rule_id: rule.id });
        toast({ message: t("alerting.subs.saved") });
      }
      void load(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleBatchSubscribe = async (action: "subscribe" | "unsubscribe") => {
    const ids = Array.from(selectedRuleIds);
    if (ids.length === 0) return;
    try {
      await batchAlertSubscriptions(
        config,
        ws,
        action,
        ids.map((rule_id) => ({ target_type: "rule", rule_id })),
      );
      setSelectedRuleIds(new Set());
      toast({
        message:
          action === "subscribe"
            ? t("alerting.subs.batchSubscribed", { count: ids.length })
            : t("alerting.subs.removed"),
      });
      void load(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleToggleRule = async (rule: AlertRule, next: boolean) => {
    try {
      const updated = await toggleAlertRule(config, ws, rule.id, next);
      setRules((prev) =>
        prev.map((r) => (r.id === updated.id ? { ...updated, target_name: r.target_name, subscribed: r.subscribed } : r)),
      );
      toast({ message: t("alerting.rules.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleDeleteRule = async () => {
    if (!deletingRule) return;
    try {
      await deleteAlertRule(config, ws, deletingRule.id);
      setRules((prev) => prev.filter((r) => r.id !== deletingRule.id));
      setDeletingRule(null);
      toast({ message: t("alerting.rules.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const quickTransition = async (ev: AlertEvent, action: "ack" | "resolve") => {
    try {
      await transitionAlertEvent(config, ws, ev.id, action);
      toast({ message: action === "ack" ? t("alerting.action.ackDone") : t("alerting.action.resolveDone") });
      notifyAlertSubscriptionChanged(scopeKind, scopeId);
      void load(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleExpireSilence = async (silenceId: string) => {
    try {
      await expireAlertSilence(config, ws, silenceId);
      toast({ message: t("alerting.silences.expired") });
      void load(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const allRulesSelected = rules.length > 0 && rules.every((r) => selectedRuleIds.has(r.id));
  const toggleSelectAllRules = (checked: boolean) => {
    setSelectedRuleIds(checked ? new Set(rules.map((r) => r.id)) : new Set());
  };
  const toggleSelectRule = (ruleId: string, checked: boolean) => {
    setSelectedRuleIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(ruleId);
      else next.delete(ruleId);
      return next;
    });
  };

  return (
    <div id="object-alerting-section" className={cn("flex flex-col gap-4", className)}>
      {failure ? <ErrorNotice failure={failure} onRetry={() => void load(false)} /> : null}

      <SectionCard
        title={t("alerting.title")}
        count={activeEventCount > 0 ? activeEventCount : rules.length}
        bodyClassName="p-0"
        action={
          <div className="flex flex-wrap items-center gap-2">
            {scopeSub && !objectSub ? <Tag>{t("alerting.subs.scopeSubscribed")}</Tag> : null}
            {showObjectSubscribe ? (
              <Button
                size="sm"
                variant={objectSub ? "default" : "ghost"}
                className={objectSub ? "border-brand/40 bg-brand/10 text-brand hover:bg-brand/15" : undefined}
                disabled={subBusy}
                onClick={() => void toggleObjectSubscribe()}
              >
                {objectSub ? <BellRing className="ic" aria-hidden="true" /> : <Bell className="ic" aria-hidden="true" />}
                {objectSub ? t("alerting.subs.subscribed") : t("alerting.subs.subscribeObject")}
              </Button>
            ) : null}
            {canEdit ? (
              <Button
                size="sm"
                variant="ghost"
                onClick={() => {
                  setSilencingEvent(null);
                  setSilenceOpen(true);
                }}
              >
                <BellOff className="ic" aria-hidden="true" />
                {t("alerting.action.silence")}
              </Button>
            ) : null}
            <Button
              size="sm"
              variant="ghost"
              onClick={() => navigate("monitoring/alerts", { target_kind: scopeKind, target_id: scopeId })}
            >
              <ExternalLink className="ic" aria-hidden="true" />
              {t("alerting.openFull")}
            </Button>
            {canEdit ? (
              <Button
                size="sm"
                variant="primary"
                onClick={() => {
                  setEditingRule(null);
                  setRuleSheetOpen(true);
                }}
              >
                <Plus className="ic" aria-hidden="true" />
                {t("alerting.rules.add")}
              </Button>
            ) : null}
          </div>
        }
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line-soft px-[18px] py-2.5">
          <Segmented
            size="sm"
            value={tab}
            label={t("alerting.title")}
            options={[
              {
                value: "rules",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <span>{t("alerting.sub.rules")}</span>
                    <span className="font-mono text-micro text-ink-3">{rules.length}</span>
                  </span>
                ),
              },
              {
                value: "events",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <span>{t("alerting.sub.events")}</span>
                    {activeEventCount > 0 ? (
                      <span className="rounded-pill bg-err px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">
                        {activeEventCount}
                      </span>
                    ) : (
                      <span className="font-mono text-micro text-ink-3">0</span>
                    )}
                  </span>
                ),
              },
              {
                value: "silences",
                label: (
                  <span className="inline-flex items-center gap-1.5">
                    <span>{t("alerting.sub.silences")}</span>
                    <span className="font-mono text-micro text-ink-3">{activeSilencesCount}</span>
                  </span>
                ),
              },
            ]}
            onValueChange={(v) => setTab(v as ObjectAlertTab)}
          />

          {tab === "rules" && selectedRuleIds.size > 0 ? (
            <div className="flex items-center gap-1.5 rounded-lg border border-brand/40 bg-brand/5 px-2.5 py-1">
              <span className="font-mono text-tiny font-medium text-ink">{selectedRuleIds.size}</span>
              <Button size="sm" variant="primary" onClick={() => void handleBatchSubscribe("subscribe")}>
                <BellRing className="ic" aria-hidden="true" />
                {t("alerting.subs.batchSubscribe")}
              </Button>
              <Button size="sm" variant="ghost" onClick={() => void handleBatchSubscribe("unsubscribe")}>
                {t("alerting.subs.batchUnsubscribe")}
              </Button>
            </div>
          ) : tab === "events" ? (
            <Segmented
              size="sm"
              value={eventStatus}
              label={t("alerting.sub.events")}
              options={[
                { value: "active", label: t("alerting.filter.active") },
                { value: "history", label: t("alerting.filter.history") },
              ]}
              onValueChange={(v) => setEventStatus(v as "active" | "history")}
            />
          ) : null}
        </div>

        {loading ? (
          <div className="flex justify-center py-8">
            <MosaicSpinner size={18} />
          </div>
        ) : tab === "rules" ? (
          rules.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 px-6 py-10 text-center">
              <SlidersHorizontal className="size-5 text-ink-4" aria-hidden="true" />
              <div className="text-small text-ink-4">{t("alerting.rules.empty")}</div>
            </div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-10">
                      <Checkbox
                        checked={allRulesSelected}
                        aria-label={t("alerting.subs.selectAll")}
                        onCheckedChange={(v) => toggleSelectAllRules(Boolean(v))}
                      />
                    </TableHead>
                    <TableHead>{t("alerting.rule.name")}</TableHead>
                    <TableHead>{t("alerting.col.condition")}</TableHead>
                    <TableHead>{t("alerting.rule.severity")}</TableHead>
                    <TableHead className="text-right">{t("alerting.col.actions")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {rules.map((rule) => {
                    const directSub = ruleSubByRuleId.has(rule.id);
                    return (
                      <TableRow key={rule.id} className="transition-colors hover:bg-surface-2/60">
                        <TableCell>
                          <Checkbox
                            checked={selectedRuleIds.has(rule.id)}
                            aria-label={rule.name}
                            onCheckedChange={(v) => toggleSelectRule(rule.id, Boolean(v))}
                          />
                        </TableCell>
                        <TableCell>
                          <div className="flex min-w-0 items-center gap-2">
                            <StatusDot tone={rule.enabled ? (rule.active_alert_count > 0 ? "err" : "ok") : "off"} />
                            <span className="truncate font-medium text-ink">{rule.name}</span>
                            {rule.is_builtin ? <Tag>{t("alerting.rule.builtin")}</Tag> : null}
                            {rule.active_alert_count > 0 ? (
                              <Pill tone="err" size="sm">
                                {rule.active_alert_count}
                              </Pill>
                            ) : null}
                          </div>
                        </TableCell>
                        <TableCell>
                          <span
                            className="block max-w-[440px] truncate font-mono text-tiny text-ink-2"
                            title={rule.compiled_promql}
                          >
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
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              className={cn(directSub && "text-brand")}
                              aria-label={directSub ? t("alerting.subs.ruleUnsubscribe") : t("alerting.subs.ruleSubscribe")}
                              title={directSub ? t("alerting.subs.ruleUnsubscribe") : t("alerting.subs.ruleSubscribe")}
                              onClick={() => void toggleRuleSubscribe(rule)}
                            >
                              {directSub ? <BellRing className="ic" aria-hidden="true" /> : <Bell className="ic" aria-hidden="true" />}
                            </Button>
                            {canEdit ? (
                              <>
                                <Switch
                                  checked={rule.enabled}
                                  aria-label={rule.name}
                                  onCheckedChange={(checked) => void handleToggleRule(rule, checked)}
                                />
                                <Button
                                  size="icon-sm"
                                  variant="ghost"
                                  aria-label={t("alerting.rules.edit")}
                                  onClick={() => {
                                    setEditingRule(rule);
                                    setRuleSheetOpen(true);
                                  }}
                                >
                                  <Pencil className="ic" aria-hidden="true" />
                                </Button>
                                {!rule.is_builtin ? (
                                  <Button
                                    size="icon-sm"
                                    variant="ghost"
                                    aria-label={t("common.delete")}
                                    onClick={() => setDeletingRule(rule)}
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
                  })}
                </TableBody>
              </Table>
            </div>
          )
        ) : tab === "events" ? (
          events.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 px-6 py-10 text-center">
              <CheckCircle2 className="size-5 text-ok" aria-hidden="true" />
              <div className="text-small text-ink-4">{t("alerting.events.empty")}</div>
            </div>
          ) : (
            <div className="overflow-x-auto">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("alerting.col.alert")}</TableHead>
                    <TableHead>{t("alerting.col.value")}</TableHead>
                    <TableHead>{t("alerting.col.state")}</TableHead>
                    <TableHead>{t("alerting.col.started")}</TableHead>
                    <TableHead className="text-right">{t("alerting.col.actions")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {events.map((ev) => (
                    <TableRow
                      key={ev.id}
                      className="cursor-pointer transition-colors hover:bg-surface-2/60"
                      onClick={() => setDetailEventId(ev.id)}
                    >
                      <TableCell>
                        <div className="flex min-w-0 items-center gap-2">
                          <Pill tone={severityTone(ev.severity)} size="sm">
                            {t(`alerting.severity.${ev.severity}`)}
                          </Pill>
                          <span className="truncate font-medium text-ink">{ev.rule_name}</span>
                          {ev.silenced ? (
                            <Tag>
                              <BellOff className="mr-1 size-3" aria-hidden="true" />
                              {t("alerting.state.silenced")}
                            </Tag>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-small">
                        {formatMetricValue(ev.trigger_value, guessUnit(ev.metric_name))} {ev.operator}{" "}
                        {formatMetricValue(ev.threshold, guessUnit(ev.metric_name))}
                      </TableCell>
                      <TableCell>
                        <Pill tone={eventStateTone(ev.state)} size="sm">
                          {t(`alerting.state.${ev.state}`)}
                        </Pill>
                      </TableCell>
                      <TableCell className="text-tiny text-ink-4">{format.relative(ev.started_at)}</TableCell>
                      <TableCell className="text-right" onClick={(e) => e.stopPropagation()}>
                        <div className="inline-flex items-center justify-end gap-1">
                          {canRespond && ev.state === "firing" ? (
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              aria-label={t("alerting.action.ack")}
                              title={t("alerting.action.ack")}
                              onClick={() => void quickTransition(ev, "ack")}
                            >
                              <Check className="ic" aria-hidden="true" />
                            </Button>
                          ) : null}
                          {ev.state === "firing" || ev.state === "acknowledged" ? (
                            <>
                              {canEdit ? (
                                <Button
                                  size="icon-sm"
                                  variant="ghost"
                                  aria-label={t("alerting.action.silence")}
                                  title={t("alerting.action.silence")}
                                  onClick={() => {
                                    setSilencingEvent(ev);
                                    setSilenceOpen(true);
                                  }}
                                >
                                  <BellOff className="ic" aria-hidden="true" />
                                </Button>
                              ) : null}
                              {canRespond ? (
                                <Button
                                  size="icon-sm"
                                  variant="ghost"
                                  aria-label={t("alerting.action.resolve")}
                                  title={t("alerting.action.resolve")}
                                  onClick={() => void quickTransition(ev, "resolve")}
                                >
                                  <CheckCircle2 className="ic" aria-hidden="true" />
                                </Button>
                              ) : null}
                            </>
                          ) : null}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )
        ) : silences.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 px-6 py-10 text-center">
            <BellOff className="size-5 text-ink-4" aria-hidden="true" />
            <div className="text-small text-ink-4">{t("alerting.silences.empty")}</div>
          </div>
        ) : (
          <div className="flex flex-col">
            {silences.map((sl) => (
              <div
                key={sl.id}
                className="flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3 last:border-b-0 transition-colors hover:bg-surface-2/60"
              >
                <div className="flex min-w-0 flex-wrap items-center gap-2">
                  <Pill tone={sl.status === "active" ? "warn" : "neutral"} size="sm">
                    {t(`alerting.silence.status.${sl.status}`)}
                  </Pill>
                  <span className="truncate font-medium text-ink">{sl.name}</span>
                  {sl.severity ? (
                    <Pill tone={severityTone(sl.severity as AlertSeverity)} size="sm">
                      {t(`alerting.severity.${sl.severity}`)}
                    </Pill>
                  ) : null}
                  {sl.comment ? <span className="truncate text-small text-ink-3">{sl.comment}</span> : null}
                </div>
                <div className="flex items-center gap-3">
                  <span className="font-mono text-micro text-ink-4">{format.relative(sl.ends_at)}</span>
                  {canEdit && (sl.status === "active" || sl.status === "pending") ? (
                    <Button size="sm" variant="ghost" onClick={() => void handleExpireSilence(sl.id)}>
                      {t("alerting.silences.expire")}
                    </Button>
                  ) : null}
                </div>
              </div>
            ))}
          </div>
        )}
      </SectionCard>

      <AlertRuleSheet
        open={ruleSheetOpen}
        editing={editingRule}
        presets={presets}
        observedMetrics={observedMetrics}
        targets={lockedTargets}
        lockedScope={{ kind: scopeKind, id: scopeId, name: scopeName }}
        onClose={() => {
          setRuleSheetOpen(false);
          setEditingRule(null);
        }}
        onSaved={() => void load(true)}
      />

      <AlertDetailSheet
        eventId={detailEventId}
        onClose={() => setDetailEventId(null)}
        onChanged={() => {
          notifyAlertSubscriptionChanged(scopeKind, scopeId);
          void load(true);
        }}
        onSilence={
          canEdit
            ? (ev) => {
                setSilencingEvent(ev);
                setSilenceOpen(true);
              }
            : undefined
        }
      />

      <AlertSilenceDialog
        open={silenceOpen}
        event={silencingEvent}
        lockedScope={silencingEvent ? undefined : { kind: scopeKind, id: scopeId, name: scopeName }}
        onClose={() => {
          setSilenceOpen(false);
          setSilencingEvent(null);
        }}
        onSaved={() => void load(true)}
      />

      <Modal
        open={deletingRule !== null}
        onClose={() => setDeletingRule(null)}
        parent={scopeName}
        title={t("alerting.rules.deleteConfirm", { name: deletingRule?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => setDeletingRule(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void handleDeleteRule()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="font-mono text-tiny text-ink-3">{deletingRule?.compiled_promql}</div>
      </Modal>
    </div>
  );
}

function severityTone(sev: AlertSeverity) {
  if (sev === "critical") return "err" as const;
  if (sev === "warning") return "warn" as const;
  return "info" as const;
}

function eventStateTone(state: AlertEvent["state"]) {
  if (state === "firing") return "err" as const;
  if (state === "acknowledged") return "warn" as const;
  if (state === "resolved") return "ok" as const;
  return "neutral" as const;
}

function guessUnit(metricName: string) {
  const lower = (metricName || "").toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active")) return "percent" as const;
  if (lower.includes("millicores")) return "millicores" as const;
  if (lower.includes("bytes") || lower.includes("mem_used") || lower.includes("mem_total")) return "bytes" as const;
  return "number" as const;
}
