import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Activity,
  Bot,
  Check,
  ChevronRight,
  Radar,
  ShieldCheck,
  Sparkles,
  Trash2,
  Zap,
} from "lucide-react";

import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ErrorNotice } from "@/components/ErrorNotice";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { useToast } from "@/components/ui/toast";
import { useAgents } from "@/hooks/useCatalog";
import { agentWho } from "@/lib/agentIdentity";
import { setAgentPermissionGrant, type Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  deleteOpsAssignment,
  getOpsObjectDetail,
  isIncidentActive,
  notifyOpsChanged,
  subscribeOpsChanges,
  triggerOpsPatrol,
  upsertOpsAssignment,
  type OpsAssignment,
  type OpsAutonomyMode,
  type OpsObjectDetail,
  type OpsObjectKind,
} from "@/lib/ops";
import { request } from "@/lib/api";
import { permissionItemByPoint, permissionLabel } from "@/lib/permissions";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { incidentPresence, incidentTone, OpsIncidentDrawer } from "./OpsIncidentDrawer";

interface AgentGrantSnapshot {
  agent_id: string;
  permission_points: string[];
  grantable_permission_points: string[];
  can_use: boolean;
}

function guardianChipStateClass(assignment?: OpsAssignment): string {
  if (!assignment) return "is-empty";
  const st = assignment.active_incident?.state;
  if (st === "acting") return "is-acting";
  if (st === "queued" || st === "investigating") return "is-investigating";
  if (st === "awaiting_approval") return "is-waiting";
  return assignment.agent_enabled ? "is-guarding" : "";
}

/**
 * Compact living guardian indicator for object list cards (Machines, Clusters, Environments, Apps, Projects).
 */
export function ResponsibleAgentCardPill({
  assignment,
  onClick,
}: {
  assignment?: OpsAssignment;
  onClick?: (e: React.MouseEvent) => void;
}) {
  const { t } = useI18n();
  if (!assignment) return null;
  const active = isIncidentActive(assignment.active_incident?.state);
  const presence = active ? incidentPresence(assignment.active_incident?.state) : "idle";
  const content = (
    <>
      <AgentAvatar
        who={agentWho(assignment.agent_id)}
        size={18}
        state={presence}
        name={assignment.agent_name}
        showRing={active}
      />
      <span className="truncate">{assignment.agent_name}</span>
      {active ? <span className="size-1.5 flex-none animate-pulse-dot rounded-full bg-terra" /> : null}
    </>
  );

  if (onClick) {
    return (
      <span
        role="button"
        tabIndex={0}
        onClick={onClick}
        className={cn("ops-card-pill pointer-events-auto relative z-20", active && "is-live")}
        title={`${t("ops.responsibleAgent")} · ${assignment.agent_name}`}
      >
        {content}
      </span>
    );
  }

  return (
    <EntityLink
      kind="agent"
      id={assignment.agent_id}
      name={assignment.agent_name}
      title={`${t("ops.responsibleAgent")} · ${assignment.agent_name}`}
      variant="plain"
      className={cn("ops-card-pill hover:border-brand-400/50 hover:text-ink", active && "is-live")}
    >
      {content}
    </EntityLink>
  );
}

/**
 * Tactile Responsible Agent header control for Machine, Cluster, Environment, App, and Project detail pages.
 * Renders a living Gent chip that opens the assignment, autonomy, permission matrix, patrol, and replay drawer.
 */
