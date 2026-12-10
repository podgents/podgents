import { useCallback, useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  Bell,
  BellOff,
  BellRing,
  Check,
  CheckCircle2,
  Clock,
  Inbox,
  Pencil,
  Plus,
  Search,
  Send,
  ShieldAlert,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";

import { AlertChannelDialog } from "@/components/alerting/AlertChannelDialog";
import { AlertDetailSheet } from "@/components/alerting/AlertDetailSheet";
import { AlertRuleSheet, type AlertTargetsCatalog } from "@/components/alerting/AlertRuleSheet";
import { AlertSilenceDialog } from "@/components/alerting/AlertSilenceDialog";
import { ProviderMark } from "@/components/integrations/ProviderMark";
import { ErrorNotice } from "@/components/ErrorNotice";
import { formatMetricValue } from "@/components/monitoring/MetricChart";
import { SectionCard } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { EntityLink } from "@/components/ui/entity-link";
import type { EntityKind } from "@/lib/entityRoutes";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { LoadingPanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import {
  batchAlertSubscriptions,
  deleteAlertChannel,
  deleteAlertRule,
  deleteAlertSubscription,
  expireAlertSilence,
  getAlertSummary,
  listAlertChannels,
  listAlertEvents,
  listAlertPresets,
  listAlertRules,
  listAlertSilences,
  listAlertSubscriptions,
  testAlertChannel,
  toggleAlertRule,
  transitionAlertEvent,
  updateAlertChannel,
  upsertAlertSubscription,
  type AlertChannel,
  type AlertChannelDescriptor,
  type AlertEvent,
  type AlertRule,
  type AlertRulePreset,
  type AlertScopeKind,
  type AlertSeverity,
  type AlertSilence,
  type AlertSubscription,
  type AlertSummary,
} from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { MetricDescriptor } from "@/lib/monitoring";
import { replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

type SubView = "events" | "rules" | "silences" | "subscriptions";

export function AlertsView({
  initialEventId,
  initialScopeKind,
  initialScopeId,
  refreshTick,
  canEdit,
  targets,
  observedMetrics,
  onSummaryChange,
}: {
  initialEventId?: string;
  initialScopeKind?: string;
  initialScopeId?: string;
  refreshTick: number;
  canEdit: boolean;
  targets: AlertTargetsCatalog;
  observedMetrics: MetricDescriptor[];
  onSummaryChange?: (summary: AlertSummary) => void;
}) {
  const { t, locale } = useI18n();
  const format = useFormat();
  const { config, can } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const canRespond = can("infra.alert.respond");

  const [subView, setSubView] = useState<SubView>("events");
  const [summary, setSummary] = useState<AlertSummary | null>(null);
  const [events, setEvents] = useState<AlertEvent[]>([]);
  const [rules, setRules] = useState<AlertRule[]>([]);
  const [presets, setPresets] = useState<AlertRulePreset[]>([]);
  const [silences, setSilences] = useState<AlertSilence[]>([]);
  const [subscriptions, setSubscriptions] = useState<AlertSubscription[]>([]);
  const [channels, setChannels] = useState<AlertChannel[]>([]);
  const [channelCatalog, setChannelCatalog] = useState<AlertChannelDescriptor[]>([]);

  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  // Event filters
  const [eventStatus, setEventStatus] = useState<"active" | "history" | "all">("active");
  const [eventSeverity, setEventSeverity] = useState<string>("all");
  const [eventScope, setEventScope] = useState<string>(initialScopeKind || "all");
  const [eventSearch, setEventSearch] = useState("");

  // Rule filters & batch selection
  const [ruleScope, setRuleScope] = useState<string>(initialScopeKind || "all");
  const [ruleSource, setRuleSource] = useState<"all" | "builtin" | "custom">("all");
  const [ruleSearch, setRuleSearch] = useState("");
  const [scopeTargetId, setScopeTargetId] = useState<string>(initialScopeId ?? "");
  const [selectedRuleIds, setSelectedRuleIds] = useState<Set<string>>(new Set());

  // Quick object subscription form
  const [subScopeKind, setSubScopeKind] = useState<AlertScopeKind>("app");
  const [subScopeId, setSubScopeId] = useState<string>("");

  // Drawers / Dialogs
  const [detailEventId, setDetailEventId] = useState<string | null>(initialEventId ?? null);
  const [ruleSheetOpen, setRuleSheetOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<AlertRule | null>(null);
  const [deletingRule, setDeletingRule] = useState<AlertRule | null>(null);
  const [silenceOpen, setSilenceOpen] = useState(false);
  const [silencingEvent, setSilencingEvent] = useState<AlertEvent | null>(null);
  const [channelDialogOpen, setChannelDialogOpen] = useState(false);
  const [editingChannel, setEditingChannel] = useState<AlertChannel | null>(null);
  const [selectedChannelDesc, setSelectedChannelDesc] = useState<AlertChannelDescriptor | null>(null);
  const [deletingChannel, setDeletingChannel] = useState<AlertChannel | null>(null);
  const [testingChannelId, setTestingChannelId] = useState<string | null>(null);

  useEffect(() => {
    if (initialEventId) {
      setDetailEventId(initialEventId);
    }
  }, [initialEventId]);

  useEffect(() => {
    if (initialScopeKind) {
      setEventScope(initialScopeKind);
      setRuleScope(initialScopeKind);
    }
    if (initialScopeId !== undefined) {
      setScopeTargetId(initialScopeId);
    }
  }, [initialScopeKind, initialScopeId]);

  const loadAll = useCallback(
    async (silent = false, signal?: AbortSignal) => {
      if (!ws) return;
      if (!silent) setLoading(true);
      setFailure(null);
      try {
        const [sum, evs, rls, prs, sils, subs, chResp] = await Promise.all([
          getAlertSummary(config, ws, signal),
          listAlertEvents(config, ws, { status: eventStatus, limit: 150 }, signal),
          listAlertRules(config, ws, undefined, signal),
          listAlertPresets(config, ws, signal),
          listAlertSilences(config, ws, false, signal),
          listAlertSubscriptions(config, ws, signal),
          listAlertChannels(config, ws, signal),
        ]);
        if (signal?.aborted) return;
        setSummary(sum);
        onSummaryChange?.(sum);
        setEvents(evs ?? []);
        setRules(rls ?? []);
        setPresets(prs ?? []);
        setSilences(sils ?? []);
        setSubscriptions(subs ?? []);
        setChannels(chResp.channels ?? []);
        setChannelCatalog(chResp.catalog ?? []);
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, eventStatus, onSummaryChange],
  );

  useEffect(() => {
    const controller = new AbortController();
    void loadAll(false, controller.signal);
    return () => controller.abort();
  }, [loadAll, refreshTick]);

  const filteredEvents = useMemo(() => {
    const kw = eventSearch.trim().toLowerCase();
    return events.filter((ev) => {
      if (eventSeverity !== "all" && ev.severity !== eventSeverity) return false;
      if (eventScope !== "all" && ev.scope_kind !== eventScope) return false;
      if (scopeTargetId && ev.scope_id !== scopeTargetId) return false;
      if (!kw) return true;
      return (
        ev.rule_name.toLowerCase().includes(kw) ||
        ev.target_name.toLowerCase().includes(kw) ||
        ev.metric_name.toLowerCase().includes(kw)
      );
    });
  }, [events, eventSeverity, eventScope, scopeTargetId, eventSearch]);

  const filteredRules = useMemo(() => {
    const kw = ruleSearch.trim().toLowerCase();
    return rules.filter((r) => {
      if (ruleScope !== "all" && r.scope_kind !== ruleScope) return false;
      if (scopeTargetId && r.scope_id !== scopeTargetId) return false;
      if (ruleSource === "builtin" && !r.is_builtin) return false;
      if (ruleSource === "custom" && r.is_builtin) return false;
      if (!kw) return true;
      return (
        r.name.toLowerCase().includes(kw) ||
        (r.target_name ?? "").toLowerCase().includes(kw) ||
        r.metric_name.toLowerCase().includes(kw) ||
        r.compiled_promql.toLowerCase().includes(kw)
      );
    });
  }, [rules, ruleScope, scopeTargetId, ruleSource, ruleSearch]);

  const subTargetChoices = useMemo(() => {
    if (subScopeKind === "machine") return targets.machines;
    if (subScopeKind === "cluster") return targets.clusters;
    if (subScopeKind === "environment") return targets.environments;
    if (subScopeKind === "app") return targets.apps;
    return [];
  }, [subScopeKind, targets]);

  const quickAck = async (ev: AlertEvent) => {
    try {
      await transitionAlertEvent(config, ws, ev.id, "ack");
      toast({ message: t("alerting.action.ackDone") });
      void loadAll(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const quickResolve = async (ev: AlertEvent) => {
    try {
      await transitionAlertEvent(config, ws, ev.id, "resolve");
      toast({ message: t("alerting.action.resolveDone") });
      void loadAll(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleToggleRule = async (rule: AlertRule, next: boolean) => {
    try {
      const updated = await toggleAlertRule(config, ws, rule.id, next);
      setRules((prev) => prev.map((r) => (r.id === updated.id ? { ...updated, target_name: r.target_name, subscribed: r.subscribed } : r)));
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
      toast({ message: action === "subscribe" ? t("alerting.subs.batchSubscribed", { count: ids.length }) : t("alerting.subs.removed") });
      void loadAll(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleAddObjectSubscription = async () => {
    if (!ws) return;
    try {
      if (subScopeKind === "system" || !subScopeId || subScopeId === "__scope__") {
        await upsertAlertSubscription(config, ws, { target_type: "scope", scope_kind: subScopeKind });
      } else {
        await upsertAlertSubscription(config, ws, {
          target_type: "object",
          scope_kind: subScopeKind,
          scope_id: subScopeId,
        });
      }
      toast({ message: t("alerting.subs.saved") });
      void loadAll(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleDeleteSubscription = async (subId: string) => {
    try {
      await deleteAlertSubscription(config, ws, subId);
      setSubscriptions((prev) => prev.filter((s) => s.id !== subId));
      toast({ message: t("alerting.subs.removed") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleExpireSilence = async (silenceId: string) => {
    try {
      await expireAlertSilence(config, ws, silenceId);
      toast({ message: t("alerting.silences.expired") });
      void loadAll(true);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleToggleChannel = async (ch: AlertChannel, enabled: boolean) => {
    try {
      const updated = await updateAlertChannel(config, ws, ch.id, {
        name: ch.name,
        enabled,
        config: ch.config,
        secret_operation: "keep",
      });
      setChannels((prev) => prev.map((c) => (c.id === updated.id ? updated : c)));
      toast({ message: t("alerting.channels.saved") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const handleTestChannel = async (ch: AlertChannel) => {
    if (testingChannelId) return;
    setTestingChannelId(ch.id);
    try {
      await testAlertChannel(config, ws, ch.id);
      toast({ message: t("alerting.channels.testSent") });
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) : t("error.unavailable"), tone: "error" });
    } finally {
      setTestingChannelId(null);
    }
  };

  const handleDeleteChannel = async () => {
    if (!deletingChannel) return;
    try {
      await deleteAlertChannel(config, ws, deletingChannel.id);
      setChannels((prev) => prev.filter((c) => c.id !== deletingChannel.id));
      setDeletingChannel(null);
      toast({ message: t("alerting.channels.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  };

  const allFilteredRulesSelected =
    filteredRules.length > 0 && filteredRules.every((r) => selectedRuleIds.has(r.id));

  const toggleSelectAllRules = (checked: boolean) => {
    if (checked) {
      setSelectedRuleIds(new Set(filteredRules.map((r) => r.id)));
    } else {
      setSelectedRuleIds(new Set());
    }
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
    <div className="flex flex-col gap-4 animate-rise motion-reduce:animate-none">
      {failure ? <ErrorNotice failure={failure} onRetry={() => void loadAll(false)} /> : null}

      {/* Summary KPI Strip */}
      <div className="grid grid-cols-2 gap-3 desk:grid-cols-5">
        <AlertKpiCard
          icon={<ShieldAlert className={cn("size-4", (summary?.firing_critical ?? 0) > 0 ? "text-err" : "text-ink-3")} />}
          label={t("alerting.kpi.critical")}
          value={summary?.firing_critical ?? 0}
          tone={(summary?.firing_critical ?? 0) > 0 ? "err" : undefined}
        />
        <AlertKpiCard
          icon={<AlertTriangle className={cn("size-4", (summary?.firing_warning ?? 0) > 0 ? "text-warn" : "text-ink-3")} />}
          label={t("alerting.kpi.warning")}
          value={summary?.firing_warning ?? 0}
          tone={(summary?.firing_warning ?? 0) > 0 ? "warn" : undefined}
        />
        <AlertKpiCard
          icon={<Clock className="size-4 text-ink-3" />}
          label={t("alerting.kpi.acknowledged")}
          value={summary?.acknowledged ?? 0}
        />
        <AlertKpiCard
          icon={<BellOff className="size-4 text-ink-3" />}
          label={t("alerting.kpi.silences")}
          value={summary?.active_silences ?? 0}
        />
        <AlertKpiCard
          icon={<SlidersHorizontal className="size-4 text-ink-3" />}
          label={t("alerting.kpi.rules")}
          value={summary?.enabled_rules ?? 0}
        />
      </div>

      {/* Sub-navigation & Primary Action */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented
          size="sm"
          value={subView}
          label={t("alerting.title")}
          options={[
            { value: "events", label: t("alerting.sub.events") },
            { value: "rules", label: t("alerting.sub.rules") },
            { value: "silences", label: t("alerting.sub.silences") },
            { value: "subscriptions", label: t("alerting.sub.subscriptions") },
          ]}
          onValueChange={(v) => setSubView(v as SubView)}
        />

        <div className="flex items-center gap-2">
          {subView === "silences" && canEdit ? (
            <Button
              size="sm"
              variant="primary"
              onClick={() => {
                setSilencingEvent(null);
                setSilenceOpen(true);
              }}
            >
              <Plus className="ic" aria-hidden="true" />
              {t("alerting.silences.add")}
            </Button>
          ) : subView !== "silences" && canEdit ? (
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
      </div>

      {loading && !summary ? (
        <LoadingPanel label={t("common.loading")} className="min-h-[300px]" />
      ) : subView === "events" ? (
        <div className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <Segmented
                size="sm"
                value={eventStatus}
                label={t("alerting.sub.events")}
                options={[
                  { value: "active", label: t("alerting.filter.active") },
                  { value: "history", label: t("alerting.filter.history") },
                  { value: "all", label: t("monitoring.target.all") },
                ]}
                onValueChange={(v) => setEventStatus(v as typeof eventStatus)}
              />
              <Select value={eventSeverity} onValueChange={setEventSeverity}>
                <SelectTrigger className="h-8 w-[124px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="all">{t("alerting.filter.allSeverities")}</SelectItem>
                    <SelectItem value="critical">{t("alerting.severity.critical")}</SelectItem>
                    <SelectItem value="warning">{t("alerting.severity.warning")}</SelectItem>
                    <SelectItem value="info">{t("alerting.severity.info")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <Select
                value={eventScope}
                onValueChange={(v) => {
                  setEventScope(v);
                  setScopeTargetId("");
                }}
              >
                <SelectTrigger className="h-8 w-[124px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="all">{t("alerting.filter.allScopes")}</SelectItem>
                    <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                    <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                    <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                    <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                    <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <div className="relative w-full sm:w-60">
              <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
              <Input
                value={eventSearch}
                placeholder={t("alerting.events.search")}
                className="h-8 pl-8"
                onChange={(e) => setEventSearch(e.target.value)}
              />
            </div>
          </div>

          <SectionCard title={t("alerting.sub.events")} count={filteredEvents.length} bodyClassName="p-0">
            {filteredEvents.length === 0 ? (
              <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center">
                <CheckCircle2 className="size-5 text-ok" aria-hidden="true" />
                <div className="text-body text-ink-3">{t("alerting.events.empty")}</div>
              </div>
            ) : (
              <div className="overflow-x-auto">
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("alerting.col.alert")}</TableHead>
                      <TableHead>{t("alerting.col.target")}</TableHead>
                      <TableHead>{t("alerting.col.value")}</TableHead>
                      <TableHead>{t("alerting.col.state")}</TableHead>
                      <TableHead>{t("alerting.col.started")}</TableHead>
                      <TableHead className="text-right">{t("alerting.col.actions")}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {filteredEvents.map((ev) => (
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
                        <TableCell>
                          <div className="flex items-center gap-1.5">
                            <Tag>{t(`alerting.scope.${ev.scope_kind}`)}</Tag>
                            {ev.scope_kind !== "system" && ev.scope_id ? (
                              <EntityLink
                                kind={ev.scope_kind as EntityKind}
                                id={ev.scope_id}
                                name={ev.target_name || ev.scope_id.slice(0, 8)}
                                className="truncate text-small text-ink-2"
                              />
                            ) : (
                              <span className="truncate text-small text-ink-2">{ev.target_name || "PodGents"}</span>
                            )}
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
                        <TableCell
                          className="text-right"
                          onClick={(e) => e.stopPropagation()}
                        >
                          <div className="inline-flex items-center justify-end gap-1">
                            {canRespond && ev.state === "firing" ? (
                              <Button
                                size="icon-sm"
                                variant="ghost"
                                aria-label={t("alerting.action.ack")}
                                title={t("alerting.action.ack")}
                                onClick={() => void quickAck(ev)}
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
                                    onClick={() => void quickResolve(ev)}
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
            )}
          </SectionCard>
        </div>
      ) : subView === "rules" ? (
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
                onValueChange={(v) => {
                  setRuleScope(v);
                  setScopeTargetId("");
                }}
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
                onValueChange={(v) => setRuleSource(v as typeof ruleSource)}
              />
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {selectedRuleIds.size > 0 ? (
                <div className="flex flex-wrap items-center gap-1.5 rounded-lg border border-brand/40 bg-brand/5 px-2.5 py-1">
                  <span className="font-mono text-tiny font-medium text-ink">{selectedRuleIds.size}</span>
                  <Button size="sm" variant="primary" onClick={() => void handleBatchSubscribe("subscribe")}>
                    <BellRing className="ic" aria-hidden="true" />
                    {t("alerting.subs.batchSubscribe")}
                  </Button>
                  <Button size="sm" variant="ghost" onClick={() => void handleBatchSubscribe("unsubscribe")}>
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
                  onChange={(e) => setRuleSearch(e.target.value)}
                />
              </div>
            </div>
          </div>

          <SectionCard title={t("alerting.sub.rules")} count={filteredRules.length} bodyClassName="p-0">
            {filteredRules.length === 0 ? (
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
                          onCheckedChange={(v) => toggleSelectAllRules(Boolean(v))}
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
                    {filteredRules.map((rule) => (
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
                    ))}
                  </TableBody>
                </Table>
              </div>
            )}
          </SectionCard>
        </div>
      ) : subView === "silences" ? (
        <SectionCard title={t("alerting.sub.silences")} count={silences.length} bodyClassName="p-0">
          {silences.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 px-6 py-12 text-center">
              <BellOff className="size-5 text-ink-4" aria-hidden="true" />
              <div className="text-body text-ink-3">{t("alerting.silences.empty")}</div>
            </div>
          ) : (
            <div className="flex flex-col">
              {silences.map((sl) => (
                <div
                  key={sl.id}
                  className="flex flex-wrap items-center justify-between gap-3 border-b border-line-soft px-[18px] py-3.5 last:border-b-0 transition-colors hover:bg-surface-2/60"
                >
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <Pill tone={sl.status === "active" ? "warn" : "neutral"} size="sm">
                      {t(`alerting.silence.status.${sl.status}`)}
                    </Pill>
                    <span className="truncate font-medium text-ink">{sl.name}</span>
                    {sl.scope_kind ? <Tag>{t(`alerting.scope.${sl.scope_kind}`)}</Tag> : null}
                    {sl.target_name ? (
                      sl.scope_kind && sl.scope_kind !== "system" && sl.scope_id ? (
                        <EntityLink kind={sl.scope_kind as EntityKind} id={sl.scope_id} name={sl.target_name} variant="chip" />
                      ) : (
                        <Tag>{sl.target_name}</Tag>
                      )
                    ) : null}
                    {sl.severity ? (
                      <Pill tone={severityTone(sl.severity as AlertSeverity)} size="sm">
                        {t(`alerting.severity.${sl.severity}`)}
                      </Pill>
                    ) : null}
                    {sl.comment ? <span className="truncate text-small text-ink-3">{sl.comment}</span> : null}
                  </div>
                  <div className="flex items-center gap-3">
                    <span className="font-mono text-micro text-ink-4">
                      {format.relative(sl.ends_at)}
                    </span>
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
      ) : (
        /* Subscriptions & Notification Channels */
        <div className="grid grid-cols-1 gap-4 desk:grid-cols-2">
          <SectionCard
            title={t("alerting.subs.title")}
            count={subscriptions.length}
            bodyClassName="flex flex-col gap-3 p-4"
          >
            {/* Quick Object / Scope Subscription Bar */}
            <div className="flex flex-wrap items-center gap-2 rounded-lg border border-line bg-surface-2/60 p-2.5">
              <Select
                value={subScopeKind}
                onValueChange={(v) => {
                  setSubScopeKind(v as AlertScopeKind);
                  setSubScopeId("");
                }}
              >
                <SelectTrigger className="h-8 w-[112px]">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                    <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                    <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                    <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                    <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>

              {subScopeKind !== "system" ? (
                <Select value={subScopeId || "__scope__"} onValueChange={setSubScopeId}>
                  <SelectTrigger className="h-8 min-w-[148px] flex-1">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="__scope__">{t("alerting.rule.allTargets")}</SelectItem>
                      {subTargetChoices.map((opt) => (
                        <SelectItem key={opt.id} value={opt.id}>
                          {opt.name}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              ) : (
                <span className="flex-1 px-2 text-small text-ink-3">PodGents</span>
              )}

              <Button size="sm" variant="primary" onClick={() => void handleAddObjectSubscription()}>
                <Bell className="ic" aria-hidden="true" />
                {t("alerting.subs.subscribe")}
              </Button>
            </div>

            {subscriptions.length === 0 ? (
              <div className="py-8 text-center text-small text-ink-4">{t("alerting.subs.empty")}</div>
            ) : (
              <div className="flex flex-col divide-y divide-line-soft rounded-lg border border-line">
                {subscriptions.map((sub) => (
                  <div key={sub.id} className="flex items-center justify-between gap-2 px-3 py-2.5">
                    <div className="flex min-w-0 items-center gap-2">
                      <Tag>{t(`alerting.subType.${sub.target_type}`)}</Tag>
                      {sub.scope_kind ? <Tag>{t(`alerting.scope.${sub.scope_kind}`)}</Tag> : null}
                      {sub.target_type === "object" && sub.scope_kind && sub.scope_kind !== "system" && sub.scope_id ? (
                        <EntityLink
                          kind={sub.scope_kind as EntityKind}
                          id={sub.scope_id}
                          name={sub.target_name || sub.scope_id.slice(0, 8)}
                          className="truncate text-small font-medium text-ink"
                        />
                      ) : (
                        <span className="truncate text-small font-medium text-ink">
                          {sub.target_type === "rule"
                            ? sub.rule_name || sub.rule_id?.slice(0, 8)
                            : sub.target_type === "object"
                              ? sub.target_name || sub.scope_id?.slice(0, 8)
                              : t("alerting.rule.allTargets")}
                        </span>
                      )}
                    </div>
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t("common.delete")}
                      onClick={() => void handleDeleteSubscription(sub.id)}
                    >
                      <Trash2 className="ic" aria-hidden="true" />
                    </Button>
                  </div>
                ))}
              </div>
            )}
          </SectionCard>

          <SectionCard
            title={t("alerting.channels.title")}
            count={channels.filter((c) => c.enabled).length}
            bodyClassName="flex flex-col gap-3 p-4"
          >
            {/* Active Configured Channels */}
            <div className="flex flex-col gap-2">
              {channels.map((ch) => {
                const isExternal = ch.channel_type !== "in_app";
                const desc = channelCatalog.find((d) => d.type === ch.channel_type) ?? null;
                const channelMode = typeof ch.config?.mode === "string" ? ch.config.mode : "webhook";
                const channelTag =
                  ch.channel_type === "feishu"
                    ? t(channelMode === "app" ? "alerting.channels.mode.app" : "alerting.channels.mode.webhook")
                    : (desc?.name[locale] ?? desc?.name.en ?? ch.channel_type);
                return (
                  <div
                    key={ch.id}
                    className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface px-3.5 py-3"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      {ch.channel_type === "in_app" ? (
                        <span className="grid size-8 flex-none place-items-center rounded-lg bg-brand/10 text-brand">
                          <Inbox className="size-4" aria-hidden="true" />
                        </span>
                      ) : (
                        <ProviderMark provider={ch.channel_type} size="md" />
                      )}
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="truncate font-medium text-ink">{ch.name}</span>
                        {ch.is_default ? <Pill tone="ok" size="sm">{t("alerting.channels.default")}</Pill> : null}
                        {isExternal ? <Tag>{channelTag}</Tag> : null}
                      </div>
                    </div>
                    <div className="flex flex-none items-center gap-1">
                      {canEdit && isExternal ? (
                        <>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            disabled={testingChannelId === ch.id}
                            aria-label={t("alerting.channels.test")}
                            title={t("alerting.channels.test")}
                            onClick={() => void handleTestChannel(ch)}
                          >
                            <Send className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("alerting.channels.edit")}
                            title={t("alerting.channels.edit")}
                            onClick={() => {
                              setSelectedChannelDesc(desc);
                              setEditingChannel(ch);
                              setChannelDialogOpen(true);
                            }}
                          >
                            <Pencil className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            aria-label={t("common.delete")}
                            title={t("common.delete")}
                            onClick={() => setDeletingChannel(ch)}
                          >
                            <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                        </>
                      ) : null}
                      {canEdit ? (
                        <Switch
                          checked={ch.enabled}
                          aria-label={ch.name}
                          onCheckedChange={(v) => void handleToggleChannel(ch, v)}
                          className="ml-1"
                        />
                      ) : (
                        <StatusDot tone={ch.enabled ? "ok" : "off"} />
                      )}
                    </div>
                  </div>
                );
              })}
            </div>

            {/* Extensible Channel Catalog */}
            <div className="grid grid-cols-1 gap-2 pt-1 sm:grid-cols-2 desk:grid-cols-3">
              {channelCatalog
                .filter((desc) => !desc.built_in)
                .map((desc) =>
                  desc.available ? (
                    <button
                      key={desc.type}
                      type="button"
                      disabled={!canEdit}
                      onClick={() => {
                        setSelectedChannelDesc(desc);
                        setEditingChannel(null);
                        setChannelDialogOpen(true);
                      }}
                      className="flex items-center justify-between gap-2 rounded-lg border border-line bg-surface px-3 py-2.5 text-left transition-colors hover:border-line-2 hover:bg-surface-2/60 disabled:cursor-not-allowed disabled:opacity-60"
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <ProviderMark provider={desc.type} size="sm" />
                        <span className="truncate text-small font-medium text-ink">
                          {desc.name[locale] ?? desc.name.en}
                        </span>
                      </span>
                      <span className="inline-flex flex-none items-center gap-0.5 text-tiny font-medium text-ink-2">
                        <Plus className="size-3.5" aria-hidden="true" />
                        {t("alerting.channels.add")}
                      </span>
                    </button>
                  ) : (
                    <div
                      key={desc.type}
                      className="flex items-center justify-between gap-2 rounded-lg border border-dashed border-line bg-surface-2/40 px-3 py-2.5"
                    >
                      <span className="truncate text-small font-medium text-ink-2">
                        {desc.name[locale] ?? desc.name.en}
                      </span>
                      <Tag>{t("alerting.channels.comingSoon")}</Tag>
                    </div>
                  ),
                )}
            </div>
          </SectionCard>
        </div>
      )}

      <AlertRuleSheet
        open={ruleSheetOpen}
        editing={editingRule}
        presets={presets}
        observedMetrics={observedMetrics}
        targets={targets}
        onClose={() => {
          setRuleSheetOpen(false);
          setEditingRule(null);
        }}
        onSaved={() => void loadAll(true)}
      />

      <AlertDetailSheet
        eventId={detailEventId}
        onClose={() => {
          setDetailEventId(null);
          if (initialEventId) replaceHash("monitoring/alerts");
        }}
        onChanged={() => void loadAll(true)}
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
        onClose={() => {
          setSilenceOpen(false);
          setSilencingEvent(null);
        }}
        onSaved={() => void loadAll(true)}
      />

      <AlertChannelDialog
        open={channelDialogOpen}
        editing={editingChannel}
        channelDescriptor={selectedChannelDesc}
        onClose={() => {
          setChannelDialogOpen(false);
          setEditingChannel(null);
          setSelectedChannelDesc(null);
        }}
        onSaved={() => void loadAll(true)}
      />

      <Modal
        open={deletingChannel !== null}
        onClose={() => setDeletingChannel(null)}
        parent={t("alerting.channels.title")}
        title={t("alerting.channels.deleteConfirm", { name: deletingChannel?.name ?? "" })}
        footer={
          <>
            <Button onClick={() => setDeletingChannel(null)}>{t("common.cancel")}</Button>
            <Button variant="danger" onClick={() => void handleDeleteChannel()}>
              {t("common.delete")}
            </Button>
          </>
        }
      >
        <div className="text-small text-ink-3">{deletingChannel?.name}</div>
      </Modal>

      <Modal
        open={deletingRule !== null}
        onClose={() => setDeletingRule(null)}
        parent={t("alerting.title")}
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

function AlertKpiCard({
  icon,
  label,
  value,
  tone,
}: {
  icon: React.ReactNode;
  label: string;
  value: number;
  tone?: "err" | "warn";
}) {
  return (
    <Card
      className={cn(
        "transition-colors hover:border-line-2",
        tone === "err" && "border-err-line bg-err-bg/30",
        tone === "warn" && "border-warn-line bg-warn-bg/30",
      )}
    >
      <CardContent className="flex items-center justify-between gap-3 px-4 py-3.5">
        <div className="min-w-0">
          <div className="truncate text-micro text-ink-4">{label}</div>
          <div
            className={cn(
              "mt-0.5 font-mono text-heading-sm font-semibold tabular-nums",
              tone === "err" ? "text-err" : tone === "warn" ? "text-warn" : "text-ink",
            )}
          >
            {value}
          </div>
        </div>
        <span className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2">
          {icon}
        </span>
      </CardContent>
    </Card>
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
