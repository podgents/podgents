import { type ReactNode, useCallback, useEffect, useState } from "react";
import { Ban, CheckCircle2, ChevronRight, History, ShieldCheck, ShieldQuestion, XCircle } from "lucide-react";

import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import type { EntityKind } from "@/lib/entityRoutes";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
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
      {assignments.length > 0 ? (
        <OpsRailCard
          title={t("ops.agentGuardedTitle")}
          icon={<ShieldCheck className="ic" aria-hidden="true" />}
          tone="bg-sage-100 text-brand-500"
        >
          <div className="flex flex-wrap gap-1.5 px-4 pb-4 pt-2">
            {assignments.map((item) => {
              const href = objectDetailRoute(item.object_kind, item.object_id);
              const live = isIncidentActive(item.active_incident?.state);
              const state = live && item.active_incident ? t(`ops.state.${item.active_incident.state}`) : "";
              return (
                <button
                  key={item.id}
                  type="button"
                  disabled={!href}
                  title={state ? `${t(`ops.object.${item.object_kind}`)} · ${state}` : undefined}
                  onClick={() => href && navigate(href)}
                  className="inline-flex max-w-full items-center gap-1.5 rounded-lg border border-line bg-surface px-2 py-1 text-micro font-medium transition-colors hover:border-brand/40 hover:bg-surface-2/60 focus-visible:outline-none focus-visible:shadow-ring disabled:cursor-default disabled:hover:border-line disabled:hover:bg-surface"
                >
                  <span
                    className={cn(
                      "size-1.5 flex-none rounded-full",
                      live ? "animate-pulse-dot bg-terra" : "bg-ok",
                    )}
                    aria-hidden="true"
                  />
                  <span className="flex-none text-ink-4">{t(`ops.object.${item.object_kind}`)}</span>
                  <span className="truncate text-ink">{item.object_name || item.object_id.slice(0, 8)}</span>
                </button>
              );
            })}
          </div>
        </OpsRailCard>
      ) : null}

      {incidents.length > 0 || actions.length > 0 ? (
        <OpsRailCard
          title={t("ops.recentActivity")}
          icon={<History className="ic" aria-hidden="true" />}
          tone="bg-info-bg text-info"
        >
          <div className="mt-1 flex flex-col divide-y divide-line-soft px-4 pb-3">
            {incidents.length > 0
              ? incidents.slice(0, 4).map((inc) => (
                  <button
                    key={inc.id}
                    type="button"
                    onClick={() => setReplayId(inc.id)}
                    className="group flex w-full items-center gap-2 py-2.5 text-left focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    <span className="min-w-0 flex-1">
                      <span className="block truncate text-small font-medium text-ink transition-colors group-hover:text-brand">
                        {inc.title}
                      </span>
                      <span className="mt-0.5 block text-micro text-ink-4">
                        {format.relative(inc.started_at)} · {t("ops.actionsCount", { count: inc.actions_count })}
                      </span>
                    </span>
                    <Pill tone={incidentTone(inc.state)} size="sm">
                      {t(`ops.state.${inc.state}`)}
                    </Pill>
                    <ChevronRight className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                  </button>
                ))
              : actions.slice(0, 4).map((act) => {
                  const outcome = act.outcome;
                  const Icon =
                    outcome === "succeeded"
                      ? CheckCircle2
                      : outcome === "awaiting_approval"
                        ? ShieldQuestion
                        : outcome === "denied"
                          ? Ban
                          : XCircle;
                  const tone =
                    outcome === "succeeded"
                      ? "text-ok"
                      : outcome === "awaiting_approval"
                        ? "text-warn"
                        : outcome === "denied"
                          ? "text-ink-3"
                          : "text-err";
                  return (
                    <div key={act.id} className="flex items-center gap-2 py-2.5">
                      <Icon className={cn("h-3.5 w-3.5 flex-none", tone)} aria-hidden="true" />
                      <span className="min-w-0 flex-1 truncate text-small">
                        <span className="font-medium text-ink">
                          {permissionLabel(t, act.permission_point, act.action_label)}
                        </span>
                        {act.object_name ? (
                          act.object_kind && act.object_id ? (
                            <>
                              <span className="text-ink-4"> · </span>
                              <EntityLink
                                kind={act.object_kind as EntityKind}
                                id={act.object_id}
                                name={act.object_name}
                                className="text-ink-3"
                              />
                            </>
                          ) : (
                            <span className="text-ink-4"> · {act.object_name}</span>
                          )
                        ) : null}
                      </span>
                      <span className="flex-none text-micro text-ink-4">{format.relative(act.created_at)}</span>
                    </div>
                  );
                })}
          </div>
        </OpsRailCard>
      ) : null}

      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}

/** Section card shared with the other agent rail panels: small icon tile, title, then the content. */
function OpsRailCard({
  title,
  icon,
  tone,
  children,
}: {
  title: string;
  icon: ReactNode;
  tone: string;
  children: ReactNode;
}) {
  return (
    <section className="rounded-xl border border-line bg-surface" aria-label={title}>
      <header className="flex items-center gap-2.5 px-4 pt-3.5">
        <span className={cn("grid size-7 place-items-center rounded-[8px]", tone)}>{icon}</span>
        <h2 className="m-0 text-base-lg font-semibold text-ink">{title}</h2>
      </header>
      {children}
    </section>
  );
}
