import { memo, useCallback, useEffect, useMemo, useState } from "react";
import { Bot, ExternalLink, Radar, ShieldCheck } from "lucide-react";
import { Segmented } from "@/components/ui/segmented";
import { getOpsOverview, listOpsActions, listOpsAssignments, listOpsIncidents, triggerOpsPatrol, type OpsActionRecord, type OpsAssignment, type OpsIncident, type OpsOverview } from "@/lib/ops";
import { OpsIncidentDrawer } from "./OpsIncidentDrawer";
import { Button, cn, dutyPresence, EntityLink, ErrorNotice, incidentPresence, isIncidentActive, navigate, objectDetailRoute, OpsActionRow, OpsAgentAvatar, OpsEmptyState, OpsIncidentRow, OpsLoading, OpsPatrolButton, OpsRow, Pill, Tag, useI18n, useOpsAction, useOpsQuery } from "./opsShared";

type OpsSubTab = "incidents" | "actions" | "coverage";
const EMPTY = { overview: null as OpsOverview | null, incidents: [] as OpsIncident[], actions: [] as OpsActionRecord[], assignments: [] as OpsAssignment[] };

/** Autonomous Ops Workbench showing on-duty agents, incident replay, action audit log, and guarded coverage. */
export function AutoOpsView({ initialIncidentId, refreshTick = 0 }: { initialIncidentId?: string; refreshTick?: number }) {
  const { t } = useI18n();
  const [subTab, setSubTab] = useState<OpsSubTab>("incidents");
  const [selectedAgentId, setSelectedAgentId] = useState("");
  const [openIncidentId, setOpenIncidentId] = useState<string | null>(initialIncidentId ?? null);
  useEffect(() => { if (initialIncidentId) setOpenIncidentId(initialIncidentId); }, [initialIncidentId]);

  const { data: { overview, incidents, actions, assignments }, loading, failure, reload, config, ws } = useOpsQuery(`${selectedAgentId}:${refreshTick}`, async (cfg, workspaceId, sig) => {
    const f = { agent_id: selectedAgentId || undefined };
    const [ov, inc, act, asg] = await Promise.all([getOpsOverview(cfg, workspaceId, sig), listOpsIncidents(cfg, workspaceId, { ...f, limit: 60 }, sig), listOpsActions(cfg, workspaceId, { ...f, limit: 80 }, sig), listOpsAssignments(cfg, workspaceId, f, sig)]);
    return { overview: ov, incidents: inc, actions: act, assignments: asg };
  }, { initial: EMPTY, subscribe: true });
  const { busy: patrollingKey, run } = useOpsAction(ws, "ops.dispatchFailed");
  const runPatrol = useCallback((a: OpsAssignment) => void run(`${a.object_kind}:${a.object_id}`, () => triggerOpsPatrol(config, ws, a.object_kind, a.object_id), "ops.patrolStarted", (c) => { void reload(); setOpenIncidentId(c.id); }), [config, ws, run, reload]);

  const onDuty = overview?.on_duty_agents ?? [];
  const kpis = useMemo(() => [
    [t("ops.kpi.guarded"), overview?.assigned_objects ?? 0, "text-ink"],
    [t("ops.kpi.activeIncidents"), overview?.active_incidents ?? 0, (overview?.active_incidents ?? 0) > 0 ? "text-terra" : "text-ink"],
    [t("ops.kpi.resolved24h"), overview?.resolved_incidents_24h ?? 0, "text-ok"],
    [t("ops.kpi.actions24h"), overview?.autonomous_actions_24h ?? 0, "text-brand"],
  ] as const, [overview, t]);
  return (
    <div className="flex flex-col gap-5">
      {failure && <ErrorNotice failure={failure} onRetry={() => void reload()} />}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {kpis.map(([label, value, tone]) => <div key={label} className="flex flex-col gap-1 rounded-xl border border-line bg-surface px-4 py-3 transition-colors hover:border-brand/25"><span className="text-micro text-ink-3">{label}</span><span className={cn("text-h2 font-semibold tabular-nums tracking-tight", tone)}>{value}</span></div>)}
      </div>
      {onDuty.length > 0 && (
        <div className="flex flex-wrap items-center gap-2.5">
          {onDuty.map((ag) => {
            const active = ag.active_incidents > 0;
            const selected = selectedAgentId === ag.agent_id;
            return (
              <OpsRow
                key={ag.agent_id} as="button" onClick={() => setSelectedAgentId(selected ? "" : ag.agent_id)}
                className={cn("group rounded-2xl border px-3 py-2 text-left transition-all duration-200 hover:-translate-y-0.5", selected ? "border-brand bg-brand/6 shadow-sm ring-1 ring-brand/20" : active ? "border-terra-200 bg-terra-50/50" : "border-line bg-surface hover:border-brand/35")}
                leading={<div className="ops-beacon-wrap">{active && <span className="ops-beacon-ring text-terra" aria-hidden="true" />}<OpsAgentAvatar id={ag.agent_id} name={ag.agent_name} size={30} state={dutyPresence(ag.live_state)} showRing={active} /></div>}
                title={<><span className="max-w-[120px] truncate text-small font-semibold text-ink">{ag.agent_name}</span><Pill tone={active ? "warn" : ag.agent_enabled ? "ok" : "neutral"} size="sm">{t(`ops.duty.${ag.live_state}`)}</Pill></>}
                meta={<span className="tabular-nums">{t("ops.guardedCount", { count: ag.guarded_count })} · {t("ops.actionsCount", { count: ag.actions_24h })}</span>}
              />
            );
          })}
          {selectedAgentId && <Button size="sm" variant="ghost" onClick={() => setSelectedAgentId("")}>{t("common.all")}</Button>}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <Segmented<OpsSubTab> value={subTab} onValueChange={setSubTab} label={t("ops.tab")} options={[{ value: "incidents", label: `${t("ops.view.incidents")} (${incidents.length})` }, { value: "actions", label: `${t("ops.view.actions")} (${actions.length})` }, { value: "coverage", label: `${t("ops.view.coverage")} (${assignments.length})` }]} />
      </div>
      {loading && !overview ? <OpsLoading /> : !loading && (
        subTab === "incidents" ? (incidents.length === 0 ? <OpsEmptyState icon={Bot} text={t("ops.empty.incidents")} /> : <div className="flex flex-col gap-2">{incidents.map((inc) => <OpsIncidentRow key={inc.id} incident={inc} variant="full" onOpen={setOpenIncidentId} />)}</div>)
          : subTab === "actions" ? (actions.length === 0 ? <OpsEmptyState icon={ShieldCheck} text={t("ops.empty.actions")} /> : <div className="divide-y divide-line rounded-xl border border-line bg-surface">{actions.map((act) => <OpsActionRow key={act.id} action={act} variant="audit" onOpenReplay={setOpenIncidentId} />)}</div>)
          : assignments.length === 0 ? <OpsEmptyState icon={Radar} text={t("ops.empty.coverage")} /> : <div className="grid grid-cols-1 gap-3 desk:grid-cols-2">{assignments.map((a) => <CoverageCard key={a.id} assign={a} patrolling={patrollingKey === `${a.object_kind}:${a.object_id}`} onPatrol={runPatrol} />)}</div>
      )}
      <OpsIncidentDrawer incidentId={openIncidentId} onClose={() => setOpenIncidentId(null)} />
    </div>
  );
}

const CoverageCard = memo(function CoverageCard({ assign, patrolling, onPatrol }: { assign: OpsAssignment; patrolling: boolean; onPatrol: (a: OpsAssignment) => void }) {
  const { t } = useI18n();
  const active = isIncidentActive(assign.active_incident?.state);
  const href = objectDetailRoute(assign.object_kind, assign.object_id);
  return (
    <OpsRow
      className={cn("flex-wrap rounded-xl border p-3.5 transition-all hover:border-brand/35", active ? "border-terra-200 bg-terra-50/40" : "border-line bg-surface")} innerClass="gap-3"
      leading={<OpsAgentAvatar id={assign.agent_id} name={assign.agent_name} size={34} state={active ? incidentPresence(assign.active_incident?.state) : "done"} showRing={active} linked />}
      title={<><Tag>{t(`ops.object.${assign.object_kind}`)}</Tag><button type="button" onClick={() => href && navigate(href)} className="truncate text-small font-semibold text-ink hover:text-brand hover:underline">{assign.object_name || assign.object_id.slice(0, 8)}</button></>}
      meta={<><EntityLink kind="agent" id={assign.agent_id} name={assign.agent_name} /><span>·</span><span className="text-ink-3">{t(`ops.mode.${assign.autonomy_mode}`)}</span><span>·</span><span className="tabular-nums text-ink-3">{assign.granted_permissions?.length ?? 0}/{assign.relevant_permissions?.length ?? 0}</span></>}
      trailing={<><OpsPatrolButton busy={patrolling} label={t("ops.patrolShort")} onClick={() => onPatrol(assign)} />{href && <Button size="icon" variant="ghost" onClick={() => navigate(href)} title={assign.object_name}><ExternalLink className="h-3.5 w-3.5" aria-hidden="true" /></Button>}</>}
    />
  );
});
