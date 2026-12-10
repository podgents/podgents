import { useCallback, useEffect, useMemo, useState } from "react";
import { AlertTriangle, ArrowUpRight, Bot, Lock } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { memberName } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useBot } from "@/hooks/useBot";
import { catalogKey } from "@/hooks/useCatalog";
import { invalidateShared } from "@/lib/resourceCache";
import {
  DEFAULT_DAILY_WAKE_LIMIT,
  DEFAULT_DESKTOP_PREFERENCE,
  DEFAULT_DESKTOP_SOURCE,
  DEFAULT_HEARTBEAT_INTERVAL_MINUTES,
  DEFAULT_MIN_WAKE_INTERVAL_SECONDS,
  DEFAULT_QUIET_END,
  DEFAULT_QUIET_START,
  MAX_DAILY_WAKE_LIMIT,
  MAX_HEARTBEAT_INTERVAL_MINUTES,
  MAX_MIN_WAKE_INTERVAL_SECONDS,
  MIN_HEARTBEAT_INTERVAL_MINUTES,
  disableBot,
  enableBot,
  updateBot,
  type BotDesktopPreference,
  type BotDesktopSource,
  type BotUpdateInput,
  type BotView,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { listTimeZones } from "@/lib/format";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { releaseBotVirtualDesktop } from "@/lib/vdesktop";
import { usePreferences } from "@/providers/preferences";

const DEFAULT_SLOT_SENTINEL = "__default__";
const AUTO_HOST_SENTINEL = "__auto__";
const HEARTBEAT_PRESETS = [
  { minutes: 15, label: "15m" },
  { minutes: 30, label: "30m" },
  { minutes: 60, label: "1h" },
  { minutes: 240, label: "4h" },
];

interface BotDraft {
  delegatedBy: string;
  wakeSlotId: string;
  quietEnabled: boolean;
  quietStart: string;
  quietEnd: string;
  quietTimezone: string;
  dailyWakeLimit: string;
  dailyTokenBudget: string;
  minWakeIntervalSeconds: string;
  heartbeatEnabled: boolean;
  heartbeatIntervalMinutes: string;
  heartbeatPrompt: string;
  desktopPreference: BotDesktopPreference;
  desktopSource: BotDesktopSource;
  desktopMachineId: string;
}

function draftFromView(view: BotView, fallbackTimeZone: string, agent: Agent): BotDraft {
  const quiet = view.quiet_hours;
  return {
    delegatedBy: view.delegated_by || agent.created_by || "",
    wakeSlotId: view.wake_slot_id || "",
    quietEnabled: Boolean(quiet?.enabled),
    quietStart: quiet?.start || DEFAULT_QUIET_START,
    quietEnd: quiet?.end || DEFAULT_QUIET_END,
    quietTimezone: quiet?.timezone || fallbackTimeZone || "UTC",
    dailyWakeLimit: String(view.daily_wake_limit ?? DEFAULT_DAILY_WAKE_LIMIT),
    dailyTokenBudget: String(view.daily_token_budget ?? 0),
    minWakeIntervalSeconds: String(view.min_wake_interval_seconds ?? DEFAULT_MIN_WAKE_INTERVAL_SECONDS),
    heartbeatEnabled: Boolean(view.heartbeat_enabled),
    heartbeatIntervalMinutes: String(view.heartbeat_interval_minutes ?? DEFAULT_HEARTBEAT_INTERVAL_MINUTES),
    heartbeatPrompt: view.heartbeat_prompt ?? "",
    desktopPreference: view.desktop_preference ?? DEFAULT_DESKTOP_PREFERENCE,
    desktopSource: view.desktop_source ?? DEFAULT_DESKTOP_SOURCE,
    desktopMachineId: view.desktop_machine_id ?? "",
  };
}

function countDraftChanges(base: BotDraft, draft: BotDraft): number {
  let count = 0;
  if (base.delegatedBy !== draft.delegatedBy) count += 1;
  if (base.wakeSlotId !== draft.wakeSlotId) count += 1;
  if (
    base.quietEnabled !== draft.quietEnabled ||
    base.quietStart !== draft.quietStart ||
    base.quietEnd !== draft.quietEnd ||
    base.quietTimezone !== draft.quietTimezone
  ) {
    count += 1;
  }
  if (base.dailyWakeLimit !== draft.dailyWakeLimit) count += 1;
  if (base.dailyTokenBudget !== draft.dailyTokenBudget) count += 1;
  if (base.minWakeIntervalSeconds !== draft.minWakeIntervalSeconds) count += 1;
  if (base.heartbeatEnabled !== draft.heartbeatEnabled) count += 1;
  if (base.heartbeatIntervalMinutes !== draft.heartbeatIntervalMinutes) count += 1;
  if (base.heartbeatPrompt !== draft.heartbeatPrompt) count += 1;
  if (base.desktopPreference !== draft.desktopPreference) count += 1;
  if (base.desktopSource !== draft.desktopSource) count += 1;
  if (base.desktopMachineId !== draft.desktopMachineId) count += 1;
  return count;
}

function parseNonNegInt(raw: string): number | null {
  if (raw.trim() === "") return 0;
  if (!/^\d+$/.test(raw.trim())) return null;
  const parsed = Number.parseInt(raw.trim(), 10);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : null;
}

export interface BotConfigDraftSession {
  agentId: string;
  base: BotDraft;
  draft: BotDraft;
  baseVersion: number;
  conflictVersion: number | null;
}

/** Reports how many Bot configuration fields differ from the saved base snapshot. */
export function botConfigDraftChanges(session: BotConfigDraftSession | null, agentId: string): number {
  if (!session || session.agentId !== agentId) return 0;
  return countDraftChanges(session.base, session.draft);
}

export interface BotConfigPaneProps {
  agent: Agent;
  members: Member[];
  canManage: boolean;
  /** Optional preloaded BotView when hosted inside the Bot workbench. */
  botView?: BotView | null;
  /** True when the Bot's bound machine reports an enabled Linux virtual desktop. */
  virtualDesktopEnabled?: boolean;
  /** True when at least one machine in the workspace has the remote virtual desktop pool enabled. */
  workspacePoolEnabled?: boolean;
  /** Workspace machines used to populate the optional fixed virtual desktop host selector. */
  machines?: Machine[];
  /** Optional parent-held draft so unsaved edits survive switching sections and closing the drawer. */
  draftSession?: BotConfigDraftSession | null;
  onDraftSessionChange?: (next: BotConfigDraftSession | null) => void;
  /** Invoked to refresh a parent-managed `botView` after an optimistic-lock conflict. */
  onReloadBot?: () => void;
  /** Show a quick button to jump directly to the Bot workbench. */
  showOpenWorkbench?: boolean;
  /** Invoked after enabling, disabling, or saving Bot configuration. */
  onChanged?: (next: BotView) => void;
}

/**
 * Self-contained Bot configuration pane shared by `AgentConfigSheet` and the Bot workbench drawer.
 * Toggling Bot mode applies immediately; guardrail edits stage locally (or in a parent-held draft)
 * and submit with optimistic locking without discarding unsaved input on external updates.
 */
export function BotConfigPane({
  agent,
  members,
  canManage,
  botView,
  virtualDesktopEnabled = false,
  workspacePoolEnabled = false,
  machines = [],
  draftSession,
  onDraftSessionChange,
  onReloadBot,
  showOpenWorkbench = true,
  onChanged,
}: BotConfigPaneProps) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { timeZone: profileZone } = usePreferences();
  const workspaceId = session.config.workspaceId ?? "";
  const currentUserId = session.user?.id ?? "";

  const fetched = useBot(session.config, agent.id, { enabled: !botView });
  const [localView, setLocalView] = useState<BotView | null>(botView ?? null);
  const view = localView ?? botView ?? fetched.data;

  useEffect(() => {
    if (botView && botView.agent_id === agent.id) {
      setLocalView(botView);
    }
  }, [botView, agent.id]);

  useEffect(() => {
    if (fetched.data && fetched.data.agent_id === agent.id) {
      setLocalView(fetched.data);
    }
  }, [fetched.data, agent.id]);

  const controlled = onDraftSessionChange !== undefined;
  const [internalSession, setInternalSession] = useState<BotConfigDraftSession | null>(null);
  const rawSession = controlled ? (draftSession ?? null) : internalSession;
  const activeSession = rawSession?.agentId === agent.id ? rawSession : null;
  const setSession = useCallback(
    (next: BotConfigDraftSession | null) => {
      if (controlled) onDraftSessionChange(next);
      else setInternalSession(next);
    },
    [controlled, onDraftSessionChange],
  );

  const [toggling, setToggling] = useState(false);
  const [saving, setSaving] = useState(false);
  const [releasingLease, setReleasingLease] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const reloadServer = useCallback(() => {
    if (onReloadBot) onReloadBot();
    else fetched.reload();
  }, [onReloadBot, fetched.reload]);

  // Reconcile incoming Bot view snapshots without discarding unsaved local edits.
  useEffect(() => {
    if (!view || view.agent_id !== agent.id) return;
    const fresh = draftFromView(view, profileZone, agent);
    if (!activeSession) {
      setSession({
        agentId: agent.id,
        base: fresh,
        draft: fresh,
        baseVersion: view.version,
        conflictVersion: null,
      });
      return;
    }
    if (view.version === activeSession.baseVersion) return;
    const dirty = countDraftChanges(activeSession.base, activeSession.draft) > 0;
    if (dirty) {
      if (activeSession.conflictVersion !== view.version) {
        setSession({ ...activeSession, conflictVersion: view.version });
      }
      return;
    }
    setSession({
      agentId: agent.id,
      base: fresh,
      draft: fresh,
      baseVersion: view.version,
      conflictVersion: null,
    });
  }, [view?.agent_id, view?.version, view?.enabled, view?.configured, profileZone, agent.id, agent.created_by, activeSession, setSession]);

  const base = activeSession?.base ?? null;
  const draft = activeSession?.draft ?? null;
  const conflictVersion = activeSession?.conflictVersion ?? null;

  const slots = agent.runtime_pool?.slots ?? [];
  const zones = useMemo(() => listTimeZones(draft?.quietTimezone || profileZone || "UTC"), [draft?.quietTimezone, profileZone]);
  const agentUnavailable = !agent.enabled || Boolean(agent.archived_at);
  const readOnly = !canManage || agentUnavailable;

  const changes = base && draft ? countDraftChanges(base, draft) : 0;

  const blockedReason = useMemo(() => {
    if (!draft) return undefined;
    if (draft.quietEnabled && draft.quietStart === draft.quietEnd) {
      return t("bot.config.invalidQuietHours");
    }
    const wakes = parseNonNegInt(draft.dailyWakeLimit);
    if (wakes === null || wakes > MAX_DAILY_WAKE_LIMIT) return t("bot.config.invalidRange");
    const tokens = parseNonNegInt(draft.dailyTokenBudget);
    if (tokens === null) return t("bot.config.invalidRange");
    const minInterval = parseNonNegInt(draft.minWakeIntervalSeconds);
    if (minInterval === null || minInterval > MAX_MIN_WAKE_INTERVAL_SECONDS) return t("bot.config.invalidRange");
    const hbInterval = parseNonNegInt(draft.heartbeatIntervalMinutes);
    if (
      draft.heartbeatEnabled &&
      (hbInterval === null ||
        hbInterval < MIN_HEARTBEAT_INTERVAL_MINUTES ||
        hbInterval > MAX_HEARTBEAT_INTERVAL_MINUTES)
    ) {
      return t("bot.config.invalidRange");
    }
    return undefined;
  }, [draft, t]);

  // Server enforces `delegated_by` may only keep the current delegator or switch to the caller.
  const memberOptions = useMemo(() => {
    const labelFor = (id: string) => {
      const found = members.find((item) => item.user_id === id);
      if (found) return memberName(found);
      if (id === view?.delegated_by && view.delegated_by_name) return view.delegated_by_name;
      if (id === currentUserId && session.user?.display_name) return session.user.display_name;
      return id.slice(0, 8);
    };
    const allowed: string[] = [];
    const add = (id: string | undefined) => {
      if (id && !allowed.includes(id)) allowed.push(id);
    };
    if (!agent.public) {
      add(view?.delegated_by || agent.created_by);
    } else {
      add(view?.delegated_by || agent.created_by);
      add(currentUserId);
      add(draft?.delegatedBy);
    }
    return allowed.map((id) => ({ id, label: labelFor(id) }));
  }, [members, agent.public, agent.created_by, view?.delegated_by, view?.delegated_by_name, currentUserId, session.user?.display_name, draft?.delegatedBy]);

  const toggleEnabled = async (nextEnabled: boolean) => {
    if (!view || !workspaceId || toggling || readOnly) return;
    setToggling(true);
    setFailure(null);
    try {
      const updated = nextEnabled
        ? await enableBot(
            session.config,
            workspaceId,
            agent.id,
            !view.configured && profileZone
              ? {
                  quiet_hours: {
                    enabled: false,
                    start: DEFAULT_QUIET_START,
                    end: DEFAULT_QUIET_END,
                    timezone: profileZone,
                  },
                }
              : undefined,
            view.version,
          )
        : await disableBot(session.config, workspaceId, agent.id, view.version);
      setLocalView(updated);
      const nextDraft = draftFromView(updated, profileZone, agent);
      if (activeSession && countDraftChanges(activeSession.base, activeSession.draft) > 0) {
        setSession(
          activeSession.conflictVersion !== null
            ? { ...activeSession, conflictVersion: updated.version }
            : { ...activeSession, baseVersion: updated.version, conflictVersion: null },
        );
      } else {
        setSession({
          agentId: agent.id,
          base: nextDraft,
          draft: nextDraft,
          baseVersion: updated.version,
          conflictVersion: null,
        });
      }
      invalidateShared(catalogKey(session.config, "agents"));
      invalidateShared(catalogKey(session.config, "agents:paged"));
      invalidateShared(catalogKey(session.config, `agent:${agent.id}`));
      onChanged?.(updated);
      toast({ message: t(updated.enabled ? "bot.action.enabledToast" : "bot.action.disabledToast") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      setFailure(err);
      if (err?.code === "precondition_failed") {
        reloadServer();
      }
      const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
      toast({ message: t(reason ?? err?.messageKey ?? "error.internal_error"), tone: "error" });
    } finally {
      setToggling(false);
    }
  };

  const save = async (targetVersion?: number) => {
    if (!view || !draft || !base || !activeSession || !workspaceId || blockedReason || saving) return;
    setSaving(true);
    setFailure(null);
    const body: BotUpdateInput = {};
    if (agent.public && draft.delegatedBy !== base.delegatedBy && draft.delegatedBy) {
      body.delegated_by = draft.delegatedBy;
    }
    if (draft.wakeSlotId !== base.wakeSlotId) {
      body.wake_slot_id = draft.wakeSlotId;
    }
    if (
      draft.quietEnabled !== base.quietEnabled ||
      draft.quietStart !== base.quietStart ||
      draft.quietEnd !== base.quietEnd ||
      draft.quietTimezone !== base.quietTimezone
    ) {
      body.quiet_hours = {
        enabled: draft.quietEnabled,
        start: draft.quietStart || DEFAULT_QUIET_START,
        end: draft.quietEnd || DEFAULT_QUIET_END,
        timezone: draft.quietTimezone || "UTC",
      };
    }
    if (draft.dailyWakeLimit !== base.dailyWakeLimit) {
      body.daily_wake_limit = parseNonNegInt(draft.dailyWakeLimit) ?? DEFAULT_DAILY_WAKE_LIMIT;
    }
    if (draft.dailyTokenBudget !== base.dailyTokenBudget) {
      body.daily_token_budget = parseNonNegInt(draft.dailyTokenBudget) ?? 0;
    }
    if (draft.minWakeIntervalSeconds !== base.minWakeIntervalSeconds) {
      body.min_wake_interval_seconds = parseNonNegInt(draft.minWakeIntervalSeconds) ?? DEFAULT_MIN_WAKE_INTERVAL_SECONDS;
    }
    if (draft.heartbeatEnabled !== base.heartbeatEnabled) {
      body.heartbeat_enabled = draft.heartbeatEnabled;
    }
    if (draft.heartbeatIntervalMinutes !== base.heartbeatIntervalMinutes) {
      body.heartbeat_interval_minutes =
        parseNonNegInt(draft.heartbeatIntervalMinutes) ?? DEFAULT_HEARTBEAT_INTERVAL_MINUTES;
    }
    if (draft.heartbeatPrompt !== base.heartbeatPrompt) {
      body.heartbeat_prompt = draft.heartbeatPrompt;
    }
    if (draft.desktopPreference !== base.desktopPreference) {
      body.desktop_preference = draft.desktopPreference;
    }
    if (draft.desktopSource !== base.desktopSource) {
      body.desktop_source = draft.desktopSource;
    }
    if (draft.desktopMachineId !== base.desktopMachineId) {
      body.desktop_machine_id = draft.desktopSource === "local" ? "" : draft.desktopMachineId;
    }

    const ifMatch = targetVersion ?? activeSession.baseVersion;
    try {
      const updated = await updateBot(session.config, workspaceId, agent.id, body, ifMatch);
      setLocalView(updated);
      const nextDraft = draftFromView(updated, profileZone, agent);
      setSession({
        agentId: agent.id,
        base: nextDraft,
        draft: nextDraft,
        baseVersion: updated.version,
        conflictVersion: null,
      });
      invalidateShared(catalogKey(session.config, "agents"));
      invalidateShared(catalogKey(session.config, "agents:paged"));
      invalidateShared(catalogKey(session.config, `agent:${agent.id}`));
      onChanged?.(updated);
      toast({ message: t("bot.config.saved") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      if (err?.code === "precondition_failed") {
        const actualRaw = err.details?.actual;
        const actual =
          typeof actualRaw === "number" && Number.isInteger(actualRaw) ? actualRaw : view.version;
        setSession({ ...activeSession, conflictVersion: actual });
        setFailure(null);
        reloadServer();
      } else {
        setFailure(err);
      }
    } finally {
      setSaving(false);
    }
  };

  const reloadLatest = () => {
    if (view && view.agent_id === agent.id) {
      const fresh = draftFromView(view, profileZone, agent);
      setSession({
        agentId: agent.id,
        base: fresh,
        draft: fresh,
        baseVersion: view.version,
        conflictVersion: null,
      });
    }
    setFailure(null);
    reloadServer();
  };

  const discard = () => {
    if (!view || !activeSession) return;
    const fresh = draftFromView(view, profileZone, agent);
    setSession({
      agentId: agent.id,
      base: fresh,
      draft: fresh,
      baseVersion: view.version,
      conflictVersion: null,
    });
    setFailure(null);
  };

  const poolMachines = useMemo(() => {
    const rank = (machine: Machine) => {
      if (machine.daemon_state === "online" && machine.virtual_desktop_pool?.docker_available) return 0;
      if (machine.daemon_state === "online") return 1;
      return 2;
    };
    return machines
      .filter((machine) => Boolean(machine.virtual_desktop_pool?.enabled) && !machine.revocation_reason)
      .sort((a, b) => rank(a) - rank(b) || (a.name || a.id).localeCompare(b.name || b.id));
  }, [machines]);

  const showDesktopHostPicker = Boolean(
    draft &&
      draft.desktopSource !== "local" &&
      (workspacePoolEnabled || poolMachines.length > 0 || Boolean(draft.desktopMachineId)),
  );
  const leasedInstance = view?.status.virtual_desktop?.instance ?? null;
  const leaseHostMismatch = Boolean(
    draft &&
      leasedInstance &&
      draft.desktopSource !== "local" &&
      draft.desktopMachineId &&
      leasedInstance.machine_id !== draft.desktopMachineId,
  );

  const releaseLeasedDesktop = async () => {
    if (!workspaceId || releasingLease || readOnly) return;
    setReleasingLease(true);
    setFailure(null);
    try {
      const nextSummary = await releaseBotVirtualDesktop(session.config, agent.id, workspaceId);
      setLocalView((prev) =>
        prev
          ? {
              ...prev,
              status: {
                ...prev.status,
                virtual_desktop: nextSummary,
              },
            }
          : prev,
      );
      reloadServer();
      toast({ message: t("bot.config.releaseLeaseToast") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
      toast({ message: t(reason ?? err?.messageKey ?? "error.internal_error"), tone: "error" });
    } finally {
      setReleasingLease(false);
    }
  };

  if (fetched.loading && !view) {
    return <StatePanel kind="loading" title={t("common.loading")} />;
  }

  if (fetched.failure && !view) {
    return <ErrorNotice failure={fetched.failure} onRetry={fetched.reload} />;
  }

  if (!view || !draft || !activeSession) {
    return <StatePanel kind="loading" title={t("common.loading")} />;
  }

  const update = (patch: Partial<BotDraft>) => {
    setSession({
      ...activeSession,
      draft: { ...activeSession.draft, ...patch },
    });
  };

  return (
    <div className="flex flex-col gap-4">
      <Card className="p-4 desk:p-5">
        <div className="flex flex-wrap items-center gap-3">
          <span className="grid size-9 flex-none place-items-center rounded-[10px] bg-sage-100 text-brand-500">
            <Bot className="h-4.5 w-4.5" aria-hidden="true" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-2">
              <b className="text-base font-semibold text-ink">{t("bot.config.title")}</b>
              <BotStateBadge
                state={view.status.state}
                activeRunStartedAt={view.status.active_run_started_at}
                nextWakeAt={view.status.next_wake_at}
                compact
              />
            </div>
            {agentUnavailable ? (
              <span className="mt-0.5 block text-tiny text-warn">{t("bot.config.agentUnavailable")}</span>
            ) : null}
          </div>
          {showOpenWorkbench && view.enabled && !agent.archived_at ? (
            <Button
              size="sm"
              variant="default"
              onClick={() => navigate(`agents/${agent.id}/bot`)}
              className="gap-1"
            >
              {t("bot.openWorkbench")}
              <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          ) : null}
          <Switch
            checked={view.enabled}
            disabled={readOnly || toggling}
            aria-label={t("bot.config.toggle")}
            onCheckedChange={(checked) => void toggleEnabled(checked)}
          />
        </div>
      </Card>

      {conflictVersion !== null ? (
        <div
          role="alert"
          className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-warn-line bg-warn-bg px-3.5 py-2.5 text-small text-warn"
        >
          <span className="inline-flex items-center gap-1.5 font-medium">
            <AlertTriangle className="h-4 w-4 flex-none" aria-hidden="true" />
            <span>{t("bot.config.conflict")}</span>
          </span>
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant="default" className="h-7 px-2.5 text-micro" onClick={reloadLatest}>
              {t("bot.memory.reloadLatest")}
            </Button>
            <Button
              size="sm"
              variant="primary"
              className="h-7 px-2.5 text-micro"
              disabled={saving || Boolean(blockedReason)}
              onClick={() => void save(Math.max(view.version, conflictVersion))}
            >
              {t("bot.memory.overwrite")}
            </Button>
          </div>
        </div>
      ) : null}

      {failure ? <ErrorNotice failure={failure} /> : null}

      {view.enabled || view.configured ? (
        <>
          <Card className="divide-y divide-line-soft">
            <div className="grid grid-cols-1 gap-4 p-4 sm:grid-cols-2 desk:p-5">
              <div className="flex flex-col gap-1.5">
                <label className="flex items-center gap-1.5 text-small font-medium text-ink">
                  <span>{t("bot.config.delegatedBy")}</span>
                  {!agent.public ? (
                    <span className="inline-flex items-center gap-1 rounded-pill bg-surface-3 px-1.5 py-0.5 text-[11px] font-normal text-ink-3">
                      <Lock className="h-2.5 w-2.5" aria-hidden="true" />
                      {t("bot.config.delegatedByPrivate")}
                    </span>
                  ) : null}
                </label>
                <Select
                  value={draft.delegatedBy || undefined}
                  disabled={readOnly || !agent.public || memberOptions.length <= 1}
                  onValueChange={(value) => update({ delegatedBy: value })}
                >
                  <SelectTrigger aria-label={t("bot.config.delegatedBy")}>
                    <SelectValue placeholder={t("bot.config.delegatedByPlaceholder")} />
                  </SelectTrigger>
                  <SelectContent>
                    {memberOptions.map((member) => (
                      <SelectItem key={member.id} value={member.id}>
                        {member.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className="flex flex-col gap-1.5">
                <label className="text-small font-medium text-ink">{t("bot.config.wakeSlot")}</label>
                <Select
                  value={draft.wakeSlotId || DEFAULT_SLOT_SENTINEL}
                  disabled={readOnly}
                  onValueChange={(value) => update({ wakeSlotId: value === DEFAULT_SLOT_SENTINEL ? "" : value })}
                >
                  <SelectTrigger aria-label={t("bot.config.wakeSlot")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={DEFAULT_SLOT_SENTINEL}>{t("bot.config.wakeSlotDefault")}</SelectItem>
                    {slots.map((slot) => (
                      <SelectItem key={slot.id} value={slot.id}>
                        {slot.id} · {slot.tool}
                        {slot.model ? ` · ${slot.model}` : ""}
                      </SelectItem>
                    ))}
                    {draft.wakeSlotId && !slots.some((slot) => slot.id === draft.wakeSlotId) ? (
                      <SelectItem value={draft.wakeSlotId}>{draft.wakeSlotId}</SelectItem>
                    ) : null}
                  </SelectContent>
                </Select>
              </div>
              {virtualDesktopEnabled ||
              workspacePoolEnabled ||
              draft.desktopPreference !== DEFAULT_DESKTOP_PREFERENCE ? (
                <div className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink">{t("bot.config.desktopPreference")}</span>
                  <Select
                    value={draft.desktopPreference}
                    disabled={readOnly}
                    onValueChange={(value) => update({ desktopPreference: value as BotDesktopPreference })}
                  >
                    <SelectTrigger aria-label={t("bot.config.desktopPreference")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="host_first">{t("bot.config.desktopPreference.hostFirst")}</SelectItem>
                      <SelectItem value="virtual_first">{t("bot.config.desktopPreference.virtualFirst")}</SelectItem>
                      <SelectItem value="virtual_only">{t("bot.config.desktopPreference.virtualOnly")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              ) : null}
              {agent.runtime_kind !== "official" &&
              (workspacePoolEnabled || poolMachines.length > 0 || draft.desktopSource !== DEFAULT_DESKTOP_SOURCE) ? (
                <div className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink">{t("bot.config.desktopSource")}</span>
                  <Select
                    value={draft.desktopSource}
                    disabled={readOnly}
                    onValueChange={(value) => {
                      const nextSource = value as BotDesktopSource;
                      update(
                        nextSource === "local"
                          ? { desktopSource: nextSource, desktopMachineId: "" }
                          : { desktopSource: nextSource },
                      );
                    }}
                  >
                    <SelectTrigger aria-label={t("bot.config.desktopSource")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">{t("bot.config.desktopSource.auto")}</SelectItem>
                      <SelectItem value="local">{t("bot.config.desktopSource.local")}</SelectItem>
                      <SelectItem value="pool">{t("bot.config.desktopSource.pool")}</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              ) : null}
              {showDesktopHostPicker ? (
                <div className="flex flex-col gap-1.5">
                  <span className="text-small font-medium text-ink">{t("bot.config.desktopMachine")}</span>
                  <Select
                    value={draft.desktopMachineId || AUTO_HOST_SENTINEL}
                    disabled={readOnly}
                    onValueChange={(value) =>
                      update({ desktopMachineId: value === AUTO_HOST_SENTINEL ? "" : value })
                    }
                  >
                    <SelectTrigger aria-label={t("bot.config.desktopMachine")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value={AUTO_HOST_SENTINEL}>{t("bot.config.desktopMachineAuto")}</SelectItem>
                      {poolMachines.map((machine) => {
                        const pool = machine.virtual_desktop_pool;
                        const used = pool?.active_instances ?? 0;
                        const max = pool?.max_instances ?? 0;
                        const online = machine.daemon_state === "online";
                        const dockerOK = Boolean(pool?.docker_available);
                        const tone = online && dockerOK ? "ok" : online ? "warn" : "off";
                        const meta = !online
                          ? `${t("bot.desktop.offline")} · ${used}/${max}`
                          : !dockerOK
                            ? `${t("bot.config.desktopMachineNoDocker")} · ${used}/${max}`
                            : `${used}/${max}`;
                        return (
                          <SelectItem key={machine.id} value={machine.id}>
                            <span className="inline-flex min-w-0 items-center gap-2">
                              <StatusDot tone={tone} className="h-1.5 w-1.5 flex-none" />
                              <span className="truncate">{machine.name || machine.hostname || machine.id.slice(0, 8)}</span>
                              <span className="flex-none font-mono text-micro text-ink-3 tabular-nums">{meta}</span>
                            </span>
                          </SelectItem>
                        );
                      })}
                      {draft.desktopMachineId && !poolMachines.some((machine) => machine.id === draft.desktopMachineId) ? (
                        <SelectItem value={draft.desktopMachineId}>
                          <span className="inline-flex min-w-0 items-center gap-2">
                            <StatusDot tone="off" className="h-1.5 w-1.5 flex-none" />
                            <span className="truncate">
                              {machines.find((machine) => machine.id === draft.desktopMachineId)?.name ||
                                view.status.virtual_desktop?.pinned_machine_name ||
                                draft.desktopMachineId.slice(0, 8)}
                            </span>
                            <span className="flex-none text-micro text-ink-3">
                              {t("bot.config.desktopMachineUnavailable")}
                            </span>
                          </span>
                        </SelectItem>
                      ) : null}
                    </SelectContent>
                  </Select>
                </div>
              ) : null}
              {leaseHostMismatch && leasedInstance ? (
                <div
                  role="status"
                  className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-warn-line bg-warn-bg px-3 py-2 text-micro text-warn sm:col-span-2"
                >
                  <span className="inline-flex min-w-0 items-center gap-1.5 font-medium">
                    <AlertTriangle className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
                    <span className="truncate">
                      {t("bot.config.desktopMachineLeaseMismatch", {
                        host: leasedInstance.machine_name || leasedInstance.machine_id.slice(0, 8),
                      })}
                    </span>
                  </span>
                  {!readOnly ? (
                    <Button
                      size="sm"
                      variant="default"
                      className="h-7 px-2.5 text-micro"
                      disabled={releasingLease}
                      onClick={() => void releaseLeasedDesktop()}
                    >
                      {t("bot.config.releaseLease")}
                    </Button>
                  ) : null}
                </div>
              ) : null}
            </div>

            <div className="flex flex-col gap-3 p-4 desk:p-5">
              <div className="flex items-center justify-between gap-3">
                <span className="text-small font-medium text-ink">{t("bot.config.quietHours")}</span>
                <Switch
                  checked={draft.quietEnabled}
                  disabled={readOnly}
                  aria-label={t("bot.config.quietHours")}
                  onCheckedChange={(checked) => update({ quietEnabled: checked })}
                />
              </div>
              {draft.quietEnabled ? (
                <div className="grid grid-cols-2 gap-3 sm:grid-cols-[1fr_1fr_1.4fr]">
                  <div className="flex flex-col gap-1">
                    <label htmlFor="bot-quiet-start" className="text-micro text-ink-3">
                      {t("bot.config.quietStart")}
                    </label>
                    <Input
                      id="bot-quiet-start"
                      type="time"
                      value={draft.quietStart}
                      disabled={readOnly}
                      onChange={(event) => update({ quietStart: event.target.value })}
                    />
                  </div>
                  <div className="flex flex-col gap-1">
                    <label htmlFor="bot-quiet-end" className="text-micro text-ink-3">
                      {t("bot.config.quietEnd")}
                    </label>
                    <Input
                      id="bot-quiet-end"
                      type="time"
                      value={draft.quietEnd}
                      disabled={readOnly}
                      onChange={(event) => update({ quietEnd: event.target.value })}
                    />
                  </div>
                  <div className="col-span-2 flex flex-col gap-1 sm:col-span-1">
                    <label className="text-micro text-ink-3">{t("bot.config.timezone")}</label>
                    <Select
                      value={draft.quietTimezone}
                      disabled={readOnly}
                      onValueChange={(value) => update({ quietTimezone: value })}
                    >
                      <SelectTrigger aria-label={t("bot.config.timezone")}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {zones.map((zone) => (
                          <SelectItem key={zone} value={zone}>
                            {zone}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              ) : null}
            </div>

            <div className="flex flex-col gap-3 p-4 desk:p-5">
              <span className="text-small font-medium text-ink">{t("bot.config.budget")}</span>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-daily-wakes" className="text-micro text-ink-3">
                    {t("bot.config.dailyWakeLimit")}
                  </label>
                  <Input
                    id="bot-daily-wakes"
                    type="number"
                    min={0}
                    max={MAX_DAILY_WAKE_LIMIT}
                    inputMode="numeric"
                    value={draft.dailyWakeLimit}
                    disabled={readOnly}
                    placeholder={t("bot.config.zeroUnlimited")}
                    onChange={(event) => update({ dailyWakeLimit: event.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-daily-tokens" className="text-micro text-ink-3">
                    {t("bot.config.dailyTokenBudget")}
                  </label>
                  <Input
                    id="bot-daily-tokens"
                    type="number"
                    min={0}
                    step={1000}
                    inputMode="numeric"
                    value={draft.dailyTokenBudget}
                    disabled={readOnly}
                    placeholder={t("bot.config.zeroUnlimited")}
                    onChange={(event) => update({ dailyTokenBudget: event.target.value })}
                  />
                </div>
                <div className="flex flex-col gap-1">
                  <label htmlFor="bot-min-interval" className="text-micro text-ink-3">
                    {t("bot.config.minWakeInterval")}
                  </label>
                  <Input
                    id="bot-min-interval"
                    type="number"
                    min={0}
                    max={MAX_MIN_WAKE_INTERVAL_SECONDS}
                    inputMode="numeric"
                    value={draft.minWakeIntervalSeconds}
                    disabled={readOnly}
                    onChange={(event) => update({ minWakeIntervalSeconds: event.target.value })}
                  />
                </div>
              </div>
            </div>

            <div className="flex flex-col gap-3 p-4 desk:p-5">
              <div className="flex items-center justify-between gap-3">
                <span className="text-small font-medium text-ink">{t("bot.config.heartbeat")}</span>
                <Switch
                  checked={draft.heartbeatEnabled}
                  disabled={readOnly}
                  aria-label={t("bot.config.heartbeat")}
                  onCheckedChange={(checked) => update({ heartbeatEnabled: checked })}
                />
              </div>
              {draft.heartbeatEnabled ? (
                <div className="flex flex-col gap-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <div className="w-28">
                      <Input
                        id="bot-hb-interval"
                        type="number"
                        min={MIN_HEARTBEAT_INTERVAL_MINUTES}
                        max={MAX_HEARTBEAT_INTERVAL_MINUTES}
                        inputMode="numeric"
                        aria-label={t("bot.config.heartbeatInterval")}
                        value={draft.heartbeatIntervalMinutes}
                        disabled={readOnly}
                        onChange={(event) => update({ heartbeatIntervalMinutes: event.target.value })}
                      />
                    </div>
                    <span className="text-micro text-ink-3">{t("bot.config.heartbeatInterval")}</span>
                    <div className="ml-auto flex flex-wrap gap-1">
                      {HEARTBEAT_PRESETS.map((preset) => {
                        const active = draft.heartbeatIntervalMinutes === String(preset.minutes);
                        return (
                          <button
                            key={preset.minutes}
                            type="button"
                            disabled={readOnly}
                            onClick={() => update({ heartbeatIntervalMinutes: String(preset.minutes) })}
                            className={cn(
                              "rounded-pill border px-2 py-0.5 font-mono text-micro transition-colors",
                              active
                                ? "border-brand bg-brand-solid text-on-brand"
                                : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                            )}
                          >
                            {preset.label}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                  <Textarea
                    rows={3}
                    value={draft.heartbeatPrompt}
                    disabled={readOnly}
                    aria-label={t("bot.config.heartbeatPrompt")}
                    placeholder={t("bot.config.heartbeatPromptPlaceholder")}
                    onChange={(event) => update({ heartbeatPrompt: event.target.value })}
                  />
                </div>
              ) : null}
            </div>
          </Card>

          {!readOnly && changes > 0 ? (
            <AgentSaveBar
              changes={changes}
              saving={saving}
              failure={failure}
              blockedReason={blockedReason}
              onSave={() => void save()}
              onDiscard={discard}
            />
          ) : null}
        </>
      ) : null}
    </div>
  );
}
