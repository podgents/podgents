import { memo } from "react";
import { Activity, Clock, ExternalLink, MessageSquare, ShieldCheck, Sparkles, Zap } from "lucide-react";
import { GentFigure } from "@/components/gent/GentFigure";
import { Markdown } from "@/components/topics/Markdown";
import { Timeline, TimelineContent, TimelineDate, TimelineHeader, TimelineIndicator, TimelineItem, TimelineSeparator, TimelineTitle } from "@/components/ui/timeline";
import { agentWho } from "@/lib/agentIdentity";
import type { EntityKind } from "@/lib/entityRoutes";
import { getOpsIncidentDetail, type OpsActionRecord, type OpsIncident } from "@/lib/ops";
import { Button, cn, EntityLink, incidentPresence, incidentSurfaceClass, incidentTone, isIncidentActive, navigate, objectDetailRoute, OpsAgentAvatar, OpsEmptyState, OpsLoading, OpsMissionBar, OpsRow, OpsSection, OpsSheetShell, OUTCOME_META, permissionLabel, Pill, Tag, useFormat, useI18n, useOpsQuery } from "./opsShared";

export { incidentPresence, incidentTone };

const THINKING = { expression: "thinking", prop: "magnifier", pose: "idle", animation: "thinking" } as const;
const FIGURE_MOOD = {
  acting: { expression: "working", prop: "wrench", pose: "idle", animation: "working" }, queued: THINKING, investigating: THINKING,
  awaiting_approval: { expression: "worried", prop: "lock", pose: "idle", animation: "waiting" }, resolved: { expression: "happy", prop: "spark", pose: "wave", animation: "done" },
  failed: { expression: "error", prop: "flag", pose: "idle", animation: "error" }, cancelled: { expression: "calm", prop: "", pose: "idle", animation: "" },
} as const;

