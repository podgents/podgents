import { type ReactNode, useEffect, useMemo, useState } from "react";
import { Activity, Bot, Check, ShieldCheck, Sparkles, Trash2, Zap } from "lucide-react";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useAgents } from "@/hooks/useCatalog";
import { request } from "@/lib/api";
import { setAgentPermissionGrant, type Agent } from "@/lib/catalog";
import { deleteOpsAssignment, getOpsObjectDetail, notifyOpsChanged, triggerOpsPatrol, upsertOpsAssignment, type OpsAssignment, type OpsAutonomyMode, type OpsObjectDetail, type OpsObjectKind } from "@/lib/ops";
import { permissionItemByPoint } from "@/lib/permissions";
import { OpsIncidentDrawer } from "./OpsIncidentDrawer";
import { Button, cn, EntityLink, incidentPresence, isIncidentActive, OpsActionRow, OpsAgentAvatar, OpsEmptyState, OpsIncidentRow, OpsLoading, OpsPatrolButton, OpsRow, OpsSection, OpsSheetShell, permissionLabel, Pill, Tag, useI18n, useOpsAction, useOpsQuery } from "./opsShared";

interface AgentGrantSnapshot { agent_id: string; permission_points: string[]; grantable_permission_points: string[]; can_use: boolean; }
const SEV_ACTIVE = { critical: "border-err-line bg-err-bg text-err", warning: "border-warn-line bg-warn-bg text-warn", info: "border-info-line bg-info-bg text-info" } as const;
const CHIP_CLASS: Record<string, string> = { acting: "is-acting", queued: "is-investigating", investigating: "is-investigating", awaiting_approval: "is-waiting" };

/** Compact living guardian indicator for object list cards. */
export function ResponsibleAgentCardPill({ assignment, onClick }: { assignment?: OpsAssignment; onClick?: (e: React.MouseEvent) => void }) {
  const { t } = useI18n();
  if (!assignment) return null;
  const active = isIncidentActive(assignment.active_incident?.state);
  const title = `${t("ops.responsibleAgent")} · ${assignment.agent_name}`;
  const content = (<><OpsAgentAvatar id={assignment.agent_id} name={assignment.agent_name} size={18} state={active ? incidentPresence(assignment.active_incident?.state) : "idle"} showRing={active} /><span className="truncate">{assignment.agent_name}</span>{active && <span className="size-1.5 flex-none animate-pulse-dot rounded-full bg-terra" />}</>);
  return onClick
    ? <span role="button" tabIndex={0} onClick={onClick} className={cn("ops-card-pill pointer-events-auto relative z-20", active && "is-live")} title={title}>{content}</span>
    : <EntityLink kind="agent" id={assignment.agent_id} name={assignment.agent_name} title={title} variant="plain" className={cn("ops-card-pill hover:border-brand-400/50 hover:text-ink", active && "is-live")}>{content}</EntityLink>;
}

