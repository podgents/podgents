import { useEffect, useMemo, useState } from "react";
import { Monitor, Plus, Save, Server, Sparkles } from "lucide-react";

import { TOOL_DEFAULT } from "@/components/agents/ModelPicker";
import { activeMachines, machineStateKey, usableTools } from "@/components/agents/runtime";
import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import {
  slugifyPresetId,
  thinkingLevelsForRuntime,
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
import {
  TOOL_META,
  getDirectModels,
  saveDirectModels,
  type AgentRuntimeKind,
  type AgentTool,
  type DirectModelConfig,
  type DirectModelPreset,
} from "@/lib/catalog";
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
  const desktopMachines = useMemo(() => machines.filter((item) => item.kind === "desktop"), [machines]);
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
  const [expandedKeys, setExpandedKeys] = useState<Record<string, boolean>>({});
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);

  const apply = (cfg: DirectModelConfig) => {
    setRuntimeKind(cfg.default_runtime_kind || "machine");
    setMachineId(cfg.default_machine_id ?? "");
    setTool(cfg.default_tool ?? "");
    setThinkingLevel(cfg.default_thinking_level ?? "");
    setFastMode(Boolean(cfg.default_fast_mode));
    setDefaultModelId(cfg.default_model_id ?? "");
    setModels(cfg.models ?? []);
  };

  useEffect(() => {
    if (!workspaceId || !session.config.token) return;
    const controller = new AbortController();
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

  const selectedMachine = machines.find((item) => item.id === machineId);
  const toolOptions = usableTools(selectedMachine);
  const thinkingOptions = thinkingLevelsForRuntime(
    runtimeKind,
    machineId,
    (tool || undefined) as AgentTool | undefined,
    machines,
    modelServiceState.data,
  );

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
    setRuntimeKind(next);
    if (next === "official") {
      setMachineId("");
      setTool("pi");
    } else if (next === "local") {
      setMachineId((current) =>
        desktopMachines.some((item) => item.id === current) ? current : (desktopMachines[0]?.id ?? ""),
      );
      setTool("pi");
    } else {
      const nextMachine = machines.find((item) => item.id === machineId) ?? machines[0];
      setMachineId(nextMachine?.id ?? "");
      const nextTools = usableTools(nextMachine);
      setTool((current) =>
        nextTools.some((item) => item.tool === current) ? current : (nextTools[0]?.tool ?? ""),
      );
    }
  };

  const handleMachineChange = (nextId: string) => {
    setMachineId(nextId);
    if (runtimeKind !== "machine") return;
    const nextMachine = machines.find((item) => item.id === nextId);
    const nextTools = usableTools(nextMachine);
    if (!nextTools.some((item) => item.tool === tool)) {
      setTool(nextTools[0]?.tool ?? "");
    }
  };

  const addModel = () => {
    if (models.length >= MAX_DIRECT_MODELS) return;
    const id = slugifyPresetId("model", models.map((item) => item.id));
    setModels((current) => [...current, { id, label: "", model: "" }]);
  };

  const updatePreset = (index: number, patch: Partial<DirectModelPreset>) => {
    setModels((current) =>
      current.map((item, pos) => (pos === index ? { ...item, ...patch } : item)),
    );
  };

  const removePreset = (index: number) => {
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
    setSaving(true);
    setFailure(null);
    try {
      const usedIds = new Set<string>();
      const idRemap = new Map<string, string>();
      const cleaned: DirectModelPreset[] = [];
      for (const item of models) {
        const model = item.model.trim();
        if (!model) continue;
        const label = item.label.trim() || model;
        const rawId = item.id.trim();
        const nextId =
          rawId && !rawId.startsWith("model") && !usedIds.has(rawId)
            ? rawId
            : slugifyPresetId(label || model, usedIds);
        usedIds.add(nextId);
        idRemap.set(item.id, nextId);
        cleaned.push({
          ...item,
          id: nextId,
          label,
          model,
        });
      }
      const mappedDefault = idRemap.get(defaultModelId) ?? (usedIds.has(defaultModelId) ? defaultModelId : "");
      const saved = await saveDirectModels(session.config, workspaceId, {
        default_runtime_kind: runtimeKind,
        default_machine_id: runtimeKind === "official" ? undefined : (machineId || undefined),
        default_tool: runtimeKind === "machine" ? ((tool || undefined) as AgentTool | undefined) : "pi",
        default_thinking_level: thinkingLevel || undefined,
        default_fast_mode: fastMode,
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

  const defaults = {
    default_runtime_kind: runtimeKind,
    default_machine_id: machineId || undefined,
    default_tool: (tool || undefined) as AgentTool | undefined,
    default_thinking_level: thinkingLevel || undefined,
    default_fast_mode: fastMode,
  };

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

              <FormField label={t("agent.field.tool")} htmlFor="dm-default-tool">
                <Select
                  value={tool}
                  disabled={loading || !selectedMachine || toolOptions.length === 0}
                  onValueChange={(next) => setTool(next as AgentTool)}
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
          ) : runtimeKind === "local" ? (
            <FormField label={t("agent.field.localDevice")} htmlFor="dm-default-local">
              <Select
                value={machineId}
                disabled={loading || desktopMachines.length === 0}
                onValueChange={handleMachineChange}
              >
                <SelectTrigger id="dm-default-local">
                  <SelectValue placeholder={t("agent.field.localDeviceEmpty")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {desktopMachines.map((item) => (
                      <SelectItem key={item.id} value={item.id}>
                        {item.name} · {t(machineStateKey(item.daemon_state))}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>
          ) : null}

          <div className="grid items-end gap-4 desk:grid-cols-2">
            <FormField label={t("agent.field.thinking")} htmlFor="dm-default-thinking">
              <Select
                value={thinkingLevel || TOOL_DEFAULT}
                disabled={loading}
                onValueChange={(next) => setThinkingLevel(next === TOOL_DEFAULT ? "" : next)}
              >
                <SelectTrigger id="dm-default-thinking">
                  <SelectValue placeholder={t("agent.field.thinkingDefault")} />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value={TOOL_DEFAULT}>{t("agent.field.thinkingDefault")}</SelectItem>
                    {thinkingOptions.map((level) => (
                      <SelectItem key={level} value={level}>
                        {level}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </FormField>

            <div className="flex h-9 items-center justify-between gap-3 rounded-[10px] border border-line bg-surface-2 px-3">
              <span className="text-small text-ink-2">{t("agent.field.fastMode")}</span>
              <Switch
                id="dm-default-fast"
                checked={fastMode}
                disabled={loading}
                aria-label={t("agent.field.fastMode")}
                onCheckedChange={setFastMode}
              />
            </div>
          </div>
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
                className="hidden grid-cols-[2rem_minmax(0,1fr)_minmax(0,1.25fr)_minmax(8.5rem,11rem)_1.75rem] items-center gap-2.5 px-1 pb-1 text-tiny text-ink-3 desk:grid"
              >
                <span className="text-center">{t("settings.directModels.defaultBadge")}</span>
                <span>{t("settings.directModels.label")}</span>
                <span>{t("settings.directModels.model")}</span>
                <span>{t("settings.directModels.runtime")}</span>
                <span />
              </div>
              <ul className="m-0 flex list-none flex-col gap-2 p-0 desk:gap-1">
                {models.map((preset, index) => (
                  <DirectModelPresetRow
                    key={`${preset.id}-${index}`}
                    preset={preset}
                    defaults={defaults}
                    isDefault={Boolean(preset.id && preset.id === (defaultModelId || models[0]?.id))}
                    expanded={Boolean(expandedKeys[preset.id])}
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