/** Replay drawer for one autonomous ops incident with live Gent hero, resolution summary, and action timeline. */
export function OpsIncidentDrawer({ incidentId, onClose }: { incidentId: string | null; onClose: () => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const { data: incident, loading, failure, reload } = useOpsQuery<OpsIncident | null>(incidentId ?? "", (cfg, ws, sig) => getOpsIncidentDetail(cfg, ws, incidentId!, sig), { initial: null, enabled: Boolean(incidentId), reset: true, pollMs: (inc) => (isIncidentActive(inc?.state) ? 5000 : undefined) });
  if (!incidentId) return null;
  const active = isIncidentActive(incident?.state);
  const objRoute = objectDetailRoute(incident?.object_kind, incident?.object_id);
  const actions = incident?.actions ?? [];
  const summary = incident?.resolution || incident?.diagnosis;
  const links = incident ? [
    incident.topic_id && ["topic", "primary", MessageSquare, t("ops.replay.openTranscript"), () => navigate(incident.run_id ? `topics/${incident.topic_id}/runs/${incident.run_id}` : `topics/${incident.topic_id}`)],
    objRoute && ["obj", "outline", ExternalLink, incident.object_name || t(`ops.object.${incident.object_kind}`), () => navigate(objRoute)],
    incident.alert_event_id && ["alert", "ghost", Activity, incident.alert_rule_name || t("ops.replay.openAlert"), () => navigate("monitoring/alerts", { event: incident.alert_event_id! })],
  ].filter(Boolean) as [string, "primary" | "outline" | "ghost", typeof Activity, string, () => void][] : [];

  return (
    <OpsSheetShell widthClass="desk:w-[min(94vw,640px)]" bodyClass="pb-[calc(1.25rem+var(--safe-bottom))]" parent={incident ? `${t(`ops.object.${incident.object_kind}`)} · ${incident.object_name || incident.object_id.slice(0, 8)}` : t("ops.replay.title")} title={incident?.title || t("common.loading")} failure={failure} onRetry={() => void reload()} onClose={onClose}>
      {loading && !incident && <OpsLoading />}
      {incident && (
        <>
          <div data-slot="incident-hero" className={cn("relative flex-none overflow-hidden rounded-xl border p-4 transition-colors", incidentSurfaceClass(incident.state))}>
            <OpsRow
              innerClass="flex-wrap gap-3.5"
              leading={<div className="flex-none">{incident.agent_avatar ? <OpsAgentAvatar id={incident.agent_id} avatar={incident.agent_avatar} name={incident.agent_name} size={52} state={incidentPresence(incident.state)} showRing={active} /> : <GentFigure who={agentWho(incident.agent_id)} width={72} {...FIGURE_MOOD[incident.state]} />}</div>}
              title={<><EntityLink kind="agent" id={incident.agent_id} name={incident.agent_name} onClick={onClose} className="text-body font-semibold text-ink" /><Pill tone={incidentTone(incident.state)} size="sm">{t(`ops.state.${incident.state}`)}</Pill><Tag>{t(`ops.trigger.${incident.trigger_kind}`)}</Tag></>}
              meta={
                <div className="mt-1 flex flex-wrap items-center gap-x-3.5 gap-y-1 text-micro text-ink-3">
                  <span className="inline-flex items-center gap-1 tabular-nums" title={format.dateTime(incident.started_at)}><Clock className="h-3.5 w-3.5" aria-hidden="true" />{format.relative(incident.started_at)}</span>
                  <span className="inline-flex items-center gap-1 tabular-nums"><Zap className="h-3.5 w-3.5 text-terra" aria-hidden="true" />{t("ops.actionsCount", { count: incident.actions_count })}</span>
                  {incident.delegated_by_name && <span className="inline-flex items-center gap-1"><ShieldCheck className="h-3.5 w-3.5 text-ok" aria-hidden="true" />{incident.delegated_by_name}</span>}
                </div>
              }
            />
            {active && <OpsMissionBar state={incident.state} variant="hero" className="mt-3.5" />}
            {links.length > 0 && <div className="mt-3.5 flex flex-wrap items-center gap-2">{links.map(([k, v, Icon, label, go]) => <Button key={k} size="sm" variant={v} onClick={() => { onClose(); go(); }}><Icon className="ic" aria-hidden="true" />{label}</Button>)}</div>}
          </div>
          {summary && <div className="flex-none rounded-xl border border-line bg-surface p-4"><div className="mb-2.5 flex items-center gap-1.5 text-micro font-semibold text-ink-3"><Sparkles className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />{t("ops.replay.summary")}</div><div className="ops-prose text-small leading-[1.7] text-ink"><Markdown source={summary} /></div></div>}
          <OpsSection className="flex-none gap-2.5" title={t("ops.replay.actionsTitle")} extra={<span className="font-mono text-micro tabular-nums text-ink-3">{actions.length}</span>}>
            {actions.length === 0 ? <OpsEmptyState compact text={active ? t("ops.replay.actionsRunning") : t("ops.replay.actionsEmpty")} /> : <div className="rounded-xl border border-line bg-surface px-4 py-1.5"><Timeline defaultValue={0}>{actions.map((act, i) => <ActionTimelineItem key={act.id} action={act} step={i + 1} onClose={onClose} />)}</Timeline></div>}
          </OpsSection>
          <div className="mt-auto flex flex-none flex-wrap items-center justify-between gap-2 border-t border-line pt-3 text-micro text-ink-4">
            <span className="inline-flex items-center gap-2"><OpsAgentAvatar id={incident.agent_id} avatar={incident.agent_avatar} name={incident.agent_name} size={22} state={incidentPresence(incident.state)} />{incident.agent_name}</span>
            <span className="tabular-nums">{format.dateTime(incident.started_at)}</span>
          </div>
        </>
      )}
    </OpsSheetShell>
  );
}

const ActionTimelineItem = memo(function ActionTimelineItem({ action: act, step, onClose }: { action: OpsActionRecord; step: number; onClose: () => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const { badgeIcon: BadgeIcon, tone, indicator, label } = OUTCOME_META[act.outcome];
  const outcomeLabel = t(`ops.outcome.${act.outcome}`);
  const targetLabel = act.object_name || (act.object_kind ? t(`ops.object.${act.object_kind}`) : "");
  const canLink = Boolean(act.object_name && objectDetailRoute(act.object_kind, act.object_id));
  return (
    <TimelineItem step={step} data-outcome={act.outcome} className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5">
      <TimelineHeader>
        <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.5rem)] group-data-[orientation=vertical]/timeline:translate-y-5.5" />
        <TimelineIndicator data-tone={tone} title={outcomeLabel} className={cn("flex size-5 items-center justify-center border [&_svg]:size-[11px] [&_svg]:stroke-[2.2] group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px]", indicator)}><BadgeIcon aria-hidden="true" /></TimelineIndicator>
        <div className="flex items-baseline justify-between gap-3">
          <TimelineTitle className="min-w-0 truncate">{permissionLabel(t, act.permission_point, act.action_label)}</TimelineTitle>
          <span className="flex flex-none items-center gap-2 text-micro tabular-nums">{act.duration_ms > 0 && <span className="font-mono text-ink-3">{act.duration_ms}ms</span>}<TimelineDate dateTime={act.created_at} title={format.dateTime(act.created_at)} className="mb-0 inline font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto">{format.relative(act.created_at)}</TimelineDate></span>
        </div>
      </TimelineHeader>
      <TimelineContent className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-micro text-ink-4">
        {act.outcome === "succeeded" ? <span className="sr-only">{outcomeLabel}</span> : <><span className={label}>{outcomeLabel}</span><span aria-hidden="true">·</span></>}
        {canLink ? <EntityLink kind={act.object_kind as EntityKind} id={act.object_id!} name={act.object_name!} onClick={onClose} className="truncate font-mono text-micro text-ink-3 hover:text-brand-soft" /> : targetLabel && <span className="truncate font-mono text-ink-3">{targetLabel}</span>}
        {targetLabel && <span aria-hidden="true">·</span>}
        <span className={cn(act.auth_mode === "elevated" && "font-medium text-info")}>{t(`ops.authMode.${act.auth_mode}`)}</span>
      </TimelineContent>
    </TimelineItem>
  );
});
