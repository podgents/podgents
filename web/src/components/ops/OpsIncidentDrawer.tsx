import { useCallback, useEffect, useState } from "react";
import {
  Activity,
  CheckCircle2,
  Clock,
  ExternalLink,
  MessageSquare,
  ShieldCheck,
  ShieldQuestion,
  Sparkles,
  XCircle,
  Zap,
} from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { GentFigure } from "@/components/gent/GentFigure";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ErrorNotice } from "@/components/ErrorNotice";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, Tag } from "@/components/ui/pill";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  getOpsIncidentDetail,
  isIncidentActive,
  objectDetailRoute,
  type OpsActionRecord,
  type OpsIncident,
  type OpsIncidentState,
} from "@/lib/ops";
import { permissionLabel } from "@/lib/permissions";
import type { PresenceState } from "@/lib/presence";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

export function incidentPresence(state?: OpsIncidentState): PresenceState {
  switch (state) {
    case "queued":
    case "investigating":
      return "thinking";
    case "acting":
      return "working";
    case "awaiting_approval":
      return "waiting";
    case "resolved":
      return "done";
    case "failed":
      return "error";
    default:
      return "idle";
  }
}

export function incidentTone(state?: OpsIncidentState): "ok" | "warn" | "err" | "info" | "neutral" {
  switch (state) {
    case "resolved":
      return "ok";
    case "awaiting_approval":
      return "warn";
    case "failed":
      return "err";
    case "queued":
    case "investigating":
    case "acting":
      return "info";
    default:
      return "neutral";
  }
}

function figureMood(state?: OpsIncidentState) {
  switch (state) {
    case "acting":
      return { expression: "working" as const, prop: "wrench" as const, pose: "idle" as const, animation: "working" as const };
    case "queued":
    case "investigating":
      return { expression: "thinking" as const, prop: "magnifier" as const, pose: "idle" as const, animation: "thinking" as const };
    case "awaiting_approval":
      return { expression: "worried" as const, prop: "lock" as const, pose: "idle" as const, animation: "waiting" as const };
    case "resolved":
      return { expression: "happy" as const, prop: "spark" as const, pose: "wave" as const, animation: "done" as const };
    case "failed":
      return { expression: "error" as const, prop: "flag" as const, pose: "idle" as const, animation: "error" as const };
    default:
      return { expression: "calm" as const, prop: "" as const, pose: "idle" as const, animation: "" as const };
  }
}

function ActionOutcomeIcon({ outcome }: { outcome: OpsActionRecord["outcome"] }) {
  switch (outcome) {
    case "succeeded":
      return <CheckCircle2 className="h-4 w-4 text-ok" aria-hidden="true" />;
    case "awaiting_approval":
      return <ShieldQuestion className="h-4 w-4 text-warn" aria-hidden="true" />;
    case "failed":
    case "denied":
      return <XCircle className="h-4 w-4 text-err" aria-hidden="true" />;
  }
}

/**
 * Full-fidelity replay drawer for one autonomous ops incident:
 * live Gent hero, resolution summary, and chronological timeline of every platform action taken.
 */
