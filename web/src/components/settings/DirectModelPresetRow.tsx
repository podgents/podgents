import { ChevronDown, RotateCcw, Star, Trash2 } from "lucide-react";

import { ModelPicker } from "@/components/agents/ModelPicker";
import { activeMachines, machineStateKey, usableTools } from "@/components/agents/runtime";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import {
  isPresetToolUnsupported,
  modelCapabilitiesOf,
  modelsForRuntime,
  presetOverrideSummary,
  reconcilePresetPatch,
  resolvePresetRuntime,
  runtimeCapabilitiesOf,
} from "@/components/topics/directModelResolve";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import {
  TOOL_META,
  type AgentRuntimeKind,
  type AgentTool,
  type DirectModelConfig,
  type DirectModelPreset,
  type Machine,
  type ModelService,
} from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

const INHERIT = "__inherit__";

export interface DirectModelPresetRowProps {
  pickerId?: string;
  toolId?: string;
  preset: DirectModelPreset;
  defaults: Pick<
    DirectModelConfig,
    "default_runtime_kind" | "default_machine_id" | "default_tool" | "default_thinking_level" | "default_fast_mode" | "service_models"
  >;
  isDefault: boolean;
  expanded: boolean;
  showValidation?: boolean;
  disabled?: boolean;
  machines: Machine[];
  modelService: ModelService | null;
  officialRuntimeEnabled: boolean;
  localRuntimeAvailable: boolean;
  onToggleExpand: () => void;
  onSetDefault: () => void;
  onChange: (patch: Partial<DirectModelPreset>) => void;
  onRemove: () => void;
}

