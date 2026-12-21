import { useEffect, useMemo, useState, type FormEvent } from "react";
import { CheckCircle2, Play, Plus, RotateCcw, Sparkles, Trash2 } from "lucide-react";

import { AlertSheet, RowAction, SCOPE_KINDS, SEVERITIES, SelectField, SwitchField, TextField, getTargetChoices, i18nOptions, toOptions, useAlertSubmit, type AlertTargetOption, type AlertTargetsCatalog } from "@/components/alerting/alertPrimitives";
import { SimpleSelect, useAsyncAction } from "@/components/infra/uiKit";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Textarea } from "@/components/ui/textarea";
import { createAlertRule, previewAlertRule, resetAlertRule, updateAlertRule, type AlertAggregation, type AlertOperator, type AlertQueryMode, type AlertRule, type AlertRulePreset, type AlertRulePreviewResult, type AlertScopeKind, type AlertSeverity, type LabelMatcher } from "@/lib/alerting";
import { cn } from "@/lib/cn";
import type { MetricDescriptor } from "@/lib/monitoring";

export type { AlertTargetOption, AlertTargetsCatalog };

const SCOPE_METRICS: Record<AlertScopeKind, string[]> = {
  machine: ["cpu_usage_active", "cpu_usage_iowait", "mem_used_percent", "disk_used_percent", "system_load_norm_5", "system_load1", "system_load5", "processes_total", "net_bytes_recv", "net_bytes_sent", "ping_average_response_ms", "ping_percent_packet_loss", "net_response_result_code", "redis_used_memory", "postgresql_numbackends", "mysql_global_status_threads_running", "nginx_active"],
  cluster: ["cluster_reachable", "cluster_nodes_not_ready", "cluster_nodes_ready", "cluster_nodes_total", "cluster_cpu_utilization_percent", "cluster_memory_utilization_percent", "cluster_cpu_millicores", "cluster_memory_bytes", "cluster_node_cpu_millicores"],
  environment: ["env_clusters_unhealthy", "env_pod_readiness_percent", "env_cert_min_expiry_days", "env_container_restarts_15m", "env_container_restarts", "env_pods_ready", "env_pods_total"],
  app: ["app_pods_ready", "app_pods_total", "app_container_restarts_15m", "app_container_restarts", "app_cpu_millicores", "app_memory_bytes", "http_response_response_time", "http_response_response_code", "http_response_result_code", "x509_cert_expiry"],
  system: ["podgents_machines_offline", "podgents_runs_error_rate_percent", "podgents_runs_failed_15m", "podgents_builds_failed_15m", "podgents_releases_failed_15m", "podgents_elevations_pending"],
};
const WINDOW_OPTS = toOptions([["60", "1m"], ["180", "3m"], ["300", "5m"], ["900", "15m"], ["1800", "30m"], ["3600", "1h"]]);
const OP_OPTS = toOptions([[">", ">"], [">=", "≥"], ["<", "<"], ["<=", "≤"], ["==", "="], ["!=", "≠"]]);
const EVAL_OPTS = toOptions([["15", "15s"], ["30", "30s"], ["60", "1m"], ["300", "5m"]]);
const FOR_OPTS = toOptions([["60", "1m"], ["120", "2m"], ["180", "3m"], ["300", "5m"], ["600", "10m"], ["900", "15m"]]);
const REPEAT_OPTS = toOptions([["600", "10m"], ["1800", "30m"], ["3600", "1h"], ["14400", "4h"], ["43200", "12h"], ["86400", "24h"]]);
const PRIMARY_LABELS = ["host", "app_name", "cluster_name", "environment_name"];
const num = (v: string, fb = 0) => Number(v) || fb;

