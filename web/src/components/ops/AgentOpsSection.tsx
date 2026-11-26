import { useCallback, useEffect, useState } from "react";
import { ChevronRight, ShieldCheck, Zap } from "lucide-react";

import { SectionCard } from "@/components/shell/ModulePage";
import { Pill } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import {
  isIncidentActive,
  listOpsActions,
  listOpsAssignments,
  listOpsIncidents,
  objectDetailRoute,
  subscribeOpsChanges,
  type OpsActionRecord,
  type OpsAssignment,
  type OpsIncident,
} from "@/lib/ops";
import { permissionLabel } from "@/lib/permissions";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { incidentTone, OpsIncidentDrawer } from "./OpsIncidentDrawer";

/**
 * Displays the objects an agent is responsible for guarding along with its recent autonomous ops records.
 */
export function AgentOpsSection({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const format = useFormat();
  const { config } = useSession();
  const ws = config.workspaceId ?? "";

  const [assignments, setAssignments] = useState<OpsAssignment[]>([]);
  const [incidents, setIncidents] = useState<OpsIncident[]>([]);
  const [actions, setActions] = useState<OpsActionRecord[]>([]);
  const [replayId, setReplayId] = useState<string | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws || !agentId) return;
      try {
        const [a, inc, act] = await Promise.all([
          listOpsAssignments(config, ws, { agent_id: agentId }, signal),
          listOpsIncidents(config, ws, { agent_id: agentId, limit: 6 }, signal),
          listOpsActions(config, ws, { agent_id: agentId, limit: 6 }, signal),
        ]);
        if (signal?.aborted) return;
        setAssignments(a);
        setIncidents(inc);
        setActions(act);
      } catch {
        // Non-blocking agent detail panel.
      }
    },
    [config, ws, agentId],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    return subscribeOpsChanges(() => {
      void load();
    });
  }, [load]);

  if (assignments.length === 0 && incidents.length === 0 && actions.length === 0) {
    return null;
  }

  return (
    <>
      <SectionCard
        title={t("ops.agentGuardedTitle")}
        count={assignments.length}
      >
        <div className="flex flex-col gap-3">
          {assignments.length > 0 ? (
            <div className="flex flex-wrap gap-2">
              {assignments.map((item) => {
                const href = objectDetailRoute(item.object_kind, item.object_id);
                const live = isIncidentActive(item.active_incident?.state);
                return (
                  <button
                    key={item.id}
                    type="button"
                    onClick={() => href && navigate(href)}
                    className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2/60 px-2.5 py-1 text-micro font-medium text-ink transition-colors hover:border-brand/40 hover:bg-surface"
                  >
                    <span
                      className={live ? "size-2 animate-pulse-dot rounded-full bg-terra" : "size-1.5 rounded-full bg-ok"}
                      aria-hidden="true"
                    />
                    <span className="text-ink-3">{t(`ops.object.${item.object_kind}`)}</span>
                    <span className="max-w-[140px] truncate">{item.object_name || item.object_id.slice(0, 8)}</span>
                  </button>
                );
              })}
            </div>
          ) : null}

          {incidents.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              {incidents.slice(0, 4).map((inc) => (
                <button
                  key={inc.id}
                  type="button"
                  onClick={() => setReplayId(inc.id)}
                  className="flex items-center justify-between gap-2 rounded-xl border border-line bg-surface px-3 py-2 text-left transition-colors hover:border-brand/35"
                >
                  <div className="min-w-0">
                    <span className="block truncate text-small font-medium text-ink">{inc.title}</span>
                    <span className="block text-micro text-ink-4">
                      {format.relative(inc.started_at)} · {t("ops.actionsCount", { count: inc.actions_count })}
                    </span>
                  </div>
                  <div className="flex flex-none items-center gap-1.5">
                    <Pill tone={incidentTone(inc.state)} size="sm">
                      {t(`ops.state.${inc.state}`)}
                    </Pill>
                    <ChevronRight className="h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
                  </div>
                </button>
              ))}
            </div>
          ) : actions.length > 0 ? (
            <div className="flex flex-col gap-1.5">
              {actions.slice(0, 4).map((act) => (
                <div
                  key={act.id}
                  className="flex items-center justify-between gap-2 rounded-xl border border-line bg-surface px-3 py-2 text-micro"
                >
                  <div className="flex min-w-0 items-center gap-2">
                    {act.auth_mode === "pregranted" ? (
                      <Zap className="h-3.5 w-3.5 flex-none text-terra" aria-hidden="true" />
                    ) : (
                      <ShieldCheck className="h-3.5 w-3.5 flex-none text-info" aria-hidden="true" />
                    )}
                    <span className="truncate font-medium text-ink">
                      {permissionLabel(t, act.permission_point, act.action_label)}
                    </span>
                    {act.object_name ? <span className="truncate text-ink-3">{act.object_name}</span> : null}
                  </div>
                  <span className="flex-none text-ink-4">{format.relative(act.created_at)}</span>
                </div>
              ))}
            </div>
          ) : null}
        </div>
      </SectionCard>

      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}
