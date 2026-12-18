import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { CheckCircle2, Plus, Upload } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { DynamicPluginForm, KeyValueRows } from "@/components/monitoring/DynamicPluginForm";
import { i18nOptions, MonitoringSheetShell, PillButtons, SelectField, type TargetOption } from "@/components/monitoring/monitoringShared";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createMonitoringConfig, updateMonitoringConfig, validateMonitoringConfig,
  type MonitoringConfig, type MonitoringConfigMode, type MonitoringScopeKind, type PluginSchema,
} from "@/lib/monitoring";
import { useSession } from "@/lib/session";

export type MonitoringTargetOption = TargetOption;
const SCOPE_KINDS: readonly MonitoringScopeKind[] = ["workspace", "machine", "cluster", "app"];
const MODE_KEYS: readonly MonitoringConfigMode[] = ["form", "raw"];

interface ConfigDraft {
  name: string; scopeKind: MonitoringScopeKind; scopeId: string; pluginId: string; mode: MonitoringConfigMode;
  enabled: boolean; intervalSeconds: string; formValues: Record<string, unknown>; rawTOML: string; labels: [string, string][];
}

const defaultsFor = (p?: PluginSchema) => Object.fromEntries((p?.fields ?? []).filter((f) => f.default !== undefined).map((f) => [f.key, f.default]));
const cleanValues = (raw: Record<string, unknown>) =>
  Object.fromEntries(Object.entries(raw).flatMap(([k, v]) => {
    if (Array.isArray(v)) { const list = v.map((i) => String(i).trim()).filter(Boolean); return list.length ? [[k, list]] : []; }
    return v !== "" && v != null ? [[k, v]] : [];
  }));

const initDraft = (editing: MonitoringConfig | null | undefined, locked: { kind: MonitoringScopeKind; id?: string } | undefined, first?: PluginSchema): ConfigDraft =>
  editing ? {
    name: editing.name, scopeKind: locked?.kind ?? editing.scope_kind, scopeId: locked?.id ?? editing.scope_id ?? "", pluginId: editing.plugin,
    mode: editing.mode, enabled: editing.enabled, intervalSeconds: String(editing.interval_seconds), formValues: editing.form_values ?? {}, rawTOML: editing.raw_toml ?? "", labels: Object.entries(editing.labels ?? {}),
  } : {
    name: "", scopeKind: locked?.kind ?? "workspace", scopeId: locked?.id ?? "", pluginId: first?.id ?? "prometheus",
    mode: "form", enabled: true, intervalSeconds: "15", formValues: defaultsFor(first), rawTOML: first?.sample_toml ?? "", labels: [],
  };

