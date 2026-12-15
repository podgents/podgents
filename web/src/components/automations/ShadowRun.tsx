import { useEffect, useRef, useState } from "react";
import { ArrowRightLeft, CircleStop, GitBranch, GitCompareArrows, Repeat2, Sparkles, UserCheck } from "lucide-react";

import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetTrigger } from "@/components/ui/sheet";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import {
  listWorkflowRuns,
  shadowWorkflowRun,
  type ShadowDraft,
  type ShadowResult,
  type ShadowStep,
  type WorkflowRun,
} from "@/lib/workflows";

interface ShadowProps {
  config: ClientConfig;
  workflowId: string;
  workflowName: string;
  run?: WorkflowRun;
  draft?: ShadowDraft;
}

export function ShadowRunButton(props: ShadowProps) {
  const { t } = useI18n();
  return (
    <Sheet>
      <SheetTrigger asChild>
        <Button size="sm">
          <GitCompareArrows className="ic" aria-hidden />
          {t("automation.shadow.title")}
        </Button>
      </SheetTrigger>
      <SheetContent
        aria-describedby={undefined}
        className="gap-0 p-0 desk:w-[min(94vw,900px)]"
        onKeyDown={(event) => event.stopPropagation()}
      >
        <EditorSheetHeader parent={props.workflowName} title={t("automation.shadow.title")} />
        <SamplePicker {...props} />
      </SheetContent>
    </Sheet>
  );
}

