import { useCallback, useEffect, useMemo, useState } from "react";

import type { AlertEventStatusFilter } from "@/components/alerting/AlertEventsPanel";
import type { AlertRuleSourceFilter } from "@/components/alerting/AlertRulesPanel";
import { filterAlertEvents, filterAlertRules } from "@/components/alerting/alertViewHelpers";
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
  type AlertSilence,
  type AlertSubscription,
  type AlertSummary,
} from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

export type AlertSubView = "events" | "rules" | "silences" | "subscriptions";

/** Encapsulates data loading, filtering, and CRUD actions for AlertsView. */
export function useAlertsController({
  initialEventId,
  initialScopeKind,
  initialScopeId,
  refreshTick,
  onSummaryChange,
}: {
  initialEventId?: string;
  initialScopeKind?: string;
  initialScopeId?: string;
  refreshTick: number;
  onSummaryChange?: (summary: AlertSummary) => void;
}) {
  const { t } = useI18n();
  const { config, can } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const canRespond = can("infra.alert.respond");

  const [subView, setSubView] = useState<AlertSubView>("events");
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

  const [eventStatus, setEventStatus] = useState<AlertEventStatusFilter>("active");
  const [eventSeverity, setEventSeverity] = useState<string>("all");
  const [eventScope, setEventScope] = useState<string>(initialScopeKind || "all");
  const [eventSearch, setEventSearch] = useState("");

  const [ruleScope, setRuleScope] = useState<string>(initialScopeKind || "all");
  const [ruleSource, setRuleSource] = useState<AlertRuleSourceFilter>("all");
  const [ruleSearch, setRuleSearch] = useState("");
  const [scopeTargetId, setScopeTargetId] = useState<string>(initialScopeId ?? "");
  const [selectedRuleIds, setSelectedRuleIds] = useState<Set<string>>(new Set());

  const [subScopeKind, setSubScopeKind] = useState<AlertScopeKind>("app");
  const [subScopeId, setSubScopeId] = useState<string>("");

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
    if (initialEventId) setDetailEventId(initialEventId);
  }, [initialEventId]);

  useEffect(() => {
    if (initialScopeKind) {
      setEventScope(initialScopeKind);
      setRuleScope(initialScopeKind);
    }
    if (initialScopeId !== undefined) setScopeTargetId(initialScopeId);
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

  const filteredEvents = useMemo(
    () => filterAlertEvents(events, eventSeverity, eventScope, scopeTargetId, eventSearch),
    [events, eventSeverity, eventScope, scopeTargetId, eventSearch],
  );

  const filteredRules = useMemo(
    () => filterAlertRules(rules, ruleScope, scopeTargetId, ruleSource, ruleSearch),
    [rules, ruleScope, scopeTargetId, ruleSource, ruleSearch],
  );

  const allFilteredRulesSelected = useMemo(
    () => filteredRules.length > 0 && filteredRules.every((r) => selectedRuleIds.has(r.id)),
    [filteredRules, selectedRuleIds],
  );

  const quickTransition = useCallback(
    async (ev: AlertEvent, action: "ack" | "resolve") => {
      try {
        await transitionAlertEvent(config, ws, ev.id, action);
        toast({ message: t(action === "ack" ? "alerting.action.ackDone" : "alerting.action.resolveDone") });
        void loadAll(true);
      } catch (err) {
        if (err instanceof ApiFailure) setFailure(err);
      }
    },
    [config, ws, toast, t, loadAll],
  );
  const quickAck = useCallback((ev: AlertEvent) => quickTransition(ev, "ack"), [quickTransition]);
  const quickResolve = useCallback((ev: AlertEvent) => quickTransition(ev, "resolve"), [quickTransition]);

  const handleOpenSilence = useCallback((ev: AlertEvent) => {
    setSilencingEvent(ev);
    setSilenceOpen(true);
  }, []);

  const handleToggleRule = useCallback(
    async (rule: AlertRule, next: boolean) => {
      try {
        const updated = await toggleAlertRule(config, ws, rule.id, next);
        setRules((prev) =>
          prev.map((r) => (r.id === updated.id ? { ...updated, target_name: r.target_name, subscribed: r.subscribed } : r)),
        );
        toast({ message: t("alerting.rules.saved") });
      } catch (err) {
        if (err instanceof ApiFailure) setFailure(err);
      }
    },
    [config, ws, toast, t],
  );

  const handleEditRule = useCallback((rule: AlertRule) => {
    setEditingRule(rule);
    setRuleSheetOpen(true);
  }, []);

  const handleDeleteRule = useCallback(async () => {
    if (!deletingRule) return;
    try {
      await deleteAlertRule(config, ws, deletingRule.id);
      setRules((prev) => prev.filter((r) => r.id !== deletingRule.id));
      setDeletingRule(null);
      toast({ message: t("alerting.rules.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  }, [config, ws, deletingRule, toast, t]);

  const handleBatchSubscribe = useCallback(
    async (action: "subscribe" | "unsubscribe") => {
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
        void loadAll(true);
      } catch (err) {
        if (err instanceof ApiFailure) setFailure(err);
      }
    },
    [config, ws, selectedRuleIds, toast, t, loadAll],
  );

  const handleAddObjectSubscription = useCallback(async () => {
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
  }, [config, ws, subScopeKind, subScopeId, toast, t, loadAll]);

  const handleDeleteSubscription = useCallback(
    async (subId: string) => {
      try {
        await deleteAlertSubscription(config, ws, subId);
        setSubscriptions((prev) => prev.filter((s) => s.id !== subId));
        toast({ message: t("alerting.subs.removed") });
      } catch (err) {
        if (err instanceof ApiFailure) setFailure(err);
      }
    },
    [config, ws, toast, t],
  );

  const handleExpireSilence = useCallback(
    async (silenceId: string) => {
      try {
        await expireAlertSilence(config, ws, silenceId);
        toast({ message: t("alerting.silences.expired") });
        void loadAll(true);
      } catch (err) {
        if (err instanceof ApiFailure) setFailure(err);
      }
    },
    [config, ws, toast, t, loadAll],
  );

  const handleToggleChannel = useCallback(
    async (ch: AlertChannel, enabled: boolean) => {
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
    },
    [config, ws, toast, t],
  );

  const handleTestChannel = useCallback(
    async (ch: AlertChannel) => {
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
    },
    [config, ws, testingChannelId, toast, t],
  );

  const handleEditChannel = useCallback((ch: AlertChannel, desc: AlertChannelDescriptor | null) => {
    setSelectedChannelDesc(desc);
    setEditingChannel(ch);
    setChannelDialogOpen(true);
  }, []);

  const handleAddChannel = useCallback((desc: AlertChannelDescriptor) => {
    setSelectedChannelDesc(desc);
    setEditingChannel(null);
    setChannelDialogOpen(true);
  }, []);

  const handleDeleteChannel = useCallback(async () => {
    if (!deletingChannel) return;
    try {
      await deleteAlertChannel(config, ws, deletingChannel.id);
      setChannels((prev) => prev.filter((c) => c.id !== deletingChannel.id));
      setDeletingChannel(null);
      toast({ message: t("alerting.channels.deleted") });
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    }
  }, [config, ws, deletingChannel, toast, t]);

  const handleEventScopeChange = useCallback((scope: string) => {
    setEventScope(scope);
    setScopeTargetId("");
  }, []);

  const handleRuleScopeChange = useCallback((scope: string) => {
    setRuleScope(scope);
    setScopeTargetId("");
  }, []);

  const handleSubScopeKindChange = useCallback((kind: AlertScopeKind) => {
    setSubScopeKind(kind);
    setSubScopeId("");
  }, []);

  const toggleSelectAllRules = useCallback(
    (checked: boolean) => {
      setSelectedRuleIds(checked ? new Set(filteredRules.map((r) => r.id)) : new Set());
    },
    [filteredRules],
  );

  const toggleSelectRule = useCallback((ruleId: string, checked: boolean) => {
    setSelectedRuleIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(ruleId);
      else next.delete(ruleId);
      return next;
    });
  }, []);

  return {
    canRespond,
    subView, setSubView,
    summary, presets, silences, subscriptions, channels, channelCatalog,
    loading, failure, loadAll,
    eventStatus, setEventStatus, eventSeverity, setEventSeverity, eventScope, eventSearch, setEventSearch,
    filteredEvents, handleEventScopeChange,
    ruleScope, ruleSource, setRuleSource, ruleSearch, setRuleSearch,
    filteredRules, selectedRuleIds, allFilteredRulesSelected,
    handleRuleScopeChange, toggleSelectAllRules, toggleSelectRule,
    subScopeKind, subScopeId, setSubScopeId, handleSubScopeKindChange,
    detailEventId, setDetailEventId,
    ruleSheetOpen, setRuleSheetOpen, editingRule, setEditingRule, deletingRule, setDeletingRule,
    silenceOpen, setSilenceOpen, silencingEvent, setSilencingEvent,
    channelDialogOpen, setChannelDialogOpen, editingChannel, setEditingChannel,
    selectedChannelDesc, setSelectedChannelDesc, deletingChannel, setDeletingChannel, testingChannelId,
    quickAck, quickResolve, handleOpenSilence, handleToggleRule, handleEditRule, handleDeleteRule,
    handleBatchSubscribe, handleAddObjectSubscription, handleDeleteSubscription, handleExpireSilence,
    handleToggleChannel, handleTestChannel, handleEditChannel, handleAddChannel, handleDeleteChannel,
  };
}
