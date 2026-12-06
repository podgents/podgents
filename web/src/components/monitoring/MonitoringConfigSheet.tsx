import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { CheckCircle2, Plus, Trash2, Upload } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { DynamicPluginForm } from "@/components/monitoring/DynamicPluginForm";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Sheet, SheetContent, SheetFooter } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createMonitoringConfig,
  updateMonitoringConfig,
  validateMonitoringConfig,
  type MonitoringConfig,
  type MonitoringConfigMode,
  type MonitoringScopeKind,
  type PluginSchema,
} from "@/lib/monitoring";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

export interface MonitoringTargetOption {
  id: string;
  name: string;
}

export function MonitoringConfigSheet({
  open,
  plugins,
  editing,
  lockedScope,
  targets,
  onClose,
  onSaved,
}: {
  open: boolean;
  plugins: PluginSchema[];
  editing?: MonitoringConfig | null;
  lockedScope?: { kind: MonitoringScopeKind; id?: string; name?: string };
  targets?: {
    machines: MonitoringTargetOption[];
    clusters: MonitoringTargetOption[];
    apps: MonitoringTargetOption[];
  };
  onClose: () => void;
  onSaved: (saved: MonitoringConfig) => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const allowedPlugins = useMemo(() => {
    if (!lockedScope) return plugins;
    const filtered = plugins.filter((p) => p.scopes.includes(lockedScope.kind));
    return filtered.length > 0 ? filtered : plugins;
  }, [plugins, lockedScope]);

  const [category, setCategory] = useState<string>("all");
  const [name, setName] = useState("");
  const [scopeKind, setScopeKind] = useState<MonitoringScopeKind>(lockedScope?.kind ?? "workspace");
  const [scopeId, setScopeId] = useState(lockedScope?.id ?? "");
  const [pluginId, setPluginId] = useState(allowedPlugins[0]?.id ?? "prometheus");
  const [mode, setMode] = useState<MonitoringConfigMode>("form");
  const [enabled, setEnabled] = useState(true);
  const [intervalSeconds, setIntervalSeconds] = useState("15");
  const [formValues, setFormValues] = useState<Record<string, unknown>>({});
  const [rawTOML, setRawTOML] = useState("");
  const [labels, setLabels] = useState<[string, string][]>([]);
  const [saving, setSaving] = useState(false);
  const [validating, setValidating] = useState(false);
  const [validationMsg, setValidationMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setValidationMsg(null);
    if (editing) {
      setName(editing.name);
      setScopeKind(lockedScope?.kind ?? editing.scope_kind);
      setScopeId(lockedScope?.id ?? editing.scope_id ?? "");
      setPluginId(editing.plugin);
      setMode(editing.mode);
      setEnabled(editing.enabled);
      setIntervalSeconds(String(editing.interval_seconds));
      setFormValues(editing.form_values ?? {});
      setRawTOML(editing.raw_toml ?? "");
      setLabels(Object.entries(editing.labels ?? {}));
    } else {
      const initialPlugin = allowedPlugins[0];
      setName("");
      setScopeKind(lockedScope?.kind ?? "workspace");
      setScopeId(lockedScope?.id ?? "");
      setPluginId(initialPlugin?.id ?? "prometheus");
      setMode("form");
      setEnabled(true);
      setIntervalSeconds("15");
      setFormValues(defaultsForPlugin(initialPlugin));
      setRawTOML(initialPlugin?.sample_toml ?? "");
      setLabels([]);
    }
  }, [open, editing, lockedScope?.kind, lockedScope?.id, allowedPlugins]);

  const activePlugin = useMemo(
    () => allowedPlugins.find((p) => p.id === pluginId) ?? allowedPlugins[0],
    [allowedPlugins, pluginId],
  );

  const visiblePlugins = useMemo(() => {
    if (category === "all") {
      return allowedPlugins.filter((p) => !p.default_enabled || p.id === pluginId);
    }
    return allowedPlugins.filter((p) => p.category === category);
  }, [allowedPlugins, category, pluginId]);

  const categories = useMemo(() => {
    const set = new Set(allowedPlugins.map((p) => p.category));
    return ["all", ...Array.from(set)];
  }, [allowedPlugins]);

  const targetChoices = useMemo(() => {
    if (!targets) return [];
    if (scopeKind === "machine") return targets.machines;
    if (scopeKind === "cluster") return targets.clusters;
    if (scopeKind === "app") return targets.apps;
    return [];
  }, [targets, scopeKind]);

  const buildPayload = () => {
    const labelMap: Record<string, string> = {};
    for (const [k, v] of labels) {
      if (k.trim() && v.trim()) labelMap[k.trim()] = v.trim();
    }
    return {
      name: name.trim(),
      scope_kind: lockedScope?.kind ?? scopeKind,
      scope_id: lockedScope ? lockedScope.id : scopeKind === "workspace" ? undefined : scopeId || undefined,
      plugin: pluginId,
      mode,
      enabled,
      interval_seconds: Number(intervalSeconds) || 15,
      labels: labelMap,
      form_values: mode === "form" ? cleanFormValues(formValues) : {},
      raw_toml: mode === "raw" ? rawTOML : "",
    };
  };

  const handleSelectPlugin = (next: PluginSchema) => {
    setPluginId(next.id);
    setFormValues(defaultsForPlugin(next));
    setRawTOML(next.sample_toml);
    setValidationMsg(null);
  };

  const handleSwitchMode = async (nextMode: MonitoringConfigMode) => {
    if (nextMode === mode) return;
    if (nextMode === "raw" && mode === "form") {
      try {
        const res = await validateMonitoringConfig(config, ws, buildPayload());
        if (res.valid && res.rendered_toml) {
          setRawTOML(res.rendered_toml);
        } else if (!rawTOML.trim() && activePlugin) {
          setRawTOML(activePlugin.sample_toml);
        }
      } catch {
        if (!rawTOML.trim() && activePlugin) setRawTOML(activePlugin.sample_toml);
      }
    }
    setMode(nextMode);
    setValidationMsg(null);
  };

  const handleUploadFile = (file: File | undefined) => {
    if (!file) return;
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === "string") {
        setRawTOML(reader.result);
        setMode("raw");
        setValidationMsg(null);
      }
    };
    reader.readAsText(file);
  };

  const handleValidate = async () => {
    setValidating(true);
    setValidationMsg(null);
    setFailure(null);
    try {
      const res = await validateMonitoringConfig(config, ws, buildPayload());
      if (res.valid) {
        if (mode === "form" && res.rendered_toml) setRawTOML(res.rendered_toml);
        setValidationMsg({ ok: true, text: t("monitoring.config.validOk") });
      } else {
        setValidationMsg({ ok: false, text: res.error ?? "Invalid configuration" });
      }
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setValidating(false);
    }
  };

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    setSaving(true);
    setFailure(null);
    try {
      const payload = buildPayload();
      const saved = editing
        ? await updateMonitoringConfig(config, ws, editing.id, payload)
        : await createMonitoringConfig(config, ws, payload);
      toast({ message: t("monitoring.configs.saved") });
      onSaved(saved);
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const secondsNum = Number(intervalSeconds);
  const validInterval = Number.isInteger(secondsNum) && secondsNum >= 5 && secondsNum <= 3600;
  const needsTarget = !lockedScope && scopeKind !== "workspace" && !scopeId;
  const canSubmit = !saving && name.trim().length > 0 && validInterval && !needsTarget && Boolean(pluginId);

  if (!open) return null;

  return (
    <Sheet open onOpenChange={(isOpen) => { if (!isOpen && !saving) onClose(); }}>
      <SheetContent className="w-full desk:w-[min(94vw,560px)]" aria-describedby={undefined}>
        <EditorSheetHeader
          parent={lockedScope?.name ?? t("monitoring.title")}
          title={editing ? t("monitoring.configs.edit") : t("monitoring.configs.add")}
        />
        <form className="flex min-h-0 flex-1 flex-col" onSubmit={(e) => void handleSubmit(e)}>
          <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 desk:px-5 desk:py-5">
            {failure ? <ErrorNotice failure={failure} /> : null}

            <FieldGroup className="gap-4">
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-[minmax(0,1fr)_120px]">
                <Field>
                  <FieldLabel htmlFor="mon-cfg-name">
                    {t("monitoring.config.name")}
                    <span className="ml-0.5 text-err">*</span>
                  </FieldLabel>
                  <Input
                    id="mon-cfg-name"
                    value={name}
                    required
                    disabled={saving}
                    placeholder={t("monitoring.config.namePlaceholder")}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
                <Field data-invalid={!validInterval}>
                  <FieldLabel htmlFor="mon-cfg-interval">{t("monitoring.config.interval")}</FieldLabel>
                  <Input
                    id="mon-cfg-interval"
                    type="number"
                    min={5}
                    max={3600}
                    step={1}
                    value={intervalSeconds}
                    disabled={saving}
                    onChange={(e) => setIntervalSeconds(e.target.value)}
                  />
                </Field>
              </div>

              {!lockedScope ? (
                <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Field>
                    <FieldLabel>{t("monitoring.config.scope")}</FieldLabel>
                    <Select
                      value={scopeKind}
                      disabled={saving}
                      onValueChange={(val) => {
                        setScopeKind(val as MonitoringScopeKind);
                        setScopeId("");
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="workspace">{t("monitoring.target.workspace")}</SelectItem>
                          <SelectItem value="machine">{t("monitoring.target.machine")}</SelectItem>
                          <SelectItem value="cluster">{t("monitoring.target.cluster")}</SelectItem>
                          <SelectItem value="app">{t("monitoring.target.app")}</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  {scopeKind !== "workspace" ? (
                    <Field>
                      <FieldLabel>
                        {t("monitoring.config.target")}
                        <span className="ml-0.5 text-err">*</span>
                      </FieldLabel>
                      <Select value={scopeId} disabled={saving} onValueChange={setScopeId}>
                        <SelectTrigger>
                          <SelectValue placeholder={t("monitoring.config.target")} />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {targetChoices.map((opt) => (
                              <SelectItem key={opt.id} value={opt.id}>
                                {opt.name}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </Field>
                  ) : null}
                </div>
              ) : null}

              <Field>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <FieldLabel>{t("monitoring.config.plugin")}</FieldLabel>
                  <div className="flex flex-wrap items-center gap-1">
                    {categories.map((cat) => (
                      <button
                        key={cat}
                        type="button"
                        onClick={() => setCategory(cat)}
                        className={cn(
                          "rounded-pill px-2 py-0.5 text-micro transition-colors duration-150",
                          category === cat
                            ? "bg-primary text-primary-foreground"
                            : "bg-surface-2 text-ink-3 hover:text-ink",
                        )}
                      >
                        {t(`monitoring.config.category.${cat}`)}
                      </button>
                    ))}
                  </div>
                </div>
                <div className="grid max-h-[212px] grid-cols-2 gap-1.5 overflow-y-auto pr-1 sm:grid-cols-3">
                  {visiblePlugins.map((plugin) => {
                    const selected = plugin.id === pluginId;
                    const displayName = plugin.name[locale] ?? plugin.name.en ?? plugin.id;
                    return (
                      <button
                        key={plugin.id}
                        type="button"
                        disabled={saving}
                        onClick={() => handleSelectPlugin(plugin)}
                        className={cn(
                          "flex items-center rounded-lg border px-3 py-2 text-left transition-all duration-150",
                          selected
                            ? "border-brand bg-brand/5 text-ink shadow-xs"
                            : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2",
                        )}
                      >
                        <span className="truncate text-small font-medium">{displayName}</span>
                      </button>
                    );
                  })}
                </div>
              </Field>
            </FieldGroup>

            <div className="flex items-center justify-between gap-2 border-y border-line-soft py-3">
              <Segmented
                size="sm"
                value={mode}
                label={t("monitoring.config.plugin")}
                options={[
                  { value: "form", label: t("monitoring.config.mode.form") },
                  { value: "raw", label: t("monitoring.config.mode.raw") },
                ]}
                onValueChange={(next) => void handleSwitchMode(next as MonitoringConfigMode)}
              />
              {mode === "raw" ? (
                <div className="flex items-center gap-2">
                  <input
                    ref={fileInputRef}
                    type="file"
                    accept=".toml,.conf,.txt"
                    className="hidden"
                    onChange={(e) => {
                      handleUploadFile(e.target.files?.[0]);
                      e.target.value = "";
                    }}
                  />
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    disabled={saving}
                    onClick={() => fileInputRef.current?.click()}
                  >
                    <Upload className="ic" aria-hidden="true" />
                    {t("monitoring.config.uploadToml")}
                  </Button>
                </div>
              ) : null}
            </div>

            {mode === "form" && activePlugin ? (
              <DynamicPluginForm
                schema={activePlugin}
                values={formValues}
                disabled={saving}
                onChange={(next) => {
                  setFormValues(next);
                  setValidationMsg(null);
                }}
              />
            ) : (
              <Textarea
                id="mon-raw-toml"
                aria-label={t("monitoring.config.mode.raw")}
                rows={11}
                value={rawTOML}
                disabled={saving}
                className="font-mono text-small leading-relaxed"
                placeholder={activePlugin?.sample_toml}
                onChange={(e) => {
                  setRawTOML(e.target.value);
                  setValidationMsg(null);
                }}
              />
            )}

            {validationMsg ? (
              <div
                className={cn(
                  "flex items-center gap-2 rounded-lg border px-3 py-2 text-small",
                  validationMsg.ok
                    ? "border-ok-line bg-ok-bg text-ok"
                    : "border-err-line bg-err-bg text-err",
                )}
              >
                {validationMsg.ok ? <CheckCircle2 className="ic" aria-hidden="true" /> : null}
                <span className="truncate">{validationMsg.text}</span>
              </div>
            ) : null}

            <div className="flex flex-col gap-3 border-t border-line-soft pt-4">
              <div className="flex items-center justify-between">
                <span className="text-small font-medium text-ink-2">{t("monitoring.config.labels")}</span>
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  disabled={saving}
                  onClick={() => setLabels((prev) => [...prev, ["", ""]])}
                >
                  <Plus className="ic" aria-hidden="true" />
                  {t("monitoring.config.addLabel")}
                </Button>
              </div>
              {labels.map(([k, v], idx) => (
                <div key={idx} className="flex items-center gap-2">
                  <Input
                    value={k}
                    placeholder={t("monitoring.config.labelKey")}
                    disabled={saving}
                    onChange={(e) =>
                      setLabels((prev) => prev.map((row, i) => (i === idx ? [e.target.value, row[1]] : row)))
                    }
                  />
                  <Input
                    value={v}
                    placeholder={t("monitoring.config.labelValue")}
                    disabled={saving}
                    onChange={(e) =>
                      setLabels((prev) => prev.map((row, i) => (i === idx ? [row[0], e.target.value] : row)))
                    }
                  />
                  <Button
                    type="button"
                    size="icon"
                    variant="ghost"
                    disabled={saving}
                    onClick={() => setLabels((prev) => prev.filter((_, i) => i !== idx))}
                  >
                    <Trash2 className="ic" aria-hidden="true" />
                  </Button>
                </div>
              ))}

              <Field orientation="horizontal" className="pt-1">
                <FieldLabel htmlFor="mon-cfg-enabled">{t("monitoring.config.enabled")}</FieldLabel>
                <Switch id="mon-cfg-enabled" checked={enabled} disabled={saving} onCheckedChange={setEnabled} />
              </Field>
            </div>
          </div>

          <SheetFooter className="flex-row flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={validating || saving || !pluginId}
              onClick={() => void handleValidate()}
            >
              {t("monitoring.config.validate")}
            </Button>
            <div className="flex items-center gap-2">
              <Button type="button" disabled={saving} onClick={onClose}>
                {t("common.cancel")}
              </Button>
              <Button type="submit" variant="primary" disabled={!canSubmit}>
                {saving ? t("common.saving") : t("common.save")}
              </Button>
            </div>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  );
}

function defaultsForPlugin(plugin?: PluginSchema): Record<string, unknown> {
  if (!plugin) return {};
  const values: Record<string, unknown> = {};
  for (const f of plugin.fields) {
    if (f.default !== undefined) values[f.key] = f.default;
  }
  return values;
}

function cleanFormValues(raw: Record<string, unknown>): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(raw)) {
    if (Array.isArray(v)) {
      const cleaned = v.map((item) => String(item).trim()).filter(Boolean);
      if (cleaned.length > 0) out[k] = cleaned;
    } else if (v !== "" && v !== undefined && v !== null) {
      out[k] = v;
    }
  }
  return out;
}