export function OpsIncidentDrawer({
  incidentId,
  onClose,
}: {
  incidentId: string | null;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config } = useSession();
  const ws = config.workspaceId ?? "";

  const [incident, setIncident] = useState<OpsIncident | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!incidentId || !ws) return;
      setLoading(true);
      setFailure(null);
      try {
        const res = await getOpsIncidentDetail(config, ws, incidentId, signal);
        if (!signal?.aborted) setIncident(res);
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, incidentId],
  );

  useEffect(() => {
    if (!incidentId) {
      setIncident(null);
      return;
    }
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [incidentId, load]);

  // Poll quietly while the incident is still active.
  useEffect(() => {
    if (!incidentId || !incident || !isIncidentActive(incident.state)) return;
    const timer = window.setInterval(() => {
      void load();
    }, 5000);
    return () => window.clearInterval(timer);
  }, [incidentId, incident?.state, load]);

  if (!incidentId) return null;

  const active = isIncidentActive(incident?.state);
  const mood = figureMood(incident?.state);
  const objRoute = objectDetailRoute(incident?.object_kind, incident?.object_id);
  const actions = incident?.actions ?? [];

  return (
    <Sheet open onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent className="w-full desk:w-[min(94vw,640px)]" aria-describedby={undefined}>
        <EditorSheetHeader
          parent={
            incident
              ? `${t(`ops.object.${incident.object_kind}`)} · ${incident.object_name || incident.object_id.slice(0, 8)}`
              : t("ops.replay.title")
          }
          title={incident?.title || t("common.loading")}
        />

        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 pb-[calc(1.25rem+var(--safe-bottom))] desk:px-5 desk:py-5">
          {failure ? <ErrorNotice failure={failure} onRetry={() => void load()} /> : null}

          {loading && !incident ? (
            <div className="grid place-items-center py-12">
              <MosaicSpinner size={24} />
            </div>
          ) : null}

          {incident ? (
            <>
              <div
                className={cn(
                  "relative overflow-hidden rounded-2xl border p-4 transition-colors",
                  active
                    ? "border-terra-200 bg-terra-50/55"
                    : incident.state === "resolved"
                      ? "border-ok-line bg-ok-bg/45"
                      : incident.state === "failed"
                        ? "border-err-line bg-err-bg/45"
                        : "border-line bg-surface-2/60",
                )}
              >
                <div className="flex flex-wrap items-center gap-4">
                  <div className="flex-none">
                    <GentFigure
                      who={agentWho(incident.agent_id)}
                      width={76}
                      expression={mood.expression}
                      pose={mood.pose}
                      prop={mood.prop}
                      animation={mood.animation}
                    />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <EntityLink
                        kind="agent"
                        id={incident.agent_id}
                        name={incident.agent_name}
                        onClick={onClose}
                        className="text-body font-semibold text-ink"
                      />
                      <Pill tone={incidentTone(incident.state)} size="sm">
                        {t(`ops.state.${incident.state}`)}
                      </Pill>
                      <Tag>{t(`ops.trigger.${incident.trigger_kind}`)}</Tag>
                    </div>
                    <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-micro text-ink-3">
                      <span className="inline-flex items-center gap-1">
                        <Clock className="h-3.5 w-3.5" aria-hidden="true" />
                        {format.relative(incident.started_at)}
                      </span>
                      <span className="inline-flex items-center gap-1 tabular-nums">
                        <Zap className="h-3.5 w-3.5 text-terra" aria-hidden="true" />
                        {t("ops.actionsCount", { count: incident.actions_count })}
                      </span>
                      {incident.delegated_by_name ? (
                        <span className="inline-flex items-center gap-1">
                          <ShieldCheck className="h-3.5 w-3.5 text-ok" aria-hidden="true" />
                          {incident.delegated_by_name}
                        </span>
                      ) : null}
                    </div>
                  </div>
                </div>

                {active ? (
                  <div className="ops-mission-track mt-3.5">
                    <div
                      className={cn(
                        "ops-mission-fill is-live",
                        incident.state === "awaiting_approval" ? "bg-warn" : "bg-terra",
                      )}
                      style={{
                        width:
                          incident.state === "queued"
                            ? "28%"
                            : incident.state === "investigating"
                              ? "56%"
                              : "80%",
                      }}
                    />
                  </div>
                ) : null}

                <div className="mt-3.5 flex flex-wrap items-center gap-2">
                  {incident.topic_id ? (
                    <Button
                      size="sm"
                      variant="primary"
                      onClick={() => {
                        onClose();
                        navigate(
                          incident.run_id
                            ? `topics/${incident.topic_id}/runs/${incident.run_id}`
                            : `topics/${incident.topic_id}`,
                        );
                      }}
                    >
                      <MessageSquare className="ic" aria-hidden="true" />
                      {t("ops.replay.openTranscript")}
                    </Button>
                  ) : null}
                  {objRoute ? (
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => {
                        onClose();
                        navigate(objRoute);
                      }}
                    >
                      <ExternalLink className="ic" aria-hidden="true" />
                      {incident.object_name || t(`ops.object.${incident.object_kind}`)}
                    </Button>
                  ) : null}
                  {incident.alert_event_id ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        onClose();
                        navigate("monitoring/alerts", { event: incident.alert_event_id! });
                      }}
                    >
                      <Activity className="ic" aria-hidden="true" />
                      {incident.alert_rule_name || t("ops.replay.openAlert")}
                    </Button>
                  ) : null}
                </div>
              </div>

              {incident.resolution || incident.diagnosis ? (
                <div className="rounded-xl border border-line bg-surface p-4">
                  <div className="mb-2 flex items-center gap-1.5 text-micro font-semibold text-ink-3">
                    <Sparkles className="h-3.5 w-3.5 text-brand" aria-hidden="true" />
                    {t("ops.replay.summary")}
                  </div>
                  <p className="m-0 whitespace-pre-wrap text-small leading-relaxed text-ink">
                    {incident.resolution || incident.diagnosis}
                  </p>
                </div>
              ) : null}

              <div className="flex flex-col gap-2.5">
                <div className="flex items-center justify-between">
                  <span className="text-small font-semibold text-ink">{t("ops.replay.actionsTitle")}</span>
                  <span className="text-micro tabular-nums text-ink-3">{actions.length}</span>
                </div>

                {actions.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-line px-4 py-6 text-center text-small text-ink-4">
                    {active ? t("ops.replay.actionsRunning") : t("ops.replay.actionsEmpty")}
                  </div>
                ) : (
                  <div className="relative flex flex-col gap-2.5 pl-4 before:absolute before:bottom-3 before:left-[7px] before:top-3 before:w-px before:bg-line">
                    {actions.map((act) => {
                      const actionTitle = permissionLabel(t, act.permission_point, act.action_label);
                      return (
                        <div
                          key={act.id}
                          className="relative rounded-xl border border-line bg-surface p-3 transition-colors hover:border-brand/30"
                        >
                          <span
                            className={cn(
                              "absolute -left-[13px] top-4 size-2.5 rounded-full border-2 border-surface",
                              act.outcome === "succeeded"
                                ? "bg-ok"
                                : act.outcome === "awaiting_approval"
                                  ? "bg-warn"
                                  : "bg-err",
                            )}
                            aria-hidden="true"
                          />
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2">
                              <ActionOutcomeIcon outcome={act.outcome} />
                              <span className="truncate text-small font-medium text-ink">{actionTitle}</span>
                            </div>
                            <div className="flex flex-none items-center gap-1.5">
                              <Pill tone={act.auth_mode === "pregranted" ? "ok" : "info"} size="sm">
                                {t(`ops.authMode.${act.auth_mode}`)}
                              </Pill>
                              {act.duration_ms > 0 ? (
                                <span className="font-mono text-micro tabular-nums text-ink-4">{act.duration_ms}ms</span>
                              ) : null}
                            </div>
                          </div>
                          <div className="mt-1.5 flex items-center justify-between gap-2 text-micro text-ink-4">
                            <span className="truncate">
                              {act.object_name || (act.object_kind ? t(`ops.object.${act.object_kind}`) : "")}
                            </span>
                            <span className="flex-none">{format.relative(act.created_at)}</span>
                          </div>
                        </div>
                      );
                    })}
                  </div>
                )}
              </div>

              <div className="mt-auto flex flex-wrap items-center justify-between gap-2 border-t border-line pt-3 text-micro text-ink-4">
                <span className="inline-flex items-center gap-2">
                  <AgentAvatar
                    who={agentWho(incident.agent_id)}
                    size={22}
                    state={incidentPresence(incident.state)}
                    name={incident.agent_name}
                  />
                  {incident.agent_name}
                </span>
                <span>{format.dateTime(incident.started_at)}</span>
              </div>
            </>
          ) : null}
        </div>
      </SheetContent>
    </Sheet>
  );
}
