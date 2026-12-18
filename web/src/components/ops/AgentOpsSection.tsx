import { type ReactNode, useState } from "react";
import { History, ShieldCheck } from "lucide-react";
import { listOpsActions, listOpsAssignments, listOpsIncidents, type OpsActionRecord, type OpsAssignment, type OpsIncident } from "@/lib/ops";
import { OpsIncidentDrawer } from "./OpsIncidentDrawer";
import { cn, isIncidentActive, navigate, objectDetailRoute, OpsActionRow, OpsIncidentRow, useI18n, useOpsQuery } from "./opsShared";

const EMPTY = { assignments: [] as OpsAssignment[], incidents: [] as OpsIncident[], actions: [] as OpsActionRecord[] };
const RailCard = ({ title, icon, tone, children }: { title: string; icon: ReactNode; tone: string; children: ReactNode }) => (
  <section className="rounded-xl border border-line bg-surface" aria-label={title}>
    <header className="flex items-center gap-2.5 px-4 pt-3.5"><span className={cn("grid size-7 place-items-center rounded-[8px]", tone)}>{icon}</span><h2 className="m-0 text-base-lg font-semibold text-ink">{title}</h2></header>
    {children}
  </section>
);

/** Displays the objects an agent guards along with its recent autonomous ops records. */
export function AgentOpsSection({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const [replayId, setReplayId] = useState<string | null>(null);
  const { data: { assignments, incidents, actions } } = useOpsQuery(agentId, async (cfg, ws, sig) => {
    const [a, i, ac] = await Promise.all([listOpsAssignments(cfg, ws, { agent_id: agentId }, sig), listOpsIncidents(cfg, ws, { agent_id: agentId, limit: 6 }, sig), listOpsActions(cfg, ws, { agent_id: agentId, limit: 6 }, sig)]);
    return { assignments: a, incidents: i, actions: ac };
  }, { initial: EMPTY, enabled: Boolean(agentId), subscribe: true });
  if (!assignments.length && !incidents.length && !actions.length) return null;
  return (
    <>
      {assignments.length > 0 && (
        <RailCard title={t("ops.agentGuardedTitle")} icon={<ShieldCheck className="ic" aria-hidden="true" />} tone="bg-sage-100 text-brand-500">
          <div className="flex flex-wrap gap-1.5 px-4 pb-4 pt-2">
            {assignments.map((item) => {
              const href = objectDetailRoute(item.object_kind, item.object_id);
              const live = isIncidentActive(item.active_incident?.state);
              const st = live && item.active_incident ? t(`ops.state.${item.active_incident.state}`) : "";
              return (
                <button key={item.id} type="button" disabled={!href} title={st ? `${t(`ops.object.${item.object_kind}`)} · ${st}` : undefined} onClick={() => href && navigate(href)} className="inline-flex max-w-full items-center gap-1.5 rounded-lg border border-line bg-surface px-2 py-1 text-micro font-medium transition-colors hover:border-brand/40 hover:bg-surface-2/60 focus-visible:outline-none focus-visible:shadow-ring disabled:cursor-default disabled:hover:border-line disabled:hover:bg-surface">
                  <span className={cn("size-1.5 flex-none rounded-full", live ? "animate-pulse-dot bg-terra" : "bg-ok")} aria-hidden="true" /><span className="flex-none text-ink-4">{t(`ops.object.${item.object_kind}`)}</span><span className="truncate text-ink">{item.object_name || item.object_id.slice(0, 8)}</span>
                </button>
              );
            })}
          </div>
        </RailCard>
      )}
      {(incidents.length > 0 || actions.length > 0) && (
        <RailCard title={t("ops.recentActivity")} icon={<History className="ic" aria-hidden="true" />} tone="bg-info-bg text-info">
          <div className="mt-1 flex flex-col divide-y divide-line-soft px-4 pb-3">
            {incidents.length > 0 ? incidents.slice(0, 4).map((inc) => <OpsIncidentRow key={inc.id} incident={inc} variant="compact" onOpen={setReplayId} />) : actions.slice(0, 4).map((act) => <OpsActionRow key={act.id} action={act} variant="rail" />)}
          </div>
        </RailCard>
      )}
      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}
