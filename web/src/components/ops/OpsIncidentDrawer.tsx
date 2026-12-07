import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  Activity,
  Ban,
  Check,
  Clock,
  ExternalLink,
  MessageSquare,
  ShieldCheck,
  ShieldQuestion,
  Sparkles,
  X,
  Zap,
} from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { GentFigure } from "@/components/gent/GentFigure";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ErrorNotice } from "@/components/ErrorNotice";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Markdown } from "@/components/topics/Markdown";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, Tag } from "@/components/ui/pill";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/ui/timeline";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { EntityKind } from "@/lib/entityRoutes";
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

function actionOutcomeMeta(outcome: OpsActionRecord["outcome"]): {
  tone: "ok" | "warn" | "neutral" | "err";
  indicatorClass: string;
  labelClass: string;
  icon: ReactNode;
} {
  switch (outcome) {
    case "succeeded":
      return {
        tone: "ok",
        indicatorClass: "border-ok-line bg-ok-bg/85 text-ok",
        labelClass: "text-ok",
        icon: <Check aria-hidden="true" />,
      };
    case "awaiting_approval":
      return {
        tone: "warn",
        indicatorClass: "border-warn-line bg-warn-bg/85 text-warn",
        labelClass: "font-medium text-warn",
        icon: <ShieldQuestion aria-hidden="true" />,
      };
    case "denied":
      return {
        tone: "neutral",
        indicatorClass: "border-line-2 bg-surface text-ink-3",
        labelClass: "font-medium text-ink-3",
        icon: <Ban aria-hidden="true" />,
      };
    case "failed":
      return {
        tone: "err",
        indicatorClass: "border-err-line bg-err-bg/85 text-err",
        labelClass: "font-medium text-err",
        icon: <X aria-hidden="true" />,
      };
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
  const summary = incident?.resolution || incident?.diagnosis;
  const hasQuickLinks = Boolean(incident?.topic_id || objRoute || incident?.alert_event_id);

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
                data-slot="incident-hero"
                className={cn(
                  "relative flex-none overflow-hidden rounded-xl border p-4 transition-colors",
                  active
                    ? "border-terra-200 bg-terra-50/55"
                    : incident.state === "resolved"
                      ? "border-ok-line bg-ok-bg/45"
                      : incident.state === "failed"
                        ? "border-err-line bg-err-bg/45"
                        : "border-line bg-surface",
                )}
              >
                <div className="flex flex-wrap items-center gap-3.5">
                  <div className="flex-none">
                    {incident.agent_avatar ? (
                      <AgentAvatar
                        who={agentWho(incident.agent_id)}
                        avatar={incident.agent_avatar}
                        size={52}
                        state={incidentPresence(incident.state)}
                        name={incident.agent_name}
                        showRing={active}
                      />
                    ) : (
                      <GentFigure
                        who={agentWho(incident.agent_id)}
                        width={72}
                        expression={mood.expression}
                        pose={mood.pose}
                        prop={mood.prop}
                        animation={mood.animation}
                      />
                    )}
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
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-3.5 gap-y-1 text-micro text-ink-3">
                      <span
                        className="inline-flex items-center gap-1 tabular-nums"
                        title={format.dateTime(incident.started_at)}
                      >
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

                {hasQuickLinks ? (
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
                ) : null}
              </div>

              {summary ? (
                <div className="flex-none rounded-xl border border-line bg-surface p-4">
                  <div className="mb-2.5 flex items-center gap-1.5 text-micro font-semibold text-ink-3">
                    <Sparkles className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                    {t("ops.replay.summary")}
                  </div>
                  <div className="ops-prose text-small leading-[1.7] text-ink">
                    <Markdown source={summary} />
                  </div>
                </div>
              ) : null}

              <div className="flex flex-none flex-col gap-2.5">
                <div className="flex items-center justify-between">
                  <span className="text-small font-semibold text-ink">{t("ops.replay.actionsTitle")}</span>
                  <span className="font-mono text-micro tabular-nums text-ink-3">{actions.length}</span>
                </div>

                {actions.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-line px-4 py-6 text-center text-small text-ink-4">
                    {active ? t("ops.replay.actionsRunning") : t("ops.replay.actionsEmpty")}
                  </div>
                ) : (
                  <div className="rounded-xl border border-line bg-surface px-4 py-1.5">
                    <Timeline defaultValue={0}>
                      {actions.map((act, index) => {
                        const actionTitle = permissionLabel(t, act.permission_point, act.action_label);
                        const outcomeMeta = actionOutcomeMeta(act.outcome);
                        const outcomeLabel = t(`ops.outcome.${act.outcome}`);
                        const targetLabel =
                          act.object_name || (act.object_kind ? t(`ops.object.${act.object_kind}`) : "");
                        const canLinkTarget = Boolean(
                          act.object_name && objectDetailRoute(act.object_kind, act.object_id),
                        );
                        return (
                          <TimelineItem
                            key={act.id}
                            step={index + 1}
                            data-outcome={act.outcome}
                            className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5"
                          >
                            <TimelineHeader>
                              <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.5rem)] group-data-[orientation=vertical]/timeline:translate-y-5.5" />
                              <TimelineIndicator
                                data-tone={outcomeMeta.tone}
                                title={outcomeLabel}
                                className={cn(
                                  "flex size-5 items-center justify-center border [&_svg]:size-[11px] [&_svg]:stroke-[2.2] group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px]",
                                  outcomeMeta.indicatorClass,
                                )}
                              >
                                {outcomeMeta.icon}
                              </TimelineIndicator>
                              <div className="flex items-baseline justify-between gap-3">
                                <TimelineTitle className="min-w-0 truncate">{actionTitle}</TimelineTitle>
                                <span className="flex flex-none items-center gap-2 text-micro tabular-nums">
                                  {act.duration_ms > 0 ? (
                                    <span className="font-mono text-ink-3">{act.duration_ms}ms</span>
                                  ) : null}
                                  <TimelineDate
                                    dateTime={act.created_at}
                                    title={format.dateTime(act.created_at)}
                                    className="mb-0 inline font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto"
                                  >
                                    {format.relative(act.created_at)}
                                  </TimelineDate>
                                </span>
                              </div>
                            </TimelineHeader>
                            <TimelineContent className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-micro text-ink-4">
                              {act.outcome === "succeeded" ? (
                                <span className="sr-only">{outcomeLabel}</span>
                              ) : (
                                <>
                                  <span className={outcomeMeta.labelClass}>{outcomeLabel}</span>
                                  <span aria-hidden="true">·</span>
                                </>
                              )}
                              {canLinkTarget ? (
                                <EntityLink
                                  kind={act.object_kind as EntityKind}
                                  id={act.object_id!}
                                  name={act.object_name!}
                                  onClick={onClose}
                                  className="truncate font-mono text-micro text-ink-3 hover:text-brand-soft"
                                />
                              ) : targetLabel ? (
                                <span className="truncate font-mono text-ink-3">{targetLabel}</span>
                              ) : null}
                              {targetLabel ? <span aria-hidden="true">·</span> : null}
                              <span className={cn(act.auth_mode === "elevated" && "font-medium text-info")}>
                                {t(`ops.authMode.${act.auth_mode}`)}
                              </span>
                            </TimelineContent>
                          </TimelineItem>
                        );
                      })}
                    </Timeline>
                  </div>
                )}
              </div>

              <div className="mt-auto flex flex-none flex-wrap items-center justify-between gap-2 border-t border-line pt-3 text-micro text-ink-4">
                <span className="inline-flex items-center gap-2">
                  <AgentAvatar
                    who={agentWho(incident.agent_id)}
                    avatar={incident.agent_avatar}
                    size={22}
                    state={incidentPresence(incident.state)}
                    name={incident.agent_name}
                  />
                  {incident.agent_name}
                </span>
                <span className="tabular-nums">{format.dateTime(incident.started_at)}</span>
              </div>
            </>
          ) : null}
        </div>
      </SheetContent>
    </Sheet>
  );
}
