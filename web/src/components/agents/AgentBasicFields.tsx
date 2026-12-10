import { Globe, Info, Lock, Monitor, RefreshCw, Server, Sparkles } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { ModelPicker, TOOL_DEFAULT } from "@/components/agents/ModelPicker";
import { RuntimePoolSection } from "@/components/agents/RuntimePoolEditor";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/cn";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { FormField } from "@/components/ui/form-field";
import { FormHero, HeroInput } from "@/components/ui/form-hero";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Tag } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Switch } from "@/components/ui/switch";
import { Segmented } from "@/components/ui/segmented";
import { useI18n } from "@/lib/i18n";
import {
  TOOL_META,
  type AgentRuntimeKind,
  type AgentTool,
  type Machine,
  type RuntimeSlot,
  type Skill,
  type Visibility,
  type WorkspaceModel,
} from "@/lib/catalog";
import { activeMachines, capabilityAllows, capabilityOf, isDesktopPiTarget, machineStateKey, usableTools, toolReasonKey } from "./runtime";
import { launchArgsIssue } from "./launchArgs";
import {
  bundledThinkingLevelsOf,
  compatibleThinkingLevel,
  modelOptionOf,
  modelOptionsOf,
  modelSelectionPatch,
} from "./modelOptions";
import type { AgentDraft } from "./draft";

export interface AgentBasicFieldsProps {
  draft: AgentDraft;
  /** Models offered by the workspace model service; only used by the bundled-Pi runtimes. */
  models?: WorkspaceModel[];
  /** False when the workspace has no complete model service: a bundled-Pi runtime cannot run yet. */
  modelServiceConfigured?: boolean;
  /** False when the platform switched the official runtime off: the option is not offered. */
  officialRuntimeEnabled?: boolean;
  /** True when the page runs inside the desktop shell, where the bundled local runtime exists. */
  localRuntimeAvailable?: boolean;
  /** Machine ID enrolled on the desktop shell currently viewing this form, prioritized first. */
  localMachineId?: string;
  /** Owner user ID whose desktop devices can run a local Agent (current user on create, creator on edit). */
  localOwnerId?: string;
  /** Saved agent id; empty when creating, only affects stable default avatar assignment. */
  agentId?: string;
  machines: Machine[] | null;
  errors: { name?: string; machine?: string; tool?: string; model?: string };
  disabled?: boolean;
  /** True while Bot mode is enabled; locks visibility to private. */
  botEnabled?: boolean;
  onChange: (patch: Partial<AgentDraft>) => void;
  onNameBlur?: () => void;
  /** Ask the selected machine to re-detect its tool catalog; the refresh control is hidden when absent. */
  onProbeTools?: () => void;
  /** A re-detection is running: the refresh control spins and is disabled so it cannot be requested twice. */
  probingTools?: boolean;
  /**
   * create: new-agent form, shows only name, runtime and prompt, rest collapsed;
   * edit: settings page with identity and runtime visible, working directory and launch
   * arguments collapsed into one "more settings" block.
   */
  layout?: "create" | "edit";
  /** In the edit layout, `runtime` drops the prompt and `prompt` keeps only it, so each settings section stays small. */
  only?: "all" | "runtime" | "prompt";
  /** Editor height for the prompt; the full-width settings drawer has room for more lines. */
  promptRows?: number;
  /** Live hydrated slot statuses from the backend agent response. */
  liveSlots?: RuntimeSlot[];
  /** Built-in skills shown for Desktop Pi creation so users can opt out right away. */
  builtinSkills?: Skill[];
  /** Toggles one built-in skill in the creation draft. */
  onToggleBuiltinSkill?: (skillId: string) => void;
}

/**
 * Agent basic settings: name, visibility, machine, tool, model, prompt and working directory.
 * Tool and model dropdowns only offer options the machine reports as usable; unavailability reasons come from reported facts.
 */
