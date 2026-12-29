import { useEffect, useState } from "react";
import { Check, ChevronDown, Cpu, RotateCcw, SlidersHorizontal, X } from "lucide-react";

import { ModelPicker, TOOL_DEFAULT } from "@/components/agents/ModelPicker";
import { activeMachines, machineStateKey, usableTools } from "@/components/agents/runtime";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from "@/components/ui/command";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useMeta } from "@/hooks/useControlPlane";
import {
  TOOL_META,
  type AgentRuntimeKind,
  type AgentTool,
  type DirectModelConfig,
  type Machine,
  type ModelService,
} from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { localRuntimeBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { useOptionalSession } from "@/lib/session";
import {
  bundledModelsOf,
  reconcileTopicDraftPatch,
  resolveDirectModelDraft,
  resolvePresetRuntime,
  type DirectModelDraft,
} from "./directModelResolve";

export interface DirectModelToolbarControlProps {
  config: DirectModelConfig | null | undefined;
  loading?: boolean;
  machines?: Machine[] | null;
  modelService?: ModelService | null;
  currentUserId?: string | null;
  value: DirectModelDraft | null;
  onChange?: (next: DirectModelDraft | null) => void;
  /** Optional commit callback used for mid-topic updates (PATCH /topics/{id}). */
  onCommit?: (next: DirectModelDraft) => void | Promise<void>;
  allowClear?: boolean;
  /** Whether the local desktop runtime can be selected (requires a private topic in detail mode). */
  allowLocalRuntime?: boolean;
  variant?: "toolbar" | "detail";
  disabled?: boolean;
  officialRuntimeEnabled?: boolean;
  localRuntimeAvailable?: boolean;
}

/**
 * Compact direct-model selector paired with a collapsed runtime override popover.
 * Shared across the new-topic composer and the active-topic detail panel.
 */
export function DirectModelToolbarControl({
  config,
  loading = false,
  machines = [],
  modelService = null,
  currentUserId = null,
  value,
  onChange,
  onCommit,
  allowClear = true,
  allowLocalRuntime = true,
  variant = "toolbar",
  disabled = false,
  officialRuntimeEnabled,
  localRuntimeAvailable,
}: DirectModelToolbarControlProps) {
  const { t } = useI18n();
  const session = useOptionalSession();
  const metaState = useMeta(
    session?.config ?? { baseUrl: "" },
    Boolean(session) && officialRuntimeEnabled === undefined,
  );
  const effectiveOfficialEnabled =
    officialRuntimeEnabled !== undefined
      ? officialRuntimeEnabled
      : metaState.meta?.features.official_runtime !== false;
  const effectiveLocalAvailable =
    localRuntimeAvailable !== undefined
      ? localRuntimeAvailable
      : Boolean(localRuntimeBridge()) && Boolean(session?.can("infra.runtime.local"));
  const [pickerOpen, setPickerOpen] = useState(false);
  const [configOpen, setConfigOpen] = useState(false);
  const [staged, setStaged] = useState<DirectModelDraft | null>(value);
  const [committing, setCommitting] = useState(false);

  const presets = config?.models ?? [];
  const activeDraft = onCommit && configOpen ? staged : value;
  const resolved = resolveDirectModelDraft(config, activeDraft, machines, modelService);
  const committedResolved = resolveDirectModelDraft(config, value, machines, modelService);
  const unresolvedPresetId = !committedResolved && value?.preset_id ? value.preset_id : "";

  useEffect(() => {
    if (configOpen) setStaged(value);
  }, [configOpen, value]);

  if (presets.length === 0 && !committedResolved && !unresolvedPresetId) return null;

  const isDetail = variant === "detail";
  if (unresolvedPresetId && !isDetail) {
    return (
      <span className="inline-flex h-8 max-w-[200px] flex-none items-center gap-1.5 rounded-full bg-surface-3 pl-2.5 pr-1 text-mini font-medium text-ink-2">
        {loading ? (
          <MosaicSpinner size={12} />
        ) : (
          <Cpu className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        )}
        <span className="truncate">{unresolvedPresetId}</span>
        {allowClear ? (
          <button
            type="button"
            aria-label={t("topic.directModel.none")}
            title={t("topic.directModel.none")}
            onClick={() => onChange?.(null)}
            className="grid size-6 flex-none place-items-center rounded-full text-ink-4 transition-colors duration-150 hover:bg-surface-2 hover:text-ink"
          >
            <X className="size-3" aria-hidden="true" />
          </button>
        ) : null}
      </span>
    );
  }

  const activeMachinesList = activeMachines(machines);
  const desktopMachinesList = activeMachinesList.filter(
    (item) => item.kind === "desktop" && (!currentUserId || !item.owner_user_id || item.owner_user_id === currentUserId),
  );
  const effectiveMachineList = resolved?.runtime_kind === "local" ? desktopMachinesList : activeMachinesList;
  const effectiveToolList = usableTools(resolved?.machine);
  const hasBundledModels = bundledModelsOf(config, modelService).length > 0;

  const applyDraft = (next: DirectModelDraft | null) => {
    if (onCommit && configOpen) {
      setStaged(next);
      return;
    }
    onChange?.(next);
  };

  const selectPreset = async (presetId: string | null) => {
    setPickerOpen(false);
    if (!presetId) {
      onChange?.(null);
      return;
    }
    const next: DirectModelDraft = { preset_id: presetId };
    if (onCommit) {
      setCommitting(true);
      try {
        await onCommit(next);
      } finally {
        setCommitting(false);
      }
    } else {
      onChange?.(next);
    }
  };

  const patchOverrides = (patch: Partial<DirectModelDraft>) => {
    if (!resolved) return;
    if (!allowLocalRuntime && patch.runtime_kind === "local" && resolved.runtime_kind !== "local") return;
    applyDraft(
      reconcileTopicDraftPatch(config, activeDraft, resolved, patch, machines, modelService, currentUserId),
    );
  };

  const resetOverrides = () => {
    if (!activeDraft?.preset_id) return;
    applyDraft({ preset_id: activeDraft.preset_id });
  };

  const commitStaged = async () => {
    if (!onCommit || !staged || !resolved?.model || committing) return;
    setCommitting(true);
    try {
      await onCommit(staged);
      setConfigOpen(false);
    } finally {
      setCommitting(false);
    }
  };

  const busy = disabled || committing;

  return (
    <div className="inline-flex min-w-0 flex-none items-center gap-1">
      <Popover open={pickerOpen} onOpenChange={setPickerOpen}>
        <PopoverTrigger asChild>
          <button
            type="button"
            disabled={busy || presets.length === 0}
            aria-expanded={pickerOpen}
            aria-label={committedResolved ? `${t("topic.directModel.pick")} ${committedResolved.label}` : t("topic.directModel.pick")}
            className={cn(
              isDetail
                ? "detail-chip max-w-[210px]"
                : "inline-flex h-8 max-w-[190px] flex-none items-center gap-1.5 rounded-full px-2.5 text-mini font-medium transition-colors duration-150",
              !isDetail &&
                (pickerOpen || committedResolved
                  ? "bg-surface-3 text-ink"
                  : "text-ink-3 hover:bg-surface-3 hover:text-ink"),
            )}
          >
            {committedResolved ? (
              <RuntimeLogo tool={committedResolved.tool} className="size-3.5 flex-none" />
            ) : (
              <Cpu className="size-3.5 flex-none" aria-hidden="true" />
            )}
            <span className="truncate">{committedResolved ? committedResolved.label : t("topic.directModel.pick")}</span>
            {isDetail && committedResolved?.thinking_level ? (
              <span className="flex-none font-mono text-micro text-ink-3">{committedResolved.thinking_level}</span>
            ) : null}
            {isDetail ? <ChevronDown className="chev" aria-hidden="true" /> : null}
          </button>
        </PopoverTrigger>
        <PopoverContent
          align="start"
          sideOffset={8}
          className="w-[min(272px,calc(100vw-24px))] p-0"
          onCloseAutoFocus={(event) => event.preventDefault()}
        >
          <Command loop>
            {presets.length > 5 ? (
              <CommandInput
                placeholder={t("topic.directModel.search")}
                aria-label={t("topic.directModel.search")}
              />
            ) : null}
            <CommandList className="max-h-[260px] overflow-y-auto overscroll-contain p-1">
              <CommandEmpty>{t("topic.directModel.empty")}</CommandEmpty>
              <CommandGroup>
                {allowClear && committedResolved ? (
                  <CommandItem
                    value="__clear_direct_model__"
                    onSelect={() => void selectPreset(null)}
                    className="justify-between text-ink-3"
                  >
                    <span>{t("topic.directModel.none")}</span>
                  </CommandItem>
                ) : null}
                {presets.map((preset) => {
                  const presetResolved = resolveDirectModelDraft(
                    config,
                    { preset_id: preset.id },
                    machines,
                    modelService,
                  );
                  const fallbackMeta = resolvePresetRuntime(
                    config ?? { default_runtime_kind: "machine", default_fast_mode: false },
                    preset,
                  );
                  const presetRuntimeKind = presetResolved?.runtime_kind ?? fallbackMeta.runtime_kind;
                  const presetTool = presetResolved?.tool ?? fallbackMeta.tool;
                  const presetThinking = presetResolved?.thinking_level ?? "";
                  const active = value?.preset_id === preset.id;
                  const blockedLocal = !allowLocalRuntime && presetRuntimeKind === "local" && !active;
                  return (
                    <CommandItem
                      key={preset.id}
                      value={preset.id}
                      disabled={blockedLocal}
                      title={blockedLocal ? t("topic.directModel.localPrivate") : undefined}
                      keywords={[preset.label, preset.model, presetTool]}
                      onSelect={() => {
                        if (!blockedLocal) void selectPreset(preset.id);
                      }}
                      className="gap-2"
                    >
                      <RuntimeLogo tool={presetTool} className="size-3.5 flex-none" />
                      <span className="min-w-0 flex-1 truncate">{preset.label}</span>
                      {blockedLocal ? (
                        <span className="flex-none text-micro text-ink-4">
                          {t("topic.directModel.privateOnly")}
                        </span>
                      ) : presetThinking ? (
                        <span className="flex-none font-mono text-micro text-ink-4">
                          {presetThinking}
                        </span>
                      ) : null}
                      {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                    </CommandItem>
                  );
                })}
              </CommandGroup>
            </CommandList>
          </Command>
        </PopoverContent>
      </Popover>

      {committedResolved ? (
        <Popover open={configOpen} onOpenChange={setConfigOpen}>
          <PopoverTrigger asChild>
            <button
              type="button"
              disabled={busy}
              aria-expanded={configOpen}
              aria-label={t("topic.directModel.config")}
              title={t("topic.directModel.config")}
              className={cn(
                "relative inline-grid flex-none place-items-center rounded-full transition-colors duration-150",
                isDetail ? "size-7 border border-line bg-surface text-ink-3 hover:border-line-2 hover:bg-surface-2 hover:text-ink" : "size-8 text-ink-3 hover:bg-surface-3 hover:text-ink",
                configOpen && "bg-surface-3 text-ink",
              )}
            >
              <SlidersHorizontal className="size-3.5" aria-hidden="true" />
              {committedResolved.customized ? (
                <span className="absolute right-1 top-1 size-1.5 rounded-full bg-brand-500" aria-hidden="true" />
              ) : null}
            </button>
          </PopoverTrigger>
          <PopoverContent
            align={isDetail ? "end" : "start"}
            sideOffset={8}
            className="w-[min(320px,calc(100vw-24px))] p-3"
          >
            {resolved ? (
              <div className="flex flex-col gap-2.5">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-mini font-semibold text-ink">{t("topic.directModel.config")}</span>
                  {resolved.customized && activeDraft?.preset_id ? (
                    <button
                      type="button"
                      disabled={busy}
                      onClick={resetOverrides}
                      className="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-tiny text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
                    >
                      <RotateCcw className="size-3" aria-hidden="true" />
                      {t("topic.directModel.reset")}
                    </button>
                  ) : null}
                </div>

                <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2">
                  <span className="truncate text-tiny text-ink-3">{t("agent.field.runtime")}</span>
                  <Select
                    value={resolved.runtime_kind}
                    disabled={busy}
                    onValueChange={(next) => patchOverrides({ runtime_kind: next as AgentRuntimeKind })}
                  >
                    <SelectTrigger className="h-8 text-mini" aria-label={t("agent.field.runtime")}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="machine">{t("agent.runtime.machine")}</SelectItem>
                        {(effectiveOfficialEnabled && hasBundledModels) || resolved.runtime_kind === "official" ? (
                          <SelectItem value="official">{t("agent.runtime.official")}</SelectItem>
                        ) : null}
                        {(effectiveLocalAvailable && hasBundledModels) || resolved.runtime_kind === "local" ? (
                          <SelectItem
                            value="local"
                            disabled={!allowLocalRuntime && resolved.runtime_kind !== "local"}
                            title={!allowLocalRuntime ? t("topic.directModel.localPrivate") : undefined}
                          >
                            {!allowLocalRuntime && resolved.runtime_kind !== "local"
                              ? `${t("agent.runtime.local")} · ${t("topic.directModel.privateOnly")}`
                              : t("agent.runtime.local")}
                          </SelectItem>
                        ) : null}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>

                {resolved.runtime_kind !== "official" ? (
                  <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2">
                    <span className="truncate text-tiny text-ink-3">{t("agent.field.machine")}</span>
                    <Select
                      value={resolved.machine_id}
                      disabled={busy || effectiveMachineList.length === 0}
                      onValueChange={(nextId) => patchOverrides({ machine_id: nextId })}
                    >
                      <SelectTrigger className="h-8 text-mini" aria-label={t("agent.field.machine")}>
                        <SelectValue
                          placeholder={
                            resolved.runtime_kind === "local"
                              ? t("agent.field.localDeviceEmpty")
                              : t("agent.field.machineEmpty")
                          }
                        />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {effectiveMachineList.map((item) => (
                            <SelectItem key={item.id} value={item.id}>
                              {item.name} · {t(machineStateKey(item.daemon_state))}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>
                ) : null}

                {resolved.runtime_kind === "machine" ? (
                  <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2">
                    <span className="truncate text-tiny text-ink-3">{t("agent.field.tool")}</span>
                    <Select
                      value={resolved.tool}
                      disabled={busy || effectiveToolList.length === 0}
                      onValueChange={(next) => patchOverrides({ tool: next as AgentTool })}
                    >
                      <SelectTrigger className="h-8 text-mini" aria-label={t("agent.field.tool")}>
                        <SelectValue placeholder={t("agent.field.toolUnavailable")} />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {effectiveToolList.map((item) => (
                            <SelectItem key={item.tool} value={item.tool}>
                              {TOOL_META[item.tool]?.name ?? item.tool}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>
                ) : null}

                <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2">
                  <span className="truncate text-tiny text-ink-3">{t("agent.field.model")}</span>
                  <ModelPicker
                    models={resolved.availableModels}
                    value={resolved.model}
                    disabled={busy}
                    allowDefault={false}
                    allowStale={false}
                    placeholder={
                      resolved.availableModels.length > 0
                        ? t("settings.directModels.selectModel")
                        : t("settings.directModels.noModelsForRuntime")
                    }
                    ariaLabel={t("agent.field.model")}
                    className="h-8 text-mini"
                    onChange={(nextModel) => {
                      if (nextModel) patchOverrides({ model: nextModel });
                    }}
                  />
                </div>

                {resolved.thinkingLevels.length > 0 ? (
                  <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2">
                    <span className="truncate text-tiny text-ink-3">{t("agent.field.thinking")}</span>
                    <Select
                      value={resolved.thinking_level || TOOL_DEFAULT}
                      disabled={busy}
                      onValueChange={(next) =>
                        patchOverrides({ thinking_level: next === TOOL_DEFAULT ? "" : next })
                      }
                    >
                      <SelectTrigger className="h-8 text-mini" aria-label={t("agent.field.thinking")}>
                        <SelectValue placeholder={t("agent.field.thinkingDefault")} />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
                          {resolved.thinkingLevels.map((level) => (
                            <SelectItem key={level} value={level}>
                              {level}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </div>
                ) : null}

                {resolved.runtime_kind === "machine" && resolved.fastTier ? (
                  <div className="grid grid-cols-[60px_minmax(0,1fr)] items-center gap-2 pt-0.5">
                    <span className="truncate text-tiny text-ink-3">{t("agent.field.fastMode")}</span>
                    <div className="flex justify-end">
                      <Switch
                        checked={resolved.fast_mode}
                        disabled={busy}
                        aria-label={t("agent.field.fastMode")}
                        onCheckedChange={(checked) => patchOverrides({ fast_mode: checked })}
                      />
                    </div>
                  </div>
                ) : null}

                {onCommit ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="primary"
                    disabled={busy || !resolved.model}
                    className="w-full"
                    onClick={() => void commitStaged()}
                  >
                    {t("topic.directModel.apply")}
                  </Button>
                ) : null}
              </div>
            ) : null}
          </PopoverContent>
        </Popover>
      ) : null}
    </div>
  );
}
