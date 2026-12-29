import { useEffect, useMemo, useRef, useState } from "react";
import { Monitor, Plus, RefreshCw, Save, Server, Sparkles } from "lucide-react";

import { TOOL_DEFAULT } from "@/components/agents/ModelPicker";
import { activeMachines, machineStateKey, usableTools } from "@/components/agents/runtime";
import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import {
  isPresetModelInvalid,
  isPresetToolUnsupported,
  modelCapabilitiesOf,
  reconcilePresetsForDefaultChange,
  resolvePresetRuntime,
  runtimeCapabilitiesOf,
  slugifyPresetId,
} from "@/components/topics/directModelResolve";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useMachines, useModelService } from "@/hooks/useCatalog";
import { useMeta } from "@/hooks/useControlPlane";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useToolProbe } from "@/hooks/useToolProbe";
import {
  TOOL_META,
  getDirectModels,
  saveDirectModels,
  type AgentRuntimeKind,
  type AgentTool,
  type DirectModelConfig,
  type DirectModelPreset,
  type WorkspaceModel,
} from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { localRuntimeBridge } from "@/lib/desktop";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { DirectModelPresetRow } from "./DirectModelPresetRow";

const MAX_DIRECT_MODELS = 64;

/** Workspace configuration for direct model chat: default runtime settings and curated model list. */
export function DirectModelsPane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const workspaceId = session.workspace?.id ?? "";
  const machinesState = useMachines(session.config);
  const modelServiceState = useModelService(session.config);
  const metaState = useMeta(session.config);

  const machines = useMemo(() => activeMachines(machinesState.data), [machinesState.data]);
  const officialRuntimeEnabled = metaState.meta?.features.official_runtime !== false;
  const localRuntimeAvailable = Boolean(localRuntimeBridge()) && session.can("infra.runtime.local");

  const [loading, setLoading] = useState(true);
  const [loadFailure, setLoadFailure] = useState<ApiFailure | null>(null);
  const [runtimeKind, setRuntimeKind] = useState<AgentRuntimeKind>("machine");
  const [machineId, setMachineId] = useState("");
  const [tool, setTool] = useState<AgentTool | "">("");
  const [thinkingLevel, setThinkingLevel] = useState("");
  const [fastMode, setFastMode] = useState(false);
  const [defaultModelId, setDefaultModelId] = useState("");
  const [models, setModels] = useState<DirectModelPreset[]>([]);
  const [serviceModels, setServiceModels] = useState<WorkspaceModel[] | undefined>(undefined);
  const [hasSavedConfig, setHasSavedConfig] = useState(false);
  const [expandedKeys, setExpandedKeys] = useState<Record<string, boolean>>({});
  const [showValidation, setShowValidation] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const touchedRef = useRef(false);

  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);

  const apply = (cfg: DirectModelConfig) => {
    setRuntimeKind(cfg.default_runtime_kind || "machine");
    setMachineId(cfg.default_machine_id ?? "");
    setTool(cfg.default_tool ?? "");
    setThinkingLevel(cfg.default_thinking_level ?? "");
    setFastMode(Boolean(cfg.default_fast_mode));
    setDefaultModelId(cfg.default_model_id ?? "");
    setModels(cfg.models ?? []);
    setServiceModels(cfg.service_models);
    setHasSavedConfig(Boolean(cfg.updated_at));
    setShowValidation(false);
  };

  useEffect(() => {
    if (!workspaceId || !session.config.token) return;
    const controller = new AbortController();
    touchedRef.current = false;
    setLoading(true);
    setLoadFailure(null);
    getDirectModels(session.config, workspaceId, controller.signal)
      .then((cfg) => {
        if (controller.signal.aborted) return;
        apply(cfg);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setLoadFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [workspaceId, session.config.token, session.config.baseUrl]);

  // Preselect the first online machine and usable tool on a fresh workspace so models are pickable right away.
  useEffect(() => {
    if (loading || hasSavedConfig || touchedRef.current || runtimeKind !== "machine" || machineId) return;
    const candidate = machines.find((item) => item.daemon_state === "online") ?? machines[0];
    if (!candidate) return;
    setMachineId(candidate.id);
    const firstTool = usableTools(candidate)[0]?.tool ?? "";
    if (firstTool) setTool(firstTool);
  }, [loading, hasSavedConfig, runtimeKind, machineId, machines]);

  const selectedMachine = machines.find((item) => item.id === machineId);
  const toolOptions = usableTools(selectedMachine);
  const probe = useToolProbe(
    session.config,
    runtimeKind === "machine" ? machineId : "",
    selectedMachine?.tools_probed_at,
    machinesState.reload,
  );
  const defaultCaps = runtimeCapabilitiesOf(
    runtimeKind,
    machineId,
    (tool || undefined) as AgentTool | undefined,
    machines,
    modelServiceState.data,
    { service_models: serviceModels },
  );

  const defaultCapabilitiesKnown = defaultCaps.models.length > 0;
  const effectiveDefaultThinking = !thinkingLevel
    ? undefined
    : defaultCapabilitiesKnown
      ? (defaultCaps.thinkingLevels.includes(thinkingLevel) ? thinkingLevel : undefined)
      : thinkingLevel;
  const effectiveDefaultFast =
    runtimeKind !== "machine"
      ? false
      : defaultCapabilitiesKnown
        ? (defaultCaps.supportsFastMode ? fastMode : false)
        : fastMode;

  const defaults = {
    default_runtime_kind: runtimeKind,
    default_machine_id: runtimeKind === "machine" ? (machineId || undefined) : undefined,
    default_tool: runtimeKind === "machine" ? ((tool || undefined) as AgentTool | undefined) : ("pi" as AgentTool),
    default_thinking_level: effectiveDefaultThinking,
    default_fast_mode: effectiveDefaultFast,
    service_models: serviceModels,
  };

  const applyDefaultTargetChange = (nextKind: AgentRuntimeKind, nextMachineId: string, nextTool: AgentTool | "") => {
    const caps = runtimeCapabilitiesOf(
      nextKind,
      nextMachineId,
      (nextTool || undefined) as AgentTool | undefined,
      machines,
      modelServiceState.data,
      { service_models: serviceModels },
    );
    const nextThinking =
      caps.models.length > 0
        ? (thinkingLevel && caps.thinkingLevels.includes(thinkingLevel) ? thinkingLevel : "")
        : thinkingLevel;
    const nextFast =
      nextKind !== "machine"
        ? false
        : caps.models.length > 0
          ? (caps.supportsFastMode ? fastMode : false)
          : fastMode;

    setThinkingLevel(nextThinking);
    setFastMode(nextFast);

    const nextDefaults = {
      default_runtime_kind: nextKind,
      default_machine_id: nextKind === "machine" ? (nextMachineId || undefined) : undefined,
      default_tool: nextKind === "machine" ? ((nextTool || undefined) as AgentTool | undefined) : ("pi" as AgentTool),
      default_thinking_level: nextThinking || undefined,
      default_fast_mode: nextFast,
      service_models: serviceModels,
    };
    const reconciled = reconcilePresetsForDefaultChange(
      defaults,
      nextDefaults,
      models,
      machines,
      modelServiceState.data,
    );
    setModels(reconciled);
    const unsupportedRows = reconciled.filter((item) => isPresetToolUnsupported(nextDefaults, item, machines));
    if (unsupportedRows.length > 0) {
      setShowValidation(true);
      setExpandedKeys((current) => {
        const next = { ...current };
        for (const item of unsupportedRows) next[item.id] = true;
        return next;
      });
    } else if (reconciled.some((item, pos) => models[pos]?.model && !item.model)) {
      setShowValidation(true);
    }
  };

  const runtimeOptions = [
    ...(localRuntimeAvailable || runtimeKind === "local"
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
    ...(officialRuntimeEnabled || runtimeKind === "official"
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
      value: "machine" as AgentRuntimeKind,
      label: (
        <>
          <Server className="ic h-3.5 w-3.5" aria-hidden="true" />
          {t("agent.runtime.machine")}
        </>
      ),
    },
  ];

  const handleRuntimeKindChange = (next: AgentRuntimeKind) => {
    touchedRef.current = true;
    setRuntimeKind(next);
    if (next === "official" || next === "local") {
      setMachineId("");
      setTool("pi");
      applyDefaultTargetChange(next, "", "pi");
    } else {
      const nextMachine =
        machines.find((item) => item.id === machineId) ??
        machines.find((item) => item.daemon_state === "online") ??
        machines[0];
      const nextMachineId = nextMachine?.id ?? "";
      const nextTools = usableTools(nextMachine);
      const nextTool = nextTools.some((item) => item.tool === tool) ? tool : (nextTools[0]?.tool ?? "");
      setMachineId(nextMachineId);
      setTool(nextTool);
      applyDefaultTargetChange(next, nextMachineId, nextTool);
    }
  };

  const handleMachineChange = (nextId: string) => {
    touchedRef.current = true;
    setMachineId(nextId);
    if (runtimeKind !== "machine") return;
    const nextMachine = machines.find((item) => item.id === nextId);
    const nextTools = usableTools(nextMachine);
    const nextTool = nextTools.some((item) => item.tool === tool) ? tool : (nextTools[0]?.tool ?? "");
    setTool(nextTool);
    applyDefaultTargetChange(runtimeKind, nextId, nextTool);
  };

  const handleToolChange = (nextTool: AgentTool) => {
    touchedRef.current = true;
    setTool(nextTool);
    applyDefaultTargetChange(runtimeKind, machineId, nextTool);
  };

  const addModel = () => {
    if (models.length >= MAX_DIRECT_MODELS) return;
    touchedRef.current = true;
    const id = slugifyPresetId("model", models.map((item) => item.id));
    setModels((current) => [...current, { id, label: "", model: "" }]);
  };

  const updatePreset = (index: number, patch: Partial<DirectModelPreset>) => {
    touchedRef.current = true;
    if (models[index]?.model && patch.model === "") {
      setShowValidation(true);
    }
    setModels((current) =>
      current.map((item, pos) => (pos === index ? { ...item, ...patch } : item)),
    );
  };

  const removePreset = (index: number) => {
    touchedRef.current = true;
    setModels((current) => {
      const removed = current[index];
      const next = current.filter((_, pos) => pos !== index);
      if (removed && removed.id === defaultModelId) {
        setDefaultModelId(next[0]?.id ?? "");
      }
      return next;
    });
  };

  const save = async () => {
    if (saving || !workspaceId) return;
    const unsupportedIndex = models.findIndex((item) =>
      isPresetToolUnsupported(defaults, item, machines),
    );
    if (unsupportedIndex !== -1) {
      const targetRow = models[unsupportedIndex]!;
      setShowValidation(true);
      setExpandedKeys((current) => ({ ...current, [targetRow.id]: true }));
      toast({ message: t("settings.directModels.toolUnsupported"), tone: "error" });
      const focusTool = () => {
        const toolEl = document.getElementById(`dm-preset-tool-${unsupportedIndex}`);
        toolEl?.scrollIntoView?.({ block: "nearest" });
        toolEl?.focus();
      };
      if (expandedKeys[targetRow.id]) focusTool();
      else requestAnimationFrame(focusTool);
      return;
    }
    const invalidIndex = models.findIndex((item) =>
      isPresetModelInvalid(defaults, item, machines, modelServiceState.data),
    );
    if (invalidIndex !== -1) {
      setShowValidation(true);
      toast({ message: t("settings.directModels.modelRequired"), tone: "error" });
      const picker = document.getElementById(`dm-preset-model-${invalidIndex}`);
      picker?.scrollIntoView?.({ block: "nearest" });
      picker?.focus();
      return;
    }

    setSaving(true);
    setFailure(null);
    try {
      const usedIds = new Set<string>();
      const idRemap = new Map<string, string>();
      const cleaned: DirectModelPreset[] = [];
      for (const item of models) {
        const model = item.model.trim();
        const label = item.label.trim() || model;
        const rawId = item.id.trim();
        const nextId =
          rawId && !rawId.startsWith("model") && !usedIds.has(rawId)
            ? rawId
            : slugifyPresetId(label || model, usedIds);
        usedIds.add(nextId);
        idRemap.set(item.id, nextId);

        const resolved = resolvePresetRuntime(defaults, item);
        const caps = modelCapabilitiesOf(
          resolved.runtime_kind,
          resolved.machine_id,
          resolved.tool,
          model,
          machines,
          modelServiceState.data,
          defaults,
        );
        const validThinking =
          item.thinking_level && (!caps.option || caps.thinkingLevels.includes(item.thinking_level))
            ? item.thinking_level
            : undefined;
        const validFast =
          item.fast_mode !== undefined && resolved.runtime_kind === "machine" && (!caps.option || Boolean(caps.fastTier))
            ? item.fast_mode
            : undefined;

        cleaned.push({
          ...item,
          id: nextId,
          label,
          model,
          thinking_level: validThinking,
          fast_mode: validFast,
        });
      }
      const mappedDefault = idRemap.get(defaultModelId) ?? (usedIds.has(defaultModelId) ? defaultModelId : "");
      const saved = await saveDirectModels(session.config, workspaceId, {
        default_runtime_kind: defaults.default_runtime_kind,
        default_machine_id: defaults.default_machine_id,
        default_tool: defaults.default_tool,
        default_thinking_level: defaults.default_thinking_level,
        default_fast_mode: defaults.default_fast_mode,
        default_model_id: mappedDefault || cleaned[0]?.id || undefined,
        models: cleaned,
      });
      apply(saved);
      toast({ message: t("settings.directModels.saved") });
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  if (loadFailure) {
    return <ErrorNotice failure={loadFailure} />;
  }

  const refreshModelsBtn =
    runtimeKind === "machine" && machineId ? (
      <Button
        size="icon-xs"
        variant="ghost"
        aria-label={t("agent.field.modelRefresh")}
        title={t("agent.field.modelRefresh")}
        disabled={loading || probe.probing}
        onClick={() => void probe.probe()}
        className="-my-0.5 text-ink-3 hover:text-ink"
      >
        <RefreshCw className={cn("ic h-3.5 w-3.5", probe.probing && "animate-spin")} aria-hidden="true" />
      </Button>
    ) : undefined;

  const showThinking = defaultCaps.thinkingLevels.length > 0;
  const showFast = defaultCaps.supportsFastMode;

  return (
    <div className="flex flex-col gap-4">
      {failure ? <ErrorNotice failure={failure} /> : null}

      <Card>
        <CardHeader>
          <CardTitle>{t("settings.directModels.defaultsTitle")}</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <FormField label={t("agent.field.runtime")}>
            <Segmented<AgentRuntimeKind>
              disabled={loading}
              className="w-fit self-start"
              value={runtimeKind}
              onValueChange={handleRuntimeKindChange}
              options={runtimeOptions}
            />
          </FormField>

          {runtimeKind === "machine" ? (
            <div className="grid gap-4 desk:grid-cols-2">
              <FormField label={t("agent.field.machine")} htmlFor="dm-default-machine">
                <Select
                  value={machineId}
                  disabled={loading || machines.length === 0}
                  onValueChange={handleMachineChange}
                >
                  <SelectTrigger id="dm-default-machine">
                    <SelectValue placeholder={t("agent.field.machineEmpty")} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {machines.map((item) => (
                        <SelectItem key={item.id} value={item.id}>
                          {item.name} · {t(machineStateKey(item.daemon_state))}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>

              <FormField label={t("agent.field.tool")} htmlFor="dm-default-tool" aside={refreshModelsBtn}>
                <Select
                  value={tool}
                  disabled={loading || !selectedMachine || toolOptions.length === 0}
                  onValueChange={(next) => handleToolChange(next as AgentTool)}
                >
                  <SelectTrigger id="dm-default-tool">
                    <SelectValue placeholder={t("agent.field.toolUnavailable")} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {toolOptions.map((item) => (
                        <SelectItem key={item.tool} value={item.tool}>
                          {TOOL_META[item.tool]?.name ?? item.tool}
                          {item.version ? ` · ${item.version}` : ""}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormField>
            </div>
          ) : null}

          {showThinking || showFast ? (
            <div className="grid items-end gap-4 desk:grid-cols-2">
              {showThinking ? (
                <FormField label={t("agent.field.thinking")} htmlFor="dm-default-thinking">
                  <Select
                    value={thinkingLevel || TOOL_DEFAULT}
                    disabled={loading}
                    onValueChange={(next) => {
                      touchedRef.current = true;
                      setThinkingLevel(next === TOOL_DEFAULT ? "" : next);
                    }}
                  >
                    <SelectTrigger id="dm-default-thinking">
                      <SelectValue placeholder={t("agent.field.thinkingDefault")} />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
                        {defaultCaps.thinkingLevels.map((level) => (
                          <SelectItem key={level} value={level}>
                            {level}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>
              ) : null}

              {showFast ? (
                <div className="flex h-9 items-center justify-between gap-3 rounded-[10px] border border-line bg-surface-2 px-3">
                  <span className="text-small text-ink-2">{t("agent.field.fastMode")}</span>
                  <Switch
                    id="dm-default-fast"
                    checked={fastMode}
                    disabled={loading}
                    aria-label={t("agent.field.fastMode")}
                    onCheckedChange={(checked) => {
                      touchedRef.current = true;
                      setFastMode(checked);
                    }}
                  />
                </div>
              ) : null}
            </div>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("settings.directModels.modelsTitle")}</CardTitle>
          <Button
            size="sm"
            variant="ghost"
            className="ml-auto"
            disabled={loading || models.length >= MAX_DIRECT_MODELS}
            onClick={addModel}
          >
            <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("settings.directModels.addModel")}
          </Button>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {models.length === 0 ? (
            <p className="m-0 text-small text-ink-3">{t("settings.directModels.empty")}</p>
          ) : (
            <div className="flex flex-col gap-2 desk:gap-1">
              <div
                aria-hidden="true"
                className="hidden grid-cols-[2rem_minmax(0,1.25fr)_minmax(0,1fr)_minmax(8.5rem,11rem)_1.75rem] items-center gap-2.5 px-1 pb-1 text-tiny text-ink-3 desk:grid"
              >
                <span className="text-center">{t("settings.directModels.defaultBadge")}</span>
                <span>{t("settings.directModels.model")}</span>
                <span>{t("settings.directModels.label")}</span>
                <span>{t("settings.directModels.runtime")}</span>
                <span />
              </div>
              <ul className="m-0 flex list-none flex-col gap-2 p-0 desk:gap-1">
                {models.map((preset, index) => (
                  <DirectModelPresetRow
                    key={`${preset.id}-${index}`}
                    pickerId={`dm-preset-model-${index}`}
                    toolId={`dm-preset-tool-${index}`}
                    preset={preset}
                    defaults={defaults}
                    isDefault={Boolean(preset.id && preset.id === (defaultModelId || models[0]?.id))}
                    expanded={Boolean(expandedKeys[preset.id])}
                    showValidation={showValidation}
                    disabled={loading}
                    machines={machines}
                    modelService={modelServiceState.data ?? null}
                    officialRuntimeEnabled={officialRuntimeEnabled}
                    localRuntimeAvailable={localRuntimeAvailable}
                    onToggleExpand={() =>
                      setExpandedKeys((current) => ({ ...current, [preset.id]: !current[preset.id] }))
                    }
                    onSetDefault={() => setDefaultModelId(preset.id)}
                    onChange={(patch) => updatePreset(index, patch)}
                    onRemove={() => removePreset(index)}
                  />
                ))}
              </ul>
            </div>
          )}

          <div className="flex items-center gap-2 pt-1">
            <Button variant="primary" size="sm" disabled={loading || saving} onClick={() => void save()}>
              {savingVisible ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
              {t("settings.directModels.save")}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