function compileVisualToPromQL(metric: string, agg: AlertAggregation, windowSec: number, matchers: LabelMatcher[], op: AlertOperator, threshold: string) {
  const valid = matchers.filter((m) => m.key.trim() !== "");
  const sel = valid.length ? `${metric}{${valid.map((m) => `${m.key.trim()}${m.op}${JSON.stringify(m.value)}`).join(", ")}}` : metric;
  const mins = Math.max(1, Math.round((windowSec || 300) / 60));
  return `${agg === "rate" || agg === "increase" ? `${agg}(${sel}[${mins}m])` : agg !== "last" ? `${agg}_over_time(${sel}[${mins}m])` : sel} ${op} ${threshold}`;
}
const makeDraft = (src?: Partial<AlertRule> | null, locked?: { kind: AlertScopeKind; id?: string }) => {
  const scope_kind: AlertScopeKind = src?.scope_kind ?? locked?.kind ?? "machine";
  return {
    name: src?.name ?? "", description: src?.description ?? "", scope_kind, scope_id: src?.scope_id ?? locked?.id ?? "", preset_id: src?.preset_id ?? "",
    severity: (src?.severity ?? "warning") as AlertSeverity, query_mode: (src?.query_mode ?? "visual") as AlertQueryMode,
    metric_name: src?.metric_name ?? SCOPE_METRICS[scope_kind]?.[0] ?? "cpu_usage_active", aggregation: (src?.aggregation ?? "avg") as AlertAggregation,
    window_seconds: String(src?.window_seconds ?? 300), operator: (src?.operator ?? ">=") as AlertOperator, threshold: String(src?.threshold ?? 85),
    label_matchers: (src?.label_matchers ?? []) as LabelMatcher[], no_data_behavior: (src?.no_data_behavior ?? "ignore") as "ignore" | "alert",
    promql_expr: src?.promql_expr || src?.compiled_promql || "", for_seconds: String(src?.for_seconds ?? 60),
    eval_interval_seconds: String(src?.eval_interval_seconds ?? 30), repeat_interval_seconds: String(src?.repeat_interval_seconds ?? 1800),
    notify_on_resolve: src?.notify_on_resolve ?? true, enabled: src?.enabled ?? true,
  };
};
type RuleDraft = ReturnType<typeof makeDraft>;
const formatSeriesLabel = (s: AlertRulePreviewResult["series"][number]) =>
  `${s.labels.host || s.labels.app_name || s.labels.cluster_name || s.labels.environment_name || (s.target_id ? s.target_id.slice(0, 8) : s.target_kind)}${Object.entries(s.labels).filter(([k]) => !PRIMARY_LABELS.includes(k)).slice(0, 3).map(([k, v]) => ` · ${k}=${v}`).join("")}`;

