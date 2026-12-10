import { useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  Brain,
  ChevronDown,
  Globe,
  Monitor,
  Plus,
  Server,
  ShieldAlert,
  Sparkles,
  Trash2,
} from "lucide-react";

import { ModelPicker, TOOL_DEFAULT } from "@/components/agents/ModelPicker";
import { QuotaCompactStrip, formatResetCountdown } from "@/components/quota/QuotaSummary";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useNow } from "@/hooks/useNow";
import {
  AGENT_TOOLS,
  TOOL_META,
  type AgentRuntimeKind,
  type AgentTool,
  type FailoverPolicy,
  type Machine,
  type RuntimeSlot,
  type SchedulingMode,
  type ToolQuota,
  type WorkspaceModel,
} from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import {
  createRuntimeSlotDraft,
  type RuntimePoolDraft,
  type RuntimeSlotDraft,
} from "./draft";
import {
  bundledThinkingLevelsOf,
  compatibleThinkingLevel,
  modelOptionOf,
  modelOptionsOf,
  modelSelectionPatch,
} from "./modelOptions";
import { activeMachines, machineStateKey, usableTools } from "./runtime";

export interface RuntimePoolSectionProps {
  pool: RuntimePoolDraft;
  machines: Machine[] | null;
  liveSlots?: RuntimeSlot[];
  serviceModels?: WorkspaceModel[];
  modelServiceConfigured?: boolean;
  officialRuntimeEnabled?: boolean;
  localRuntimeAvailable?: boolean;
  localMachineId?: string;
  localOwnerId?: string;
  disabled?: boolean;
  onChange: (pool: RuntimePoolDraft) => void;
}

const SCHEDULING_MODES: SchedulingMode[] = [
  "priority",
  "quota_aware",
  "least_loaded",
  "round_robin",
  "weighted",
];

const COMPACT_SELECT = "h-8 rounded-sm px-2.5 text-mini";
const COMPACT_INPUT = "h-8 rounded-sm px-2.5 font-mono text-mini desk:text-mini tabular-nums";

function findQuotaForTarget(machines: Machine[] | null, machineId: string, tool: AgentTool): ToolQuota | undefined {
  if (!machineId) return undefined;
  const machine = machines?.find((item) => item.id === machineId);
  if (!machine) return undefined;
  const fromTool = machine.tools.find((item) => item.tool === tool)?.quota;
  if (fromTool) return fromTool;
  return machine.tool_quotas?.find((item) => item.tool === tool);
}

/**
 * Backup runtime pool and scheduling/failover controls.
 *
 * Slot 0 stays rendered in the primary runtime fields above so existing forms keep their layout,
 * while backup slots (#2..#N), scheduling mode, and failover policy live here.
 */
