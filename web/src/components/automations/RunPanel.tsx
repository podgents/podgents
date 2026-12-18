import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowRightLeft,
  ChevronRight,
  CircleStop,
  GitBranch,
  MessageSquareText,
  RefreshCw,
  Repeat2,
  Sparkles,
  Timer,
  TriangleAlert,
  UserCheck,
  type LucideIcon,
} from "lucide-react";

import { ShadowRunButton } from "@/components/automations/ShadowRun";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Pill, StatusDot } from "@/components/ui/pill";
import { formatDuration } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import { useVisiblePolling } from "@/hooks/usePolling";
import { useOptionalTopicDrawer } from "@/providers/topicDrawer";
import type { ClientConfig } from "@/lib/api";
import {
  getWorkflowRun,
  listWorkflowRuns,
  type WorkflowRun,
  type WorkflowRunStatus,
  type WorkflowRunStep,
  type WorkflowStepKind,
} from "@/lib/workflows";
import { cn } from "@/lib/cn";

const STATUS_TONE: Record<WorkflowRunStatus, "ok" | "err" | "run" | "neutral" | "warn"> = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  queued: "warn",
  waiting: "warn",
  cancelled: "neutral",
};

const STATUS_DOT: Record<WorkflowRunStatus, "ok" | "err" | "run" | "idle" | "warn"> = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  queued: "warn",
  waiting: "warn",
  cancelled: "idle",
};

const STATUS_TEXT: Record<WorkflowRunStatus, string> = {
  succeeded: "text-ok",
  failed: "text-err",
  running: "text-terra",
  waiting: "text-amber",
  queued: "text-amber",
  cancelled: "text-ink-3",
};

const STEP_KINDS: Record<WorkflowStepKind, { icon: LucideIcon; color: string }> = {
  agent: { icon: Sparkles, color: "var(--terra)" },
  condition: { icon: GitBranch, color: "var(--sky)" },
  loop: { icon: Repeat2, color: "var(--plum)" },
  break: { icon: CircleStop, color: "var(--amber)" },
  human_gate: { icon: UserCheck, color: "var(--amber)" },
  handoff: { icon: ArrowRightLeft, color: "var(--jade)" },
};

/**
 * Run history in a side sheet: the runs of one recipe on the left, the trace of the selected
 * one on the right. A run is judged by what the agent did, so the trace shows the step, the
 * outcome the agent returned, and the failure reason in the same place.
 */