/** Slide-over editor sheet for creating, previewing, and editing alert rules. */
export function AlertRuleSheet({ open, editing, presets, observedMetrics, targets, lockedScope, onClose, onSaved }: {
  open: boolean; editing?: AlertRule | null; presets: AlertRulePreset[]; observedMetrics: MetricDescriptor[];
  targets: AlertTargetsCatalog; lockedScope?: { kind: AlertScopeKind; id?: string; name?: string }; onClose: () => void; onSaved: (rule: AlertRule) => void;
}) {
  const { t, locale, config, ws, busy: saving, failure: saveFailure, setFailure: setSaveFailure, submit } = useAlertSubmit();
  const { busy: previewing, failure: previewFailure, setFailure: setPreviewFailure, run: runPreviewAsync } = useAsyncAction();
  const [draft, setDraft] = useState<RuleDraft>(() => makeDraft(editing, lockedScope));
  const [preview, setPreview] = useState<AlertRulePreviewResult | null>(null);
  const patch = (next: Partial<RuleDraft>) => setDraft((prev) => ({ ...prev, ...next }));
  const patchMatcher = (idx: number, next: Partial<LabelMatcher>) => patch({ label_matchers: draft.label_matchers.map((r, i) => (i === idx ? { ...r, ...next } : r)) });

  useEffect(() => {
    if (!open) return;
    setSaveFailure(null); setPreviewFailure(null); setPreview(null); setDraft(makeDraft(editing, lockedScope));
  }, [open, editing, lockedScope?.kind, lockedScope?.id, setSaveFailure, setPreviewFailure]);

  const scopePresets = presets.filter((p) => p.scope_kind === draft.scope_kind);
  const metricOptions = useMemo(() => Array.from(new Set([...(SCOPE_METRICS[draft.scope_kind] ?? []), ...observedMetrics.filter((m) => m.target_kind === draft.scope_kind || draft.scope_kind === "machine").map((m) => m.metric_name), ...(draft.metric_name ? [draft.metric_name] : [])])), [draft.scope_kind, observedMetrics, draft.metric_name]);
  const targetOpts = [{ value: "__all__", label: t("alerting.rule.allTargets") }, ...getTargetChoices(draft.scope_kind, targets).map((o) => ({ value: o.id, label: o.name }))];
  const aggOpts = [...(["avg", "max", "min", "sum", "last"] as const).map((v) => ({ value: v, label: t(`monitoring.explorer.agg.${v}`) })), { value: "rate", label: "Rate" }, { value: "increase", label: "Increase" }];
  const forOpts = [{ value: "0", label: t("alerting.dur.instant") }, ...FOR_OPTS];
  const repeatOpts = [{ value: "0", label: t("alerting.dur.once") }, ...REPEAT_OPTS];

  const applyPreset = (p: AlertRulePreset) => {
    setDraft(makeDraft({ ...p, preset_id: p.id, name: p.name[locale] ?? p.name.en ?? p.id, description: p.summary[locale] ?? p.summary.en ?? "", scope_kind: draft.scope_kind, scope_id: draft.scope_id, enabled: draft.enabled, notify_on_resolve: draft.notify_on_resolve, eval_interval_seconds: num(draft.eval_interval_seconds, 30) }));
    setPreview(null);
  };
  const buildPayload = () => ({
    ...draft, name: draft.name.trim(), description: draft.description.trim(), scope_kind: lockedScope?.kind ?? draft.scope_kind,
    scope_id: lockedScope?.id ?? (draft.scope_kind === "system" ? undefined : draft.scope_id && draft.scope_id !== "__all__" ? draft.scope_id : undefined),
    preset_id: draft.preset_id || undefined, metric_name: draft.metric_name.trim(), window_seconds: num(draft.window_seconds, 300),
    label_matchers: draft.label_matchers.filter((m) => m.key.trim() !== ""), threshold: num(draft.threshold),
    promql_expr: draft.query_mode === "promql" ? draft.promql_expr.trim() : "", eval_interval_seconds: num(draft.eval_interval_seconds, 30),
    for_seconds: Math.max(0, num(draft.for_seconds)), repeat_interval_seconds: Math.max(0, num(draft.repeat_interval_seconds)),
  });
  const onDone = (saved: AlertRule) => { onSaved(saved); onClose(); };
  const handlePreview = async () => { if (!previewing && ws) { const res = await runPreviewAsync(() => previewAlertRule(config, ws, buildPayload())); if (res) setPreview(res); } };
  const handleSubmit = (e: FormEvent) => { e.preventDefault(); const p = buildPayload(); void submit((w) => (editing ? updateAlertRule(config, w, editing.id, p) : createAlertRule(config, w, p)), "alerting.rules.saved", onDone); };
  const canSubmit = !saving && draft.name.trim().length > 0 && (draft.query_mode === "visual" ? draft.metric_name.trim().length > 0 : draft.promql_expr.trim().length > 0);
  if (!open) return null;

  return (
    <AlertSheet width="w-full desk:w-[min(94vw,600px)]" parent={lockedScope?.name ?? t("alerting.title")} title={editing ? t("alerting.rules.edit") : t("alerting.rules.add")}
      onClose={() => { if (!saving) onClose(); }} failure={saveFailure ?? previewFailure} onSubmit={handleSubmit}
      footer={<>
        <div>{editing?.is_builtin ? <Button type="button" size="sm" variant="ghost" disabled={saving} onClick={() => void submit((w) => resetAlertRule(config, w, editing.id), "alerting.rules.resetDone", onDone)}><RotateCcw className="ic" aria-hidden="true" />{t("alerting.rules.resetDefault")}</Button> : null}</div>
        <div className="flex items-center gap-2"><Button type="button" disabled={saving} onClick={onClose}>{t("common.cancel")}</Button><Button type="submit" variant="primary" disabled={!canSubmit}>{t(saving ? "common.saving" : "common.save")}</Button></div>
      </>}>
      <FieldGroup className="gap-4">
        {!(lockedScope || editing?.is_builtin) ? (
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <SelectField label={t("alerting.rule.scope")} value={draft.scope_kind} disabled={saving} options={i18nOptions(t, "alerting.scope", SCOPE_KINDS)} onChange={(v) => { const next = v as AlertScopeKind; patch({ scope_kind: next, scope_id: "", metric_name: SCOPE_METRICS[next]?.[0] ?? "" }); setPreview(null); }} />
            {draft.scope_kind !== "system" ? <SelectField label={t("alerting.rule.target")} value={draft.scope_id || "__all__"} disabled={saving} options={targetOpts} onChange={(v) => patch({ scope_id: v === "__all__" ? "" : v })} /> : null}
          </div>
        ) : null}
        {!editing && scopePresets.length > 0 ? (
          <Field>
            <FieldLabel className="flex items-center gap-1.5"><Sparkles className="size-3.5 text-brand" aria-hidden="true" />{t("alerting.rule.presets")}</FieldLabel>
            <div className="grid max-h-[156px] grid-cols-2 gap-1.5 overflow-y-auto pr-0.5 sm:grid-cols-3">
              {scopePresets.map((p) => (
                <button key={p.id} type="button" onClick={() => applyPreset(p)} className={cn("flex items-center justify-between gap-1.5 rounded-lg border px-2.5 py-2 text-left transition-all duration-150", draft.preset_id === p.id ? "border-brand bg-brand/5 text-ink" : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2")}>
                  <span className="truncate text-tiny font-medium">{p.name[locale] ?? p.name.en}</span>
                  <span className={cn("size-1.5 flex-none rounded-full", p.severity === "critical" ? "bg-err" : p.severity === "warning" ? "bg-amber" : "bg-sky")} />
                </button>
              ))}
            </div>
          </Field>
        ) : null}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_140px]">
          <TextField id="alert-rule-name" label={<>{t("alerting.rule.name")}<span className="ml-0.5 text-err">*</span></>} value={draft.name} required disabled={saving} placeholder={t("alerting.rule.namePlaceholder")} onChange={(name) => patch({ name })} />
          <SelectField label={t("alerting.rule.severity")} value={draft.severity} disabled={saving} options={i18nOptions(t, "alerting.severity", SEVERITIES)} onChange={(v) => patch({ severity: v as AlertSeverity })} />
        </div>
      </FieldGroup>

      <div className="flex items-center justify-between gap-2 border-y border-line-soft py-3">
        <Segmented size="sm" value={draft.query_mode} label={t("alerting.rule.queryMode")} options={[{ value: "visual", label: t("alerting.rule.mode.visual") }, { value: "promql", label: "PromQL" }]}
          onValueChange={(next) => { const m = next as AlertQueryMode; patch({ query_mode: m, promql_expr: m === "promql" && !draft.promql_expr.trim() && draft.metric_name.trim() ? compileVisualToPromQL(draft.metric_name.trim(), draft.aggregation, num(draft.window_seconds, 300), draft.label_matchers, draft.operator, draft.threshold) : draft.promql_expr }); setPreview(null); }} />
        <Button type="button" size="sm" variant="ghost" disabled={previewing || saving} onClick={() => void handlePreview()}><Play className="ic" aria-hidden="true" />{t(previewing ? "alerting.rule.testing" : "alerting.rule.test")}</Button>
      </div>

      {draft.query_mode === "visual" ? (
        <FieldGroup className="gap-4">
          <TextField id="alert-metric" list="alert-metric-suggestions" label={t("alerting.rule.metric")} value={draft.metric_name} disabled={saving} className="font-mono text-small" onChange={(metric_name) => { patch({ metric_name }); setPreview(null); }} />
          <datalist id="alert-metric-suggestions">{metricOptions.map((m) => <option key={m} value={m} />)}</datalist>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            {([["aggregation", "aggregation", aggOpts], ["window", "window_seconds", WINDOW_OPTS], ["operator", "operator", OP_OPTS]] as const).map(([key, field, opts]) => (
              <SelectField key={field} label={t(`alerting.rule.${key}`)} value={draft[field]} disabled={saving} options={opts} onChange={(v) => patch({ [field]: v } as Partial<RuleDraft>)} />
            ))}
            <TextField id="alert-threshold" type="number" step="any" label={t("alerting.rule.threshold")} value={draft.threshold} disabled={saving} className="font-mono" onChange={(threshold) => patch({ threshold })} />
          </div>
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between">
              <span className="text-small font-medium text-ink-2">{t("alerting.rule.matchers")}</span>
              <Button type="button" size="sm" variant="ghost" disabled={saving} onClick={() => patch({ label_matchers: [...draft.label_matchers, { key: "", op: "=", value: "" }] })}><Plus className="ic" aria-hidden="true" />{t("alerting.rule.addMatcher")}</Button>
            </div>
            {draft.label_matchers.map((m, idx) => (
              <div key={idx} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 rounded-lg border border-line-soft bg-surface-2/50 p-2 sm:grid-cols-[minmax(0,1fr)_76px_minmax(0,1fr)_32px] sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0">
                <Input value={m.key} placeholder={t("monitoring.config.labelKey")} className="font-mono text-small" onChange={(e) => patchMatcher(idx, { key: e.target.value })} />
                <SimpleSelect value={m.op} options={["=", "!=", "=~", "!~"]} className="w-[76px] font-mono text-small sm:w-full" onValueChange={(v) => patchMatcher(idx, { op: v as LabelMatcher["op"] })} />
                <Input value={m.value} placeholder={t("monitoring.config.labelValue")} className="font-mono text-small" onChange={(e) => patchMatcher(idx, { value: e.target.value })} />
                <RowAction icon={Trash2} label={t("common.delete")} className="justify-self-end" onClick={() => patch({ label_matchers: draft.label_matchers.filter((_, i) => i !== idx) })} />
              </div>
            ))}
          </div>
        </FieldGroup>
      ) : <Field><FieldLabel htmlFor="alert-promql">PromQL</FieldLabel><Textarea id="alert-promql" rows={4} value={draft.promql_expr} disabled={saving} className="font-mono text-small leading-relaxed" placeholder="avg_over_time(cpu_usage_active[5m]) >= 90" onChange={(e) => { patch({ promql_expr: e.target.value }); setPreview(null); }} /></Field>}

      {preview ? (
        <div className={cn("flex flex-col gap-2 rounded-lg border px-3.5 py-2.5 text-small", preview.valid ? "border-line bg-surface-2/70 text-ink" : "border-err-line bg-err-bg text-err")}>
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">{preview.valid ? <CheckCircle2 className="size-4 flex-none text-ok" aria-hidden="true" /> : null}<span className="truncate font-mono text-tiny">{preview.compiled_promql || preview.error}</span></div>
            {preview.valid ? <div className="flex flex-none items-center gap-1.5"><Tag className="font-mono">{preview.series_count}</Tag><Pill tone={preview.firing_count > 0 ? "err" : "ok"} size="sm">{preview.firing_count > 0 ? `${preview.firing_count} ${t("alerting.state.firing")}` : "OK"}</Pill></div> : null}
          </div>
          {preview.valid && preview.series.length > 0 ? <div className="flex max-h-[120px] flex-col gap-1 overflow-y-auto pt-1">{preview.series.slice(0, 6).map((s, idx) => <div key={idx} className="flex items-center justify-between gap-2 text-tiny"><span className="truncate font-mono text-ink-2">{formatSeriesLabel(s)}</span><span className={cn("font-mono font-medium", s.firing ? "text-err" : "text-ink")}>{s.value}</span></div>)}</div> : null}
        </div>
      ) : null}

      <div className="grid grid-cols-1 gap-3 border-t border-line-soft pt-4 sm:grid-cols-3">
        {([["forDuration", "for_seconds", forOpts], ["evalInterval", "eval_interval_seconds", EVAL_OPTS], ["repeatInterval", "repeat_interval_seconds", repeatOpts]] as const).map(([key, field, opts]) => (
          <SelectField key={field} label={t(`alerting.rule.${key}`)} value={draft[field]} disabled={saving} options={opts} onChange={(v) => patch({ [field]: v })} />
        ))}
      </div>
      <FieldGroup className="gap-3">
        <TextField id="alert-rule-desc" label={t("alerting.rule.summary")} value={draft.description} disabled={saving} placeholder={t("alerting.rule.summaryPlaceholder")} onChange={(description) => patch({ description })} />
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <SwitchField id="alert-rule-nodata" label={t("alerting.rule.noDataAlert")} checked={draft.no_data_behavior === "alert"} disabled={saving} onChange={(v) => patch({ no_data_behavior: v ? "alert" : "ignore" })} />
          <SwitchField id="alert-rule-resolve-notify" label={t("alerting.rule.notifyResolve")} checked={draft.notify_on_resolve} disabled={saving} onChange={(notify_on_resolve) => patch({ notify_on_resolve })} />
        </div>
        <SwitchField id="alert-rule-enabled" label={t("alerting.rule.enabled")} checked={draft.enabled} disabled={saving} onChange={(enabled) => patch({ enabled })} />
      </FieldGroup>
    </AlertSheet>
  );
}