export function MonitoringConfigSheet({ open, plugins, editing, lockedScope, targets, onClose, onSaved }: {
  open: boolean; plugins: PluginSchema[]; editing?: MonitoringConfig | null;
  lockedScope?: { kind: MonitoringScopeKind; id?: string; name?: string };
  targets?: { machines: MonitoringTargetOption[]; clusters: MonitoringTargetOption[]; apps: MonitoringTargetOption[] };
  onClose: () => void; onSaved: (saved: MonitoringConfig) => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const fileRef = useRef<HTMLInputElement | null>(null);

  const allowedPlugins = useMemo(() => { const f = lockedScope ? plugins.filter((p) => p.scopes.includes(lockedScope.kind)) : plugins; return f.length ? f : plugins; }, [plugins, lockedScope]);
  const [category, setCategory] = useState("all");
  const [draft, setDraft] = useState<ConfigDraft>(() => initDraft(editing, lockedScope, allowedPlugins[0]));
  const [ui, setUi] = useState({ saving: false, validating: false, msg: null as { ok: boolean; text: string } | null, failure: null as ApiFailure | null });
  const patch = (next: Partial<ConfigDraft>, clearMsg = false) => { setDraft((p) => ({ ...p, ...next })); if (clearMsg) setUi((s) => ({ ...s, msg: null })); };

  useEffect(() => {
    if (!open) return;
    setUi({ saving: false, validating: false, msg: null, failure: null });
    setDraft(initDraft(editing, lockedScope, allowedPlugins[0]));
  }, [open, editing, lockedScope?.kind, lockedScope?.id, allowedPlugins]);

  const activePlugin = useMemo(() => allowedPlugins.find((p) => p.id === draft.pluginId) ?? allowedPlugins[0], [allowedPlugins, draft.pluginId]);
  const visiblePlugins = useMemo(() => (category === "all" ? allowedPlugins.filter((p) => !p.default_enabled || p.id === draft.pluginId) : allowedPlugins.filter((p) => p.category === category)), [allowedPlugins, category, draft.pluginId]);
  const categories = useMemo(() => ["all", ...Array.from(new Set(allowedPlugins.map((p) => p.category)))], [allowedPlugins]);
  const targetChoices = !targets || draft.scopeKind === "workspace" ? [] : targets[draft.scopeKind === "machine" ? "machines" : draft.scopeKind === "cluster" ? "clusters" : "apps"];

  const buildPayload = () => ({
    name: draft.name.trim(), scope_kind: lockedScope?.kind ?? draft.scopeKind,
    scope_id: lockedScope ? lockedScope.id : draft.scopeKind === "workspace" ? undefined : draft.scopeId || undefined,
    plugin: draft.pluginId, mode: draft.mode, enabled: draft.enabled, interval_seconds: Number(draft.intervalSeconds) || 15,
    labels: Object.fromEntries(draft.labels.filter(([k, v]) => k.trim() && v.trim()).map(([k, v]) => [k.trim(), v.trim()])),
    form_values: draft.mode === "form" ? cleanValues(draft.formValues) : {}, raw_toml: draft.mode === "raw" ? draft.rawTOML : "",
  });

  const handleSwitchMode = async (mode: MonitoringConfigMode) => {
    if (mode === draft.mode) return;
    let rawTOML = draft.rawTOML;
    if (mode === "raw" && draft.mode === "form") {
      try { const res = await validateMonitoringConfig(config, ws, buildPayload()); rawTOML = res.valid && res.rendered_toml ? res.rendered_toml : (rawTOML.trim() || activePlugin?.sample_toml || ""); }
      catch { if (!rawTOML.trim() && activePlugin) rawTOML = activePlugin.sample_toml; }
    }
    patch({ mode, rawTOML }, true);
  };

  const handleValidate = async () => {
    setUi((s) => ({ ...s, validating: true, msg: null, failure: null }));
    try {
      const res = await validateMonitoringConfig(config, ws, buildPayload());
      if (res.valid && draft.mode === "form" && res.rendered_toml) patch({ rawTOML: res.rendered_toml });
      setUi((s) => ({ ...s, validating: false, msg: res.valid ? { ok: true, text: t("monitoring.config.validOk") } : { ok: false, text: res.error ?? "Invalid configuration" } }));
    } catch (err) { setUi((s) => ({ ...s, validating: false, failure: err instanceof ApiFailure ? err : s.failure })); }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (ui.saving) return;
    setUi((s) => ({ ...s, saving: true, failure: null }));
    try {
      const p = buildPayload();
      const saved = editing ? await updateMonitoringConfig(config, ws, editing.id, p) : await createMonitoringConfig(config, ws, p);
      toast({ message: t("monitoring.configs.saved") });
      onSaved(saved); onClose();
    } catch (err) { setUi((s) => ({ ...s, failure: err instanceof ApiFailure ? err : s.failure })); }
    finally { setUi((s) => ({ ...s, saving: false })); }
  };

  const secs = Number(draft.intervalSeconds);
  const validInterval = Number.isInteger(secs) && secs >= 5 && secs <= 3600;
  const canSubmit = !ui.saving && draft.name.trim().length > 0 && validInterval && (Boolean(lockedScope) || draft.scopeKind === "workspace" || Boolean(draft.scopeId)) && Boolean(draft.pluginId);
  if (!open) return null;

  return (
    <MonitoringSheetShell
      open parent={lockedScope?.name ?? t("monitoring.title")} title={t(editing ? "monitoring.configs.edit" : "monitoring.configs.add")}
      bodyClassName="gap-5 desk:py-5" footerClassName="justify-between" onClose={() => { if (!ui.saving) onClose(); }} onSubmit={(e) => void handleSubmit(e)}
      footer={<><Button type="button" size="sm" variant="ghost" disabled={ui.validating || ui.saving || !draft.pluginId} onClick={() => void handleValidate()}>{t("monitoring.config.validate")}</Button><div className="flex items-center gap-2"><Button type="button" disabled={ui.saving} onClick={onClose}>{t("common.cancel")}</Button><Button type="submit" variant="primary" disabled={!canSubmit}>{t(ui.saving ? "common.saving" : "common.save")}</Button></div></>}
    >
      {ui.failure ? <ErrorNotice failure={ui.failure} /> : null}
      <FieldGroup className="gap-4">
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-[minmax(0,1fr)_120px]">
          <Field><FieldLabel htmlFor="mon-cfg-name">{t("monitoring.config.name")}<span className="ml-0.5 text-err">*</span></FieldLabel><Input id="mon-cfg-name" value={draft.name} required disabled={ui.saving} placeholder={t("monitoring.config.namePlaceholder")} onChange={(e) => patch({ name: e.target.value })} /></Field>
          <Field data-invalid={!validInterval}><FieldLabel htmlFor="mon-cfg-interval">{t("monitoring.config.interval")}</FieldLabel><Input id="mon-cfg-interval" type="number" min={5} max={3600} step={1} value={draft.intervalSeconds} disabled={ui.saving} onChange={(e) => patch({ intervalSeconds: e.target.value })} /></Field>
        </div>
        {!lockedScope ? (
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <SelectField label={t("monitoring.config.scope")} value={draft.scopeKind} disabled={ui.saving} options={i18nOptions(t, "monitoring.target", SCOPE_KINDS)} onValueChange={(v) => patch({ scopeKind: v as MonitoringScopeKind, scopeId: "" })} />
            {draft.scopeKind !== "workspace" ? <SelectField label={t("monitoring.config.target")} required value={draft.scopeId} disabled={ui.saving} placeholder={t("monitoring.config.target")} options={targetChoices.map((o) => ({ value: o.id, label: o.name }))} onValueChange={(scopeId) => patch({ scopeId })} /> : null}
          </div>
        ) : null}
        <Field>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <FieldLabel>{t("monitoring.config.plugin")}</FieldLabel>
            <PillButtons items={categories} value={category} onChange={setCategory} itemClass="rounded-pill px-2 py-0.5 text-micro transition-colors duration-150" activeClass="bg-primary text-primary-foreground" idleClass="bg-surface-2 text-ink-3 hover:text-ink" getLabel={(c) => t(`monitoring.config.category.${c}`)} />
          </div>
          <div className="grid max-h-[212px] grid-cols-2 gap-1.5 overflow-y-auto pr-1 sm:grid-cols-3">
            {visiblePlugins.map((p) => (
              <button key={p.id} type="button" disabled={ui.saving} onClick={() => patch({ pluginId: p.id, formValues: defaultsFor(p), rawTOML: p.sample_toml }, true)} className={cn("flex items-center rounded-lg border px-3 py-2 text-left transition-all duration-150", p.id === draft.pluginId ? "border-brand bg-brand/5 text-ink shadow-xs" : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2")}>
                <span className="truncate text-small font-medium">{p.name[locale] ?? p.name.en ?? p.id}</span>
              </button>
            ))}
          </div>
        </Field>
      </FieldGroup>

      <div className="flex items-center justify-between gap-2 border-y border-line-soft py-3">
        <Segmented size="sm" value={draft.mode} label={t("monitoring.config.plugin")} options={i18nOptions(t, "monitoring.config.mode", MODE_KEYS)} onValueChange={(next) => void handleSwitchMode(next as MonitoringConfigMode)} />
        {draft.mode === "raw" ? (
          <div className="flex items-center gap-2">
            <input ref={fileRef} type="file" accept=".toml,.conf,.txt" className="hidden" onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ""; if (!f) return; const r = new FileReader(); r.onload = () => { if (typeof r.result === "string") patch({ rawTOML: r.result, mode: "raw" }, true); }; r.readAsText(f); }} />
            <Button type="button" size="sm" variant="ghost" disabled={ui.saving} onClick={() => fileRef.current?.click()}><Upload className="ic" aria-hidden="true" />{t("monitoring.config.uploadToml")}</Button>
          </div>
        ) : null}
      </div>

      {draft.mode === "form" && activePlugin
        ? <DynamicPluginForm schema={activePlugin} values={draft.formValues} disabled={ui.saving} onChange={(formValues) => patch({ formValues }, true)} />
        : <Textarea id="mon-raw-toml" aria-label={t("monitoring.config.mode.raw")} rows={11} value={draft.rawTOML} disabled={ui.saving} className="font-mono text-small leading-relaxed" placeholder={activePlugin?.sample_toml} onChange={(e) => patch({ rawTOML: e.target.value }, true)} />}

      {ui.msg ? <div className={cn("flex items-center gap-2 rounded-lg border px-3 py-2 text-small", ui.msg.ok ? "border-ok-line bg-ok-bg text-ok" : "border-err-line bg-err-bg text-err")}>{ui.msg.ok ? <CheckCircle2 className="ic" aria-hidden="true" /> : null}<span className="truncate">{ui.msg.text}</span></div> : null}

      <div className="flex flex-col gap-3 border-t border-line-soft pt-4">
        <div className="flex items-center justify-between"><span className="text-small font-medium text-ink-2">{t("monitoring.config.labels")}</span><Button type="button" size="sm" variant="ghost" disabled={ui.saving} onClick={() => patch({ labels: [...draft.labels, ["", ""]] })}><Plus className="ic" aria-hidden="true" />{t("monitoring.config.addLabel")}</Button></div>
        <KeyValueRows rows={draft.labels} disabled={ui.saving} onChange={(labels) => patch({ labels })} />
        <Field orientation="horizontal" className="pt-1"><FieldLabel htmlFor="mon-cfg-enabled">{t("monitoring.config.enabled")}</FieldLabel><Switch id="mon-cfg-enabled" checked={draft.enabled} disabled={ui.saving} onCheckedChange={(enabled) => patch({ enabled })} /></Field>
      </div>
    </MonitoringSheetShell>
  );
}