function SamplePicker({ config, workflowId, run, draft }: ShadowProps) {
  const { t } = useI18n();
  const format = useFormat();
  const [runs, setRuns] = useState<WorkflowRun[] | null>(run ? [run] : null);
  const [selected, setSelected] = useState(run?.id);
  const [failed, setFailed] = useState(false);
  const workspaceId = config.workspaceId ?? "";

  useEffect(() => {
    if (run) return;
    const controller = new AbortController();
    listWorkflowRuns(config, workspaceId, workflowId, controller.signal)
      .then((items) => {
        if (controller.signal.aborted) return;
        const samples = items.filter((item) => item.status === "succeeded");
        setRuns(samples);
        setSelected(samples[0]?.id);
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      });
    return () => controller.abort();
  }, [config, workspaceId, workflowId, run]);

  if (!runs?.length || !selected) {
    return <Notice message={t(failed ? "error.unavailable" : runs ? "automation.shadow.empty" : "common.loading")} />;
  }
  return (
    <>
      <div className="flex items-center gap-3 border-b border-line bg-surface px-4 py-3 text-small text-ink-3 desk:px-5">
        <span className="shrink-0">{t("automation.shadow.sample")}</span>
        {run ? (
          <span className="text-ink">{format.dateTime(run.started_at ?? run.created_at)}</span>
        ) : (
          <Select value={selected} onValueChange={setSelected}>
            <SelectTrigger className="min-w-0 sm:w-auto" aria-label={t("automation.shadow.sample")}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {runs.map((item) => (
                <SelectItem key={item.id} value={item.id}>
                  {format.dateTime(item.started_at ?? item.created_at)} · v{item.definition_version ?? 0}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
      </div>
      <Comparison key={selected} config={config} workflowId={workflowId} runId={selected} draft={draft} />
    </>
  );
}

function Notice({ message }: { message: string }) {
  return <div role="status" className="p-8 text-center text-small text-ink-3">{message}</div>;
}

function Comparison({ config, workflowId, runId, draft }: Pick<ShadowProps, "config" | "workflowId" | "draft"> & { runId: string }) {
  const { t } = useI18n();
  const [result, setResult] = useState<ShadowResult>();
  const [error, setError] = useState<string>();
  const focus = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const controller = new AbortController();
    setResult(undefined);
    setError(undefined);
    shadowWorkflowRun(config, config.workspaceId ?? "", workflowId, runId, draft, controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) setResult(data);
      })
      .catch((err) => {
        if (controller.signal.aborted) return;
        const failure = err instanceof ApiFailure ? err : null;
        const reason = failure?.details.reason;
        if (reason === "shadow_sample_unavailable") setError("automation.shadow.unavailable");
        else if (reason === "shadow_limit") setError("automation.shadow.shadow_limit");
        else if (failure?.code === "invalid_argument") setError("automation.shadow.invalid");
        else setError(failure?.messageKey ?? "error.unavailable");
      });
    return () => controller.abort();
  }, [config, workflowId, runId, draft]);

  if (!result) return <Notice message={t(error ?? "common.loading")} />;
  const { before, after, first_change: change, first_divergence: split, stopped } = result;
  const target = split ?? (stopped ? after.length : change);
  const summary = split ? t("automation.shadow.diverged", { step: split })
    : stopped ? t("automation.shadow.partial")
    : change ? t("automation.shadow.changed", { step: change }) : t("automation.shadow.same");
  const left = t("automation.shadow.before", { version: result.definition_version });
  const right = draft ? t("automation.shadow.draft") : t("automation.shadow.after", { version: result.current_version });
  return (
    <>
      <div className="flex flex-wrap items-center gap-2 px-4 py-3 desk:px-5" role="status">
        <button
          type="button"
          disabled={!target}
          className={cn("inline-flex items-center gap-2 text-small font-semibold", target && "hover:underline", split || stopped ? "text-terra" : "text-ok")}
          onClick={() => focus.current?.scrollIntoView({ block: "center" })}
        >
          <GitBranch className="ic" aria-hidden />
          {summary}
        </button>
        {stopped && <span className="text-small text-ink-3">{t(`automation.shadow.${stopped}`)}</span>}
      </div>
      <div className="hidden grid-cols-2 gap-3 px-5 pb-2 text-mini font-medium text-ink-3 sm:grid">
        <span>{left}</span><span>{right}</span>
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 pb-[calc(1rem+var(--safe-bottom))] desk:px-5">
        {Array.from({ length: Math.max(before.length, after.length) }, (_, index) => (
          <div
            key={index}
            ref={index + 1 === target ? focus : undefined}
            className="mb-3 grid gap-1.5 sm:grid-cols-2 sm:gap-3"
          >
            <TraceStep step={before[index]} position={index + 1} label={left} highlight={!after[index] && index + 1 === target} />
            <TraceStep step={after[index]} position={index + 1} label={right} highlight={index + 1 === target} />
          </div>
        ))}
      </div>
    </>
  );
}

const ICONS = { agent: Sparkles, human_gate: UserCheck, handoff: ArrowRightLeft, loop: Repeat2, condition: GitBranch, break: CircleStop };

function TraceStep({ step, position, label, highlight }: {
  step?: ShadowStep;
  position: number;
  label: string;
  highlight?: boolean;
}) {
  const { t } = useI18n();
  if (!step) return <div className="hidden sm:block" />;
  const Icon = ICONS[step.kind];
  const matchAt = step.match && step.excerpt ? step.excerpt.indexOf(step.match) : -1;
  return (
    <article
      aria-label={`${label} · ${position}`}
      className={cn("min-w-0 rounded-[12px] border bg-surface px-3.5 py-3 [overflow-wrap:anywhere]", highlight ? "border-terra" : "border-line")}
    >
      <div className="flex flex-wrap items-center gap-1.5 text-micro text-ink-3">
        <span className="mr-1 sm:hidden">{label}</span>
        <span className="tabular-nums text-ink-4">{String(position).padStart(2, "0")}</span>
        <Icon className="size-3.5" aria-hidden />
        <b className="font-medium text-ink-2">{t(`automation.step.${step.kind}`)}</b>
        {step.rounds && <span>{t("automation.run.round", { count: step.rounds.join(".") })}</span>}
        {step.changed && <span className="text-terra">{t("automation.shadow.updated")}</span>}
        {step.source === "unknown" && <Pill size="sm" tone="warn">{t("automation.shadow.unknown")}</Pill>}
        {step.source === "sample" && <span className="ml-auto">{t("automation.shadow.sampleOutput")}</span>}
        {step.decision !== undefined && (
          <Pill className="ml-auto" size="sm" tone={step.decision ? "ok" : "neutral"}>
            {t(step.decision ? "automation.step.then" : "automation.step.else")}
          </Pill>
        )}
      </div>
      {step.input && <p className="m-0 mt-2 whitespace-pre-wrap text-small leading-relaxed text-ink">{step.input}</p>}
      {step.max_iterations && <div className="mt-1 text-micro text-ink-3">{t("automation.step.iterations", { count: step.max_iterations })}</div>}
      {step.outcome && <div className="mt-1 text-micro text-ink-3">{step.outcome}</div>}
      <div className="mt-1 flex flex-wrap items-center gap-x-2 text-micro text-ink-3">
        {step.target && <span>{t(`automation.step.target.${step.target}`)}</span>}
        {step.agent_id && <span title={step.agent_id}>{step.agent_id.slice(0, 8)}</span>}
        {step.no_match && <span>{t("automation.shadow.noMatch")}</span>}
        {step.decision !== undefined && step.input && <span>{t(`automation.shadow.${step.source}`)}</span>}
        {step.evidence_step && <span>{t("automation.shadow.evidence", { step: step.evidence_step })}</span>}
      </div>
      {step.excerpt && (
        <div className="mt-2 whitespace-pre-wrap rounded-[8px] bg-surface-2 px-2.5 py-2 text-small leading-relaxed text-ink-2">
          {step.match && matchAt >= 0 ? (
            <>{step.excerpt.slice(0, matchAt)}<mark className="rounded bg-warn-bg px-0.5 font-semibold text-warn">{step.match}</mark>{step.excerpt.slice(matchAt + step.match.length)}</>
          ) : step.excerpt}
        </div>
      )}
    </article>
  );
}