export function ResponsibleAgentControl({
  objectKind,
  objectId,
  objectName,
  canManage = true,
}: {
  objectKind: OpsObjectKind;
  objectId: string;
  objectName?: string;
  canManage?: boolean;
}) {
  const { t } = useI18n();
  const { config } = useSession();
  const ws = config.workspaceId ?? "";

  const [detail, setDetail] = useState<OpsObjectDetail | null>(null);
  const [sheetOpen, setSheetOpen] = useState(false);
  const [replayIncidentId, setReplayIncidentId] = useState<string | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws || !objectId) return;
      try {
        const res = await getOpsObjectDetail(config, ws, objectKind, objectId, signal);
        if (!signal?.aborted) setDetail(res);
      } catch {
        // Non-blocking header control.
      }
    },
    [config, ws, objectKind, objectId],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    return subscribeOpsChanges((ev) => {
      if (!ev.objectKind || (ev.objectKind === objectKind && (!ev.objectId || ev.objectId === objectId))) {
        void load();
      }
    });
  }, [objectKind, objectId, load]);

  const assignment = detail?.resolved.assignment;
  const activeIncident = assignment?.active_incident;
  const active = isIncidentActive(activeIncident?.state);
  const presence = active ? incidentPresence(activeIncident?.state) : "idle";

  return (
    <>
      <button
        type="button"
        onClick={() => setSheetOpen(true)}
        className={cn("ops-guardian-chip", guardianChipStateClass(assignment))}
        title={assignment ? `${t("ops.responsibleAgent")} · ${assignment.agent_name}` : t("ops.assignAction")}
      >
        {assignment ? (
          <>
            <AgentAvatar
              who={agentWho(assignment.agent_id)}
              size={26}
              state={presence}
              name={assignment.agent_name}
              showRing={active}
            />
            <span className="flex min-w-0 items-center gap-1.5">
              <span className="max-w-[116px] truncate font-medium text-ink">{assignment.agent_name}</span>
              {active ? (
                <span className="text-micro font-medium text-terra-600">
                  {t(`ops.state.${activeIncident?.state}`)}
                </span>
              ) : detail?.resolved.inherited ? (
                <span className="rounded-pill bg-surface-2 px-1.5 py-0.5 text-[10px] text-ink-3">
                  {t(`ops.object.${detail.resolved.inherited_from_kind ?? objectKind}`)}
                </span>
              ) : (
                <span className="ops-live-dot" aria-hidden="true" />
              )}
            </span>
          </>
        ) : (
          <>
            <Bot className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
            <span className="font-medium">{t("ops.assignShort")}</span>
          </>
        )}
      </button>

      {sheetOpen ? (
        <ResponsibleAgentSheet
          objectKind={objectKind}
          objectId={objectId}
          objectName={objectName}
          detail={detail}
          canManage={canManage}
          onClose={() => setSheetOpen(false)}
          onUpdated={() => {
            notifyOpsChanged({ objectKind, objectId });
            void load();
          }}
          onOpenReplay={(id) => {
            setSheetOpen(false);
            setReplayIncidentId(id);
          }}
        />
      ) : null}

      <OpsIncidentDrawer incidentId={replayIncidentId} onClose={() => setReplayIncidentId(null)} />
    </>
  );
}