export function RuntimePoolSection({
  pool,
  machines,
  liveSlots,
  serviceModels = [],
  modelServiceConfigured = false,
  officialRuntimeEnabled = true,
  localRuntimeAvailable = false,
  localMachineId = "",
  localOwnerId = "",
  disabled = false,
  onChange,
}: RuntimePoolSectionProps) {
  const { t, locale } = useI18n();
  const [policyOpen, setPolicyOpen] = useState(() => pool.slots.length > 1 || pool.scheduling_mode !== "priority");
  const now = useNow(Boolean(liveSlots?.some((slot) => Boolean(slot.cooldown_until))));
  const machineOptions = activeMachines(machines);
  const localDeviceOptions = machineOptions
    .filter(
      (item) =>
        item.kind === "desktop" && (!localOwnerId || !item.owner_user_id || item.owner_user_id === localOwnerId),
    )
    .sort((left, right) => {
      if (left.id === localMachineId && right.id !== localMachineId) return -1;
      if (right.id === localMachineId && left.id !== localMachineId) return 1;
      const leftOnline = left.daemon_state === "online" ? 0 : 1;
      const rightOnline = right.daemon_state === "online" ? 0 : 1;
      return leftOnline - rightOnline || left.name.localeCompare(right.name);
    });

  const primaryLive = liveSlots?.[0];
  const primaryQuota =
    primaryLive?.quota ??
    (pool.slots[0]?.runtime_kind === "machine"
      ? findQuotaForTarget(machines, pool.slots[0].machine_id, pool.slots[0].tool)
      : undefined);

  const backupSlots = pool.slots.slice(1);
  const canAdd = !disabled && pool.slots.length < 16;

  const updateSlots = (nextSlots: RuntimeSlotDraft[]) => {
    const normalized = nextSlots.map((slot, idx) => ({ ...slot, priority: idx }));
    onChange({ ...pool, slots: normalized });
  };

  const updateSlot = (index: number, patch: Partial<RuntimeSlotDraft>) => {
    const next = pool.slots.map((slot, idx) => (idx === index ? { ...slot, ...patch } : slot));
    updateSlots(next);
  };

  const moveSlot = (index: number, delta: -1 | 1) => {
    const target = index + delta;
    if (target < 0 || target >= pool.slots.length) return;
    const next = [...pool.slots];
    const [moved] = next.splice(index, 1);
    if (!moved) return;
    next.splice(target, 0, moved);
    updateSlots(next);
  };

  const removeSlot = (index: number) => {
    if (pool.slots.length <= 1) return;
    const next = pool.slots.filter((_, idx) => idx !== index);
    updateSlots(next);
  };

  const addBackupSlot = () => {
    if (!canAdd) return;
    const baseSlot = pool.slots[0];
    // Pick a different tool or machine by default if available so adding a backup feels immediate.
    const nextMachine =
      machineOptions.find((m) => m.id !== baseSlot?.machine_id && usableTools(m).length > 0) ??
      machineOptions.find((m) => m.id === baseSlot?.machine_id) ??
      machineOptions[0];
    const nextTools = usableTools(nextMachine);
    const alternateTool =
      nextTools.find((tool) => tool.tool !== baseSlot?.tool)?.tool ??
      nextTools[0]?.tool ??
      baseSlot?.tool ??
      "claude-code";

    const added = createRuntimeSlotDraft(
      {
        runtime_kind: nextMachine ? "machine" : (baseSlot?.runtime_kind ?? "machine"),
        machine_id: nextMachine?.id ?? "",
        tool: alternateTool,
        priority: pool.slots.length,
        weight: 1,
      },
      pool.slots.length,
    );
    setPolicyOpen(true);
    updateSlots([...pool.slots, added]);
  };

  const updateFailover = (patch: Partial<FailoverPolicy>) => {
    onChange({
      ...pool,
      failover: { ...pool.failover, ...patch },
    });
  };

  const primaryCooldown = primaryLive?.cooldown_until
    ? formatResetCountdown(primaryLive.cooldown_until, now, locale)
    : null;

  return (
    <div className="rounded-[12px] border border-line bg-surface-2/60 transition-colors duration-150">
      <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <button
            type="button"
            aria-expanded={policyOpen}
            onClick={() => setPolicyOpen((prev) => !prev)}
            className="inline-flex items-center gap-1.5 text-mini font-semibold text-ink transition-colors hover:text-brand-600 focus-visible:outline-none"
          >
            <ChevronDown
              className={cn("h-3.5 w-3.5 text-ink-3 transition-transform duration-150", policyOpen && "rotate-180")}
              aria-hidden="true"
            />
            {t("agent.pool.title")}
          </button>
          <span className="rounded-pill bg-surface px-2 py-0.5 font-mono text-micro text-ink-3 ring-1 ring-line">
            {t("agent.pool.slotCount", { count: pool.slots.length })}
          </span>
          {primaryQuota ? <QuotaCompactStrip quota={primaryQuota} /> : null}
          {primaryCooldown ? (
            <span className="inline-flex items-center gap-1 rounded-pill bg-warn-bg px-2 py-0.5 text-micro font-medium text-warn">
              <ShieldAlert className="h-3 w-3" aria-hidden="true" />
              {primaryCooldown}
            </span>
          ) : null}
        </div>

        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={!canAdd}
          onClick={addBackupSlot}
          className="h-7 gap-1 rounded-sm bg-surface px-2.5 text-micro"
        >
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("agent.pool.addSlot")}
        </Button>
      </div>

      {policyOpen ? (
        <div className="border-t border-line">
          <div className="flex flex-col gap-2.5 px-3.5 py-3">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <label className="flex flex-col gap-1.5">
                <span className="text-micro font-medium leading-none text-ink-3">{t("agent.pool.scheduling")}</span>
                <Select
                  value={pool.scheduling_mode}
                  disabled={disabled}
                  onValueChange={(value) => onChange({ ...pool, scheduling_mode: value as SchedulingMode })}
                >
                  <SelectTrigger className={COMPACT_SELECT}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {SCHEDULING_MODES.map((mode) => (
                        <SelectItem key={mode} value={mode}>
                          {t(`agent.pool.mode.${mode}`)}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </label>

              <label className="flex flex-col gap-1.5">
                <span className="text-micro font-medium leading-none text-ink-3">{t("agent.pool.maxAttempts")}</span>
                <Input
                  type="number"
                  min={1}
                  max={10}
                  disabled={disabled || !pool.failover.enabled}
                  value={pool.failover.max_attempts}
                  onChange={(e) =>
                    updateFailover({ max_attempts: Math.max(1, Math.min(10, Number(e.target.value) || 1)) })
                  }
                  className={COMPACT_INPUT}
                />
              </label>

              <label className="flex flex-col gap-1.5">
                <span className="text-micro font-medium leading-none text-ink-3">{t("agent.pool.cooldown")}</span>
                <Input
                  type="number"
                  min={0}
                  max={86400}
                  step={30}
                  disabled={disabled || !pool.failover.enabled}
                  value={pool.failover.cooldown_seconds}
                  onChange={(e) =>
                    updateFailover({ cooldown_seconds: Math.max(0, Math.min(86400, Number(e.target.value) || 0)) })
                  }
                  className={COMPACT_INPUT}
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <label
                className={cn(
                  "flex h-8 cursor-pointer items-center justify-between gap-2 rounded-sm border border-line bg-surface px-2.5 transition-colors hover:border-line-2",
                  disabled && "cursor-not-allowed opacity-60",
                )}
              >
                <span className="text-mini font-medium text-ink-2">{t("agent.pool.failover")}</span>
                <Switch
                  checked={pool.failover.enabled}
                  disabled={disabled}
                  onCheckedChange={(checked) => updateFailover({ enabled: checked })}
                  aria-label={t("agent.pool.failover")}
                />
              </label>

              <label
                className={cn(
                  "flex h-8 cursor-pointer items-center justify-between gap-2 rounded-sm border border-line bg-surface px-2.5 transition-colors hover:border-line-2",
                  (disabled || !pool.failover.enabled) && "cursor-not-allowed opacity-60",
                )}
              >
                <span className="text-mini font-medium text-ink-2">{t("agent.pool.crossTool")}</span>
                <Switch
                  checked={pool.failover.allow_cross_tool}
                  disabled={disabled || !pool.failover.enabled}
                  onCheckedChange={(checked) => updateFailover({ allow_cross_tool: checked })}
                  aria-label={t("agent.pool.crossTool")}
                />
              </label>
            </div>

            {pool.scheduling_mode === "weighted" && pool.slots[0] ? (
              <div className="flex items-center justify-between gap-3 border-t border-line-soft pt-2.5 text-mini">
                <span className="font-mono font-semibold text-ink-2">
                  #1 · {TOOL_META[pool.slots[0].tool]?.name ?? pool.slots[0].tool}
                </span>
                <label className="flex items-center gap-2">
                  <span className="text-micro text-ink-3">{t("agent.pool.weight")}</span>
                  <Input
                    type="number"
                    min={1}
                    max={100}
                    disabled={disabled}
                    value={pool.slots[0].weight}
                    onChange={(e) => updateSlot(0, { weight: Math.max(1, Math.min(100, Number(e.target.value) || 1)) })}
                    className="h-7 w-16 rounded-sm px-2 font-mono text-mini desk:text-mini tabular-nums"
                  />
                </label>
              </div>
            ) : null}
          </div>

          {backupSlots.length > 0 ? (
            <div className="divide-y divide-line rounded-b-[11px] border-t border-line bg-surface">
              {backupSlots.map((slot, offset) => {
                const index = offset + 1;
                const live = liveSlots?.find((item) => item.id === slot.id);
                const selectedMachine = machines?.find((item) => item.id === slot.machine_id);
                const unboundMachine =
                  selectedMachine && !machineOptions.some((item) => item.id === selectedMachine.id)
                    ? selectedMachine
                    : undefined;
                const unboundLocal =
                  slot.runtime_kind === "local" &&
                  selectedMachine &&
                  !localDeviceOptions.some((item) => item.id === selectedMachine.id)
                    ? selectedMachine
                    : undefined;
                const quota =
                  live?.quota ??
                  (slot.runtime_kind === "machine"
                    ? findQuotaForTarget(machines, slot.machine_id, slot.tool)
                    : undefined);
                const cooldown = live?.cooldown_until
                  ? formatResetCountdown(live.cooldown_until, now, locale)
                  : null;
                const tools = usableTools(selectedMachine);
                const toolMissing = Boolean(selectedMachine) && !tools.some((item) => item.tool === slot.tool);
                const toolMeta = selectedMachine?.tools.find((item) => item.tool === slot.tool);
                const models = modelOptionsOf(toolMeta);
                const selectedModel = modelOptionOf(models, slot.model);
                const bundled = slot.runtime_kind !== "machine";
                const selectedServiceModel = bundled
                  ? serviceModels.find((item) => item.id === slot.model)
                  : undefined;
                const thinkingLevels = bundled
                  ? bundledThinkingLevelsOf(selectedServiceModel)
                  : (selectedModel?.thinking_levels ?? []);
                const showThinking = thinkingLevels.length > 0;
                const staleThinking =
                  showThinking && Boolean(slot.thinking_level) && !thinkingLevels.includes(slot.thinking_level);

                return (
                  <div
                    key={slot.id}
                    className={cn(
                      "flex flex-col gap-2.5 px-3.5 py-3 transition-opacity duration-150",
                      !slot.enabled && "opacity-60",
                    )}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-micro font-semibold text-ink-2">
                          #{index + 1}
                        </span>
                        <RuntimeLogo tool={slot.tool} className="h-3.5 w-3.5 flex-none" />
                        <span className="truncate text-mini font-medium text-ink">
                          {TOOL_META[slot.tool]?.name ?? slot.tool}
                        </span>
                        {quota ? <QuotaCompactStrip quota={quota} /> : null}
                        {cooldown ? (
                          <span className="inline-flex items-center gap-1 rounded-pill bg-warn-bg px-2 py-0.5 text-micro text-warn">
                            <ShieldAlert className="h-3 w-3" aria-hidden="true" />
                            {cooldown}
                          </span>
                        ) : null}
                      </div>

                      <div className="flex items-center gap-1.5">
                        {pool.scheduling_mode === "weighted" ? (
                          <Input
                            type="number"
                            min={1}
                            max={100}
                            disabled={disabled}
                            value={slot.weight}
                            aria-label={t("agent.pool.weight")}
                            onChange={(e) =>
                              updateSlot(index, { weight: Math.max(1, Math.min(100, Number(e.target.value) || 1)) })
                            }
                            className="mr-0.5 h-7 w-14 rounded-sm px-2 font-mono text-micro desk:text-micro tabular-nums"
                          />
                        ) : null}
                        <div className="flex items-center gap-0.5">
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            disabled={disabled}
                            aria-label={t("agent.pool.moveUp")}
                            onClick={() => moveSlot(index, -1)}
                          >
                            <ArrowUp className="h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            disabled={disabled || index === pool.slots.length - 1}
                            aria-label={t("agent.pool.moveDown")}
                            onClick={() => moveSlot(index, 1)}
                          >
                            <ArrowDown className="h-3.5 w-3.5" aria-hidden="true" />
                          </Button>
                        </div>
                        <Switch
                          checked={slot.enabled}
                          disabled={disabled}
                          onCheckedChange={(checked) => updateSlot(index, { enabled: checked })}
                          aria-label={t("agent.pool.slotEnabled")}
                        />
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          disabled={disabled}
                          aria-label={t("agent.pool.removeSlot")}
                          onClick={() => removeSlot(index)}
                          className="text-ink-3 hover:text-err"
                        >
                          <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                        </Button>
                      </div>
                    </div>

                    <div className="flex flex-col gap-2">
                      <div
                        className={cn(
                          "grid grid-cols-1 gap-2",
                          slot.runtime_kind === "machine"
                            ? "sm:grid-cols-[minmax(0,0.9fr)_minmax(0,1.25fr)_minmax(0,0.95fr)]"
                            : "sm:grid-cols-2",
                        )}
                      >
                        <Select
                          value={slot.runtime_kind}
                          disabled={disabled}
                          onValueChange={(value) => {
                            const kind = value as AgentRuntimeKind;
                            const preferredDesktop =
                              localDeviceOptions.find((item) => item.id !== pool.slots[0]?.machine_id)?.id ??
                              localDeviceOptions[0]?.id ??
                              "";
                            const preferredMachine =
                              machineOptions.find(
                                (item) => item.id !== pool.slots[0]?.machine_id && usableTools(item).length > 0,
                              )?.id ??
                              machineOptions.find((item) => usableTools(item).length > 0)?.id ??
                              machineOptions[0]?.id ??
                              "";
                            const nextMachineId =
                              kind === "local" ? preferredDesktop : kind === "machine" ? preferredMachine : "";
                            const nextMachine = machines?.find((item) => item.id === nextMachineId);
                            const nextTool =
                              kind === "machine"
                                ? (usableTools(nextMachine)[0]?.tool ?? slot.tool)
                                : ("pi" as AgentTool);
                            updateSlot(index, {
                              runtime_kind: kind,
                              machine_id: nextMachineId,
                              tool: nextTool,
                              model: "",
                              thinking_level: "",
                              fast_mode: false,
                            });
                          }}
                        >
                          <SelectTrigger aria-label={t("agent.field.runtime")} className={COMPACT_SELECT}>
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectGroup>
                              {localRuntimeAvailable || slot.runtime_kind === "local" ? (
                                <SelectItem value="local">
                                  <span className="inline-flex items-center gap-1.5">
                                    <Monitor className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                                    {t("agent.runtime.local")}
                                  </span>
                                </SelectItem>
                              ) : null}
                              {officialRuntimeEnabled || slot.runtime_kind === "official" ? (
                                <SelectItem value="official">
                                  <span className="inline-flex items-center gap-1.5">
                                    <Sparkles className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                                    {t("agent.runtime.official")}
                                  </span>
                                </SelectItem>
                              ) : null}
                              <SelectItem value="machine">
                                <span className="inline-flex items-center gap-1.5">
                                  <Server className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                                  {t("agent.runtime.machine")}
                                </span>
                              </SelectItem>
                            </SelectGroup>
                          </SelectContent>
                        </Select>

                        {slot.runtime_kind === "machine" ? (
                          <>
                            <Select
                              value={slot.machine_id}
                              disabled={disabled || (machineOptions.length === 0 && !unboundMachine)}
                              onValueChange={(nextMachineId) => {
                                const nextM = machines?.find((item) => item.id === nextMachineId);
                                const nextTools = usableTools(nextM);
                                const keepTool = nextTools.some((item) => item.tool === slot.tool);
                                if (!keepTool) {
                                  updateSlot(index, {
                                    machine_id: nextMachineId,
                                    tool: nextTools[0]?.tool ?? slot.tool,
                                    model: "",
                                    thinking_level: "",
                                    fast_mode: false,
                                  });
                                  return;
                                }
                                const nextModels = modelOptionsOf(
                                  nextM?.tools.find((item) => item.tool === slot.tool),
                                );
                                const nextModel = modelOptionOf(nextModels, slot.model);
                                updateSlot(index, {
                                  machine_id: nextMachineId,
                                  tool: slot.tool,
                                  model: slot.model,
                                  thinking_level: compatibleThinkingLevel(nextModel, slot.thinking_level),
                                  fast_mode: nextModel?.fast_tier ? slot.fast_mode : false,
                                });
                              }}
                            >
                              <SelectTrigger aria-label={t("agent.field.machine")} className={COMPACT_SELECT}>
                                <SelectValue placeholder={t("agent.field.machineEmpty")} />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectGroup>
                                  {unboundMachine ? (
                                    <SelectItem value={unboundMachine.id} disabled>
                                      {unboundMachine.name} · {t(machineStateKey(unboundMachine.daemon_state))}
                                    </SelectItem>
                                  ) : null}
                                  {machineOptions.map((item) => (
                                    <SelectItem key={item.id} value={item.id}>
                                      {item.name} · {t(machineStateKey(item.daemon_state))}
                                    </SelectItem>
                                  ))}
                                </SelectGroup>
                              </SelectContent>
                            </Select>

                            <Select
                              value={slot.tool}
                              disabled={disabled || !selectedMachine}
                              onValueChange={(nextTool) =>
                                updateSlot(index, {
                                  tool: nextTool as AgentTool,
                                  model: "",
                                  thinking_level: "",
                                  fast_mode: false,
                                })
                              }
                            >
                              <SelectTrigger aria-label={t("agent.field.tool")} className={COMPACT_SELECT}>
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectGroup>
                                  {toolMissing ? (
                                    <SelectItem value={slot.tool} disabled>
                                      {TOOL_META[slot.tool]?.name ?? slot.tool}
                                    </SelectItem>
                                  ) : null}
                                  {(selectedMachine ? tools : AGENT_TOOLS.map((tool) => ({ tool, version: "" }))).map(
                                    (item) => (
                                      <SelectItem key={item.tool} value={item.tool}>
                                        {TOOL_META[item.tool].name}
                                      </SelectItem>
                                    ),
                                  )}
                                </SelectGroup>
                              </SelectContent>
                            </Select>
                          </>
                        ) : slot.runtime_kind === "local" ? (
                          <Select
                            value={slot.machine_id}
                            disabled={disabled || (localDeviceOptions.length === 0 && !unboundLocal)}
                            onValueChange={(nextMachineId) => updateSlot(index, { machine_id: nextMachineId })}
                          >
                            <SelectTrigger aria-label={t("agent.field.localDevice")} className={COMPACT_SELECT}>
                              <SelectValue placeholder={t("agent.field.localDeviceEmpty")} />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
                                {unboundLocal ? (
                                  <SelectItem value={unboundLocal.id} disabled>
                                    {unboundLocal.name} · {t(machineStateKey(unboundLocal.daemon_state))}
                                  </SelectItem>
                                ) : null}
                                {localDeviceOptions.map((item) => (
                                  <SelectItem key={item.id} value={item.id}>
                                    {item.name}
                                    {item.id === localMachineId ? ` (${t("agent.field.currentDevice")})` : ""} ·{" "}
                                    {t(machineStateKey(item.daemon_state))}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        ) : (
                          <div className="flex h-8 items-center gap-1.5 rounded-sm border border-line bg-surface-2 px-2.5 text-mini text-ink-3">
                            <Globe className="h-3.5 w-3.5" aria-hidden="true" />
                            <span>Pi</span>
                          </div>
                        )}
                      </div>

                      <div
                        className={cn(
                          "grid grid-cols-1 gap-2",
                          showThinking && "sm:grid-cols-[minmax(0,1.6fr)_minmax(0,1fr)]",
                        )}
                      >
                        {bundled ? (
                          <Select
                            value={slot.model}
                            disabled={disabled || !modelServiceConfigured || serviceModels.length === 0}
                            onValueChange={(next) => updateSlot(index, { model: next, thinking_level: "" })}
                          >
                            <SelectTrigger aria-label={t("agent.field.model")} className={COMPACT_SELECT}>
                              <SelectValue placeholder={t("agent.field.modelPlaceholder")} />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
                                {serviceModels.map((item) => (
                                  <SelectItem key={item.id} value={item.id}>
                                    {item.name || item.id}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        ) : models.length > 0 ? (
                          <ModelPicker
                            models={models}
                            value={slot.model}
                            disabled={disabled}
                            ariaLabel={t("agent.field.model")}
                            className={COMPACT_SELECT}
                            onChange={(next) => {
                              const option = modelOptionOf(models, next);
                              updateSlot(
                                index,
                                option
                                  ? modelSelectionPatch(option)
                                  : { model: next, thinking_level: "", fast_mode: false },
                              );
                            }}
                          />
                        ) : (
                          <Input
                            value={slot.model}
                            maxLength={80}
                            disabled={disabled}
                            aria-label={t("agent.field.model")}
                            onChange={(e) => updateSlot(index, { model: e.target.value, thinking_level: "" })}
                            placeholder={t("agent.field.modelPlaceholder")}
                            className={COMPACT_INPUT}
                          />
                        )}

                        {showThinking ? (
                          <Select
                            value={slot.thinking_level || TOOL_DEFAULT}
                            disabled={disabled}
                            onValueChange={(next) =>
                              updateSlot(index, { thinking_level: next === TOOL_DEFAULT ? "" : next })
                            }
                          >
                            <SelectTrigger
                              aria-label={t("agent.field.thinking")}
                              title={t("agent.field.thinking")}
                              className={COMPACT_SELECT}
                            >
                              <span className="flex min-w-0 items-center gap-1.5">
                                <Brain className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
                                <span className="truncate">
                                  <SelectValue placeholder={t("agent.field.thinkingDefault")} />
                                </span>
                              </span>
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
                                <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
                                {staleThinking ? (
                                  <SelectItem value={slot.thinking_level} disabled>
                                    {slot.thinking_level}
                                  </SelectItem>
                                ) : null}
                                {thinkingLevels.map((level) => (
                                  <SelectItem key={level} value={level}>
                                    {level}
                                  </SelectItem>
                                ))}
                              </SelectGroup>
                            </SelectContent>
                          </Select>
                        ) : null}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
