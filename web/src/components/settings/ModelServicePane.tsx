import { useEffect, useState } from "react";
import { Plus, Save, Trash2, Zap } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { MAX_MODELS, mergeDiscoveredModels } from "@/lib/modelService";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import {
  getModelService,
  saveModelService,
  testModelService,
  type ModelService,
  type ModelServiceAPI,
  type WorkspaceModel,
} from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

const API_OPTIONS: { value: ModelServiceAPI; label: string }[] = [
  { value: "openai-completions", label: "OpenAI Chat Completions" },
  { value: "openai-responses", label: "OpenAI Responses" },
  { value: "anthropic-messages", label: "Anthropic Messages" },
];

/**
 * Workspace model endpoint used by the official runtime.
 *
 * The key is write-only: the form shows only whether one is stored, and an empty field keeps it.
 * Models saved here are the only ones an official-runtime Agent can pick, so the runtime never
 * calls a model the endpoint does not offer.
 */
/** Context windows are counts: keep digits only so a pasted value stays valid. */
function digitsOnly(value: string): number {
  const digits = value.replace(/[^0-9]/g, "");
  return digits ? Number(digits) : 0;
}

export function ModelServicePane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const workspaceId = session.workspace?.id ?? "";

  const [loading, setLoading] = useState(true);
  const [loadFailure, setLoadFailure] = useState<ApiFailure | null>(null);
  const [baseUrl, setBaseUrl] = useState("");
  const [api, setApi] = useState<ModelServiceAPI>("openai-completions");
  const [models, setModels] = useState<WorkspaceModel[]>([]);
  const [defaultModel, setDefaultModel] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [keyConfigured, setKeyConfigured] = useState(false);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tested, setTested] = useState(false);
  const [discovered, setDiscovered] = useState(0);

  const savingVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  const testingVisible = useMinimumVisible(testing, MIN_ACTION_MS);

  const apply = (service: ModelService) => {
    setBaseUrl(service.base_url);
    setApi(service.api);
    // A switch is binary: a stored model without an explicit flag means that capability is off.
    setModels(
      service.models.map((item) => ({
        ...item,
        reasoning: Boolean(item.reasoning),
        vision: Boolean(item.vision),
      })),
    );
    setDefaultModel(service.default_model);
    setKeyConfigured(service.api_key_configured);
    setApiKey("");
  };

  useEffect(() => {
    if (!workspaceId || !session.config.token) return;
    const controller = new AbortController();
    setLoading(true);
    setLoadFailure(null);
    getModelService(session.config, workspaceId, controller.signal)
      .then((service) => {
        if (controller.signal.aborted) return;
        apply(service);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setLoadFailure(error instanceof ApiFailure ? error : null);
        setLoading(false);
      });
    return () => controller.abort();
  }, [workspaceId, session.config.token, session.config.baseUrl]);

  const updateModel = (index: number, patch: Partial<WorkspaceModel>) => {
    setModels((current) => current.map((item, position) => (position === index ? { ...item, ...patch } : item)));
    setTested(false);
  };

  const removeModel = (index: number) => {
    setModels((current) => {
      const next = current.filter((_, position) => position !== index);
      if (!next.some((item) => item.id === defaultModel)) setDefaultModel(next[0]?.id ?? "");
      return next;
    });
    setTested(false);
  };

  const canSave = Boolean(
    baseUrl.trim() && models.length > 0 && models.length <= MAX_MODELS && (apiKey.trim() || keyConfigured),
  );
  // A stored key makes the endpoint testable without typing it again.
  const canTest = Boolean(baseUrl.trim() && (apiKey.trim() || keyConfigured));

  const payload = () => ({
    base_url: baseUrl.trim(),
    api,
    models: models
      .map((item) => ({
        id: item.id.trim(),
        name: item.name?.trim() || undefined,
        reasoning: item.reasoning,
        vision: item.vision,
        context_window: item.context_window,
        max_tokens: item.max_tokens,
        // Levels only describe a reasoning model; switching thinking off must stay off.
        thinking_levels: item.reasoning ? item.thinking_levels : undefined,
      }))
      .filter((item) => item.id),
    default_model: defaultModel || models[0]?.id || "",
    api_key: apiKey.trim() || undefined,
  });

  const test = async () => {
    if (!canTest || testing) return;
    setTesting(true);
    setFailure(null);
    setTested(false);
    setDiscovered(0);
    try {
      const result = await testModelService(session.config, workspaceId, payload());
      // Discovery never overwrites manual input: only new models are added.
      const merged = mergeDiscoveredModels(models, result.models ?? []);
      setModels(merged.models);
      if (!merged.models.some((item) => item.id === defaultModel)) {
        setDefaultModel(merged.models[0]?.id ?? "");
      }
      setDiscovered(merged.added);
      setTested(true);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setTesting(false);
    }
  };

  const save = async () => {
    if (!canSave || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const saved = await saveModelService(session.config, workspaceId, payload());
      apply(saved);
      toast({ message: t("settings.modelService.saved") });
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  if (loadFailure) {
    return <ErrorNotice failure={loadFailure} />;
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("settings.modelService.title")}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {failure ? <ErrorNotice failure={failure} /> : null}

        <div className="grid gap-4 desk:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <FormField label={t("settings.modelService.baseUrl")} htmlFor="model-service-base-url">
            <Input
              id="model-service-base-url"
              value={baseUrl}
              disabled={loading}
              placeholder="https://api.example.com/v1"
              className="font-mono text-mini"
              onChange={(event) => {
                setBaseUrl(event.target.value);
                setTested(false);
              }}
            />
          </FormField>
          <FormField label={t("settings.modelService.api")} htmlFor="model-service-api">
            <Select
              value={api}
              disabled={loading}
              onValueChange={(next) => {
                setApi(next as ModelServiceAPI);
                setTested(false);
              }}
            >
              <SelectTrigger id="model-service-api">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {API_OPTIONS.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
        </div>

        <FormField
          label={t("settings.modelService.key")}
          htmlFor="model-service-key"
          hint={keyConfigured ? t("settings.modelService.keyConfigured") : undefined}
        >
          <Input
            id="model-service-key"
            type="password"
            autoComplete="off"
            value={apiKey}
            disabled={loading}
            placeholder={keyConfigured ? "••••••••" : t("settings.modelService.keyPlaceholder")}
            onChange={(event) => {
              setApiKey(event.target.value);
              setTested(false);
            }}
          />
        </FormField>

        <div className="flex flex-col gap-2">
          <div className="flex items-center justify-between gap-3">
            <span className="text-small text-ink-2">{t("settings.modelService.models")}</span>
            <Button
              size="sm"
              variant="ghost"
              disabled={loading || models.length >= MAX_MODELS}
              onClick={() => {
                setModels((current) => [...current, { id: "" }]);
                setTested(false);
              }}
            >
              <Plus className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("settings.modelService.addModel")}
            </Button>
          </div>
          {models.length === 0 ? (
            <p className="m-0 text-small text-ink-3">{t("settings.modelService.empty")}</p>
          ) : (
            <div className="flex flex-col gap-2 desk:gap-0.5">
              <div
                aria-hidden="true"
                className="hidden grid-cols-[minmax(0,1fr)_minmax(4.5rem,7rem)_3rem_3rem_1.75rem] items-center gap-2.5 px-1 pb-1 text-tiny text-ink-3 desk:grid"
              >
                <span>{t("settings.modelService.modelId")}</span>
                <span>{t("settings.modelService.contextWindow")}</span>
                <span className="text-center">{t("settings.modelService.thinking")}</span>
                <span className="text-center">{t("settings.modelService.vision")}</span>
                <span />
              </div>
              <ul className="m-0 flex list-none flex-col gap-2 p-0 desk:gap-1">
                {models.map((model, index) => (
                  <li
                    key={index}
                    className="flex flex-col gap-2 rounded-lg border border-line bg-surface-2/60 p-2.5 transition-colors duration-150 desk:grid desk:grid-cols-[minmax(0,1fr)_minmax(4.5rem,7rem)_3rem_3rem_1.75rem] desk:items-center desk:gap-2.5 desk:rounded-md desk:border-0 desk:bg-transparent desk:px-1 desk:py-0.5 desk:hover:bg-surface-2"
                  >
                    <Input
                      value={model.id}
                      maxLength={120}
                      disabled={loading}
                      placeholder={t("settings.modelService.modelIdPlaceholder")}
                      className="h-9 min-w-0 font-mono text-mini desk:h-8"
                      aria-label={t("settings.modelService.models")}
                      onChange={(event) => updateModel(index, { id: event.target.value })}
                    />
                    <div className="flex flex-wrap items-center gap-2.5 desk:contents">
                      <Input
                        value={model.context_window ? String(model.context_window) : ""}
                        inputMode="numeric"
                        disabled={loading}
                        placeholder={t("settings.modelService.contextWindow")}
                        className="h-8 min-w-0 flex-1 font-mono text-mini desk:flex-none"
                        aria-label={t("settings.modelService.contextWindow")}
                        onChange={(event) => updateModel(index, { context_window: digitsOnly(event.target.value) })}
                      />
                      <label className="inline-flex items-center gap-1.5 text-tiny text-ink-3 desk:justify-center">
                        <Switch
                          checked={Boolean(model.reasoning)}
                          disabled={loading}
                          aria-label={t("settings.modelService.reasoning")}
                          title={
                            model.thinking_levels?.length
                              ? model.thinking_levels.join(" · ")
                              : t("settings.modelService.reasoning")
                          }
                          onCheckedChange={(checked) =>
                            // Turning thinking off clears detected levels, otherwise saving would
                            // turn it back on.
                            updateModel(index, checked ? { reasoning: true } : { reasoning: false, thinking_levels: undefined })
                          }
                        />
                        <span className="desk:hidden">{t("settings.modelService.thinking")}</span>
                      </label>
                      <label className="inline-flex items-center gap-1.5 text-tiny text-ink-3 desk:justify-center">
                        <Switch
                          checked={Boolean(model.vision)}
                          disabled={loading}
                          aria-label={t("settings.modelService.supportsVision")}
                          title={t("settings.modelService.supportsVision")}
                          onCheckedChange={(checked) => updateModel(index, { vision: checked })}
                        />
                        <span className="desk:hidden">{t("settings.modelService.vision")}</span>
                      </label>
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={loading}
                        className="ml-auto desk:ml-0"
                        aria-label={t("settings.modelService.removeModel")}
                        title={t("settings.modelService.removeModel")}
                        onClick={() => removeModel(index)}
                      >
                        <Trash2 className="ic h-3.5 w-3.5" aria-hidden="true" />
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>

        {models.length > 0 ? (
          <FormField label={t("settings.modelService.defaultModel")} htmlFor="model-service-default">
            <Select value={defaultModel || models[0]?.id || ""} disabled={loading} onValueChange={setDefaultModel}>
              <SelectTrigger id="model-service-default">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {models
                    .filter((item) => item.id.trim())
                    .map((item) => (
                      <SelectItem key={item.id} value={item.id.trim()}>
                        {item.name || item.id}
                      </SelectItem>
                    ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </FormField>
        ) : null}

        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" size="sm" disabled={!canTest || testing} onClick={() => void test()}>
            {testingVisible ? <MosaicSpinner size={14} /> : <Zap className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("settings.modelService.test")}
          </Button>
          <Button variant="primary" size="sm" disabled={!canSave || saving} onClick={() => void save()}>
            {savingVisible ? <MosaicSpinner size={14} /> : <Save className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("settings.modelService.save")}
          </Button>
          {tested ? (
            <span className="text-small text-ok">
              {discovered > 0
                ? t("settings.modelService.testOkAdded", { count: discovered })
                : t("settings.modelService.testOk")}
            </span>
          ) : null}
        </div>
      </CardContent>
    </Card>
  );
}
