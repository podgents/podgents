import { useState } from "react";
import { ChevronRight, RotateCw, Sparkles, Zap } from "lucide-react";
import type { AlertEvent } from "@/lib/alerting";
import { dispatchAlertToAgent, getOpsObjectDetail, listOpsIncidents, notifyOpsChanged, type OpsIncident, type OpsObjectKind, type OpsResolvedAssignment } from "@/lib/ops";
import { OpsIncidentDrawer } from "./OpsIncidentDrawer";
import { Button, cn, EntityLink, incidentPresence, incidentSurfaceClass, incidentTone, isIncidentActive, OpsAgentAvatar, OpsMissionBar, OpsRow, Pill, useI18n, useOpsAction, useOpsQuery } from "./opsShared";

const SCOPES = new Set<OpsObjectKind>(["machine", "cluster", "environment", "app", "project"]);
const EMPTY = { incident: null as OpsIncident | null, resolved: null as OpsResolvedAssignment | null };

/** Compact live agent status strip embedded inside AlertDetailSheet. */
export function AlertAgentStrip({ event }: { event: AlertEvent }) {
  const { t } = useI18n();
  const [replayId, setReplayId] = useState<string | null>(null);
  const validScope = SCOPES.has(event.scope_kind as OpsObjectKind) && Boolean(event.scope_id);
  const { data: { incident, resolved }, setData, config, ws } = useOpsQuery(`${event.id}:${event.scope_kind}:${event.scope_id ?? ""}`, async (cfg, workspaceId, sig) => {
    const [incList, objDetail] = await Promise.all([listOpsIncidents(cfg, workspaceId, { alert_event_id: event.id, limit: 1 }, sig), getOpsObjectDetail(cfg, workspaceId, event.scope_kind as OpsObjectKind, event.scope_id!, sig)]);
    return { incident: incList[0] ?? null, resolved: objDetail.resolved };
  }, { initial: EMPTY, enabled: validScope });
  const { busy, run } = useOpsAction(ws, "ops.dispatchFailed");
  const dispatch = () => void run("dispatch", () => dispatchAlertToAgent(config, ws, event.id), "ops.dispatched", (created) => {
    setData((prev) => ({ ...prev, incident: created }));
    notifyOpsChanged({ objectKind: event.scope_kind as OpsObjectKind, objectId: event.scope_id });
  });
  if (!validScope || (!incident && !resolved?.assignment)) return null;
  const agentId = incident?.agent_id ?? resolved?.assignment?.agent_id ?? "";
  const agentName = incident?.agent_name ?? resolved?.assignment?.agent_name ?? "";
  const active = isIncidentActive(incident?.state);
  const canRedispatch = Boolean(resolved?.assignment) && (incident?.state === "failed" || incident?.state === "cancelled");
  return (
    <>
      <div className={cn("rounded-xl border p-3 transition-colors", incidentSurfaceClass(incident?.state, "border-line bg-surface-2/50", "bg-err-bg/35"))}>
        <OpsRow
          className="flex-wrap"
          leading={<OpsAgentAvatar id={agentId} name={agentName} size={30} state={incident ? incidentPresence(incident.state) : "idle"} showRing={active} linked />}
          title={<><EntityLink kind="agent" id={agentId} name={agentName} className="truncate text-small font-semibold text-ink" /><Pill tone={incident ? incidentTone(incident.state) : "ok"} size="sm">{incident ? t(`ops.state.${incident.state}`) : t("ops.onDuty")}</Pill></>}
          meta={incident && <span className="inline-flex items-center gap-1 tabular-nums text-ink-3"><Zap className="h-3 w-3 text-terra" aria-hidden="true" />{t("ops.actionsCount", { count: incident.actions_count })}</span>}
          trailing={incident
            ? <>{canRedispatch && <Button size="sm" variant="primary" disabled={Boolean(busy)} onClick={dispatch}><RotateCw className={cn("ic", busy && "animate-spin")} aria-hidden="true" />{t("ops.redispatch")}</Button>}<Button size="sm" variant="outline" onClick={() => setReplayId(incident.id)}>{t("ops.replay.open")}<ChevronRight className="ic" aria-hidden="true" /></Button></>
            : <Button size="sm" variant="primary" disabled={Boolean(busy)} onClick={dispatch}><Sparkles className="ic" aria-hidden="true" />{t("ops.dispatchNow")}</Button>}
        />
        {incident && <OpsMissionBar state={incident.state} className="mt-2.5" />}
      </div>
      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}
