import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import {
  AlertTriangle,
  Archive,
  Bell,
  BellOff,
  Check,
  CheckCircle2,
  ExternalLink,
  MessageSquare,
  RotateCcw,
  Send,
  Sparkles,
  TrendingUp,
  Zap,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AlertAgentStrip } from "@/components/ops/AlertAgentStrip";
import { formatMetricValue, MetricChart, type MetricUnit } from "@/components/monitoring/MetricChart";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Markdown } from "@/components/topics/Markdown";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Pill, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/ui/timeline";
import { cn } from "@/lib/cn";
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
              <div className="flex flex-none flex-col gap-3">
                <div className="flex items-center justify-between">
                  <span className="text-small font-semibold text-ink">{t("alerting.detail.timeline")}</span>
                  {(detail?.activities.length ?? 0) > 0 ? (
                    <span className="font-mono text-micro tabular-nums text-ink-3">{detail?.activities.length}</span>
                  ) : null}
                </div>
                {(detail?.activities.length ?? 0) > 0 ? (
                  <div className="rounded-xl border border-line bg-surface px-4 py-1.5">
                    <Timeline defaultValue={0}>
                      {(detail?.activities ?? []).map((act, index) => {
                        const meta = alertActivityMeta(act.action);
                        return (
                          <TimelineItem
                            key={act.id}
                            step={index + 1}
                            className="border-b border-line-soft py-2.5 last:border-b-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-2.5 group-data-[orientation=vertical]/timeline:last:pb-2.5"
                          >
                            <TimelineHeader>
                              <TimelineSeparator className="group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px] group-data-[orientation=vertical]/timeline:h-[calc(100%-1.5rem)] group-data-[orientation=vertical]/timeline:translate-y-5.5" />
                              <TimelineIndicator
                                className={cn(
                                  "flex size-5 items-center justify-center border [&_svg]:size-[11px] [&_svg]:stroke-[2.2] group-data-[orientation=vertical]/timeline:-left-5 group-data-[orientation=vertical]/timeline:top-[9px]",
                                  meta.indicatorClass,
                                )}
                              >
                                {meta.icon}
                              </TimelineIndicator>
                              <div className="flex items-baseline justify-between gap-3">
                                <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 text-small">
                                  <TimelineTitle>{t(`alerting.activity.${act.action}`)}</TimelineTitle>
                                  {act.actor_name ? (
                                    <span className="text-micro text-ink-3">{act.actor_name}</span>
                                  ) : null}
                                </div>
                                <TimelineDate
                                  dateTime={act.created_at}
                                  title={format.dateTime(act.created_at)}
                                  className="mb-0 flex-none font-normal text-ink-4 group-data-[orientation=vertical]/timeline:max-sm:h-auto"
                                >
                                  {format.relative(act.created_at)}
                                </TimelineDate>
                              </div>
                            </TimelineHeader>
                            {act.message ? (
                              act.actor_kind === "agent" ? (
                                <TimelineContent className="ops-prose mt-1 text-small leading-relaxed text-ink-2">
                                  <Markdown source={act.message} />
                                </TimelineContent>
                              ) : (
                                <TimelineContent className="mt-1 whitespace-pre-wrap break-words text-small leading-relaxed text-ink-2">
                                  {act.message}
                                </TimelineContent>
                              )
                            ) : null}
                          </TimelineItem>
                        );
                      })}
                    </Timeline>
                  </div>
                ) : null}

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

function alertActivityMeta(action: string): { indicatorClass: string; icon?: ReactNode } {
  switch (action) {
    case "triggered":
      return { indicatorClass: "border-err-line bg-err-bg/85 text-err", icon: <AlertTriangle aria-hidden="true" /> };
    case "reopened":
      return { indicatorClass: "border-err-line bg-err-bg/85 text-err", icon: <RotateCcw aria-hidden="true" /> };
    case "resolved":
    case "agent_resolved":
      return { indicatorClass: "border-ok-line bg-ok-bg/85 text-ok", icon: <Check aria-hidden="true" /> };
    case "acknowledged":
      return { indicatorClass: "border-warn-line bg-warn-bg/85 text-warn", icon: <Check aria-hidden="true" /> };
    case "silenced":
      return { indicatorClass: "border-warn-line bg-warn-bg/85 text-warn", icon: <BellOff aria-hidden="true" /> };
    case "notified":
      return { indicatorClass: "border-info-line bg-info-bg/85 text-info", icon: <Bell aria-hidden="true" /> };
    case "agent_dispatched":
      return { indicatorClass: "border-info-line bg-info-bg/85 text-info", icon: <Sparkles aria-hidden="true" /> };
    case "agent_acted":
      return { indicatorClass: "border-info-line bg-info-bg/85 text-info", icon: <Zap aria-hidden="true" /> };
    case "commented":
      return { indicatorClass: "border-line-2 bg-surface text-ink-3", icon: <MessageSquare aria-hidden="true" /> };
    case "closed":
      return { indicatorClass: "border-line-2 bg-surface text-ink-3", icon: <Archive aria-hidden="true" /> };
    case "unacknowledged":
      return { indicatorClass: "border-line-2 bg-surface text-ink-3", icon: <RotateCcw aria-hidden="true" /> };
    default:
      return { indicatorClass: "border-line-2 bg-surface" };
  }
}

function guessMetricUnit(metricName: string): MetricUnit {
  const lower = (metricName || "").toLowerCase();
  if (lower.includes("percent") || lower.includes("usage_active") || lower.includes("usage_idle")) return "percent";
  if (lower.includes("millicores")) return "millicores";
  if (lower.includes("bytes") || lower.includes("mem_used") || lower.includes("mem_total")) return "bytes";
  return "number";
}
