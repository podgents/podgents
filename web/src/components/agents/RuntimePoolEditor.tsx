import { useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronDown,
  Globe,
  Monitor,
  Plus,
  Server,
  ShieldAlert,
  Sparkles,
  Trash2,
} from "lucide-react";

import { ModelPicker } from "@/components/agents/ModelPicker";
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
import { modelOptionOf, modelOptionsOf } from "./modelOptions";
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
    <div className="flex flex-col gap-3 rounded-xl border border-line bg-surface-2/60 p-3.5 transition-all duration-200">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() => setPolicyOpen((prev) => !prev)}
            className="inline-flex items-center gap-1.5 text-mini font-semibold text-ink transition-colors hover:text-brand-600 focus-visible:outline-none"
          >
            <ChevronDown
              className={cn("h-3.5 w-3.5 text-ink-3 transition-transform duration-150", policyOpen && "rotate-180")}
              aria-hidden="true"
            />
            {t("agent.pool.title")}
          </button>
          <span className="rounded-pill bg-surface px-2 py-0.5 font-mono text-micro text-ink-3 ring-1 ring-line-soft">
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
          className="h-7 gap-1 px-2.5 text-micro"
        >
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("agent.pool.addSlot")}
        </Button>
      </div>

      {policyOpen ? (
        <div className="flex flex-col gap-3 pt-1">
          <div className="flex flex-col gap-2.5 rounded-lg border border-line-soft bg-surface p-3">
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-ink-3">{t("agent.pool.scheduling")}</span>
                <Select
                  value={pool.scheduling_mode}
                  disabled={disabled}
                  onValueChange={(value) => onChange({ ...pool, scheduling_mode: value as SchedulingMode })}
                >
                  <SelectTrigger className="h-8 text-mini">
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

              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-ink-3">{t("agent.pool.maxAttempts")}</span>
                <Input
                  type="number"
                  min={1}
                  max={10}
                  disabled={disabled || !pool.failover.enabled}
                  value={pool.failover.max_attempts}
                  onChange={(e) =>
                    updateFailover({ max_attempts: Math.max(1, Math.min(10, Number(e.target.value) || 1)) })
                  }
                  className="h-8 font-mono text-mini tabular-nums"
                />
              </label>

              <label className="flex flex-col gap-1">
                <span className="text-micro font-medium text-ink-3">{t("agent.pool.cooldown")}</span>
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
                  className="h-8 font-mono text-mini tabular-nums"
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <div className="flex items-center justify-between gap-2 rounded-md border border-line-soft px-3 py-1.5">
                <span className="text-micro font-medium text-ink-2">{t("agent.pool.failover")}</span>
                <Switch
                  checked={pool.failover.enabled}
                  disabled={disabled}
                  onCheckedChange={(checked) => updateFailover({ enabled: checked })}
                  aria-label={t("agent.pool.failover")}
                />
              </div>

              <div className="flex items-center justify-between gap-2 rounded-md border border-line-soft px-3 py-1.5">
                <span className="text-micro font-medium text-ink-2">{t("agent.pool.crossTool")}</span>
                <Switch
                  checked={pool.failover.allow_cross_tool}
                  disabled={disabled || !pool.failover.enabled}
                  onCheckedChange={(checked) => updateFailover({ allow_cross_tool: checked })}
                  aria-label={t("agent.pool.crossTool")}
                />
              </div>
            </div>
          </div>

          {pool.scheduling_mode === "weighted" && pool.slots[0] ? (
            <div className="flex items-center justify-between gap-3 rounded-lg border border-line-soft bg-surface px-3 py-2 text-micro">
              <span className="font-mono font-semibold text-ink-2">#1 · {TOOL_META[pool.slots[0].tool]?.name ?? pool.slots[0].tool}</span>
              <label className="flex items-center gap-2">
                <span className="text-ink-3">{t("agent.pool.weight")}</span>
                <Input
                  type="number"
                  min={1}
                  max={100}
                  disabled={disabled}
                  value={pool.slots[0].weight}
                  onChange={(e) => updateSlot(0, { weight: Math.max(1, Math.min(100, Number(e.target.value) || 1)) })}
                  className="h-7 w-16 font-mono text-mini"
                />
              </label>
            </div>
          ) : null}

          {backupSlots.length > 0 ? (
            <div className="flex flex-col gap-2">
              {backupSlots.map((slot, offset) => {
                const index = offset + 1;
                const live = liveSlots?.find((item) => item.id === slot.id);
                const selectedMachine = machines?.find((item) => item.id === slot.machine_id);
                const quota =
                  live?.quota ??
                  (slot.runtime_kind === "machine"
                    ? findQuotaForTarget(machines, slot.machine_id, slot.tool)
                    : undefined);
                const cooldown = live?.cooldown_until
                  ? formatResetCountdown(live.cooldown_until, now, locale)
                  : null;
                const tools = usableTools(selectedMachine);
                const toolMeta = selectedMachine?.tools.find((item) => item.tool === slot.tool);
                const models = modelOptionsOf(toolMeta);
                const bundled = slot.runtime_kind !== "machine";

                return (
                  <div
                    key={slot.id}
                    className={cn(
                      "flex flex-col gap-2.5 rounded-lg border border-line bg-surface p-3 transition-opacity duration-150",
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

                      <div className="flex items-center gap-1">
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
                            className="mr-1 h-7 w-14 font-mono text-micro"
                          />
                        ) : null}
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
                        >
                          <Trash2 className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                        </Button>
                      </div>
                    </div>

                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <Select
                        value={slot.runtime_kind}
                        disabled={disabled}
                        onValueChange={(value) => {
                          const kind = value as AgentRuntimeKind;
                          const preferredDesktop =
                            localDeviceOptions.find((item) => item.id !== pool.slots[0]?.machine_id)?.id ??
                            localDeviceOptions[0]?.id ??
                            "";
                          updateSlot(index, {
                            runtime_kind: kind,
                            machine_id: kind === "local" ? preferredDesktop : "",
                            model: "",
                            thinking_level: "",
                            fast_mode: false,
                            ...(kind !== "machine" ? { tool: "pi" as AgentTool } : {}),
                          });
                        }}
                      >
                        <SelectTrigger className="h-8 text-mini">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {localRuntimeAvailable || slot.runtime_kind === "local" ? (
                              <SelectItem value="local">
                                <span className="inline-flex items-center gap-1.5">
                                  <Monitor className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("agent.runtime.local")}
                                </span>
                              </SelectItem>
                            ) : null}
                            {officialRuntimeEnabled || slot.runtime_kind === "official" ? (
                              <SelectItem value="official">
                                <span className="inline-flex items-center gap-1.5">
                                  <Sparkles className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("agent.runtime.official")}
                                </span>
                              </SelectItem>
                            ) : null}
                            <SelectItem value="machine">
                              <span className="inline-flex items-center gap-1.5">
                                <Server className="h-3.5 w-3.5" aria-hidden="true" />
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
                            disabled={disabled || machineOptions.length === 0}
                            onValueChange={(nextMachineId) => {
                              const nextM = machines?.find((item) => item.id === nextMachineId);
                              const nextTools = usableTools(nextM);
                              const keep = nextTools.some((item) => item.tool === slot.tool);
                              updateSlot(index, {
                                machine_id: nextMachineId,
                                tool: keep ? slot.tool : (nextTools[0]?.tool ?? slot.tool),
                                model: keep ? slot.model : "",
                                thinking_level: keep ? slot.thinking_level : "",
                                fast_mode: keep ? slot.fast_mode : false,
                              });
                            }}
                          >
                            <SelectTrigger className="h-8 text-mini">
                              <SelectValue placeholder={t("agent.field.machineEmpty")} />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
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
                            <SelectTrigger className="h-8 text-mini">
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              <SelectGroup>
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
                          disabled={disabled || localDeviceOptions.length === 0}
                          onValueChange={(nextMachineId) => updateSlot(index, { machine_id: nextMachineId })}
                        >
                          <SelectTrigger className="h-8 text-mini">
                            <SelectValue placeholder={t("agent.field.localDeviceEmpty")} />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectGroup>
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
                        <div className="flex h-8 items-center gap-1.5 rounded-md border border-line-soft bg-surface-2 px-2.5 text-micro text-ink-3">
                          <Globe className="h-3.5 w-3.5" aria-hidden="true" />
                          <span>Pi</span>
                        </div>
                      )}

                      {bundled ? (
                        <div className="sm:col-span-2">
                          <Select
                            value={slot.model}
                            disabled={disabled || !modelServiceConfigured || serviceModels.length === 0}
                            onValueChange={(next) => updateSlot(index, { model: next, thinking_level: "" })}
                          >
                            <SelectTrigger className="h-8 text-mini">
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
                        </div>
                      ) : models.length > 0 ? (
                        <ModelPicker
                          models={models}
                          value={slot.model}
                          disabled={disabled}
                          onChange={(next) => {
                            const option = modelOptionOf(models, next);
                            updateSlot(index, {
                              model: next,
                              thinking_level: option?.default_thinking_level ?? "",
                              fast_mode: false,
                            });
                          }}
                        />
                      ) : (
                        <Input
                          value={slot.model}
                          maxLength={80}
                          disabled={disabled}
                          onChange={(e) => updateSlot(index, { model: e.target.value })}
                          placeholder={t("agent.field.modelPlaceholder")}
                          className="h-8 font-mono text-mini"
                        />
                      )}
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
