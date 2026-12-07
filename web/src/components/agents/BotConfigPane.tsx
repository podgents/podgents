import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowUpRight, Bot, Lock } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { memberName } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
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
  type BotUpdateInput,
  type BotView,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { listTimeZones } from "@/lib/format";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { usePreferences } from "@/providers/preferences";

const DEFAULT_SLOT_SENTINEL = "__default__";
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
  return count;
}

function parseNonNegInt(raw: string): number | null {
  if (raw.trim() === "") return 0;
  if (!/^\d+$/.test(raw.trim())) return null;
  const parsed = Number.parseInt(raw.trim(), 10);
  return Number.isSafeInteger(parsed) && parsed >= 0 ? parsed : null;
}

export interface BotConfigPaneProps {
  agent: Agent;
  members: Member[];
  canManage: boolean;
  /** Optional preloaded BotView when hosted inside the Bot workbench. */
  botView?: BotView | null;
  /** Show a quick button to jump directly to the Bot workbench. */
  showOpenWorkbench?: boolean;
  /** Invoked after enabling, disabling, or saving Bot configuration. */
  onChanged?: (next: BotView) => void;
}

/**
 * Self-contained Bot configuration pane shared by `AgentConfigSheet` and the Bot workbench drawer.
 * Toggling Bot mode applies immediately; guardrail edits stage locally and submit with optimistic locking.
 */
export function BotConfigPane({
  agent,
  members,
  canManage,
  botView,
  showOpenWorkbench = true,
  onChanged,
}: BotConfigPaneProps) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { timeZone: profileZone } = usePreferences();
  const workspaceId = session.config.workspaceId ?? "";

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

  const [base, setBase] = useState<BotDraft | null>(null);
  const [draft, setDraft] = useState<BotDraft | null>(null);
  const [toggling, setToggling] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const keepDraftRef = useRef(false);

  useEffect(() => {
    if (!view || view.agent_id !== agent.id) return;
    const next = draftFromView(view, profileZone, agent);
    if (keepDraftRef.current) {
      keepDraftRef.current = false;
      setBase(next);
      return;
    }
    setBase(next);
    setDraft(next);
  }, [view?.agent_id, view?.version, view?.enabled, view?.configured, profileZone, agent.created_by]);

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

  const memberOptions = useMemo(() => {
    const list = members.map((item) => ({ id: item.user_id, label: memberName(item) }));
    const currentId = draft?.delegatedBy || view?.delegated_by;
    if (currentId && !list.some((item) => item.id === currentId)) {
      list.unshift({
        id: currentId,
        label: view?.delegated_by_name || currentId.slice(0, 8),
      });
    }
    return list;
  }, [members, draft?.delegatedBy, view?.delegated_by, view?.delegated_by_name]);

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
      setBase(nextDraft);
      setDraft(nextDraft);
      invalidateShared(catalogKey(session.config, "agents"));
      invalidateShared(catalogKey(session.config, "agents:paged"));
      invalidateShared(catalogKey(session.config, `agent:${agent.id}`));
      onChanged?.(updated);
      toast({ message: t(updated.enabled ? "bot.action.enabledToast" : "bot.action.disabledToast") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      setFailure(err);
      if (err?.code === "precondition_failed") {
        fetched.reload();
      }
      const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
      toast({ message: t(reason ?? err?.messageKey ?? "error.internal_error"), tone: "error" });
    } finally {
      setToggling(false);
    }
  };

  const save = async () => {
    if (!view || !draft || !base || !workspaceId || blockedReason || saving) return;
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

    try {
      const updated = await updateBot(session.config, workspaceId, agent.id, body, view.version);
      setLocalView(updated);
      const nextDraft = draftFromView(updated, profileZone, agent);
      setBase(nextDraft);
      setDraft(nextDraft);
      invalidateShared(catalogKey(session.config, "agents"));
      invalidateShared(catalogKey(session.config, "agents:paged"));
      invalidateShared(catalogKey(session.config, `agent:${agent.id}`));
      onChanged?.(updated);
      toast({ message: t("bot.config.saved") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      setFailure(err);
      if (err?.code === "precondition_failed") {
        keepDraftRef.current = true;
        toast({ message: t("bot.config.conflict"), tone: "error" });
        fetched.reload();
      }
    } finally {
      setSaving(false);
    }
  };

  const discard = () => {
    if (!base) return;
    setDraft(base);
    setFailure(null);
  };

  if (fetched.loading && !view) {
    return <StatePanel kind="loading" title={t("common.loading")} />;
  }

  if (fetched.failure && !view) {
    return <ErrorNotice failure={fetched.failure} onRetry={fetched.reload} />;
  }

  if (!view || !draft) {
    return <StatePanel kind="loading" title={t("common.loading")} />;
  }

  const update = (patch: Partial<BotDraft>) => {
    setDraft((current) => (current ? { ...current, ...patch } : current));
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
                  disabled={readOnly || !agent.public}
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
