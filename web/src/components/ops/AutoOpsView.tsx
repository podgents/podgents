import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Activity,
  Bot,
  CheckCircle2,
  ChevronRight,
  ExternalLink,
  Radar,
  ShieldCheck,
  ShieldQuestion,
  XCircle,
  Zap,
} from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ErrorNotice } from "@/components/ErrorNotice";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  getOpsOverview,
  isIncidentActive,
  listOpsActions,
  listOpsAssignments,
  listOpsIncidents,
  objectDetailRoute,
  subscribeOpsChanges,
  triggerOpsPatrol,
  type OpsActionRecord,
  type OpsAssignment,
  type OpsIncident,
  type OpsOnDutyAgent,
  type OpsOverview,
} from "@/lib/ops";
import { permissionLabel } from "@/lib/permissions";
import type { PresenceState } from "@/lib/presence";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { incidentPresence, incidentTone, OpsIncidentDrawer } from "./OpsIncidentDrawer";

type OpsSubTab = "incidents" | "actions" | "coverage";

function dutyPresence(state: OpsOnDutyAgent["live_state"]): PresenceState {
  switch (state) {
    case "investigating":
      return "thinking";
    case "acting":
      return "working";
    case "awaiting_approval":
      return "waiting";
    case "paused":
      return "silent";
    default:
      return "done";
  }
}

/**
 * Autonomous Ops Workbench (embedded in Monitoring -> Auto-Ops):
 * live on-duty agents roster, incident replay list, full action audit log, and guarded fleet coverage.
 */
