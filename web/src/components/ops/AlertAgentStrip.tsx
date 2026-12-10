import { useCallback, useEffect, useState } from "react";
import { ChevronRight, RotateCw, Sparkles, Zap } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { agentWho } from "@/lib/agentIdentity";
import type { AlertEvent } from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  dispatchAlertToAgent,
  getOpsObjectDetail,
  isIncidentActive,
  listOpsIncidents,
  notifyOpsChanged,
  type OpsIncident,
  type OpsObjectKind,
  type OpsResolvedAssignment,
} from "@/lib/ops";
import { useSession } from "@/lib/session";
import { incidentPresence, incidentTone, OpsIncidentDrawer } from "./OpsIncidentDrawer";

const ASSIGNABLE_SCOPES = new Set<OpsObjectKind>(["machine", "cluster", "environment", "app", "project"]);

/**
 * Compact live agent status strip embedded inside AlertDetailSheet:
 * shows active autonomous triage progress, replay trigger, or one-click dispatch to the responsible agent.
 */
export function AlertAgentStrip({ event }: { event: AlertEvent }) {
  const { t } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [incident, setIncident] = useState<OpsIncident | null>(null);
  const [resolved, setResolved] = useState<OpsResolvedAssignment | null>(null);
  const [dispatching, setDispatching] = useState(false);
  const [replayId, setReplayId] = useState<string | null>(null);

  const validScope = ASSIGNABLE_SCOPES.has(event.scope_kind as OpsObjectKind) && Boolean(event.scope_id);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws || !validScope) return;
      try {
        const [incList, objDetail] = await Promise.all([
          listOpsIncidents(config, ws, { alert_event_id: event.id, limit: 1 }, signal),
          getOpsObjectDetail(config, ws, event.scope_kind as OpsObjectKind, event.scope_id!, signal),
        ]);
        if (signal?.aborted) return;
        setIncident(incList[0] ?? null);
        setResolved(objDetail.resolved);
      } catch {
        // Non-blocking alert enrichment.
      }
    },
    [config, ws, validScope, event.id, event.scope_kind, event.scope_id],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const handleDispatch = async () => {
    if (!ws || dispatching) return;
    setDispatching(true);
    try {
      const created = await dispatchAlertToAgent(config, ws, event.id);
      setIncident(created);
      notifyOpsChanged({ objectKind: event.scope_kind as OpsObjectKind, objectId: event.scope_id });
      toast({ message: t("ops.dispatched") });
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("ops.dispatchFailed"), tone: "error" });
    } finally {
      setDispatching(false);
    }
  };

  if (!validScope || (!incident && !resolved?.assignment)) return null;

  const agentId = incident?.agent_id ?? resolved?.assignment?.agent_id ?? "";
  const agentName = incident?.agent_name ?? resolved?.assignment?.agent_name ?? "";
  const active = isIncidentActive(incident?.state);
  const canRedispatch = Boolean(resolved?.assignment) && (incident?.state === "failed" || incident?.state === "cancelled");
  const progressWidth = !incident
    ? "0%"
    : incident.state === "queued"
      ? "25%"
      : incident.state === "investigating"
        ? "55%"
        : incident.state === "acting" || incident.state === "awaiting_approval"
          ? "78%"
          : "100%";

  return (
    <>
      <div
        className={cn(
          "rounded-xl border p-3 transition-colors",
          active
            ? "border-terra-200 bg-terra-50/55"
            : incident?.state === "resolved"
              ? "border-ok-line bg-ok-bg/45"
              : incident?.state === "failed"
                ? "border-err-line bg-err-bg/35"
                : "border-line bg-surface-2/50",
        )}
      >
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2.5">
            <EntityLink kind="agent" id={agentId} name={agentName} variant="avatar">
              <AgentAvatar
                who={agentWho(agentId)}
                size={30}
                state={incident ? incidentPresence(incident.state) : "idle"}
                name={agentName}
                showRing={active}
              />
            </EntityLink>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <EntityLink kind="agent" id={agentId} name={agentName} className="truncate text-small font-semibold text-ink" />
                {incident ? (
                  <Pill tone={incidentTone(incident.state)} size="sm">
                    {t(`ops.state.${incident.state}`)}
                  </Pill>
                ) : (
                  <Pill tone="ok" size="sm">
                    {t("ops.onDuty")}
                  </Pill>
                )}
              </div>
              {incident ? (
                <div className="mt-0.5 flex items-center gap-2 text-micro text-ink-3">
                  <span className="inline-flex items-center gap-1 tabular-nums">
                    <Zap className="h-3 w-3 text-terra" aria-hidden="true" />
                    {t("ops.actionsCount", { count: incident.actions_count })}
                  </span>
                </div>
              ) : null}
            </div>
          </div>

          <div className="flex flex-none items-center gap-1.5">
            {incident ? (
              <>
                {canRedispatch ? (
                  <Button size="sm" variant="primary" disabled={dispatching} onClick={() => void handleDispatch()}>
                    <RotateCw className={cn("ic", dispatching && "animate-spin")} aria-hidden="true" />
                    {t("ops.redispatch")}
                  </Button>
                ) : null}
                <Button size="sm" variant="outline" onClick={() => setReplayId(incident.id)}>
                  {t("ops.replay.open")}
                  <ChevronRight className="ic" aria-hidden="true" />
                </Button>
              </>
            ) : (
              <Button size="sm" variant="primary" disabled={dispatching} onClick={() => void handleDispatch()}>
                <Sparkles className="ic" aria-hidden="true" />
                {t("ops.dispatchNow")}
              </Button>
            )}
          </div>
        </div>

        {incident ? (
          <div className="ops-mission-track mt-2.5">
            <div
              className={cn(
                "ops-mission-fill",
                active && "is-live",
                incident.state === "resolved"
                  ? "bg-ok"
                  : incident.state === "failed"
                    ? "bg-err"
                    : incident.state === "awaiting_approval"
                      ? "bg-warn"
                      : "bg-terra",
              )}
              style={{ width: progressWidth }}
            />
          </div>
        ) : null}
      </div>

      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}