export function AgentBasicFields({
  draft,
  models: serviceModels,
  modelServiceConfigured = false,
  officialRuntimeEnabled = true,
  localRuntimeAvailable = false,
  localMachineId = "",
  localOwnerId = "",
  agentId,
  machines,
  errors,
  disabled,
  botEnabled = false,
  onChange,
  onNameBlur,
  onProbeTools,
  probingTools = false,
  layout = "edit",
  only = "all",
  promptRows,
  liveSlots,
  builtinSkills = [],
  onToggleBuiltinSkill,
}: AgentBasicFieldsProps) {
  const { t } = useI18n();
  const official = draft.runtime_kind === "official";
  const local = draft.runtime_kind === "local";
  const machine = machines?.find((item) => item.id === draft.machine_id);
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
  const preferredLocalMachineId = localDeviceOptions[0]?.id ?? "";
  // A bound machine that has since been unbound stays visible as the current value, since hiding it
  // would show an empty field for a value that is still saved; it just cannot be picked again.
  const unboundCurrent =
    machine && !machineOptions.some((item) => item.id === machine.id) ? machine : undefined;
  const unboundLocalCurrent =
    local && machine && !localDeviceOptions.some((item) => item.id === machine.id) ? machine : undefined;
  // Runtimes that supply both the host and the tool hide the machine and tool pickers.
  const bundledRuntime = official || local;
  const offeredModels = serviceModels ?? [];
  const selectedBundledModel = offeredModels.find((item) => item.id === draft.model);
  const options = usableTools(machine);
  const reported = machine?.tools ?? [];
  const toolValue = draft.tool;
  const toolMissing = Boolean(machine) && !options.some((tool) => tool.tool === toolValue);
  const capabilities = machine?.tools.find((tool) => tool.tool === draft.tool)?.capabilities ?? [];
  const modelCapability = capabilityOf(capabilities, "model_select");
  const modelSupported = capabilityAllows(capabilities, "model_select");
  // Model, thinking level and fast mode all come from the tool's own report; fall back to free input when there is no catalog.
  const models = modelOptionsOf(machine?.tools.find((tool) => tool.tool === draft.tool));
  const selectedModel = modelOptionOf(models, draft.model);
  const thinkingLevels = selectedModel?.thinking_levels ?? [];
  const fastTier = selectedModel?.fast_tier ?? "";
  const modelSelectable = models.length > 0;

  const selectModel = (next: string) => onChange(modelSelectionPatch(modelOptionOf(models, next)));

  // The catalog is detected by the Daemon: before picking a model the machine can be asked to
  // re-detect, otherwise newly installed models only appear after the probe cache expires.
  const refreshModels = onProbeTools ? (
    <Button
      size="icon-xs"
      variant="ghost"
      aria-label={t("agent.field.modelRefresh")}
      title={t("agent.field.modelRefresh")}
      disabled={disabled || probingTools}
      onClick={onProbeTools}
      className="-my-0.5 text-ink-3 hover:text-ink"
    >
      <RefreshCw className={cn("ic h-3.5 w-3.5", probingTools && "animate-spin")} aria-hidden="true" />
    </Button>
  ) : undefined;

  const displayName = draft.name.trim();
  const creating = layout === "create";
  const desktopPi = isDesktopPiTarget(draft.runtime_kind, draft.tool, machine);
  const canSkills = bundledRuntime || desktopPi || capabilities.length === 0 || capabilityAllows(capabilities, "skills");

  const builtinSkillsField =
    creating && canSkills && builtinSkills.length > 0 ? (
      <FormField label={t("agent.skills.title")}>
        <div className="sheet-pair grid gap-2.5">
          {builtinSkills.map((skill) => {
            const enabled = draft.skills.includes(skill.id);
            return (
              <label
                key={skill.id}
                className={cn(
                  "flex cursor-pointer items-center justify-between gap-3 rounded-lg border px-3 py-2.5 transition-colors duration-150",
                  enabled ? "border-sage-300 bg-sage-50/60" : "border-line bg-surface hover:bg-surface-2",
                  disabled && "cursor-not-allowed opacity-60",
                )}
              >
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate text-body font-medium text-ink">{skill.name}</span>
                  <Tag>{t("settings.skills.source.builtin")}</Tag>
                </span>
                <Switch
                  checked={enabled}
                  disabled={disabled}
                  aria-label={skill.name}
                  onCheckedChange={() => onToggleBuiltinSkill?.(skill.id)}
                />
              </label>
            );
          })}
        </div>
      </FormField>
    ) : null;

  // Runtime choice comes before machine and tool: the bundled runtimes provide both.
  const runtimeField = (
    <FormField label={t("agent.field.runtime")}>
      <Segmented<AgentRuntimeKind>
        disabled={disabled}
        className="w-fit self-start"
        value={draft.runtime_kind}
        onValueChange={(value) =>
          onChange({
            runtime_kind: value,
            // Switching to a local runtime defaults to the current computer when enrolled; official clears machine_id.
            machine_id: value === "local" ? preferredLocalMachineId : "",
            model: "",
            thinking_level: "",
            fast_mode: false,
            runtimeSkills: [],
            ...(value !== "machine" ? { tool: "pi" as AgentTool } : {}),
            // The local runtime always runs on its owner's computer, so it stays private.
            ...(value === "local" ? { visibility: "private" as const } : {}),
          })
        }
        options={[
          // A runtime already in use keeps its option visible so the current state stays truthful;
          // others only see runtimes this page can actually reach.
          ...(localRuntimeAvailable || local
            ? [
                {
                  value: "local" as AgentRuntimeKind,
                  label: (
                    <>
                      <Monitor className="ic h-3.5 w-3.5" aria-hidden="true" />
                      {t("agent.runtime.local")}
                    </>
                  ),
                },
              ]
            : []),
          ...(officialRuntimeEnabled || official
            ? [
                {
                  value: "official" as AgentRuntimeKind,
                  label: (
                    <>
                      <Sparkles className="ic h-3.5 w-3.5" aria-hidden="true" />
                      {t("agent.runtime.official")}
                    </>
                  ),
                },
              ]
            : []),
          {
            value: "machine",
            label: (
              <>
                <Server className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("agent.runtime.machine")}
              </>
            ),
          },
        ]}
      />
    </FormField>
  );

  const bundledModelField = (
    <FormField
      label={t("agent.field.model")}
      htmlFor="agent-bundled-model"
      hint={modelServiceConfigured ? undefined : t("agent.runtime.modelServiceMissing")}
    >
      <Select
        value={draft.model}
        disabled={disabled || offeredModels.length === 0}
        onValueChange={(next) => onChange({ model: next, thinking_level: "" })}
      >
        <SelectTrigger id="agent-bundled-model">
          <SelectValue placeholder={t("agent.field.modelPlaceholder")} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {offeredModels.map((item) => (
              <SelectItem key={item.id} value={item.id}>
                {item.name || item.id}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </FormField>
  );

  const bundledThinkingOptions = bundledThinkingLevelsOf(selectedBundledModel);
  const bundledThinkingField =
    bundledThinkingOptions.length > 0 ? (
    <FormField label={t("agent.field.thinking")} htmlFor="agent-bundled-thinking">
      <Select
        value={draft.thinking_level || TOOL_DEFAULT}
        disabled={disabled}
        onValueChange={(next) => onChange({ thinking_level: next === TOOL_DEFAULT ? "" : next })}
      >
        <SelectTrigger id="agent-bundled-thinking">
          <SelectValue placeholder={t("agent.field.thinkingDefault")} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
            {bundledThinkingOptions.map((level) => (
              <SelectItem key={level} value={level}>
                {level}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </FormField>
  ) : null;

  const visibilityField = (
    <FormField
      label={t("agent.field.visibility")}
      hint={local || botEnabled ? undefined : creating ? undefined : t("agent.field.visibilityHint")}
    >
      <Segmented<Visibility>
        disabled={disabled || local || botEnabled}
        className="w-fit self-start"
        value={botEnabled ? "private" : draft.visibility}
        onValueChange={(value) => onChange({ visibility: value })}
        options={[
          {
            value: "public",
            label: (
              <>
                <Globe className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("agents.public")}
              </>
            ),
          },
          {
            value: "private",
            label: (
              <>
                <Lock className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("agents.private")}
              </>
            ),
          },
        ]}
      />
    </FormField>
  );

  const machineField = (
    <FormField label={t("agent.field.machine")} htmlFor="agent-machine" error={errors.machine}>
      <Select
        value={draft.machine_id}
        disabled={disabled || (machineOptions.length === 0 && !unboundCurrent)}
        onValueChange={(next) => {
          const machine = machines?.find((item) => item.id === next);
          const nextTools = usableTools(machine);
          const keepTool = nextTools.some((tool) => tool.tool === draft.tool);
          const fallback = nextTools[0]?.tool;
          if (!keepTool) {
            onChange({
              machine_id: next,
              tool: fallback ?? draft.tool,
              model: "",
              thinking_level: "",
              fast_mode: false,
            });
            return;
          }
          const nextModels = modelOptionsOf(machine?.tools.find((tool) => tool.tool === draft.tool));
          const nextModel = modelOptionOf(nextModels, draft.model);
          onChange({
            machine_id: next,
            tool: draft.tool,
            model: draft.model,
            thinking_level: compatibleThinkingLevel(nextModel, draft.thinking_level),
            fast_mode: nextModel?.fast_tier ? draft.fast_mode : false,
          });
        }}
      >
        <SelectTrigger id="agent-machine">
          <SelectValue placeholder={t("agent.field.machineEmpty")} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {unboundCurrent ? (
              <SelectItem value={unboundCurrent.id} disabled>
                {unboundCurrent.name} · {t(machineStateKey(unboundCurrent.daemon_state))}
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
    </FormField>
  );

  // A desktop machine carries the app's own Pi for its local runtime, so this picker only lists
  // the user's installation; the note stays behind an info button instead of taking a row.
  const desktopMachineHint =
    machine?.kind === "desktop" ? (
      <Popover>
        <PopoverTrigger asChild>
          <Button
            type="button"
            size="icon-xs"
            variant="ghost"
            aria-label={t("agent.field.desktopPiHint")}
            className="-my-0.5 text-ink-4 hover:text-ink-2"
          >
            <Info className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </PopoverTrigger>
        <PopoverContent collisionPadding={12} className="w-64 p-3 text-small leading-relaxed text-ink-2">
          {t("agent.field.desktopPiHint")}
        </PopoverContent>
      </Popover>
    ) : undefined;

  const toolField = (
    <FormField
      label={t("agent.field.tool")}
      aside={desktopMachineHint}
      error={errors.tool}
      hint={
        machine
          ? toolMissing
            ? t("agent.field.toolUnavailable")
            : reported.length === 0
              ? t("agent.field.toolNotReported")
              : undefined
          : undefined
      }
    >
      <Select
        value={toolValue}
        disabled={disabled || !machine}
        onValueChange={(next) =>
          onChange({ tool: next as AgentTool, model: "", thinking_level: "", fast_mode: false })
        }
      >
        <SelectTrigger>
          <SelectValue placeholder={t("agent.field.toolUnavailable")} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {toolMissing ? (
              <SelectItem value={toolValue} disabled>
                {TOOL_META[toolValue]?.name ?? toolValue} · {t("agent.field.toolUnavailable")}
              </SelectItem>
            ) : null}
            {options.map((tool) => (
              <SelectItem key={tool.tool} value={tool.tool}>
                {TOOL_META[tool.tool].name}
                {tool.version ? ` · ${tool.version}` : ""}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    </FormField>
  );

  const modelField = (
    <FormField
      label={t("agent.field.model")}
      htmlFor="agent-model"
      aside={refreshModels}
      hint={
        modelCapability && !modelSupported
          ? `${t("agent.field.modelUnsupported")}${modelCapability.note ? ` · ${modelCapability.note}` : ""}`
          : undefined
      }
    >
      {modelSelectable ? (
        <ModelPicker
          id="agent-model"
          models={models}
          value={draft.model}
          disabled={disabled || (Boolean(machine) && !modelSupported)}
          onChange={selectModel}
        />
      ) : (
        <Input
          id="agent-model"
          value={draft.model}
          maxLength={80}
          disabled={disabled || (Boolean(machine) && !modelSupported)}
          onChange={(event) => onChange({ model: event.target.value })}
          placeholder={t("agent.field.modelPlaceholder")}
          className="font-mono text-mini"
        />
      )}
    </FormField>
  );

  const thinkingField =
    thinkingLevels.length > 0 ? (
      <FormField label={t("agent.field.thinking")} htmlFor="agent-thinking">
        <Select
          value={draft.thinking_level || TOOL_DEFAULT}
          disabled={disabled}
          onValueChange={(next) => onChange({ thinking_level: next === TOOL_DEFAULT ? "" : next })}
        >
          <SelectTrigger id="agent-thinking">
            <SelectValue placeholder={t("agent.field.thinkingDefault")} />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
              {thinkingLevels.map((level) => (
                <SelectItem key={level} value={level}>
                  {level}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </FormField>
    ) : null;

  const fastModeField = fastTier ? (
    <div className="flex items-center justify-between gap-3 rounded-lg border border-line bg-surface-2 px-3 py-2.5">
      <span className="text-small text-ink-2">{t("agent.field.fastMode")}</span>
      <Switch
        id="agent-fast-mode"
        checked={draft.fast_mode}
        disabled={disabled}
        onCheckedChange={(checked) => onChange({ fast_mode: checked })}
        aria-label={t("agent.field.fastMode")}
      />
    </div>
  ) : null;

  const descriptionField = (
    <FormField label={t("agent.field.description")} htmlFor="agent-description">
      <Input
        id="agent-description"
        value={draft.description}
        maxLength={200}
        disabled={disabled}
        onChange={(event) => onChange({ description: event.target.value })}
        placeholder={t("agent.field.descriptionPlaceholder")}
      />
    </FormField>
  );

  const promptField = (
    <FormField
      label={t("agent.field.prompt")}
      htmlFor="agent-prompt"
      hint={creating ? undefined : t("agent.field.promptHint")}
    >
      <RichTextInput
        id="agent-prompt"
        rows={creating ? 5 : (promptRows ?? 8)}
        maxLength={20000}
        disabled={disabled}
        value={draft.role_prompt}
        onChange={(role_prompt) => onChange({ role_prompt })}
        placeholder={t("agent.field.promptPlaceholder")}
      />
    </FormField>
  );

  const workDirField = (
    <FormField
      label={t("agent.field.workDir")}
      htmlFor="agent-workdir"
      hint={creating ? undefined : t("agent.field.workDirHint")}
    >
      <div className="relative">
        <Server className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-4" aria-hidden="true" />
        <Input
          id="agent-workdir"
          value={draft.work_dir}
          maxLength={512}
          disabled={disabled}
          onChange={(event) => onChange({ work_dir: event.target.value })}
          placeholder="workspaces/checkout"
          className="pl-8 font-mono text-mini"
        />
      </div>
    </FormField>
  );

  const launchArgsField = (
    <FormField
      label={t("agent.field.launchArgs")}
      htmlFor="agent-launch-args"
      hint={creating ? undefined : t("agent.field.launchArgsHint")}
      error={launchArgsIssue(draft.launchArgs) ? t("agent.field.launchArgsUnclosed") : undefined}
    >
      <Input
        id="agent-launch-args"
        value={draft.launchArgs}
        maxLength={2000}
        disabled={disabled}
        onChange={(event) => onChange({ launchArgs: event.target.value })}
        placeholder="--max-turns 12"
        className="font-mono text-mini"
        spellCheck={false}
      />
    </FormField>
  );

  const toolReason = toolReasonKey(machine?.tools.find((tool) => tool.tool === draft.tool)?.reason);

  const toolReasonNote = toolReason ? <p className="m-0 text-small text-ink-3">{t(toolReason)}</p> : null;

  const localDeviceField = (
    <FormField label={t("agent.field.localDevice")} htmlFor="agent-local-device" error={errors.machine}>
      <Select
        value={draft.machine_id}
        disabled={disabled || (localDeviceOptions.length === 0 && !unboundLocalCurrent)}
        onValueChange={(next) => onChange({ machine_id: next })}
      >
        <SelectTrigger id="agent-local-device">
          <SelectValue placeholder={t("agent.field.localDeviceEmpty")} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {unboundLocalCurrent ? (
              <SelectItem value={unboundLocalCurrent.id} disabled>
                {unboundLocalCurrent.name} · {t(machineStateKey(unboundLocalCurrent.daemon_state))}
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
    </FormField>
  );

  const runtimePoolField = (
    <RuntimePoolSection
      pool={draft.runtime_pool}
      machines={machines}
      liveSlots={liveSlots}
      serviceModels={serviceModels}
      modelServiceConfigured={modelServiceConfigured}
      officialRuntimeEnabled={officialRuntimeEnabled}
      localRuntimeAvailable={localRuntimeAvailable}
      localMachineId={localMachineId}
      localOwnerId={localOwnerId}
      disabled={disabled}
      onChange={(runtime_pool) => onChange({ runtime_pool })}
    />
  );

  if (creating) {
    const summary = [
      t(draft.visibility === "public" ? "agents.public" : "agents.private"),
      draft.work_dir.trim(),
    ]
      .filter(Boolean)
      .join(" · ");

    return (
      <div className="sheet-form flex flex-col gap-5">
        <FormHero>
          <div className="flex items-center gap-3">
            <AvatarPicker
              value={draft.avatar}
              name={displayName}
              size="lg"
              disabled={disabled}
              fallback={<AgentMark agentId={agentId ?? ""} name={displayName} size={44} />}
              onChange={(avatar) => onChange({ avatar })}
            />
            <FormField
              label={t("agent.field.name")}
              htmlFor="agent-name"
              labelHidden
              required
              error={errors.name}
              className="flex-1 gap-1"
            >
              <HeroInput
                id="agent-name"
                value={draft.name}
                maxLength={80}
                disabled={disabled}
                onBlur={onNameBlur}
                onChange={(event) => onChange({ name: event.target.value })}
                placeholder={t("agent.field.namePlaceholder")}
              />
            </FormField>
          </div>
        </FormHero>

        {runtimeField}

        {local ? (
          <>
            <div className="sheet-pair grid gap-4">
              {localDeviceField}
              {bundledModelField}
            </div>
            {bundledThinkingField}
          </>
        ) : official ? (
          <div className="sheet-pair grid gap-4">
            {bundledModelField}
            {bundledThinkingField}
          </div>
        ) : (
          <>
            <div className="sheet-pair grid gap-4">
              {machineField}
              {toolField}
            </div>
            <div className="sheet-pair grid gap-4">
              {modelField}
              {thinkingField}
            </div>
          </>
        )}

        {runtimePoolField}

        {builtinSkillsField}

        {descriptionField}

        {promptField}

        <FormDisclosure label={t("form.moreSettings")} summary={summary}>
          <div className="sheet-pair grid gap-4">
            {visibilityField}
            {workDirField}
          </div>
          {launchArgsField}
          {fastModeField}
        </FormDisclosure>

        {bundledRuntime ? null : toolReasonNote}
      </div>
    );
  }

  if (only === "prompt") {
    return <div className="flex flex-col gap-5">{promptField}</div>;
  }

  return (
    <div className="sheet-form flex flex-col gap-5">
      <div className="sheet-pair grid gap-4">
        <FormField label={t("agent.field.name")} htmlFor="agent-name" error={errors.name}>
          <div className="flex items-center gap-2">
            <AvatarPicker
              value={draft.avatar}
              name={displayName}
              disabled={disabled}
              fallback={<AgentMark agentId={agentId ?? ""} name={displayName} size={36} />}
              onChange={(avatar) => onChange({ avatar })}
            />
            <Input
              id="agent-name"
              className="flex-1"
              value={draft.name}
              maxLength={80}
              disabled={disabled}
              onBlur={onNameBlur}
              onChange={(event) => onChange({ name: event.target.value })}
              placeholder={t("agent.field.namePlaceholder")}
            />
          </div>
        </FormField>
        {visibilityField}
      </div>

      {runtimeField}

      {local ? (
        <>
          <div className="sheet-pair grid gap-4">
            {localDeviceField}
            {bundledModelField}
          </div>
          {bundledThinkingField}
        </>
      ) : official ? (
        <div className="sheet-pair grid gap-4">
          {bundledModelField}
          {bundledThinkingField}
        </div>
      ) : (
        <>
          <div className="sheet-pair grid gap-4">
            {machineField}
            {toolField}
          </div>
          <div className="sheet-pair grid gap-4">
            {modelField}
            {thinkingField}
          </div>
        </>
      )}

      {runtimePoolField}

      {descriptionField}

      {only === "runtime" ? null : promptField}

      {/* Working directory and launch arguments are rarely touched: keep the section short until needed. */}
      <FormDisclosure label={t("form.moreSettings")} summary={draft.work_dir.trim() || t("agent.field.workDirHint")}>
        {workDirField}
        {launchArgsField}
        {fastModeField ? <div className="mt-4">{fastModeField}</div> : null}
      </FormDisclosure>

      {bundledRuntime ? null : toolReasonNote}
    </div>
  );
}