export function AutoOpsView({
  initialIncidentId,
  refreshTick = 0,
}: {
  initialIncidentId?: string;
  refreshTick?: number;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [subTab, setSubTab] = useState<OpsSubTab>("incidents");
  const [selectedAgentId, setSelectedAgentId] = useState<string>("");
  const [overview, setOverview] = useState<OpsOverview | null>(null);
  const [incidents, setIncidents] = useState<OpsIncident[]>([]);
  const [actions, setActions] = useState<OpsActionRecord[]>([]);
  const [assignments, setAssignments] = useState<OpsAssignment[]>([]);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [openIncidentId, setOpenIncidentId] = useState<string | null>(initialIncidentId ?? null);
  const [patrollingKey, setPatrollingKey] = useState<string | null>(null);

  useEffect(() => {
    if (initialIncidentId) setOpenIncidentId(initialIncidentId);
  }, [initialIncidentId]);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws) return;
      setFailure(null);
      try {
        const [ov, incList, actList, assignList] = await Promise.all([
          getOpsOverview(config, ws, signal),
          listOpsIncidents(config, ws, { agent_id: selectedAgentId || undefined, limit: 60 }, signal),
          listOpsActions(config, ws, { agent_id: selectedAgentId || undefined, limit: 80 }, signal),
          listOpsAssignments(config, ws, { agent_id: selectedAgentId || undefined }, signal),
        ]);
        if (signal?.aborted) return;
        setOverview(ov);
        setIncidents(incList);
        setActions(actList);
        setAssignments(assignList);
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, selectedAgentId],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load, refreshTick]);

  useEffect(() => {
    return subscribeOpsChanges(() => {
      void load();
    });
  }, [load]);

  const runPatrol = async (assign: OpsAssignment) => {
    const key = `${assign.object_kind}:${assign.object_id}`;
    if (!ws || patrollingKey) return;
    setPatrollingKey(key);
    try {
      const created = await triggerOpsPatrol(config, ws, assign.object_kind, assign.object_id);
      toast({ message: t("ops.patrolStarted") });
      void load();
      setOpenIncidentId(created.id);
    } catch (err) {
      const f = err instanceof ApiFailure ? err : null;
      toast({ message: f ? t(f.messageKey) || f.code : t("ops.dispatchFailed"), tone: "error" });
    } finally {
      setPatrollingKey(null);
    }
  };

  const onDuty = overview?.on_duty_agents ?? [];
  const kpis = useMemo(
    () => [
      { label: t("ops.kpi.guarded"), value: overview?.assigned_objects ?? 0, tone: "text-ink" },
      { label: t("ops.kpi.activeIncidents"), value: overview?.active_incidents ?? 0, tone: (overview?.active_incidents ?? 0) > 0 ? "text-terra" : "text-ink" },
      { label: t("ops.kpi.resolved24h"), value: overview?.resolved_incidents_24h ?? 0, tone: "text-ok" },
      { label: t("ops.kpi.actions24h"), value: overview?.autonomous_actions_24h ?? 0, tone: "text-brand" },
    ],
    [overview, t],
  );

  return (
    <div className="flex flex-col gap-5">
      {failure ? <ErrorNotice failure={failure} onRetry={() => void load()} /> : null}

      {/* KPI Strip */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {kpis.map((item) => (
          <div
            key={item.label}
            className="flex flex-col gap-1 rounded-xl border border-line bg-surface px-4 py-3 transition-colors hover:border-brand/25"
          >
            <span className="text-micro text-ink-3">{item.label}</span>
            <span className={cn("text-h2 font-semibold tabular-nums tracking-tight", item.tone)}>
              {item.value}
            </span>
          </div>
        ))}
      </div>

      {/* On-Duty Agents Live Strip */}
      {onDuty.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2.5">
          {onDuty.map((ag) => {
            const active = ag.active_incidents > 0;
            const selected = selectedAgentId === ag.agent_id;
            return (
              <button
                key={ag.agent_id}
                type="button"
                onClick={() => setSelectedAgentId(selected ? "" : ag.agent_id)}
                className={cn(
                  "group flex items-center gap-2.5 rounded-2xl border px-3 py-2 text-left transition-all duration-200 hover:-translate-y-0.5",
                  selected
                    ? "border-brand bg-brand/6 shadow-sm ring-1 ring-brand/20"
                    : active
                      ? "border-terra-200 bg-terra-50/50"
                      : "border-line bg-surface hover:border-brand/35",
                )}
              >
                <div className="ops-beacon-wrap">
                  {active ? <span className="ops-beacon-ring text-terra" aria-hidden="true" /> : null}
                  <AgentAvatar
                    who={agentWho(ag.agent_id)}
                    size={30}
                    state={dutyPresence(ag.live_state)}
                    name={ag.agent_name}
                    showRing={active}
                  />
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-1.5">
                    <span className="max-w-[120px] truncate text-small font-semibold text-ink">{ag.agent_name}</span>
                    <Pill tone={active ? "warn" : ag.agent_enabled ? "ok" : "neutral"} size="sm">
                      {t(`ops.duty.${ag.live_state}`)}
                    </Pill>
                  </div>
                  <div className="mt-0.5 flex items-center gap-2 text-micro tabular-nums text-ink-4">
                    <span>{t("ops.guardedCount", { count: ag.guarded_count })}</span>
                    <span>·</span>
                    <span>{t("ops.actionsCount", { count: ag.actions_24h })}</span>
                  </div>
                </div>
              </button>
            );
          })}
          {selectedAgentId ? (
            <Button size="sm" variant="ghost" onClick={() => setSelectedAgentId("")}>
              {t("common.all")}
            </Button>
          ) : null}
        </div>
      ) : null}

      {/* View Switcher */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented<OpsSubTab>
          value={subTab}
          onValueChange={setSubTab}
          label={t("ops.tab")}
          options={[
            { value: "incidents", label: `${t("ops.view.incidents")} (${incidents.length})` },
            { value: "actions", label: `${t("ops.view.actions")} (${actions.length})` },
            { value: "coverage", label: `${t("ops.view.coverage")} (${assignments.length})` },
          ]}
        />
      </div>

      {loading && !overview ? (
        <div className="grid place-items-center py-12">
          <MosaicSpinner size={24} />
        </div>
      ) : null}

      {/* Incidents Timeline */}
      {!loading && subTab === "incidents" ? (
        incidents.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-line py-14 text-center">
            <Bot className="h-7 w-7 text-ink-4" aria-hidden="true" />
            <span className="text-small font-medium text-ink-2">{t("ops.empty.incidents")}</span>
          </div>
        ) : (
          <div className="flex flex-col gap-2">
            {incidents.map((inc) => {
              const active = isIncidentActive(inc.state);
              return (
                <button
                  key={inc.id}
                  type="button"
                  onClick={() => setOpenIncidentId(inc.id)}
                  className={cn(
                    "group flex items-center justify-between gap-4 rounded-xl border px-4 py-3 text-left transition-all duration-150 hover:border-brand/35 hover:shadow-xs",
                    active ? "border-terra-200 bg-terra-50/35" : "border-line bg-surface",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <AgentAvatar
                      who={agentWho(inc.agent_id)}
                      size={32}
                      state={incidentPresence(inc.state)}
                      name={inc.agent_name}
                      showRing={active}
                    />
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-small font-semibold text-ink">{inc.title}</span>
                        <Pill tone={incidentTone(inc.state)} size="sm">
                          {t(`ops.state.${inc.state}`)}
                        </Pill>
                        <Tag>{t(`ops.object.${inc.object_kind}`)}</Tag>
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-micro text-ink-3">
                        <span>{inc.agent_name}</span>
                        <span>·</span>
                        <span className="inline-flex items-center gap-1 tabular-nums">
                          <Zap className="h-3 w-3 text-terra" aria-hidden="true" />
                          {t("ops.actionsCount", { count: inc.actions_count })}
                        </span>
                        <span>·</span>
                        <span className="text-ink-4">{format.relative(inc.started_at)}</span>
                      </div>
                    </div>
                  </div>
                  <ChevronRight className="h-4 w-4 flex-none text-ink-4 transition-transform group-hover:translate-x-0.5 group-hover:text-ink" aria-hidden="true" />
                </button>
              );
            })}
          </div>
        )
      ) : null}

      {/* Full Agent Action Audit Log */}
      {!loading && subTab === "actions" ? (
        actions.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-line py-14 text-center">
            <ShieldCheck className="h-7 w-7 text-ink-4" aria-hidden="true" />
            <span className="text-small font-medium text-ink-2">{t("ops.empty.actions")}</span>
          </div>
        ) : (
          <div className="divide-y divide-line rounded-xl border border-line bg-surface">
            {actions.map((act) => {
              const targetHref = objectDetailRoute(act.object_kind, act.object_id);
              return (
                <div
                  key={act.id}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 transition-colors hover:bg-surface-2/50"
                >
                  <div className="flex min-w-0 items-center gap-3">
                    {act.outcome === "succeeded" ? (
                      <CheckCircle2 className="h-4 w-4 flex-none text-ok" aria-hidden="true" />
                    ) : act.outcome === "awaiting_approval" ? (
                      <ShieldQuestion className="h-4 w-4 flex-none text-warn" aria-hidden="true" />
                    ) : (
                      <XCircle className="h-4 w-4 flex-none text-err" aria-hidden="true" />
                    )}
                    <EntityLink kind="agent" id={act.agent_id} name={act.agent_name} variant="avatar">
                      <AgentAvatar who={agentWho(act.agent_id)} size={26} name={act.agent_name} showRing={false} />
                    </EntityLink>
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="truncate text-small font-medium text-ink">
                          {permissionLabel(t, act.permission_point, act.action_label)}
                        </span>
                        {act.object_name ? (
                          <button
                            type="button"
                            disabled={!targetHref}
                            onClick={() => targetHref && navigate(targetHref)}
                            className="truncate text-micro font-medium text-brand hover:underline disabled:no-underline"
                          >
                            {act.object_name}
                          </button>
                        ) : null}
                      </div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-2 text-micro text-ink-4">
                        <EntityLink kind="agent" id={act.agent_id} name={act.agent_name} />
                        {act.duration_ms > 0 ? <span className="font-mono tabular-nums">{act.duration_ms}ms</span> : null}
                      </div>
                    </div>
                  </div>
                  <div className="flex flex-none items-center gap-2">
                    <Pill tone={act.auth_mode === "pregranted" ? "ok" : "info"} size="sm">
                      {t(`ops.authMode.${act.auth_mode}`)}
                    </Pill>
                    {act.incident_id ? (
                      <Button size="sm" variant="ghost" onClick={() => setOpenIncidentId(act.incident_id!)}>
                        <Activity className="ic" aria-hidden="true" />
                        {t("ops.replay.open")}
                      </Button>
                    ) : null}
                    <span className="text-micro text-ink-4">{format.relative(act.created_at)}</span>
                  </div>
                </div>
              );
            })}
          </div>
        )
      ) : null}

      {/* Coverage Matrix */}
      {!loading && subTab === "coverage" ? (
        assignments.length === 0 ? (
          <div className="flex flex-col items-center justify-center gap-2 rounded-2xl border border-dashed border-line py-14 text-center">
            <Radar className="h-7 w-7 text-ink-4" aria-hidden="true" />
            <span className="text-small font-medium text-ink-2">{t("ops.empty.coverage")}</span>
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 desk:grid-cols-2">
            {assignments.map((assign) => {
              const active = isIncidentActive(assign.active_incident?.state);
              const href = objectDetailRoute(assign.object_kind, assign.object_id);
              const pKey = `${assign.object_kind}:${assign.object_id}`;
              return (
                <div
                  key={assign.id}
                  className={cn(
                    "flex flex-wrap items-center justify-between gap-3 rounded-xl border p-3.5 transition-all hover:border-brand/35",
                    active ? "border-terra-200 bg-terra-50/40" : "border-line bg-surface",
                  )}
                >
                  <div className="flex min-w-0 items-center gap-3">
                    <EntityLink kind="agent" id={assign.agent_id} name={assign.agent_name} variant="avatar">
                      <AgentAvatar
                        who={agentWho(assign.agent_id)}
                        size={34}
                        state={active ? incidentPresence(assign.active_incident?.state) : "done"}
                        name={assign.agent_name}
                        showRing={active}
                      />
                    </EntityLink>
                    <div className="min-w-0">
                      <div className="flex items-center gap-1.5">
                        <Tag>{t(`ops.object.${assign.object_kind}`)}</Tag>
                        <button
                          type="button"
                          onClick={() => href && navigate(href)}
                          className="truncate text-small font-semibold text-ink hover:text-brand hover:underline"
                        >
                          {assign.object_name || assign.object_id.slice(0, 8)}
                        </button>
                      </div>
                      <div className="mt-1 flex flex-wrap items-center gap-2 text-micro text-ink-3">
                        <EntityLink kind="agent" id={assign.agent_id} name={assign.agent_name} />
                        <span>·</span>
                        <span>{t(`ops.mode.${assign.autonomy_mode}`)}</span>
                        <span>·</span>
                        <span className="tabular-nums">
                          {assign.granted_permissions?.length ?? 0}/{assign.relevant_permissions?.length ?? 0}
                        </span>
                      </div>
                    </div>
                  </div>

                  <div className="flex flex-none items-center gap-1.5">
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={patrollingKey === pKey}
                      onClick={() => void runPatrol(assign)}
                    >
                      <Radar className={cn("ic", patrollingKey === pKey && "animate-spin")} aria-hidden="true" />
                      {t("ops.patrolShort")}
                    </Button>
                    {href ? (
                      <Button size="icon" variant="ghost" onClick={() => navigate(href)} title={assign.object_name}>
                        <ExternalLink className="h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    ) : null}
                  </div>
                </div>
              );
            })}
          </div>
        )
      ) : null}

      <OpsIncidentDrawer incidentId={openIncidentId} onClose={() => setOpenIncidentId(null)} />
    </div>
  );
}