function ResponsibleAgentSheet({
  objectKind,
  objectId,
  objectName,
  detail,
  canManage,
  onClose,
  onUpdated,
  onOpenReplay,
}: {
  objectKind: OpsObjectKind;
  objectId: string;
  objectName?: string;
  detail: OpsObjectDetail | null;
  canManage: boolean;
  onClose: () => void;
  onUpdated: () => void;
  onOpenReplay: (incidentId: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const agentsState = useAgents(config);
  const agents = useMemo(
    () => (agentsState.data ?? []).filter((a: Agent) => !a.archived_at),
    [agentsState.data],
  );

  const directAssignment = detail && !detail.resolved.inherited ? detail.resolved.assignment : undefined;
  const effectiveAssignment = detail?.resolved.assignment;

  const [selectedAgentId, setSelectedAgentId] = useState<string>(directAssignment?.agent_id ?? effectiveAssignment?.agent_id ?? "");
  const [autonomyMode, setAutonomyMode] = useState<OpsAutonomyMode>(directAssignment?.autonomy_mode ?? "auto");
  const [severities, setSeverities] = useState<string[]>(directAssignment?.alert_severities ?? ["critical", "warning"]);
  const [cooldownSeconds, setCooldownSeconds] = useState<string>(String(directAssignment?.cooldown_seconds ?? 300));
  const [notifyOnAction, setNotifyOnAction] = useState<boolean>(directAssignment?.notify_on_action ?? true);
  const [note, setNote] = useState<string>(directAssignment?.note ?? "");
  const [grant, setGrant] = useState<AgentGrantSnapshot | null>(null);
  const [grantSaving, setGrantSaving] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [patrolling, setPatrolling] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!selectedAgentId && effectiveAssignment?.agent_id) {
      setSelectedAgentId(effectiveAssignment.agent_id);
    }
  }, [effectiveAssignment?.agent_id, selectedAgentId]);

  // Fetch the signed-in user's live permission grant for the selected agent.
  useEffect(() => {
    if (!ws || !selectedAgentId) {
      setGrant(null);
      return;
    }
    const controller = new AbortController();
    void request<AgentGrantSnapshot>(
      config,
      `/api/v1/workspaces/${encodeURIComponent(ws)}/agents/${encodeURIComponent(selectedAgentId)}/permissions`,
      { signal: controller.signal },
    )
      .then((res) => {
        if (!controller.signal.aborted) setGrant(res);
      })
      .catch(() => {
        if (!controller.signal.aborted) setGrant(null);
      });
    return () => controller.abort();
  }, [config, ws, selectedAgentId]);

  const relevantPoints = detail?.relevant_permissions ?? [];
  const grantedSet = useMemo(() => new Set(grant?.permission_points ?? []), [grant]);
  const grantableSet = useMemo(() => new Set(grant?.grantable_permission_points ?? []), [grant]);

  const toggleSeverity = (sev: string) => {
    setSeverities((prev) => {
      if (prev.includes(sev)) {
        return prev.length > 1 ? prev.filter((s) => s !== sev) : prev;
      }
      return [...prev, sev];
    });
  };

  const togglePermission = async (point: string, nextOn: boolean) => {
    if (!ws || !selectedAgentId || !grant || grantSaving) return;
    setGrantSaving(point);
    const nextPoints = nextOn
      ? Array.from(new Set([...grant.permission_points, point]))
      : grant.permission_points.filter((p) => p !== point);
    try {
      const updated = await setAgentPermissionGrant(config, ws, selectedAgentId, nextPoints);
      setGrant(updated);
      toast({ message: nextOn ? t("ops.perm.granted") : t("ops.perm.revoked") });
      onUpdated();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setGrantSaving(null);
    }
  };

  const handleSave = async () => {
    if (!ws || !selectedAgentId || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const parsedCooldown = Number.parseInt(cooldownSeconds, 10);
      const clampedCooldown = Number.isFinite(parsedCooldown)
        ? Math.max(0, Math.min(86400, parsedCooldown))
        : (directAssignment?.cooldown_seconds ?? 300);
      await upsertOpsAssignment(config, ws, {
        object_kind: objectKind,
        object_id: objectId,
        agent_id: selectedAgentId,
        autonomy_mode: autonomyMode,
        alert_severities: severities,
        cooldown_seconds: clampedCooldown,
        notify_on_action: notifyOnAction,
        note: note.trim(),
      });
      toast({ message: t("ops.saved") });
      onUpdated();
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handleUnassign = async () => {
    if (!ws || !directAssignment || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      await deleteOpsAssignment(config, ws, objectKind, objectId);
      toast({ message: t("ops.removed") });
      onUpdated();
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handlePatrol = async () => {
    if (!ws || patrolling) return;
    setPatrolling(true);
    setFailure(null);
    try {
      const inc = await triggerOpsPatrol(config, ws, objectKind, objectId);
      toast({ message: t("ops.patrolStarted") });
      onUpdated();
      onOpenReplay(inc.id);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setPatrolling(false);
    }
  };

  const recentIncidents = detail?.recent_incidents ?? [];
  const recentActions = detail?.recent_actions ?? [];

  return (
    <Sheet open onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent className="w-full desk:w-[min(94vw,560px)]" aria-describedby={undefined}>
        <EditorSheetHeader
          parent={`${t(`ops.object.${objectKind}`)}${objectName ? ` · ${objectName}` : ""}`}
          title={t("ops.responsibleAgent")}
        />

        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 desk:px-5 desk:py-5">
          {failure ? <ErrorNotice failure={failure} /> : null}

          {detail?.resolved.inherited && effectiveAssignment ? (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-info-line bg-info-bg/50 px-3.5 py-2.5 text-small">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <EntityLink
                  kind="agent"
                  id={effectiveAssignment.agent_id}
                  name={effectiveAssignment.agent_name}
                  onClick={onClose}
                  className="gap-2 font-medium text-ink"
                >
                  <AgentAvatar who={agentWho(effectiveAssignment.agent_id)} size={24} name={effectiveAssignment.agent_name} />
                  <span className="truncate">{effectiveAssignment.agent_name}</span>
                </EntityLink>
                {detail.resolved.inherited_from_kind && detail.resolved.inherited_from_id ? (
                  <EntityLink
                    kind={detail.resolved.inherited_from_kind}
                    id={detail.resolved.inherited_from_id}
                    name={t("ops.inheritedFrom", {
                      scope: detail.resolved.inherited_from_name || t(`ops.object.${detail.resolved.inherited_from_kind}`),
                    })}
                    variant="chip"
                    onClick={onClose}
                  />
                ) : (
                  <Tag>
                    {t("ops.inheritedFrom", {
                      scope: t(`ops.object.${detail.resolved.inherited_from_kind ?? objectKind}`),
                    })}
                  </Tag>
                )}
              </div>
              <Button size="sm" variant="outline" disabled={patrolling} onClick={() => void handlePatrol()}>
                <Radar className={cn("ic", patrolling && "animate-spin")} aria-hidden="true" />
                {t("ops.patrolNow")}
              </Button>
            </div>
          ) : null}

          {/* Agent selection roster */}
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-small font-semibold text-ink">{t("ops.selectAgent")}</span>
              {directAssignment ? (
                <Button size="sm" variant="outline" disabled={patrolling} onClick={() => void handlePatrol()}>
                  <Radar className={cn("ic", patrolling && "animate-spin")} aria-hidden="true" />
                  {t("ops.patrolNow")}
                </Button>
              ) : null}
            </div>

            {agentsState.loading && agents.length === 0 ? (
              <div className="grid place-items-center py-6">
                <MosaicSpinner size={20} />
              </div>
            ) : agents.length === 0 ? (
              <div className="rounded-xl border border-dashed border-line px-4 py-6 text-center text-small text-ink-4">
                {t("ops.noAgents")}
              </div>
            ) : (
              <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {agents.map((ag) => {
                  const selected = selectedAgentId === ag.id;
                  return (
                    <button
                      key={ag.id}
                      type="button"
                      disabled={!canManage}
                      onClick={() => setSelectedAgentId(ag.id)}
                      className={cn(
                        "group flex items-center gap-2.5 rounded-xl border p-2.5 text-left transition-all duration-200",
                        selected
                          ? "border-brand bg-brand/5 shadow-sm ring-1 ring-brand/25"
                          : "border-line bg-surface hover:border-brand/35 hover:bg-surface-2/60",
                        !canManage && "cursor-default opacity-80",
                      )}
                    >
                      <div className="relative flex-none">
                        <EntityAvatar
                          value={ag.avatar}
                          name={ag.name}
                          size={32}
                          fallback={
                            <AgentAvatar
                              who={agentWho(ag.id)}
                              size={32}
                              state={selected ? "done" : "idle"}
                              name={ag.name}
                              showRing={false}
                            />
                          }
                        />
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-small font-medium text-ink">{ag.name}</span>
                          <StatusDot tone={ag.enabled ? "ok" : "off"} />
                        </div>
                        <span className="block truncate text-micro text-ink-4">
                          {ag.tool || ag.runtime_kind || "agent"}
                        </span>
                      </div>
                      {selected ? <Check className="h-4 w-4 flex-none text-brand" aria-hidden="true" /> : null}
                    </button>
                  );
                })}
              </div>
            )}
          </div>

          {/* Autonomy & alert routing controls */}
          {selectedAgentId ? (
            <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface-2/40 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-small font-medium text-ink">{t("ops.autonomyMode")}</span>
                <ToggleGroup
                  type="single"
                  value={autonomyMode}
                  onValueChange={(v) => {
                    if (v === "auto" || v === "observe") setAutonomyMode(v);
                  }}
                  disabled={!canManage}
                >
                  <ToggleGroupItem value="auto" size="sm">
                    <Zap className="mr-1 h-3.5 w-3.5 text-terra" aria-hidden="true" />
                    {t("ops.mode.auto")}
                  </ToggleGroupItem>
                  <ToggleGroupItem value="observe" size="sm">
                    <Activity className="mr-1 h-3.5 w-3.5 text-info" aria-hidden="true" />
                    {t("ops.mode.observe")}
                  </ToggleGroupItem>
                </ToggleGroup>
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-small font-medium text-ink">{t("ops.alertTrigger")}</span>
                <div className="flex flex-wrap items-center gap-1.5">
                  {(["critical", "warning", "info"] as const).map((sev) => {
                    const on = severities.includes(sev);
                    return (
                      <button
                        key={sev}
                        type="button"
                        disabled={!canManage}
                        onClick={() => toggleSeverity(sev)}
                        className={cn(
                          "rounded-pill border px-2.5 py-1 text-micro font-medium transition-colors",
                          on
                            ? sev === "critical"
                              ? "border-err-line bg-err-bg text-err"
                              : sev === "warning"
                                ? "border-warn-line bg-warn-bg text-warn"
                                : "border-info-line bg-info-bg text-info"
                            : "border-line bg-surface text-ink-4 hover:text-ink-2",
                        )}
                      >
                        {t(`alerting.severity.${sev}`)}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="flex items-center justify-between gap-3">
                <label htmlFor="ops-cooldown-seconds" className="text-small font-medium text-ink">
                  {t("ops.cooldown")}
                </label>
                <div className="flex items-center gap-1.5">
                  <Input
                    id="ops-cooldown-seconds"
                    type="number"
                    min={0}
                    max={86400}
                    step={30}
                    disabled={!canManage}
                    value={cooldownSeconds}
                    onChange={(e) => setCooldownSeconds(e.target.value)}
                    className="h-8 w-24 text-right font-mono"
                  />
                  <span className="font-mono text-micro text-ink-4">s</span>
                </div>
              </div>

              <div className="flex items-center justify-between gap-3">
                <span className="text-small font-medium text-ink">{t("ops.notifyOnAction")}</span>
                <Switch
                  checked={notifyOnAction}
                  disabled={!canManage}
                  onCheckedChange={setNotifyOnAction}
                />
              </div>

              <Input
                value={note}
                disabled={!canManage}
                onChange={(e) => setNote(e.target.value)}
                placeholder={t("ops.runbookPlaceholder")}
              />
            </div>
          ) : null}

          {/* Live object-scoped permission matrix */}
          {selectedAgentId && grant && relevantPoints.length > 0 ? (
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between">
                <span className="inline-flex items-center gap-1.5 text-small font-semibold text-ink">
                  <ShieldCheck className="h-4 w-4 text-ok" aria-hidden="true" />
                  {t("ops.permissionsTitle")}
                </span>
                <span className="text-micro tabular-nums text-ink-3">
                  {relevantPoints.filter((p) => grantedSet.has(p)).length}/{relevantPoints.length}
                </span>
              </div>
              <div className="divide-y divide-line rounded-xl border border-line bg-surface">
                {relevantPoints.map((point) => {
                  const granted = grantedSet.has(point);
                  const grantable = grantableSet.has(point);
                  const meta = permissionItemByPoint(point);
                  const friendlyName = permissionLabel(t, point);
                  return (
                    <div key={point} className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
                      <div className="flex min-w-0 flex-1 items-center gap-2">
                        <span className="truncate text-small font-medium text-ink">{friendlyName}</span>
                        {meta?.risky ? (
                          <span className="flex-none rounded-pill bg-warn-bg px-1.5 py-0.5 text-[10px] font-medium text-warn">
                            {t("agent.perm.risk")}
                          </span>
                        ) : null}
                      </div>
                      <div className="flex flex-none items-center gap-2.5">
                        <Pill tone={granted ? "ok" : "warn"} size="sm">
                          {granted ? t("ops.perm.auto") : t("ops.perm.approval")}
                        </Pill>
                        <Switch
                          checked={granted}
                          aria-label={friendlyName}
                          disabled={!grantable || !grant.can_use || grantSaving === point}
                          onCheckedChange={(checked) => void togglePermission(point, checked)}
                        />
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          ) : null}

          {/* Recent ops activity on this object */}
          {recentIncidents.length > 0 || recentActions.length > 0 ? (
            <div className="flex flex-col gap-2">
              <span className="inline-flex items-center gap-1.5 text-small font-semibold text-ink">
                <Sparkles className="h-4 w-4 text-brand" aria-hidden="true" />
                {t("ops.recentActivity")}
              </span>
              <div className="flex flex-col gap-1.5">
                {recentIncidents.slice(0, 4).map((inc) => (
                  <button
                    key={inc.id}
                    type="button"
                    onClick={() => onOpenReplay(inc.id)}
                    className="flex items-center justify-between gap-3 rounded-xl border border-line bg-surface px-3 py-2.5 text-left transition-colors hover:border-brand/35 hover:bg-surface-2/60"
                  >
                    <div className="flex min-w-0 items-center gap-2.5">
                      <AgentAvatar
                        who={agentWho(inc.agent_id)}
                        size={24}
                        state={incidentPresence(inc.state)}
                        name={inc.agent_name}
                      />
                      <div className="min-w-0">
                        <span className="block truncate text-small font-medium text-ink">{inc.title}</span>
                        <span className="block text-micro text-ink-4">
                          {format.relative(inc.started_at)} · {t("ops.actionsCount", { count: inc.actions_count })}
                        </span>
                      </div>
                    </div>
                    <div className="flex flex-none items-center gap-1.5">
                      <Pill tone={incidentTone(inc.state)} size="sm">
                        {t(`ops.state.${inc.state}`)}
                      </Pill>
                      <ChevronRight className="h-4 w-4 text-ink-4" aria-hidden="true" />
                    </div>
                  </button>
                ))}
                {recentActions.slice(0, 5).map((act) => {
                  const outcomeTone =
                    act.outcome === "succeeded"
                      ? "ok"
                      : act.outcome === "awaiting_approval"
                        ? "warn"
                        : "err";
                  const label = act.action_label || permissionLabel(t, act.permission_point);
                  const rowBody = (
                    <>
                      <div className="flex min-w-0 items-center gap-2">
                        <Tag className="flex-none font-mono">{act.http_method}</Tag>
                        <div className="min-w-0">
                          <span className="block truncate text-small font-medium text-ink">{label}</span>
                          <span className="block truncate text-micro text-ink-4">
                            {act.agent_name} · {format.relative(act.created_at)}
                          </span>
                        </div>
                      </div>
                      <div className="flex flex-none items-center gap-1.5">
                        <Pill tone={outcomeTone} size="sm">
                          {t(`ops.outcome.${act.outcome}`)}
                        </Pill>
                        {act.incident_id ? <ChevronRight className="h-4 w-4 text-ink-4" aria-hidden="true" /> : null}
                      </div>
                    </>
                  );
                  return act.incident_id ? (
                    <button
                      key={act.id}
                      type="button"
                      onClick={() => onOpenReplay(act.incident_id!)}
                      className="flex items-center justify-between gap-3 rounded-xl border border-line bg-surface px-3 py-2 text-left transition-colors hover:border-brand/35 hover:bg-surface-2/60"
                    >
                      {rowBody}
                    </button>
                  ) : (
                    <div
                      key={act.id}
                      className="flex items-center justify-between gap-3 rounded-xl border border-line bg-surface px-3 py-2"
                    >
                      {rowBody}
                    </div>
                  );
                })}
              </div>
            </div>
          ) : null}
        </div>

        {/* Footer actions */}
        {canManage ? (
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5 desk:py-3.5">
            {directAssignment ? (
              <Button size="sm" variant="ghost" className="text-err hover:bg-err-bg" disabled={saving} onClick={() => void handleUnassign()}>
                <Trash2 className="ic" aria-hidden="true" />
                {t("ops.unassign")}
              </Button>
            ) : (
              <span />
            )}
            <div className="flex items-center gap-2">
              <Button size="sm" variant="ghost" onClick={onClose}>
                {t("common.cancel")}
              </Button>
              <Button size="sm" variant="primary" disabled={!selectedAgentId || saving} onClick={() => void handleSave()}>
                {t("common.save")}
              </Button>
            </div>
          </div>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
