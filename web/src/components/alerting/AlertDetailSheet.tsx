import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  Archive,
  BellOff,
  Check,
  CheckCircle2,
  ExternalLink,
  RotateCcw,
  Send,
  TrendingUp,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AlertAgentStrip } from "@/components/ops/AlertAgentStrip";
import { formatMetricValue, MetricChart, type MetricUnit } from "@/components/monitoring/MetricChart";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import {
  getAlertEventDetail,
  getAlertEventMetrics,
  transitionAlertEvent,
  type AlertDrilldownMetrics,
  type AlertEvent,
  type AlertEventDetail,
} from "@/lib/alerting";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

export function AlertDetailSheet({
  eventId,
  onClose,
  onChanged,
  onSilence,
}: {
  eventId: string | null;
  onClose: () => void;
  onChanged: () => void;
  onSilence?: (ev: AlertEvent) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { config, can } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";
  const canRespond = can("infra.alert.respond");

  const [detail, setDetail] = useState<AlertEventDetail | null>(null);
  const [drilldown, setDrilldown] = useState<AlertDrilldownMetrics | null>(null);
  const [padMinutes, setPadMinutes] = useState("30");
  const [loading, setLoading] = useState(false);
  const [metricsLoading, setMetricsLoading] = useState(false);
  const [acting, setActing] = useState(false);
  const [comment, setComment] = useState("");
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const loadDetail = useCallback(
    async (signal?: AbortSignal) => {
      if (!eventId || !ws) return;
      setLoading(true);
      setFailure(null);
      try {
        const res = await getAlertEventDetail(config, ws, eventId, signal);
        if (!signal?.aborted) setDetail(res);
      } catch (err) {
        if (!signal?.aborted && err instanceof ApiFailure) setFailure(err);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [config, ws, eventId],
  );

  const loadMetrics = useCallback(
    async (signal?: AbortSignal) => {
      if (!eventId || !ws) return;
      setMetricsLoading(true);
      try {
        const res = await getAlertEventMetrics(config, ws, eventId, Number(padMinutes) || 30, signal);
        if (!signal?.aborted) setDrilldown(res);
      } catch {
        if (!signal?.aborted) setDrilldown(null);
      } finally {
        if (!signal?.aborted) setMetricsLoading(false);
      }
    },
    [config, ws, eventId, padMinutes],
  );

  useEffect(() => {
    if (!eventId) {
      setDetail(null);
      setDrilldown(null);
      return;
    }
    const controller = new AbortController();
    void loadDetail(controller.signal);
    return () => controller.abort();
  }, [eventId, loadDetail]);

  useEffect(() => {
    if (!eventId) return;
    const controller = new AbortController();
    void loadMetrics(controller.signal);
    return () => controller.abort();
  }, [eventId, loadMetrics]);

  const runAction = async (action: "ack" | "unack" | "resolve" | "close" | "comment", note?: string) => {
    if (!eventId || !ws || acting) return;
    setActing(true);
    setFailure(null);
    try {
      const updated = await transitionAlertEvent(config, ws, eventId, action, note);
      setDetail(updated);
      if (action === "comment") setComment("");
      toast({ message: t(`alerting.action.${action}Done`) });
      onChanged();
    } catch (err) {
      if (err instanceof ApiFailure) setFailure(err);
    } finally {
      setActing(false);
    }
  };

  const handleComment = (e: FormEvent) => {
    e.preventDefault();
    if (!comment.trim()) return;
    void runAction("comment", comment.trim());
  };

  const openTargetObject = (ev: AlertEvent) => {
    if (!ev.scope_id) return;
    onClose();
    if (ev.scope_kind === "machine") navigate(`infra/machines/${ev.scope_id}`);
    else if (ev.scope_kind === "cluster") navigate(`infra/clusters/${ev.scope_id}`);
    else if (ev.scope_kind === "environment") navigate(`infra/environments/${ev.scope_id}`);
    else if (ev.scope_kind === "app") navigate(`apps/${ev.scope_id}/alerts`);
  };

  const openInExplorer = (ev: AlertEvent) => {
    const query: Record<string, string> = {};
    if (ev.metric_name) query.metric = ev.metric_name;
    if (ev.scope_kind) query.target_kind = ev.scope_kind;
    if (ev.scope_id) query.target_id = ev.scope_id;
    if (drilldown?.from) query.from = drilldown.from;
    if (drilldown?.to) query.to = drilldown.to;
    onClose();
    navigate("monitoring/explorer", query);
  };

  if (!eventId) return null;

  const ev = detail?.event ?? null;
  const sevTone = ev?.severity === "critical" ? "err" : ev?.severity === "warning" ? "warn" : "info";
  const stateTone =
    ev?.state === "firing"
      ? "err"
      : ev?.state === "acknowledged"
        ? "warn"
        : ev?.state === "resolved"
          ? "ok"
          : "neutral";

  return (
    <Sheet open onOpenChange={(isOpen) => { if (!isOpen) onClose(); }}>
      <SheetContent className="w-full desk:w-[min(94vw,680px)]" aria-describedby={undefined}>
        <EditorSheetHeader
          parent={ev ? `${t(`alerting.scope.${ev.scope_kind}`)}${ev.target_name ? ` · ${ev.target_name}` : ""}` : t("alerting.title")}
          title={ev?.rule_name ?? t("common.loading")}
        />

        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 pb-[calc(1.25rem+var(--safe-bottom))] desk:px-5 desk:py-5">
          {failure ? <ErrorNotice failure={failure} onRetry={() => void loadDetail()} /> : null}

          {loading && !ev ? (
            <div className="flex justify-center py-12">
              <MosaicSpinner size={20} />
            </div>
          ) : ev ? (
            <>
              {/* Status Strip & Actions */}
              <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-line bg-surface-2/60 px-4 py-3">
                <div className="flex flex-wrap items-center gap-2">
                  <Pill tone={sevTone} size="sm">
                    {t(`alerting.severity.${ev.severity}`)}
                  </Pill>
                  <Pill tone={stateTone} size="sm">
                    {t(`alerting.state.${ev.state}`)}
                  </Pill>
                  {ev.silenced ? (
                    <Pill tone="neutral" size="sm">
                      <BellOff className="size-3" aria-hidden="true" />
                      {t("alerting.state.silenced")}
                    </Pill>
                  ) : null}
                  <span className="font-mono text-small font-semibold text-ink">
                    {formatMetricValue(ev.trigger_value, guessMetricUnit(ev.metric_name))} {ev.operator}{" "}
                    {formatMetricValue(ev.threshold, guessMetricUnit(ev.metric_name))}
                  </span>
                </div>

                <div className="flex flex-wrap items-center gap-1.5">
                  {canRespond && ev.state === "firing" ? (
                    <Button size="sm" variant="primary" disabled={acting} onClick={() => void runAction("ack")}>
                      <Check className="ic" aria-hidden="true" />
                      {t("alerting.action.ack")}
                    </Button>
                  ) : null}
                  {canRespond && ev.state === "acknowledged" ? (
                    <Button size="sm" variant="ghost" disabled={acting} onClick={() => void runAction("unack")}>
                      <RotateCcw className="ic" aria-hidden="true" />
                      {t("alerting.action.unack")}
                    </Button>
                  ) : null}
                  {ev.state === "firing" || ev.state === "acknowledged" ? (
                    <>
                      {onSilence ? (
                        <Button size="sm" variant="ghost" disabled={acting} onClick={() => onSilence(ev)}>
                          <BellOff className="ic" aria-hidden="true" />
                          {t("alerting.action.silence")}
                        </Button>
                      ) : null}
                      {canRespond ? (
                        <Button size="sm" variant="ghost" disabled={acting} onClick={() => void runAction("resolve")}>
                          <CheckCircle2 className="ic" aria-hidden="true" />
                          {t("alerting.action.resolve")}
                        </Button>
                      ) : null}
                    </>
                  ) : null}
                  {canRespond && ev.state === "resolved" ? (
                    <Button size="sm" variant="ghost" disabled={acting} onClick={() => void runAction("close")}>
                      <Archive className="ic" aria-hidden="true" />
                      {t("alerting.action.close")}
                    </Button>
                  ) : null}
                </div>
              </div>

              {/* Responsible Agent Autonomous Ops Strip */}
              <AlertAgentStrip event={ev} />

              {/* Key Facts */}
              <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                <FactTile label={t("alerting.detail.startedAt")} value={format.relative(ev.started_at)} />
                <FactTile
                  label={t("alerting.detail.resolvedAt")}
                  value={ev.resolved_at ? format.relative(ev.resolved_at) : "—"}
                />
                <FactTile label={t("alerting.detail.notifyCount")} value={String(ev.notify_count)} mono />
                <div className="flex flex-col justify-between rounded-lg border border-line bg-surface px-3 py-2.5">
                  <span className="text-micro text-ink-4">{t("alerting.rule.target")}</span>
                  {ev.scope_id && ev.scope_kind !== "system" ? (
                    <button
                      type="button"
                      onClick={() => openTargetObject(ev)}
                      className="mt-1 inline-flex items-center gap-1 truncate text-left text-small font-medium text-brand hover:underline"
                    >
                      <span className="truncate">{ev.target_name || ev.scope_id.slice(0, 8)}</span>
                      <ExternalLink className="size-3 flex-none" aria-hidden="true" />
                    </button>
                  ) : (
                    <span className="mt-1 truncate text-small font-medium text-ink">{ev.target_name || "PodGents"}</span>
                  )}
                </div>
              </div>

              {/* Metric Drilldown */}
              <div className="flex flex-col gap-3">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-small font-medium text-ink">
                    <TrendingUp className="size-4 text-ink-3" aria-hidden="true" />
                    <span>{t("alerting.detail.drilldown")}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <Segmented
                      size="sm"
                      value={padMinutes}
                      label={t("alerting.detail.drilldown")}
                      options={[
                        { value: "15", label: "±15m" },
                        { value: "30", label: "±30m" },
                        { value: "120", label: "±2h" },
                        { value: "360", label: "±6h" },
                      ]}
                      onValueChange={setPadMinutes}
                    />
                    <Button size="sm" variant="ghost" onClick={() => openInExplorer(ev)}>
                      <ExternalLink className="ic" aria-hidden="true" />
                      {t("alerting.detail.openExplorer")}
                    </Button>
                  </div>
                </div>

                {drilldown?.primary ? (
                  <MetricChart
                    title={drilldown.primary.metric_name}
                    series={drilldown.primary.series}
                    unit={guessMetricUnit(drilldown.primary.metric_name)}
                    loading={metricsLoading}
                    height={176}
                  />
                ) : (
                  <MetricChart
                    title={ev.metric_name || ev.rule_name}
                    series={[]}
                    unit={guessMetricUnit(ev.metric_name)}
                    loading={metricsLoading}
                    height={140}
                  />
                )}

                {drilldown && drilldown.companions.length > 0 ? (
                  <div
                    className={
                      drilldown.companions.length === 1
                        ? "grid grid-cols-1 gap-3"
                        : "grid grid-cols-1 gap-3 sm:grid-cols-2"
                    }
                  >
                    {drilldown.companions.slice(0, 2).map((comp) => (
                      <MetricChart
                        key={comp.metric_name}
                        title={comp.metric_name}
                        series={comp.series}
                        unit={guessMetricUnit(comp.metric_name)}
                        loading={metricsLoading}
                        height={136}
                      />
                    ))}
                  </div>
                ) : null}
              </div>

              {/* Trigger Expression & Labels */}
              <div className="flex flex-col gap-2 rounded-lg border border-line bg-surface px-3.5 py-3">
                <div className="font-mono text-tiny text-ink-2 break-all">{ev.trigger_expr || ev.metric_name}</div>
                {Object.keys(ev.labels).length > 0 ? (
                  <div className="flex flex-wrap gap-1 pt-1">
                    {Object.entries(ev.labels).map(([k, v]) => (
                      <Tag key={k} className="font-mono">
                        {k}={v}
                      </Tag>
                    ))}
                  </div>
                ) : null}
              </div>

              {/* Activity Timeline & Comment */}
              <div className="flex flex-col gap-3">
                <div className="text-small font-medium text-ink">{t("alerting.detail.timeline")}</div>
                <div className="flex flex-col gap-2">
                  {(detail?.activities ?? []).map((act) => (
                    <div
                      key={act.id}
                      className="flex items-start justify-between gap-3 rounded-lg border border-line-soft bg-surface px-3 py-2 text-small"
                    >
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <Tag>{t(`alerting.activity.${act.action}`)}</Tag>
                        {act.actor_name ? <span className="font-medium text-ink">{act.actor_name}</span> : null}
                        {act.message ? <span className="text-ink-2">{act.message}</span> : null}
                      </div>
                      <span className="flex-none text-micro text-ink-4">{format.relative(act.created_at)}</span>
                    </div>
                  ))}
                </div>

                {canRespond ? (
                  <form onSubmit={handleComment} className="flex items-center gap-2 pt-1">
                    <Input
                      value={comment}
                      disabled={acting}
                      placeholder={t("alerting.detail.commentPlaceholder")}
                      onChange={(e) => setComment(e.target.value)}
                    />
                    <Button type="submit" size="sm" variant="ghost" disabled={acting || !comment.trim()}>
                      <Send className="ic" aria-hidden="true" />
                      {t("alerting.detail.send")}
                    </Button>
                  </form>
                ) : null}
              </div>
            </>
          ) : null}
        </div>
      </SheetContent>
    </Sheet>
  );
}

function FactTile({ label, value, mono }: { label: string; value: string; mono?: boolean }) {
  return (
    <div className="flex flex-col justify-between rounded-lg border border-line bg-surface px-3 py-2.5">
      <span className="text-micro text-ink-4">{label}</span>
      <span className={`mt-1 truncate text-small font-medium text-ink ${mono ? "font-mono" : ""}`}>{value}</span>
    </div>
  );
}

function guessMetricUnit(metricName: string): MetricUnit {
  const lower = (metricName || "").toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active") || lower.includes("usage_idle")) return "percent";
  if (lower.includes("millicores")) return "millicores";
  if (lower.includes("bytes") || lower.includes("mem_used") || lower.includes("mem_total")) return "bytes";
  return "number";
}