/** Single model preset row in workspace direct-model settings with runtime-linked pickers and overrides. */
export function DirectModelPresetRow({
  pickerId,
  toolId,
  preset,
  defaults,
  isDefault,
  expanded,
  showValidation = false,
  disabled = false,
  machines,
  modelService,
  officialRuntimeEnabled,
  localRuntimeAvailable,
  onToggleExpand,
  onSetDefault,
  onChange,
  onRemove,
}: DirectModelPresetRowProps) {
  const { t } = useI18n();
  const resolved = resolvePresetRuntime(defaults, preset);
  const machineList = activeMachines(machines);
  const effectiveMachine = machines.find((item) => item.id === resolved.machine_id);
  const toolOptions = usableTools(effectiveMachine);
  const availableModels = modelsForRuntime(
    resolved.runtime_kind,
    resolved.machine_id,
    resolved.tool,
    machines,
    modelService,
    defaults,
  );
  const modelCaps = modelCapabilitiesOf(
    resolved.runtime_kind,
    resolved.machine_id,
    resolved.tool,
    preset.model,
    machines,
    modelService,
    defaults,
  );
  const runtimeCaps = runtimeCapabilitiesOf(
    resolved.runtime_kind,
    resolved.machine_id,
    resolved.tool,
    machines,
    modelService,
    defaults,
  );
  const thinkingOptions = preset.model ? modelCaps.thinkingLevels : runtimeCaps.thinkingLevels;
  const supportsFastMode =
    resolved.runtime_kind === "machine" &&
    (preset.model ? Boolean(modelCaps.fastTier) : runtimeCaps.supportsFastMode);
  const toolUnsupported = isPresetToolUnsupported(defaults, preset, machines);
  const modelStale =
    Boolean(preset.model.trim()) &&
    availableModels.length > 0 &&
    !availableModels.some((item) => item.id === preset.model);
  const modelInvalid = modelStale || (showValidation && !preset.model.trim());

  const hasOverride = Boolean(
    preset.runtime_kind ||
      preset.machine_id ||
      preset.tool ||
      preset.thinking_level ||
      preset.fast_mode !== undefined,
  );

  const summary = presetOverrideSummary(preset, machines, {
    machine: t("agent.runtime.machine"),
    official: t("agent.runtime.official"),
    local: t("agent.runtime.local"),
  });

  const applyLinked = (patch: Partial<DirectModelPreset>) => {
    onChange(reconcilePresetPatch(defaults, preset, patch, machines, modelService));
  };

  const resetOverrides = () => {
    applyLinked({
      runtime_kind: undefined,
      machine_id: undefined,
      tool: undefined,
      thinking_level: undefined,
      fast_mode: undefined,
    });
  };

  return (
    <li className="flex flex-col gap-2 rounded-lg border border-line bg-surface-2/40 p-2.5 transition-colors duration-150 desk:rounded-md desk:border-0 desk:bg-transparent desk:p-0">
      <div className="flex flex-col gap-2 desk:grid desk:grid-cols-[2rem_minmax(0,1.25fr)_minmax(0,1fr)_minmax(8.5rem,11rem)_1.75rem] desk:items-center desk:gap-2.5 desk:rounded-md desk:px-1 desk:py-1 desk:hover:bg-surface-2/70">
        <button
          type="button"
          disabled={disabled}
          aria-pressed={isDefault}
          aria-label={t("settings.directModels.setDefault")}
          title={t("settings.directModels.setDefault")}
          onClick={onSetDefault}
          className={cn(
            "inline-grid size-7 flex-none place-items-center rounded-md transition-colors duration-150",
            isDefault ? "text-amber" : "text-ink-4 hover:bg-surface-3 hover:text-ink-2",
          )}
        >
          <Star className={cn("size-3.5", isDefault && "fill-current")} aria-hidden="true" />
        </button>

        <ModelPicker
          id={pickerId}
          models={availableModels}
          value={preset.model}
          disabled={disabled}
          allowDefault={false}
          allowStale={false}
          invalid={modelInvalid}
          placeholder={
            availableModels.length > 0
              ? t("settings.directModels.selectModel")
              : t("settings.directModels.noModelsForRuntime")
          }
          ariaLabel={t("settings.directModels.model")}
          className="h-9 text-mini desk:h-8"
          onChange={(nextModel) => applyLinked({ model: nextModel })}
        />

        <Input
          value={preset.label}
          maxLength={80}
          disabled={disabled}
          placeholder={t("settings.directModels.labelPlaceholder")}
          aria-label={t("settings.directModels.label")}
          className="h-9 min-w-0 text-mini desk:h-8"
          onChange={(event) => onChange({ label: event.target.value })}
        />

        <div className="flex items-center gap-1.5 desk:contents">
          <button
            type="button"
            disabled={disabled}
            aria-expanded={expanded}
            onClick={onToggleExpand}
            className={cn(
              "inline-flex h-8 min-w-0 flex-1 items-center gap-1.5 rounded-md border px-2 text-left text-tiny transition-colors duration-150 desk:w-full",
              toolUnsupported
                ? "border-err bg-surface text-err"
                : hasOverride || expanded
                  ? "border-line-2 bg-surface text-ink"
                  : "border-transparent bg-surface-2/80 text-ink-3 hover:border-line hover:text-ink",
            )}
          >
            <RuntimeLogo tool={resolved.tool} className="size-3.5 flex-none" />
            <span className="min-w-0 flex-1 truncate">
              {hasOverride ? summary : t("settings.directModels.inheritDefault")}
            </span>
            <ChevronDown
              className={cn("size-3 flex-none text-ink-4 transition-transform duration-150", expanded && "rotate-180")}
              aria-hidden="true"
            />
          </button>

          <Button
            size="icon-xs"
            variant="ghost"
            disabled={disabled}
            aria-label={t("settings.directModels.removeModel")}
            title={t("settings.directModels.removeModel")}
            onClick={onRemove}
          >
            <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      </div>

      {expanded ? (
        <div className="flex flex-col gap-2.5 rounded-lg border border-line-soft bg-surface-2/60 p-3 desk:ml-9">
          <div className="grid grid-cols-2 gap-2.5 desk:grid-cols-[repeat(auto-fit,minmax(130px,1fr))]">
            <label className="flex min-w-0 flex-col gap-1">
              <span className="text-micro text-ink-3">{t("agent.field.runtime")}</span>
              <Select
                value={preset.runtime_kind || INHERIT}
                disabled={disabled}
                onValueChange={(next) =>
                  applyLinked({
                    runtime_kind: next === INHERIT ? undefined : (next as AgentRuntimeKind),
                  })
                }
              >
                <SelectTrigger className="h-8 w-full text-tiny" aria-label={t("agent.field.runtime")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value={INHERIT}>{t("settings.directModels.inheritDefault")}</SelectItem>
                    <SelectItem value="machine">{t("agent.runtime.machine")}</SelectItem>
                    {officialRuntimeEnabled || preset.runtime_kind === "official" ? (
                      <SelectItem value="official">{t("agent.runtime.official")}</SelectItem>
                    ) : null}
                    {localRuntimeAvailable || preset.runtime_kind === "local" ? (
                      <SelectItem value="local">{t("agent.runtime.local")}</SelectItem>
                    ) : null}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </label>

            {resolved.runtime_kind === "machine" ? (
              <label className="flex min-w-0 flex-col gap-1">
                <span className="text-micro text-ink-3">{t("agent.field.machine")}</span>
                <Select
                  value={preset.machine_id || INHERIT}
                  disabled={disabled || machineList.length === 0}
                  onValueChange={(next) =>
                    applyLinked({ machine_id: next === INHERIT ? undefined : next })
                  }
                >
                  <SelectTrigger className="h-8 w-full text-tiny" aria-label={t("agent.field.machine")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value={INHERIT}>{t("settings.directModels.inheritDefault")}</SelectItem>
                      {machineList.map((item) => (
                        <SelectItem key={item.id} value={item.id}>
                          {item.name} · {t(machineStateKey(item.daemon_state))}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </label>
            ) : null}

            {resolved.runtime_kind === "machine" ? (
              <label className="flex min-w-0 flex-col gap-1">
                <span className="text-micro text-ink-3">{t("agent.field.tool")}</span>
                <Select
                  value={preset.tool || INHERIT}
                  disabled={disabled || toolOptions.length === 0}
                  onValueChange={(next) =>
                    applyLinked({ tool: next === INHERIT ? undefined : (next as AgentTool) })
                  }
                >
                  <SelectTrigger
                    id={toolId}
                    aria-invalid={toolUnsupported || undefined}
                    className={cn("h-8 w-full text-tiny", toolUnsupported && "border-err focus-visible:border-err")}
                    aria-label={t("agent.field.tool")}
                  >
                    <SelectValue
                      placeholder={
                        toolUnsupported
                          ? (TOOL_META[resolved.tool]?.name ?? resolved.tool)
                          : t("agent.field.toolUnavailable")
                      }
                    />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value={INHERIT}>{t("settings.directModels.inheritDefault")}</SelectItem>
                      {toolOptions.map((item) => (
                        <SelectItem key={item.tool} value={item.tool}>
                          {TOOL_META[item.tool]?.name ?? item.tool}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </label>
            ) : null}

            {thinkingOptions.length > 0 ? (
              <label className="flex min-w-0 flex-col gap-1">
                <span className="text-micro text-ink-3">{t("agent.field.thinking")}</span>
                <Select
                  value={preset.thinking_level || INHERIT}
                  disabled={disabled}
                  onValueChange={(next) =>
                    onChange({ thinking_level: next === INHERIT ? undefined : next })
                  }
                >
                  <SelectTrigger className="h-8 w-full text-tiny" aria-label={t("agent.field.thinking")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value={INHERIT}>{t("settings.directModels.inheritDefault")}</SelectItem>
                      {thinkingOptions.map((level) => (
                        <SelectItem key={level} value={level}>
                          {level}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </label>
            ) : null}

            {supportsFastMode ? (
              <label className="flex min-w-0 flex-col gap-1">
                <span className="text-micro text-ink-3">{t("agent.field.fastMode")}</span>
                <Select
                  value={preset.fast_mode === undefined ? INHERIT : preset.fast_mode ? "on" : "off"}
                  disabled={disabled}
                  onValueChange={(next) =>
                    onChange({
                      fast_mode: next === INHERIT ? undefined : next === "on",
                    })
                  }
                >
                  <SelectTrigger className="h-8 w-full text-tiny" aria-label={t("agent.field.fastMode")}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value={INHERIT}>{t("settings.directModels.inheritDefault")}</SelectItem>
                      <SelectItem value="on">{t("settings.directModels.fastOn")}</SelectItem>
                      <SelectItem value="off">{t("settings.directModels.fastOff")}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </label>
            ) : null}
          </div>

          {hasOverride ? (
            <div className="flex justify-end">
              <Button
                size="sm"
                variant="ghost"
                disabled={disabled}
                className="h-7 px-2 text-tiny text-ink-3 hover:text-ink"
                onClick={resetOverrides}
              >
                <RotateCcw className="size-3" aria-hidden="true" />
                {t("settings.directModels.resetOverride")}
              </Button>
            </div>
          ) : null}
        </div>
      ) : null}
    </li>
  );
}