export function RunPanel({
  open,
  onClose,
  config,
  workflowId,
  workflowName,
  canManage,
}: {
  open: boolean;
  onClose: () => void;
  config: ClientConfig;
  workflowId: string;
  workflowName: string;
  canManage?: boolean;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const topicDrawer = useOptionalTopicDrawer();
  const [runs, setRuns] = useState<WorkflowRun[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detail, setDetail] = useState<WorkflowRun | null>(null);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState(false);
  const workspaceId = config.workspaceId ?? "";
  const listReqRef = useRef<{ seq: number; controller: AbortController | null }>({ seq: 0, controller: null });

  const refresh = () => {
    if (!workspaceId || !workflowId) return;
    listReqRef.current.controller?.abort();
    const controller = new AbortController();
    const seq = ++listReqRef.current.seq;
    listReqRef.current.controller = controller;
    setLoading(true);
    listWorkflowRuns(config, workspaceId, workflowId, controller.signal)
      .then((items) => {
        if (listReqRef.current.seq !== seq) return;
        setRuns(items);
        setFailure(false);
        setSelectedId((current) => current ?? items[0]?.id ?? null);
      })
      .catch(() => {
        if (listReqRef.current.seq !== seq || controller.signal.aborted) return;
        setFailure(true);
      })
      .finally(() => {
        if (listReqRef.current.seq === seq) setLoading(false);
      });
  };

  useEffect(() => {
    if (!open) {
      listReqRef.current.seq += 1;
      listReqRef.current.controller?.abort();
      listReqRef.current.controller = null;
      return;
    }
    setRuns([]);
    setSelectedId(null);
    setDetail(null);
    setFailure(false);
    refresh();
    return () => {
      listReqRef.current.seq += 1;
      listReqRef.current.controller?.abort();
      listReqRef.current.controller = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, workspaceId, workflowId]);

  useVisiblePolling(refresh, open && runs.some((run) => ["queued", "running", "waiting"].includes(run.status)), 2500);

  useEffect(() => {
    if (!open || !selectedId) return;
    let cancelled = false;
    const load = () => {
      getWorkflowRun(config, workspaceId, workflowId, selectedId)
        .then((run) => {
          if (!cancelled) setDetail(run);
        })
        .catch(() => {
          if (!cancelled) setFailure(true);
        });
    };
    load();
    const timer = window.setInterval(() => {
      if (document.visibilityState === "visible") load();
    }, 2500);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [open, selectedId, config, workspaceId, workflowId]);

  const selected = useMemo(
    () => (detail?.id === selectedId ? detail : runs.find((run) => run.id === selectedId) ?? runs[0] ?? null),
    [detail, runs, selectedId],
  );

  const groups = useMemo(() => {
    const now = new Date();
    const today = format.date(now);
    const yesterday = format.date(new Date(now.getTime() - 86_400_000));
    const out: { key: string; label: string; runs: WorkflowRun[] }[] = [];
    const byDay = new Map<string, WorkflowRun[]>();
    for (const run of runs) {
      const day = format.date(run.started_at ?? run.created_at);
      const bucket = byDay.get(day);
      if (bucket) bucket.push(run);
      else byDay.set(day, [run]);
    }
    for (const [day, items] of byDay) {
      const label =
        day === today ? t("automation.run.today") : day === yesterday ? t("automation.run.yesterday") : day;
      out.push({ key: day, label, runs: items });
    }
    return out;
  }, [runs, format, t]);

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,1000px)]">
        <EditorSheetHeader
          parent={t("nav.automations")}
          title={`${workflowName} · ${t("automation.run.title")}`}
          action={
            <Button size="icon-sm" variant="ghost" onClick={refresh} aria-label={t("automation.run.refresh")}>
              <RefreshCw className={cn("h-3.5 w-3.5", loading && "animate-spin")} aria-hidden="true" />
            </Button>
          }
        />
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain desk:overflow-hidden">
          <div className="grid desk:h-full desk:min-h-0 desk:grid-cols-[248px_minmax(0,1fr)]">
            <aside className="flex min-h-0 flex-col gap-3 px-3 pb-3 pt-3 desk:border-r desk:border-line desk:py-4">
              {failure ? (
                <div className="rounded-[10px] bg-err-bg px-2.5 py-2 text-small text-err">{t("error.unavailable")}</div>
              ) : null}
              {runs.length === 0 && !loading ? (
                <EmptyHint className="rounded-[12px] border border-dashed border-line-2 py-8" title={t("automation.run.empty")} />
              ) : null}
              <div className="flex max-h-[240px] min-h-0 flex-col gap-3 overflow-y-auto desk:max-h-none desk:flex-1">
                {groups.map((group) => (
                  <div key={group.key}>
                    <div className="px-2 pb-1.5 text-micro font-medium text-ink-4">{group.label}</div>
                    <div className="flex flex-col gap-0.5">
                      {group.runs.map((run) => {
                        const active = selected?.id === run.id;
                        return (
                          <button
                            key={run.id}
                            type="button"
                            onClick={() => setSelectedId(run.id)}
                            aria-current={active ? "true" : undefined}
                            className={cn(
                              "flex items-center gap-2.5 rounded-[10px] px-2.5 py-1.5 text-left transition-colors duration-150",
                              active ? "bg-surface-3" : "hover:bg-surface-3/60",
                            )}
                          >
                            <StatusDot tone={STATUS_DOT[run.status]} />
                            <span className="min-w-0 flex-1">
                              <b
                                className={cn(
                                  "block truncate text-small font-semibold tabular-nums",
                                  active ? "text-ink" : "text-ink-2",
                                )}
                              >
                                {format.time(run.started_at ?? run.created_at)}
                              </b>
                              <span className="mt-0.5 flex items-center gap-1.5 text-micro">
                                <span className={STATUS_TEXT[run.status]}>{t(`automation.run.status.${run.status}`)}</span>
                                {run.trigger === "manual" ? null : (
                                  <>
                                    <span className="text-ink-4" aria-hidden="true">
                                      ·
                                    </span>
                                    <span className="text-ink-3">{t(`automation.run.trigger.${run.trigger}`)}</span>
                                  </>
                                )}
                              </span>
                            </span>
                            {run.started_at && run.finished_at ? (
                              <span className="flex-none text-micro tabular-nums text-ink-4">
                                {formatDuration(new Date(run.finished_at).getTime() - new Date(run.started_at).getTime())}
                              </span>
                            ) : null}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            </aside>

            <section className="min-w-0 border-t border-line px-4 py-4 desk:min-h-0 desk:overflow-y-auto desk:border-t-0 desk:px-5 desk:py-4">
              {selected ? (
                <div className="flex flex-col gap-3.5">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                    <Pill tone={STATUS_TONE[selected.status]} size="sm">
                      <StatusDot tone={STATUS_DOT[selected.status]} />
                      {t(`automation.run.status.${selected.status}`)}
                    </Pill>
                    <span className="text-small text-ink-2">{format.dateTime(selected.started_at ?? selected.created_at)}</span>
                    {selected.started_at && selected.finished_at ? (
                      <span className="inline-flex items-center gap-1 text-micro tabular-nums text-ink-3">
                        <Timer className="h-3 w-3" aria-hidden="true" />
                        {formatDuration(new Date(selected.finished_at).getTime() - new Date(selected.started_at).getTime())}
                      </span>
                    ) : null}
                    {selected.status === "running" ? (
                      <span className="inline-flex items-center gap-1 text-micro text-terra">
                        <span className="size-1.5 animate-pulse-dot rounded-full bg-terra" aria-hidden="true" />
                        {t("automation.run.live")}
                      </span>
                    ) : null}
                    {canManage && selected.status === "succeeded" ? (
                      <ShadowRunButton key={selected.id} config={config} workflowId={workflowId} workflowName={workflowName} run={selected} />
                    ) : null}
                    {selected.topic_id ? (
                      <a
                        href={`#/topics/${selected.topic_id}`}
                        onClick={(event) => {
                          if (
                            !topicDrawer ||
                            event.metaKey ||
                            event.ctrlKey ||
                            event.shiftKey ||
                            event.altKey ||
                            event.button !== 0
                          ) {
                            return;
                          }
                          event.preventDefault();
                          topicDrawer.openTopic(selected.topic_id!);
                        }}
                        className="ml-auto inline-flex items-center gap-1 rounded-[8px] px-1.5 py-1 text-micro text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <MessageSquareText className="h-3 w-3" aria-hidden="true" />
                        {t(selected.status === "waiting" ? "automation.gate.respond" : "automation.run.openTopic")}
                      </a>
                    ) : null}
                  </div>

                  {selected.error ? (
                    <div className="flex items-start gap-2.5 rounded-[12px] border border-err-line bg-err-bg px-3 py-2.5">
                      <TriangleAlert className="mt-0.5 h-3.5 w-3.5 flex-none text-err" aria-hidden="true" />
                      <div className="min-w-0">
                        <p className="m-0 text-small font-medium text-err">{errorSummary(t, selected.error)}</p>
                        <p className="m-0 mt-0.5 break-words font-mono text-micro text-ink-3">{selected.error}</p>
                      </div>
                    </div>
                  ) : null}

                  {selected.output && !selected.steps?.some((step) => step.result && step.output === selected.output) ? (
                    <div>
                      <div className="mb-1.5 text-micro font-medium text-ink-4">{t("automation.run.output")}</div>
                      <div className="rounded-[12px] border border-line-soft bg-surface-2/60 px-3 py-2.5">
                        <p className="m-0 whitespace-pre-wrap break-words text-small leading-relaxed text-ink-2">
                          {selected.output}
                        </p>
                      </div>
                    </div>
                  ) : null}

                  <div>
                    <div className="mb-1.5 flex items-center gap-2">
                      <span className="text-micro font-medium text-ink-4">{t("automation.run.steps")}</span>
                      {selected.steps && selected.steps.length > 0 ? (
                        <span className="text-micro tabular-nums text-ink-4">{selected.steps.length}</span>
                      ) : null}
                    </div>
                    {selected.steps && selected.steps.length > 0 ? (
                      <StepTrace steps={selected.steps} />
                    ) : (
                      <p className="m-0 rounded-[10px] bg-surface-2 px-2.5 py-2 text-small text-ink-3">
                        {t("automation.run.noSteps")}
                      </p>
                    )}
                  </div>
                </div>
              ) : (
                <div className="grid min-h-[180px] place-items-center text-small text-ink-3">
                  {loading ? t("common.loading") : t("automation.run.empty")}
                </div>
              )}
            </section>
          </div>
        </div>
      </SheetContent>
    </Sheet>
  );
}

function StepTrace({ steps }: { steps: WorkflowRunStep[] }) {
  const { t } = useI18n();
  return (
    <ol className="m-0 flex list-none flex-col gap-1.5 p-0">
      {steps.map((step) => {
        const kind = STEP_KINDS[step.kind] ?? STEP_KINDS.agent;
        const Icon = kind.icon;
        const tone =
          step.status === "succeeded"
            ? "text-ok"
            : step.status === "failed"
              ? "text-err"
              : step.status === "running"
                ? "text-terra"
                : "text-ink-3";
        const duration =
          step.started_at && step.finished_at
            ? formatDuration(new Date(step.finished_at).getTime() - new Date(step.started_at).getTime())
            : null;
        return (
          <li key={step.id}>
            <details open={step.kind === "human_gate" || undefined} className="group rounded-[12px] border border-line-soft bg-surface transition-colors duration-150 open:border-line-2">
              <summary className="flex cursor-pointer list-none items-center gap-2.5 px-2.5 py-2">
                <span
                  className="grid size-6 flex-none place-items-center rounded-[8px] border"
                  style={{
                    color: kind.color,
                    borderColor: `color-mix(in srgb, ${kind.color} 22%, var(--line))`,
                    background: `color-mix(in srgb, ${kind.color} 10%, var(--surface))`,
                  }}
                  aria-hidden="true"
                >
                  <Icon className="h-3.5 w-3.5" strokeWidth={1.9} />
                </span>
                <b className="text-small font-semibold text-ink">{t(`automation.step.${step.kind}`)}</b>
                {step.iteration ? (
                  <span className="rounded-pill bg-surface-3 px-1.5 py-px text-micro text-ink-3">
                    {t("automation.run.round", { count: step.iteration })}
                  </span>
                ) : null}
                <span className="ml-auto flex flex-none items-center gap-2">
                  {duration ? <span className="text-micro tabular-nums text-ink-4">{duration}</span> : null}
                  <span className={cn("flex items-center gap-1 text-micro", tone)}>
                    <StatusDot
                      tone={
                        step.status === "succeeded"
                          ? "ok"
                          : step.status === "failed"
                            ? "err"
                            : step.status === "running"
                              ? "run"
                              : "idle"
                      }
                    />
                    {step.result ? t(`automation.gate.${step.result.decision}`) : t(`automation.run.step.${step.status}`)}
                  </span>
                </span>
                <ChevronRight
                  className="h-3.5 w-3.5 flex-none text-ink-4 transition-transform duration-200 group-open:rotate-90"
                  aria-hidden="true"
                />
              </summary>
              <div className="border-t border-line-soft px-2.5 py-2">
                {step.input ? (
                  <p className="m-0 line-clamp-3 text-micro leading-relaxed text-ink-3">{step.input}</p>
                ) : null}
                {step.result ? (
                  <div className="mt-1 space-y-1 break-words text-small text-ink-2">
                    {Object.entries(step.result.values ?? {}).map(([key, value]) => (
                      <div key={key} className="whitespace-pre-wrap">
                        {key !== "answer" || Object.keys(step.result?.values ?? {}).length > 1 ? (
                          <span className="text-ink-3">{key}: </span>
                        ) : null}
                        {String(value)}
                      </div>
                    ))}
                    {step.result.note ? <p className="whitespace-pre-wrap">{step.result.note}</p> : null}
                  </div>
                ) : step.output ? (
                  <pre className="m-0 mt-1.5 max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-[8px] bg-surface-2 px-2 py-1.5 font-sans text-micro leading-relaxed text-ink-2">
                    {step.output}
                  </pre>
                ) : null}
                {step.error ? <p className="m-0 mt-1.5 break-words text-micro text-err">{step.error}</p> : null}
                {!step.input && !step.output && !step.error ? (
                  <p className="m-0 text-micro text-ink-4">{t("automation.run.noOutput")}</p>
                ) : null}
              </div>
            </details>
          </li>
        );
      })}
    </ol>
  );
}

/**
 * A run's error text is the engine's own reason. Known reasons get a sentence in the
 * reader's language; the raw reason stays underneath as the exact code.
 */
function errorSummary(t: (key: string) => string, error: string) {
  const reason = error.startsWith("workflow: ") ? error.slice("workflow: ".length) : error;
  switch (reason) {
    case "run timed out":
    case "agent step timed out":
      return t("automation.run.error.timedOut");
    case "control_plane_restarted":
      return t("automation.run.error.restarted");
    case "run_never_settled":
      return t("automation.run.error.neverSettled");
    case "run_timed_out":
      return t("automation.run.error.budget");
    case "run_never_started":
      return t("automation.run.error.neverStarted");
    case "no agent was triggered":
      return t("automation.run.error.noAgent");
    case "agent_run_cancelled":
      return t("automation.run.error.cancelled");
    case "agent_run_unknown":
      return t("automation.run.error.unknown");
    case "agent_run_failed":
      return t("automation.run.error.agent");
    default:
      return t("automation.run.error.engine");
  }
}