/** Tactile Responsible Agent header control for Machine, Cluster, Environment, App, and Project detail pages. */
export function ResponsibleAgentControl({ objectKind, objectId, objectName, canManage = true }: { objectKind: OpsObjectKind; objectId: string; objectName?: string; canManage?: boolean }) {
  const { t } = useI18n();
  const [sheetOpen, setSheetOpen] = useState(false);
  const [replayId, setReplayId] = useState<string | null>(null);
  const { data: detail, reload } = useOpsQuery<OpsObjectDetail | null>(`${objectKind}:${objectId}`, (cfg, ws, sig) => getOpsObjectDetail(cfg, ws, objectKind, objectId, sig), { initial: null, enabled: Boolean(objectId), subscribe: true, filter: (ev) => !ev.objectKind || (ev.objectKind === objectKind && (!ev.objectId || ev.objectId === objectId)) });
  const assignment = detail?.resolved.assignment;
  const activeInc = assignment?.active_incident;
  const active = isIncidentActive(activeInc?.state);
  const chipState = !assignment ? "is-empty" : (activeInc?.state && CHIP_CLASS[activeInc.state]) || (assignment.agent_enabled ? "is-guarding" : "");
  const badge = active ? <span className="text-micro font-medium text-terra-600">{t(`ops.state.${activeInc?.state}`)}</span>
    : detail?.resolved.inherited ? <span className="rounded-pill bg-surface-2 px-1.5 py-0.5 text-[10px] text-ink-3">{t(`ops.object.${detail.resolved.inherited_from_kind ?? objectKind}`)}</span>
    : <span className="ops-live-dot" aria-hidden="true" />;
  return (
    <>
      <button type="button" onClick={() => setSheetOpen(true)} className={cn("ops-guardian-chip", chipState)} title={assignment ? `${t("ops.responsibleAgent")} · ${assignment.agent_name}` : t("ops.assignAction")}>
        {assignment ? <><OpsAgentAvatar id={assignment.agent_id} name={assignment.agent_name} size={26} state={active ? incidentPresence(activeInc?.state) : "idle"} showRing={active} /><span className="flex min-w-0 items-center gap-1.5"><span className="max-w-[116px] truncate font-medium text-ink">{assignment.agent_name}</span>{badge}</span></> : <><Bot className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" /><span className="font-medium">{t("ops.assignShort")}</span></>}
      </button>
      {sheetOpen && <ResponsibleAgentSheet objectKind={objectKind} objectId={objectId} objectName={objectName} detail={detail} canManage={canManage} onClose={() => setSheetOpen(false)} onUpdated={() => { notifyOpsChanged({ objectKind, objectId }); void reload(); }} onOpenReplay={(id) => { setSheetOpen(false); setReplayId(id); }} />}
      <OpsIncidentDrawer incidentId={replayId} onClose={() => setReplayId(null)} />
    </>
  );
}

function ResponsibleAgentSheet({ objectKind, objectId, objectName, detail, canManage, onClose, onUpdated, onOpenReplay }: { objectKind: OpsObjectKind; objectId: string; objectName?: string; detail: OpsObjectDetail | null; canManage: boolean; onClose: () => void; onUpdated: () => void; onOpenReplay: (id: string) => void }) {
  const { t } = useI18n();
  const direct = detail && !detail.resolved.inherited ? detail.resolved.assignment : undefined;
  const effective = detail?.resolved.assignment;
  const [form, setForm] = useState(() => ({ agentId: direct?.agent_id ?? effective?.agent_id ?? "", mode: (direct?.autonomy_mode ?? "auto") as OpsAutonomyMode, severities: direct?.alert_severities ?? ["critical", "warning"], cooldown: String(direct?.cooldown_seconds ?? 300), notify: direct?.notify_on_action ?? true, note: direct?.note ?? "" }));
  const patch = (next: Partial<typeof form>) => setForm((f) => ({ ...f, ...next }));
  useEffect(() => { if (!form.agentId && effective?.agent_id) patch({ agentId: effective.agent_id }); }, [effective?.agent_id, form.agentId]);

  const { data: grant, setData: setGrant, config, ws } = useOpsQuery<AgentGrantSnapshot | null>(form.agentId, (cfg, workspaceId, sig) => request<AgentGrantSnapshot>(cfg, `/api/v1/workspaces/${encodeURIComponent(workspaceId)}/agents/${encodeURIComponent(form.agentId)}/permissions`, { signal: sig }).catch(() => null), { initial: null, enabled: Boolean(form.agentId), reset: true });
  const { busy, failure, run } = useOpsAction(ws);
  const agentsState = useAgents(config);
  const agents = useMemo(() => (agentsState.data ?? []).filter((a: Agent) => !a.archived_at), [agentsState.data]);
  const relevantPoints = detail?.relevant_permissions ?? [];
  const grantedSet = useMemo(() => new Set(grant?.permission_points ?? []), [grant]);
  const grantableSet = useMemo(() => new Set(grant?.grantable_permission_points ?? []), [grant]);

  const toggleSeverity = (sev: string) => setForm((f) => ({ ...f, severities: f.severities.includes(sev) ? (f.severities.length > 1 ? f.severities.filter((s) => s !== sev) : f.severities) : [...f.severities, sev] }));
  const togglePermission = (point: string, nextOn: boolean) => {
    if (!form.agentId || !grant) return;
    const nextPoints = nextOn ? Array.from(new Set([...grant.permission_points, point])) : grant.permission_points.filter((p) => p !== point);
    void run(`perm:${point}`, () => setAgentPermissionGrant(config, ws, form.agentId, nextPoints), nextOn ? "ops.perm.granted" : "ops.perm.revoked", (u) => { setGrant(u); onUpdated(); });
  };
  const handleSave = () => {
    if (!form.agentId) return;
    const parsed = Number.parseInt(form.cooldown, 10);
    const cooldown = Number.isFinite(parsed) ? Math.max(0, Math.min(86400, parsed)) : (direct?.cooldown_seconds ?? 300);
    void run("save", () => upsertOpsAssignment(config, ws, { object_kind: objectKind, object_id: objectId, agent_id: form.agentId, autonomy_mode: form.mode, alert_severities: form.severities, cooldown_seconds: cooldown, notify_on_action: form.notify, note: form.note.trim() }), "ops.saved", () => { onUpdated(); onClose(); });
  };

  const patrolBtn = <OpsPatrolButton busy={busy === "patrol"} label={t("ops.patrolNow")} onClick={() => void run("patrol", () => triggerOpsPatrol(config, ws, objectKind, objectId), "ops.patrolStarted", (inc) => { onUpdated(); onOpenReplay(inc.id); })} />;
  const recentIncidents = detail?.recent_incidents ?? [];
  const recentActions = detail?.recent_actions ?? [];
  const settingRows: Array<[string, ReactNode, string?]> = [
    [t("ops.autonomyMode"), <ToggleGroup type="single" value={form.mode} onValueChange={(v) => { if (v === "auto" || v === "observe") patch({ mode: v }); }} disabled={!canManage}><ToggleGroupItem value="auto" size="sm"><Zap className="mr-1 h-3.5 w-3.5 text-terra" aria-hidden="true" />{t("ops.mode.auto")}</ToggleGroupItem><ToggleGroupItem value="observe" size="sm"><Activity className="mr-1 h-3.5 w-3.5 text-info" aria-hidden="true" />{t("ops.mode.observe")}</ToggleGroupItem></ToggleGroup>],
    [t("ops.alertTrigger"), <div className="flex flex-wrap items-center gap-1.5">{(["critical", "warning", "info"] as const).map((sev) => <button key={sev} type="button" disabled={!canManage} onClick={() => toggleSeverity(sev)} className={cn("rounded-pill border px-2.5 py-1 text-micro font-medium transition-colors", form.severities.includes(sev) ? SEV_ACTIVE[sev] : "border-line bg-surface text-ink-4 hover:text-ink-2")}>{t(`alerting.severity.${sev}`)}</button>)}</div>],
    [t("ops.cooldown"), <div className="flex items-center gap-1.5"><Input id="ops-cooldown-seconds" type="number" min={0} max={86400} step={30} disabled={!canManage} value={form.cooldown} onChange={(e) => patch({ cooldown: e.target.value })} className="h-8 w-24 text-right font-mono" /><span className="font-mono text-micro text-ink-4">s</span></div>, "ops-cooldown-seconds"],
    [t("ops.notifyOnAction"), <Switch checked={form.notify} disabled={!canManage} onCheckedChange={(notify) => patch({ notify })} />],
  ];

  return (
    <OpsSheetShell
      widthClass="desk:w-[min(94vw,560px)]" parent={`${t(`ops.object.${objectKind}`)}${objectName ? ` · ${objectName}` : ""}`} title={t("ops.responsibleAgent")} failure={failure} onClose={onClose}
      footer={canManage && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5 desk:py-3.5">
          {direct ? <Button size="sm" variant="ghost" className="text-err hover:bg-err-bg" disabled={busy === "save"} onClick={() => void run("save", () => deleteOpsAssignment(config, ws, objectKind, objectId), "ops.removed", () => { onUpdated(); onClose(); })}><Trash2 className="ic" aria-hidden="true" />{t("ops.unassign")}</Button> : <span />}
          <div className="flex items-center gap-2"><Button size="sm" variant="ghost" onClick={onClose}>{t("common.cancel")}</Button><Button size="sm" variant="primary" disabled={!form.agentId || busy === "save"} onClick={handleSave}>{t("common.save")}</Button></div>
        </div>
      )}
    >
      {detail?.resolved.inherited && effective && (
        <OpsRow className="flex-wrap rounded-xl border border-info-line bg-info-bg/50 px-3.5 py-2.5 text-small" trailing={patrolBtn} title={<>
          <EntityLink kind="agent" id={effective.agent_id} name={effective.agent_name} onClick={onClose} className="gap-2 font-medium text-ink"><OpsAgentAvatar id={effective.agent_id} name={effective.agent_name} size={24} /><span className="truncate">{effective.agent_name}</span></EntityLink>
          {detail.resolved.inherited_from_kind && detail.resolved.inherited_from_id
            ? <EntityLink kind={detail.resolved.inherited_from_kind} id={detail.resolved.inherited_from_id} name={t("ops.inheritedFrom", { scope: detail.resolved.inherited_from_name || t(`ops.object.${detail.resolved.inherited_from_kind}`) })} variant="chip" onClick={onClose} />
            : <Tag>{t("ops.inheritedFrom", { scope: t(`ops.object.${detail.resolved.inherited_from_kind ?? objectKind}`) })}</Tag>}
        </>} />
      )}
      <OpsSection title={t("ops.selectAgent")} extra={direct && patrolBtn}>
        {agentsState.loading && agents.length === 0 ? <OpsLoading size={20} className="py-6" /> : agents.length === 0 ? <OpsEmptyState compact text={t("ops.noAgents")} /> : (
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {agents.map((ag) => {
              const selected = form.agentId === ag.id;
              return <OpsRow key={ag.id} as="button" disabled={!canManage} onClick={() => patch({ agentId: ag.id })}
                className={cn("group rounded-xl border p-2.5 text-left transition-all duration-200", selected ? "border-brand bg-brand/5 shadow-sm ring-1 ring-brand/25" : "border-line bg-surface hover:border-brand/35 hover:bg-surface-2/60", !canManage && "cursor-default opacity-80")}
                leading={<EntityAvatar value={ag.avatar} name={ag.name} size={32} fallback={<OpsAgentAvatar id={ag.id} name={ag.name} size={32} state={selected ? "done" : "idle"} showRing={false} />} />}
                title={<><span className="truncate text-small font-medium text-ink">{ag.name}</span><StatusDot tone={ag.enabled ? "ok" : "off"} /></>}
                meta={<span className="truncate">{ag.tool || ag.runtime_kind || "agent"}</span>}
                trailing={selected && <Check className="h-4 w-4 text-brand" aria-hidden="true" />} />;
            })}
          </div>
        )}
      </OpsSection>
      {form.agentId && (
        <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface-2/40 p-3.5">
          {settingRows.map(([label, control, htmlFor]) => <div key={label} className="flex flex-wrap items-center justify-between gap-2">{htmlFor ? <label htmlFor={htmlFor} className="text-small font-medium text-ink">{label}</label> : <span className="text-small font-medium text-ink">{label}</span>}{control}</div>)}
          <Input value={form.note} disabled={!canManage} onChange={(e) => patch({ note: e.target.value })} placeholder={t("ops.runbookPlaceholder")} />
        </div>
      )}
      {form.agentId && grant && relevantPoints.length > 0 && (
        <OpsSection title={<><ShieldCheck className="h-4 w-4 text-ok" aria-hidden="true" />{t("ops.permissionsTitle")}</>} extra={<span className="text-micro tabular-nums text-ink-3">{relevantPoints.filter((p) => grantedSet.has(p)).length}/{relevantPoints.length}</span>}>
          <div className="divide-y divide-line rounded-xl border border-line bg-surface">
            {relevantPoints.map((point) => {
              const granted = grantedSet.has(point);
              const friendlyName = permissionLabel(t, point);
              return <OpsRow key={point} className="flex-wrap gap-2 px-3.5 py-2.5" trailingClass="gap-2.5"
                title={<><span className="truncate text-small font-medium text-ink">{friendlyName}</span>{permissionItemByPoint(point)?.risky && <span className="flex-none rounded-pill bg-warn-bg px-1.5 py-0.5 text-[10px] font-medium text-warn">{t("agent.perm.risk")}</span>}</>}
                trailing={<><Pill tone={granted ? "ok" : "warn"} size="sm">{granted ? t("ops.perm.auto") : t("ops.perm.approval")}</Pill><Switch checked={granted} aria-label={friendlyName} disabled={!grantableSet.has(point) || !grant.can_use || busy === `perm:${point}`} onCheckedChange={(c) => togglePermission(point, c)} /></>} />;
            })}
          </div>
        </OpsSection>
      )}
      {(recentIncidents.length > 0 || recentActions.length > 0) && (
        <OpsSection title={<><Sparkles className="h-4 w-4 text-brand" aria-hidden="true" />{t("ops.recentActivity")}</>}>
          <div className="flex flex-col gap-1.5">
            {recentIncidents.slice(0, 4).map((inc) => <OpsIncidentRow key={inc.id} incident={inc} variant="card" onOpen={onOpenReplay} />)}
            {recentActions.slice(0, 5).map((act) => <OpsActionRow key={act.id} action={act} variant="sheet" onOpenReplay={onOpenReplay} />)}
          </div>
        </OpsSection>
      )}
    </OpsSheetShell>
  );
}
