import { useEffect, useMemo, useState, type FormEvent } from "react";
import { CheckCircle2, Play, Plus, RotateCcw, Sparkles, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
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
import {
  createAlertRule,
  previewAlertRule,
  resetAlertRule,
  updateAlertRule,
  type AlertAggregation,
  type AlertOperator,
  type AlertQueryMode,
  type AlertRule,
  type AlertRulePreset,
  type AlertRulePreviewResult,
  type AlertScopeKind,
  type AlertSeverity,
  type LabelMatcher,
} from "@/lib/alerting";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { MetricDescriptor } from "@/lib/monitoring";
import { useSession } from "@/lib/session";

export interface AlertTargetOption {
  id: string;
  name: string;
}

export interface AlertTargetsCatalog {
  machines: AlertTargetOption[];
  clusters: AlertTargetOption[];
  environments: AlertTargetOption[];
  apps: AlertTargetOption[];
}

const SCOPE_METRICS: Record<AlertScopeKind, string[]> = {
  machine: [
    "cpu_usage_active",
    "cpu_usage_iowait",
    "mem_used_percent",
    "disk_used_percent",
    "system_load_norm_5",
    "system_load1",
    "system_load5",
    "processes_total",
    "net_bytes_recv",
    "net_bytes_sent",
    "ping_average_response_ms",
    "ping_percent_packet_loss",
    "net_response_result_code",
    "redis_used_memory",
    "postgresql_numbackends",
    "mysql_global_status_threads_running",
    "nginx_active",
  ],
  cluster: [
    "cluster_reachable",
    "cluster_nodes_not_ready",
    "cluster_nodes_ready",
    "cluster_nodes_total",
    "cluster_cpu_utilization_percent",
    "cluster_memory_utilization_percent",
    "cluster_cpu_millicores",
    "cluster_memory_bytes",
    "cluster_node_cpu_millicores",
  ],
  environment: [
    "env_clusters_unhealthy",
    "env_pod_readiness_percent",
    "env_cert_min_expiry_days",
    "env_container_restarts_15m",
    "env_container_restarts",
    "env_pods_ready",
    "env_pods_total",
  ],
  app: [
    "app_pods_ready",
    "app_pods_total",
    "app_container_restarts_15m",
    "app_container_restarts",
    "app_cpu_millicores",
    "app_memory_bytes",
    "http_response_response_time",
    "http_response_response_code",
    "http_response_result_code",
    "x509_cert_expiry",
  ],
  system: [
    "podgents_machines_offline",
    "podgents_runs_error_rate_percent",
    "podgents_runs_failed_15m",
    "podgents_builds_failed_15m",
    "podgents_releases_failed_15m",
    "podgents_elevations_pending",
  ],
};

function compileVisualToPromQL(
  metricName: string,
  aggregation: AlertAggregation,
  windowSeconds: number,
  matchers: LabelMatcher[],
  operator: AlertOperator,
  threshold: string,
): string {
  const validMatchers = matchers.filter((m) => m.key.trim() !== "");
  const selector =
    validMatchers.length > 0
      ? `${metricName}{${validMatchers.map((m) => `${m.key.trim()}${m.op}${JSON.stringify(m.value)}`).join(", ")}}`
      : metricName;
  const mins = Math.max(1, Math.round((windowSeconds || 300) / 60));
  let lhs = selector;
  if (aggregation === "rate" || aggregation === "increase") {
    lhs = `${aggregation}(${selector}[${mins}m])`;
  } else if (aggregation !== "last") {
    lhs = `${aggregation}_over_time(${selector}[${mins}m])`;
  }
  return `${lhs} ${operator} ${threshold}`;
}

export function AlertRuleSheet({
  open,
  editing,
  presets,
  observedMetrics,
  targets,
  lockedScope,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing?: AlertRule | null;
  presets: AlertRulePreset[];
  observedMetrics: MetricDescriptor[];
  targets: AlertTargetsCatalog;
  lockedScope?: { kind: AlertScopeKind; id?: string; name?: string };
  onClose: () => void;
  onSaved: (rule: AlertRule) => void;
}) {
  const { t, locale } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [scopeKind, setScopeKind] = useState<AlertScopeKind>(lockedScope?.kind ?? "machine");
  const [scopeId, setScopeId] = useState(lockedScope?.id ?? "");
  const [presetId, setPresetId] = useState("");
  const [severity, setSeverity] = useState<AlertSeverity>("warning");
  const [queryMode, setQueryMode] = useState<AlertQueryMode>("visual");
  const [metricName, setMetricName] = useState("cpu_usage_active");
  const [aggregation, setAggregation] = useState<AlertAggregation>("avg");
  const [windowSeconds, setWindowSeconds] = useState("300");
  const [operator, setOperator] = useState<AlertOperator>(">=");
  const [threshold, setThreshold] = useState("85");
  const [matchers, setMatchers] = useState<LabelMatcher[]>([]);
  const [noDataBehavior, setNoDataBehavior] = useState<"ignore" | "alert">("ignore");
  const [promqlExpr, setPromqlExpr] = useState("");
  const [forSeconds, setForSeconds] = useState("60");
  const [evalInterval, setEvalInterval] = useState("30");
  const [repeatInterval, setRepeatInterval] = useState("1800");
  const [notifyOnResolve, setNotifyOnResolve] = useState(true);
  const [enabled, setEnabled] = useState(true);

  const [saving, setSaving] = useState(false);
  const [previewing, setPreviewing] = useState(false);
  const [preview, setPreview] = useState<AlertRulePreviewResult | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    setPreview(null);
    if (editing) {
      setName(editing.name);
      setDescription(editing.description);
      setScopeKind(editing.scope_kind);
      setScopeId(editing.scope_id ?? "");
      setPresetId(editing.preset_id ?? "");
      setSeverity(editing.severity);
      setQueryMode(editing.query_mode);
      setMetricName(editing.metric_name);
      setAggregation(editing.aggregation);
      setWindowSeconds(String(editing.window_seconds));
      setOperator(editing.operator);
      setThreshold(String(editing.threshold));
      setMatchers(editing.label_matchers ?? []);
      setNoDataBehavior(editing.no_data_behavior ?? "ignore");
      setPromqlExpr(editing.promql_expr || editing.compiled_promql);
      setForSeconds(String(editing.for_seconds));
      setEvalInterval(String(editing.eval_interval_seconds));
      setRepeatInterval(String(editing.repeat_interval_seconds));
      setNotifyOnResolve(editing.notify_on_resolve);
      setEnabled(editing.enabled);
    } else {
      const sk = lockedScope?.kind ?? "machine";
      setName("");
      setDescription("");
      setScopeKind(sk);
      setScopeId(lockedScope?.id ?? "");
      setPresetId("");
      setSeverity("warning");
      setQueryMode("visual");
      setMetricName(SCOPE_METRICS[sk]?.[0] ?? "cpu_usage_active");
      setAggregation("avg");
      setWindowSeconds("300");
      setOperator(">=");
      setThreshold("85");
      setMatchers([]);
      setNoDataBehavior("ignore");
      setPromqlExpr("");
      setForSeconds("60");
      setEvalInterval("30");
      setRepeatInterval("1800");
      setNotifyOnResolve(true);
      setEnabled(true);
    }
  }, [open, editing, lockedScope?.kind, lockedScope?.id]);

  const scopePresets = useMemo(
    () => presets.filter((p) => p.scope_kind === scopeKind),
    [presets, scopeKind],
  );

  const metricOptions = useMemo(() => {
    const set = new Set<string>(SCOPE_METRICS[scopeKind] ?? []);
    for (const m of observedMetrics) {
      if (m.target_kind === scopeKind || scopeKind === "machine") {
        set.add(m.metric_name);
      }
    }
    if (metricName) set.add(metricName);
    return Array.from(set);
  }, [scopeKind, observedMetrics, metricName]);

  const targetChoices = useMemo(() => {
    if (scopeKind === "machine") return targets.machines;
    if (scopeKind === "cluster") return targets.clusters;
    if (scopeKind === "environment") return targets.environments;
    if (scopeKind === "app") return targets.apps;
    return [];
  }, [scopeKind, targets]);

  const applyPreset = (preset: AlertRulePreset) => {
    setPresetId(preset.id);
    setName(preset.name[locale] ?? preset.name.en ?? preset.id);
    setDescription(preset.summary[locale] ?? preset.summary.en ?? "");
    setSeverity(preset.severity);
    setQueryMode(preset.query_mode);
    setMetricName(preset.metric_name);
    setAggregation(preset.aggregation);
    setWindowSeconds(String(preset.window_seconds));
    setOperator(preset.operator);
    setThreshold(String(preset.threshold));
    setMatchers(preset.label_matchers ?? []);
    setNoDataBehavior(preset.no_data_behavior ?? "ignore");
    setForSeconds(String(preset.for_seconds));
    setRepeatInterval(String(preset.repeat_interval_seconds ?? 1800));
    setPromqlExpr(preset.promql_expr ?? "");
    setPreview(null);
  };

  const buildPayload = () => ({
    name: name.trim(),
    description: description.trim(),
    scope_kind: lockedScope?.kind ?? scopeKind,
    scope_id:
      lockedScope?.id ??
      (scopeKind === "system" ? undefined : scopeId && scopeId !== "__all__" ? scopeId : undefined),
    preset_id: presetId || undefined,
    enabled,
    severity,
    query_mode: queryMode,
    metric_name: metricName.trim(),
    aggregation,
    window_seconds: Number(windowSeconds) || 300,
    label_matchers: matchers.filter((m) => m.key.trim() !== ""),
    operator,
    threshold: Number(threshold) || 0,
    no_data_behavior: noDataBehavior,
    promql_expr: queryMode === "promql" ? promqlExpr.trim() : "",
    eval_interval_seconds: Number(evalInterval) || 30,
    for_seconds: Math.max(0, Number(forSeconds) || 0),
    repeat_interval_seconds: Math.max(0, Number(repeatInterval) || 0),
    notify_on_resolve: notifyOnResolve,
  });

  const handlePreview = async () => {
    if (previewing || !ws) return;
    setPreviewing(true);
    setFailure(null);
    try {
      const res = await previewAlertRule(config, ws, buildPayload());
      setPreview(res);
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setPreviewing(false);
    }
  };

  const handleResetBuiltin = async () => {
    if (!editing || !editing.is_builtin || saving || !ws) return;
    setSaving(true);
    setFailure(null);
    try {
      const restored = await resetAlertRule(config, ws, editing.id);
      toast({ message: t("alerting.rules.resetDone") });
      onSaved(restored);
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (saving || !ws) return;
    setSaving(true);
    setFailure(null);
    try {
      const payload = buildPayload();
      const saved = editing
        ? await updateAlertRule(config, ws, editing.id, payload)
        : await createAlertRule(config, ws, payload);
      toast({ message: t("alerting.rules.saved") });
      onSaved(saved);
      onClose();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setSaving(false);
    }
  };

  const canSubmit =
    !saving &&
    name.trim().length > 0 &&
    (queryMode === "visual" ? metricName.trim().length > 0 : promqlExpr.trim().length > 0);
  const scopeLocked = Boolean(lockedScope || editing?.is_builtin);

  if (!open) return null;

  return (
    <Sheet open onOpenChange={(isOpen) => { if (!isOpen && !saving) onClose(); }}>
      <SheetContent className="w-full desk:w-[min(94vw,600px)]" aria-describedby={undefined}>
        <EditorSheetHeader
          parent={lockedScope?.name ?? t("alerting.title")}
          title={editing ? t("alerting.rules.edit") : t("alerting.rules.add")}
        />
        <form className="flex min-h-0 flex-1 flex-col" onSubmit={(e) => void handleSubmit(e)}>
          <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 desk:px-5 desk:py-5">
            {failure ? <ErrorNotice failure={failure} /> : null}

            {/* Scope & Target */}
            <FieldGroup className="gap-4">
              {!scopeLocked ? (
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel>{t("alerting.rule.scope")}</FieldLabel>
                    <Select
                      value={scopeKind}
                      disabled={saving}
                      onValueChange={(v) => {
                        const next = v as AlertScopeKind;
                        setScopeKind(next);
                        setScopeId("");
                        setMetricName(SCOPE_METRICS[next]?.[0] ?? "");
                        setPreview(null);
                      }}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="machine">{t("alerting.scope.machine")}</SelectItem>
                          <SelectItem value="cluster">{t("alerting.scope.cluster")}</SelectItem>
                          <SelectItem value="environment">{t("alerting.scope.environment")}</SelectItem>
                          <SelectItem value="app">{t("alerting.scope.app")}</SelectItem>
                          <SelectItem value="system">{t("alerting.scope.system")}</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  {scopeKind !== "system" ? (
                    <Field>
                      <FieldLabel>{t("alerting.rule.target")}</FieldLabel>
                      <Select
                        value={scopeId || "__all__"}
                        disabled={saving}
                        onValueChange={(v) => setScopeId(v === "__all__" ? "" : v)}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem value="__all__">{t("alerting.rule.allTargets")}</SelectItem>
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

              {/* Preset Picker (for new custom rules) */}
              {!editing && scopePresets.length > 0 ? (
                <Field>
                  <FieldLabel className="flex items-center gap-1.5">
                    <Sparkles className="size-3.5 text-brand" aria-hidden="true" />
                    {t("alerting.rule.presets")}
                  </FieldLabel>
                  <div className="grid max-h-[156px] grid-cols-2 gap-1.5 overflow-y-auto pr-0.5 sm:grid-cols-3">
                    {scopePresets.map((preset) => {
                      const active = presetId === preset.id;
                      return (
                        <button
                          key={preset.id}
                          type="button"
                          onClick={() => applyPreset(preset)}
                          className={cn(
                            "flex items-center justify-between gap-1.5 rounded-lg border px-2.5 py-2 text-left transition-all duration-150",
                            active
                              ? "border-brand bg-brand/5 text-ink"
                              : "border-line bg-surface text-ink-2 hover:border-line-2 hover:bg-surface-2",
                          )}
                        >
                          <span className="truncate text-tiny font-medium">
                            {preset.name[locale] ?? preset.name.en}
                          </span>
                          <span
                            className={cn(
                              "size-1.5 flex-none rounded-full",
                              preset.severity === "critical"
                                ? "bg-err"
                                : preset.severity === "warning"
                                  ? "bg-amber"
                                  : "bg-sky",
                            )}
                          />
                        </button>
                      );
                    })}
                  </div>
                </Field>
              ) : null}

              {/* Name & Severity */}
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,1fr)_140px]">
                <Field>
                  <FieldLabel htmlFor="alert-rule-name">
                    {t("alerting.rule.name")}
                    <span className="ml-0.5 text-err">*</span>
                  </FieldLabel>
                  <Input
                    id="alert-rule-name"
                    value={name}
                    required
                    disabled={saving}
                    placeholder={t("alerting.rule.namePlaceholder")}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel>{t("alerting.rule.severity")}</FieldLabel>
                  <Select value={severity} disabled={saving} onValueChange={(v) => setSeverity(v as AlertSeverity)}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="critical">{t("alerting.severity.critical")}</SelectItem>
                        <SelectItem value="warning">{t("alerting.severity.warning")}</SelectItem>
                        <SelectItem value="info">{t("alerting.severity.info")}</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
              </div>
            </FieldGroup>

            {/* Query Mode Switcher: Visual vs PromQL */}
            <div className="flex items-center justify-between gap-2 border-y border-line-soft py-3">
              <Segmented
                size="sm"
                value={queryMode}
                label={t("alerting.rule.queryMode")}
                options={[
                  { value: "visual", label: t("alerting.rule.mode.visual") },
                  { value: "promql", label: "PromQL" },
                ]}
                onValueChange={(next) => {
                  const m = next as AlertQueryMode;
                  if (m === "promql" && !promqlExpr.trim() && metricName.trim()) {
                    setPromqlExpr(
                      compileVisualToPromQL(
                        metricName.trim(),
                        aggregation,
                        Number(windowSeconds) || 300,
                        matchers,
                        operator,
                        threshold,
                      ),
                    );
                  }
                  setQueryMode(m);
                  setPreview(null);
                }}
              />
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={previewing || saving}
                onClick={() => void handlePreview()}
              >
                <Play className="ic" aria-hidden="true" />
                {previewing ? t("alerting.rule.testing") : t("alerting.rule.test")}
              </Button>
            </div>

            {queryMode === "visual" ? (
              <FieldGroup className="gap-4">
                <Field>
                  <FieldLabel htmlFor="alert-metric">{t("alerting.rule.metric")}</FieldLabel>
                  <Input
                    id="alert-metric"
                    list="alert-metric-suggestions"
                    value={metricName}
                    disabled={saving}
                    className="font-mono text-small"
                    onChange={(e) => {
                      setMetricName(e.target.value);
                      setPreview(null);
                    }}
                  />
                  <datalist id="alert-metric-suggestions">
                    {metricOptions.map((m) => (
                      <option key={m} value={m} />
                    ))}
                  </datalist>
                </Field>

                <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                  <Field>
                    <FieldLabel>{t("alerting.rule.aggregation")}</FieldLabel>
                    <Select
                      value={aggregation}
                      disabled={saving}
                      onValueChange={(v) => setAggregation(v as AlertAggregation)}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="avg">{t("monitoring.explorer.agg.avg")}</SelectItem>
                          <SelectItem value="max">{t("monitoring.explorer.agg.max")}</SelectItem>
                          <SelectItem value="min">{t("monitoring.explorer.agg.min")}</SelectItem>
                          <SelectItem value="sum">{t("monitoring.explorer.agg.sum")}</SelectItem>
                          <SelectItem value="last">{t("monitoring.explorer.agg.last")}</SelectItem>
                          <SelectItem value="rate">Rate</SelectItem>
                          <SelectItem value="increase">Increase</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <FieldLabel>{t("alerting.rule.window")}</FieldLabel>
                    <Select value={windowSeconds} disabled={saving} onValueChange={setWindowSeconds}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="60">1m</SelectItem>
                          <SelectItem value="180">3m</SelectItem>
                          <SelectItem value="300">5m</SelectItem>
                          <SelectItem value="900">15m</SelectItem>
                          <SelectItem value="1800">30m</SelectItem>
                          <SelectItem value="3600">1h</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <FieldLabel>{t("alerting.rule.operator")}</FieldLabel>
                    <Select value={operator} disabled={saving} onValueChange={(v) => setOperator(v as AlertOperator)}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value=">">&gt;</SelectItem>
                          <SelectItem value=">=">&ge;</SelectItem>
                          <SelectItem value="<">&lt;</SelectItem>
                          <SelectItem value="<=">&le;</SelectItem>
                          <SelectItem value="==">=</SelectItem>
                          <SelectItem value="!=">&ne;</SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="alert-threshold">{t("alerting.rule.threshold")}</FieldLabel>
                    <Input
                      id="alert-threshold"
                      type="number"
                      step="any"
                      value={threshold}
                      disabled={saving}
                      className="font-mono"
                      onChange={(e) => setThreshold(e.target.value)}
                    />
                  </Field>
                </div>

                {/* Label Matchers */}
                <div className="flex flex-col gap-2">
                  <div className="flex items-center justify-between">
                    <span className="text-small font-medium text-ink-2">{t("alerting.rule.matchers")}</span>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={saving}
                      onClick={() => setMatchers((prev) => [...prev, { key: "", op: "=", value: "" }])}
                    >
                      <Plus className="ic" aria-hidden="true" />
                      {t("alerting.rule.addMatcher")}
                    </Button>
                  </div>
                  {matchers.map((m, idx) => (
                    <div
                      key={idx}
                      className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-2 rounded-lg border border-line-soft bg-surface-2/50 p-2 sm:grid-cols-[minmax(0,1fr)_76px_minmax(0,1fr)_32px] sm:rounded-none sm:border-0 sm:bg-transparent sm:p-0"
                    >
                      <Input
                        value={m.key}
                        placeholder={t("monitoring.config.labelKey")}
                        className="font-mono text-small"
                        onChange={(e) =>
                          setMatchers((prev) => prev.map((row, i) => (i === idx ? { ...row, key: e.target.value } : row)))
                        }
                      />
                      <Select
                        value={m.op}
                        onValueChange={(v) =>
                          setMatchers((prev) =>
                            prev.map((row, i) => (i === idx ? { ...row, op: v as LabelMatcher["op"] } : row)),
                          )
                        }
                      >
                        <SelectTrigger className="w-[76px] font-mono text-small sm:w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            <SelectItem value="=">=</SelectItem>
                            <SelectItem value="!=">!=</SelectItem>
                            <SelectItem value="=~">=~</SelectItem>
                            <SelectItem value="!~">!~</SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <Input
                        value={m.value}
                        placeholder={t("monitoring.config.labelValue")}
                        className="font-mono text-small"
                        onChange={(e) =>
                          setMatchers((prev) => prev.map((row, i) => (i === idx ? { ...row, value: e.target.value } : row)))
                        }
                      />
                      <Button
                        type="button"
                        size="icon"
                        variant="ghost"
                        className="justify-self-end"
                        onClick={() => setMatchers((prev) => prev.filter((_, i) => i !== idx))}
                      >
                        <Trash2 className="ic" aria-hidden="true" />
                      </Button>
                    </div>
                  ))}
                </div>
              </FieldGroup>
            ) : (
              <Field>
                <FieldLabel htmlFor="alert-promql">PromQL</FieldLabel>
                <Textarea
                  id="alert-promql"
                  rows={4}
                  value={promqlExpr}
                  disabled={saving}
                  className="font-mono text-small leading-relaxed"
                  placeholder="avg_over_time(cpu_usage_active[5m]) >= 90"
                  onChange={(e) => {
                    setPromqlExpr(e.target.value);
                    setPreview(null);
                  }}
                />
              </Field>
            )}

            {/* Live Preview Output */}
            {preview ? (
              <div
                className={cn(
                  "flex flex-col gap-2 rounded-lg border px-3.5 py-2.5 text-small",
                  preview.valid
                    ? "border-line bg-surface-2/70 text-ink"
                    : "border-err-line bg-err-bg text-err",
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    {preview.valid ? <CheckCircle2 className="size-4 flex-none text-ok" aria-hidden="true" /> : null}
                    <span className="truncate font-mono text-tiny">{preview.compiled_promql || preview.error}</span>
                  </div>
                  {preview.valid ? (
                    <div className="flex flex-none items-center gap-1.5">
                      <Tag className="font-mono">{preview.series_count}</Tag>
                      {preview.firing_count > 0 ? (
                        <Pill tone="err" size="sm">
                          {preview.firing_count} {t("alerting.state.firing")}
                        </Pill>
                      ) : (
                        <Pill tone="ok" size="sm">
                          OK
                        </Pill>
                      )}
                    </div>
                  ) : null}
                </div>
                {preview.valid && preview.series.length > 0 ? (
                  <div className="flex max-h-[120px] flex-col gap-1 overflow-y-auto pt-1">
                    {preview.series.slice(0, 6).map((s, idx) => (
                      <div key={idx} className="flex items-center justify-between gap-2 text-tiny">
                        <span className="truncate font-mono text-ink-2">
                          {s.labels.host || s.labels.app_name || s.labels.cluster_name || s.labels.environment_name || (s.target_id ? s.target_id.slice(0, 8) : s.target_kind)}
                          {Object.entries(s.labels)
                            .filter(([k]) => k !== "host" && k !== "app_name" && k !== "cluster_name" && k !== "environment_name")
                            .slice(0, 3)
                            .map(([k, v]) => ` · ${k}=${v}`)
                            .join("")}
                        </span>
                        <span className={cn("font-mono font-medium", s.firing ? "text-err" : "text-ink")}>
                          {s.value}
                        </span>
                      </div>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : null}

            {/* Evaluation Timing & Recovery */}
            <div className="grid grid-cols-1 gap-3 border-t border-line-soft pt-4 sm:grid-cols-3">
              <Field>
                <FieldLabel>{t("alerting.rule.forDuration")}</FieldLabel>
                <Select value={forSeconds} disabled={saving} onValueChange={setForSeconds}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="0">{t("alerting.dur.instant")}</SelectItem>
                      <SelectItem value="60">1m</SelectItem>
                      <SelectItem value="120">2m</SelectItem>
                      <SelectItem value="180">3m</SelectItem>
                      <SelectItem value="300">5m</SelectItem>
                      <SelectItem value="600">10m</SelectItem>
                      <SelectItem value="900">15m</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field>
                <FieldLabel>{t("alerting.rule.evalInterval")}</FieldLabel>
                <Select value={evalInterval} disabled={saving} onValueChange={setEvalInterval}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="15">15s</SelectItem>
                      <SelectItem value="30">30s</SelectItem>
                      <SelectItem value="60">1m</SelectItem>
                      <SelectItem value="300">5m</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>

              <Field>
                <FieldLabel>{t("alerting.rule.repeatInterval")}</FieldLabel>
                <Select value={repeatInterval} disabled={saving} onValueChange={setRepeatInterval}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="0">{t("alerting.dur.once")}</SelectItem>
                      <SelectItem value="600">10m</SelectItem>
                      <SelectItem value="1800">30m</SelectItem>
                      <SelectItem value="3600">1h</SelectItem>
                      <SelectItem value="14400">4h</SelectItem>
                      <SelectItem value="43200">12h</SelectItem>
                      <SelectItem value="86400">24h</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </div>

            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel htmlFor="alert-rule-desc">{t("alerting.rule.summary")}</FieldLabel>
                <Input
                  id="alert-rule-desc"
                  value={description}
                  disabled={saving}
                  placeholder={t("alerting.rule.summaryPlaceholder")}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </Field>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="alert-rule-nodata">{t("alerting.rule.noDataAlert")}</FieldLabel>
                  <Switch
                    id="alert-rule-nodata"
                    checked={noDataBehavior === "alert"}
                    disabled={saving}
                    onCheckedChange={(v) => setNoDataBehavior(v ? "alert" : "ignore")}
                  />
                </Field>
                <Field orientation="horizontal">
                  <FieldLabel htmlFor="alert-rule-resolve-notify">{t("alerting.rule.notifyResolve")}</FieldLabel>
                  <Switch
                    id="alert-rule-resolve-notify"
                    checked={notifyOnResolve}
                    disabled={saving}
                    onCheckedChange={setNotifyOnResolve}
                  />
                </Field>
              </div>

              <Field orientation="horizontal">
                <FieldLabel htmlFor="alert-rule-enabled">{t("alerting.rule.enabled")}</FieldLabel>
                <Switch id="alert-rule-enabled" checked={enabled} disabled={saving} onCheckedChange={setEnabled} />
              </Field>
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row flex-wrap items-center justify-between gap-2 border-t border-line px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            <div>
              {editing?.is_builtin ? (
                <Button type="button" size="sm" variant="ghost" disabled={saving} onClick={() => void handleResetBuiltin()}>
                  <RotateCcw className="ic" aria-hidden="true" />
                  {t("alerting.rules.resetDefault")}
                </Button>
              ) : null}
            </div>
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
