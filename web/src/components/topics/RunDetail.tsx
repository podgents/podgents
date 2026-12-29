import { useEffect, useMemo, useState, type ReactNode } from "react"
import { Check, CircleSlash, Clock, Copy, RefreshCw, Square, TriangleAlert, X } from "lucide-react"

import { AgentMark } from "@/components/agents/AgentMark"
import { DirectModelAvatar } from "@/components/topics/DirectModelAvatar"
import type { AgentTool } from "@/lib/catalog"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card"
import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block"
import { EntityLink } from "@/components/ui/entity-link"
import { Separator } from "@/components/ui/separator"
import { useOptionalToast } from "@/components/ui/toast"
import { copyTextToClipboard } from "@/lib/clipboard"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useI18n } from "@/lib/i18n"
import { useFormat } from "@/lib/useFormat"
import { cn } from "@/lib/cn"
import type { ClientConfig } from "@/lib/api"
import { formatDuration, formatTokens, usageShares, usageTotal } from "@/lib/conversationFormat"
import { failureReasonKey } from "@/lib/messages"
import { isActiveRun, type Run, type RunAttempt } from "@/lib/conversation"
import { buildToolWaterfall, fileChangesOf, latestAttemptOf, toolCallsOf } from "@/lib/reviewDelta"
import { RunChangesPanel } from "./RunChangesPanel"
import { RunLogPanel } from "./RunLogPanel"
import { RunToolWaterfall } from "./RunToolWaterfall"
import type { RunLogStep } from "./runLogSteps"

export type RunDetailTab = "process" | "changes" | "tools" | "details"

/**
 * Run detail: compact header and full transcript, with diagnostic facts in the info tab.
 * Logs and facts come from server snapshots and runtime transcripts; never infer
 * "what should have happened" in the UI.
 */
export function RunDetail({
  run,
  config,
  agentName,
  agentAvatar,
  isDirectModel = false,
  machineName,
  topicRuns,
  resolveAgentName,
  initialTab = "process",
  onQuoteToDraft,
  onReviewed,
  onBack,
  onReload,
  onStop,
}: {
  run: Run
  config: ClientConfig
  agentName: string
  agentAvatar?: string | null
  isDirectModel?: boolean
  machineName?: string
  /** Optional topic run list used to compute incremental changes against earlier rounds. */
  topicRuns?: readonly Run[]
  /** Resolves display names for historical runs authored by other agents in the same topic. */
  resolveAgentName?: (agentId: string) => string | undefined
  initialTab?: RunDetailTab
  /** Writes a source-attributed review citation back to the topic composer draft. */
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void
  onReviewed?: () => void
  onBack: () => void
  onReload: () => void
  onStop: () => void
}) {
  const { t } = useI18n()
  const active = isActiveRun(run.state)
  const stopping = Boolean(run.cancel_requested_at) && active
  const duration = runDuration(run)
  const queue = queueDuration(run)
  const elapsed = useElapsed(run, active)
  const attempt = latestAttemptOf(run)
  const [logSteps, setLogSteps] = useState<readonly RunLogStep[]>([])

  const fileChanges = useMemo(() => fileChangesOf(run)?.changes ?? null, [run])
  const structuredToolCalls = useMemo(() => toolCallsOf(run), [run])
  const waterfall = useMemo(
    () => buildToolWaterfall(structuredToolCalls, logSteps, attempt?.started_at ?? run.created_at),
    [structuredToolCalls, logSteps, attempt?.started_at, run.created_at],
  )
  const showChangesTab = fileChanges !== null
  const showToolsTab = waterfall.items.length > 0
  const resolvedInitialTab: RunDetailTab =
    initialTab === "changes" && !showChangesTab
      ? "process"
      : initialTab === "tools" && !showToolsTab
        ? "process"
        : initialTab

  const meta = [t(`run.trigger.${run.trigger}`), formatDuration(active ? elapsed : duration), attempt?.model ?? ""]
    .filter(Boolean)
    .join(" · ")

  return (
    <Tabs defaultValue={resolvedInitialTab} className="flex h-full min-h-0 flex-col bg-surface [--ink-3:var(--ink-2)] [--ink-4:var(--ink-2)]">
      <header className="flex flex-none flex-wrap items-center gap-2 px-3 pb-2.5 pt-3 desk:flex-nowrap desk:gap-2.5 desk:px-4">
        {isDirectModel ? (
          <DirectModelAvatar tool={attempt?.tool as AgentTool | undefined} name={agentName} size={24} />
        ) : (
          <EntityLink kind="agent" id={run.agent_id} name={agentName} variant="avatar" onClick={onBack}>
            <AgentMark agentId={run.agent_id} name={agentName} avatar={agentAvatar} size={24} />
          </EntityLink>
        )}
        <div className="min-w-0 flex-1">
          <h2 className="m-0 truncate text-mini font-semibold text-ink">
            {isDirectModel ? agentName : <EntityLink kind="agent" id={run.agent_id} name={agentName} onClick={onBack} />}
          </h2>
          <p className="m-0 mt-0.5 truncate text-micro text-ink-3">{meta}</p>
        </div>
        <Badge variant={stateVariant(run.state)} size="sm" className="gap-1">
          <span className="flex size-3 items-center justify-center [&_svg]:size-3" aria-hidden="true">
            {active ? <span className="size-1.5 animate-pulse rounded-full bg-current" /> : <StateGlyph state={run.state} />}
          </span>
          {stopping ? t("chat.run.stopping") : t(`run.state.${run.state}`)}
        </Badge>
        <div className="flex flex-none items-center gap-0.5">
          {active ? (
            <Button
              size="icon-sm"
              variant="ghost"
              className="flex-none text-ink-3 hover:text-err"
              aria-label={t("chat.run.stop")}
              title={t("chat.run.stop")}
              onClick={onStop}
            >
              <Square className="size-3 fill-current" aria-hidden="true" />
            </Button>
          ) : null}
          <Button size="icon-sm" variant="ghost" aria-label={t("common.refresh")} title={t("common.refresh")} onClick={onReload}>
            <RefreshCw className="ic" aria-hidden="true" />
          </Button>
          <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onBack}>
            <X className="ic" aria-hidden="true" />
          </Button>
        </div>
      </header>

      <TabsList className="flex-none gap-4 px-4 [&_[data-slot=tabs-trigger]]:text-ink-2" aria-label={t("chat.run.debug")}>
        <TabsTrigger value="process" className="py-1.5 text-mini data-[state=active]:after:bg-brand-500">{t("chat.run.process")}</TabsTrigger>
        {showChangesTab ? (
          <TabsTrigger value="changes" className="py-1.5 text-mini data-[state=active]:after:bg-brand-500">
            <span>{t("run.tab.changes")}</span>
            {fileChanges.items.length > 0 ? (
              <span className="font-mono text-micro tabular-nums text-ink-3">{fileChanges.items.length}</span>
            ) : null}
          </TabsTrigger>
        ) : null}
        {showToolsTab ? (
          <TabsTrigger value="tools" className="py-1.5 text-mini data-[state=active]:after:bg-brand-500">
            <span>{t("run.tab.tools")}</span>
            <span className="font-mono text-micro tabular-nums text-ink-3">{waterfall.items.length}</span>
          </TabsTrigger>
        ) : null}
        <TabsTrigger value="details" className="py-1.5 text-mini data-[state=active]:after:bg-brand-500">{t("run.page.details")}</TabsTrigger>
      </TabsList>
      <TabsContent value="process" forceMount className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden">
        {run.state === "failed" || run.state === "unknown" ? <div className="px-4 pt-2.5"><FailureCard run={run} /></div> : null}
        <RunLogPanel run={run} config={config} active={active} onStepsChange={setLogSteps} className="min-h-0 flex-1" />
      </TabsContent>
      {showChangesTab ? (
        <TabsContent value="changes" className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden">
          <RunChangesPanel
            run={run}
            topicRuns={topicRuns}
            workspaceId={config.workspaceId}
            agentName={agentName}
            resolveAgentName={resolveAgentName}
            onQuoteToDraft={onQuoteToDraft}
            onReviewed={onReviewed}
          />
        </TabsContent>
      ) : null}
      {showToolsTab ? (
        <TabsContent value="tools" className="flex min-h-0 flex-1 flex-col data-[state=inactive]:hidden">
          <RunToolWaterfall
            waterfall={waterfall}
            agentName={agentName}
            onQuoteToDraft={onQuoteToDraft}
          />
        </TabsContent>
      ) : null}
      <TabsContent value="details" className="min-h-0 flex-1 overflow-y-auto p-4">
        <div className="flex flex-col gap-3">
          <RunIdRow runId={run.id} />
          <div className="grid items-start gap-3 desk:grid-cols-2 [&_[data-slot=card]]:rounded-md [&_[data-slot=card]]:border-0 [&_[data-slot=card]]:bg-surface-2 [&_[data-slot=card]]:shadow-none [&_[data-slot=card-header]]:px-3.5 [&_[data-slot=card-header]]:py-2.5 [&_[data-slot=card-title]]:text-mini [&_[data-slot=card-content]]:px-3.5 [&_[data-slot=card-content]]:py-3">
            <RunFacts run={run} agentName={agentName} isDirectModel={isDirectModel} machineName={machineName} elapsed={active ? elapsed : duration} queue={queue} />
            <div className="flex min-w-0 flex-col gap-3"><UsageCard run={run} /><AttemptsCard run={run} /></div>
          </div>
        </div>
      </TabsContent>
    </Tabs>
  )
}

/** Terminal states use a scannable glyph; active runs swap it for a pulsing dot outside. */
function StateGlyph({ state }: { state: Run["state"] }) {
  switch (state) {
    case "succeeded":
      return <Check aria-hidden="true" />
    case "failed":
    case "unknown":
      return <TriangleAlert aria-hidden="true" />
    case "cancelled":
      return <CircleSlash aria-hidden="true" />
    default:
      return <Clock aria-hidden="true" />
  }
}

function RunFacts({ run, agentName, isDirectModel, machineName, elapsed, queue }: { run: Run; agentName: string; isDirectModel?: boolean; machineName?: string; elapsed: number; queue: number }) {
  const { t } = useI18n()
  const format = useFormat()
  const attempt = latestAttemptOf(run)
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-body-lg">{t("run.page.details")}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-2 p-3.5 text-tiny">
        <InfoRow label={t("run.triggerLabel")} value={t(`run.trigger.${run.trigger}`)} />
        <InfoRow
          label={t("run.agentConfig")}
          value={isDirectModel ? agentName : <EntityLink kind="agent" id={run.agent_id} name={agentName} />}
        />
        <InfoRow
          label={t("run.machine")}
          value={
            attempt?.machine_id ? (
              <EntityLink kind="machine" id={attempt.machine_id} name={machineName ?? attempt.machine_id} />
            ) : (
              machineName ?? "—"
            )
          }
        />
        <InfoRow
          label={t("run.tool")}
          value={attempt?.tool ? `${attempt.tool}${attempt.tool_version ? ` ${attempt.tool_version}` : ""}` : "—"}
        />
        <InfoRow label={t("run.session")} value={t(`run.session${sessionSuffix(attempt?.session_reuse)}`)} />
        <InfoRow label={t("run.workdir")} value={t(`run.page.dir${dirSuffix(attempt?.dir_reuse)}`)} />
        <InfoRow label={t("run.inputs")} value={inputRange(run, t)} />
        <Separator className="my-0.5" />
        <InfoRow label={t("run.page.started")} value={format.dateTime(run.created_at)} />
        <InfoRow label={t("run.page.updated")} value={format.dateTime(run.updated_at)} />
        <InfoRow
          label={t("run.duration")}
          value={`${formatDuration(elapsed)}${
            queue > 0 ? ` · ${t("run.queue", { value: formatDuration(queue) })}` : ""
          }`}
        />
      </CardContent>
    </Card>
  )
}

function FailureCard({ run }: { run: Run }) {
  const { t } = useI18n()
  return (
    <Card className="border-err-line">
      <CardHeader className="items-start gap-2">
        <TriangleAlert className="ic mt-0.5 flex-none text-err" aria-hidden="true" />
        <div className="min-w-0">
          <CardTitle className="text-mini">{t(failureReasonKey(run.failure_reason))}</CardTitle>
          <div className="mt-0.5 text-tiny text-ink-3">
            {t("run.failure", { stage: t(`run.failureStage.${run.failure_stage ?? "unknown"}`) })}
            {" · "}
            {run.retryable ? t("run.retryable") : t("run.notRetryable")}
          </div>
        </div>
      </CardHeader>
      {run.failure_detail ? (
        <CardContent className="p-3 pt-2.5">
          <CodeBlock size="sm" variant="outline">
            <CodeBlockContent wrap className="max-h-40 py-2 text-err/90">
              {run.failure_detail}
            </CodeBlockContent>
          </CodeBlock>
        </CardContent>
      ) : null}
    </Card>
  )
}

/** The run ID is the handle support and the API use; copy it without leaving the dialog. */
function RunIdRow({ runId }: { runId: string }) {
  const { t } = useI18n()
  const toastCtx = useOptionalToast()
  const [copied, setCopied] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = window.setTimeout(() => setCopied(false), 1500)
    return () => window.clearTimeout(timer)
  }, [copied])
  const copy = async () => {
    const ok = await copyTextToClipboard(runId)
    setCopied(ok)
    if (!ok) toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" })
  }
  return (
    <div className="flex min-w-0 items-center gap-2 rounded-md bg-surface-2 py-1.5 ps-3.5 pe-2">
      <span className="flex-none text-micro text-ink-3">{t("run.id")}</span>
      <code className="min-w-0 flex-1 break-all font-mono text-tiny text-ink-2">{runId}</code>
      <Button
        size="icon-xs"
        variant="ghost"
        className="flex-none"
        aria-label={copied ? t("common.copied") : t("common.copy")}
        title={copied ? t("common.copied") : t("common.copy")}
        onClick={() => void copy()}
      >
        {copied ? <Check className="size-3" aria-hidden="true" /> : <Copy className="size-3" aria-hidden="true" />}
      </Button>
    </div>
  )
}

function InfoRow({ label, value }: { label: string; value: ReactNode }) {
  return (
    <div className="flex min-w-0 items-baseline gap-3">
      <span className="w-[92px] flex-none text-ink-3">{label}</span>
      <span className="min-w-0 flex-1 break-words text-ink-2">{value}</span>
    </div>
  )
}

function UsageCard({ run }: { run: Run }) {
  const { t } = useI18n()
  const usage = usageTotal(run.usage)
  if (usage.total === 0 && run.usage?.completeness !== "complete") return null
  // Matches topic details: cache reads count as input and are not double-counted in the total;
  // "other input" is the non-cached portion of input.
  const otherInput = Math.max(usage.input - usage.cacheRead, 0)
  const shares = usageShares([usage.cacheRead, otherInput, usage.output])
  const legend = [
    { key: "cacheRead", label: t("detail.usage.cacheRead"), value: usage.cacheRead, tone: "bg-brand-500", share: shares[0] ?? 0 },
    { key: "otherInput", label: t("detail.usage.input"), value: otherInput, tone: "bg-jade", share: shares[1] ?? 0 },
    { key: "output", label: t("detail.usage.output"), value: usage.output, tone: "bg-terra", share: shares[2] ?? 0 },
  ].filter((row) => row.value > 0)

  return (
    <Card>
      <CardHeader className="justify-between">
        <CardTitle className="text-body-lg" title={t("detail.usage.note")}>
          {t("run.usage")}
        </CardTitle>
        {run.usage?.completeness ? (
          <Badge variant="tag" size="tag" className="text-micro">
            {t(`run.usage.${run.usage.completeness}`)}
          </Badge>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-2.5 p-3.5 text-tiny">
        <div className="flex h-1.5 overflow-hidden rounded-full bg-line-soft" aria-hidden="true">
          {legend.map((row) => (
            <div key={row.key} className={cn("h-full", row.tone)} style={{ width: `${Math.max(2, Math.round(row.share))}%` }} />
          ))}
        </div>
        {legend.map((row) => (
          <div key={row.key} className="flex items-baseline justify-between gap-2">
            <span className="flex items-center gap-1.5 text-ink-3">
              <span className={cn("size-2 rounded-full", row.tone)} aria-hidden="true" />
              {row.label}
            </span>
            <span className="font-mono text-ink-2">{formatTokens(row.value)}</span>
          </div>
        ))}
        <div className="mt-0.5 flex items-baseline justify-between gap-2 border-t border-line-soft pt-2">
          <span className="text-ink-3">{t("run.usage.total")}</span>
          <span className="font-mono font-semibold text-ink">{formatTokens(usage.total)}</span>
        </div>
      </CardContent>
    </Card>
  )
}

function AttemptsCard({ run }: { run: Run }) {
  const { t } = useI18n()
  if (run.attempts.length === 0) {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-body-lg">{t("run.attempts")}</CardTitle>
        </CardHeader>
        <CardContent className="p-3.5 text-tiny text-ink-3">{t("run.noAttempts")}</CardContent>
      </Card>
    )
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-body-lg">{t("run.attempts")}</CardTitle>
        <span className="text-micro text-ink-4">{run.attempts.length}</span>
      </CardHeader>
      <CardContent className="flex flex-col gap-2.5 p-3.5 text-tiny">
        {run.attempts.map((attempt, index) => (
          <div key={attempt.attempt_id} className="flex flex-col gap-1">
            {index > 0 ? <Separator className="mb-1.5" /> : null}
            <div className="flex items-center gap-2">
              <span className="text-ink-2">{t("run.attempt", { n: attempt.attempt_no })}</span>
              <Badge variant={attemptVariant(attempt)} size="tag" className="text-micro">
                {t(`run.attemptState.${attempt.state}`)}
              </Badge>
              <span className="ms-auto font-mono text-micro text-ink-3">{formatDuration(attempt.duration_ms ?? 0)}</span>
            </div>
            <div className="truncate text-micro text-ink-4">
              {[attempt.model, attempt.tool, attempt.machine_id].filter(Boolean).join(" · ")}
            </div>
            {attempt.failure_reason ? (
              <div className="text-micro text-err">{t(failureReasonKey(attempt.failure_reason))}</div>
            ) : null}
          </div>
        ))}
      </CardContent>
    </Card>
  )
}

/** Live run duration: active runs tick every second; terminal runs use the server duration. */
function useElapsed(run: Run, active: boolean): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [active])
  const started = new Date(run.attempts?.[0]?.started_at ?? run.created_at).getTime()
  if (Number.isNaN(started)) return 0
  return Math.max(0, now - started)
}

function runDuration(run: Run): number {
  const attempts = run.attempts ?? []
  const total = attempts.reduce((sum, item) => sum + (item.duration_ms ?? 0), 0)
  if (total > 0) return total
  const started = new Date(attempts[0]?.started_at ?? run.created_at).getTime()
  const finished = new Date(run.updated_at).getTime()
  if (Number.isNaN(started) || Number.isNaN(finished)) return 0
  return Math.max(0, finished - started)
}

/** Queue duration = first actual start - creation; omit when there is no start time instead of guessing 0. */
function queueDuration(run: Run): number {
  const attempt = run.attempts?.[0]
  if (!attempt?.started_at) return 0
  const queuedAt = new Date(attempt.created_at ?? run.created_at).getTime()
  const startedAt = new Date(attempt.started_at).getTime()
  if (Number.isNaN(queuedAt) || Number.isNaN(startedAt)) return 0
  return Math.max(0, startedAt - queuedAt)
}

function inputRange(run: Run, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (!run.inputs || run.inputs.length === 0) return t("run.inputs.none")
  const watermarks = run.inputs.map((item) => item.watermark).filter((value) => Number.isFinite(value))
  if (watermarks.length === 0) return t("run.inputs.count", { count: run.inputs.length })
  const from = Math.min(...watermarks)
  const to = Math.max(...watermarks)
  return `${t("run.inputs.count", { count: run.inputs.length })} · ${t("run.inputs.messages", { from, to })}`
}

function sessionSuffix(reuse: RunAttempt["session_reuse"]): "Resumed" | "Rebuilt" | "New" {
  if (reuse === "resumed") return "Resumed"
  if (reuse === "rebuilt") return "Rebuilt"
  return "New"
}

function dirSuffix(reuse: RunAttempt["dir_reuse"]): "Resumed" | "Recreated" | "New" {
  if (reuse === "resumed") return "Resumed"
  if (reuse === "recreated") return "Recreated"
  return "New"
}

function attemptVariant(attempt: RunAttempt): "ok" | "err" | "warn" | "run" | "neutral" {
  switch (attempt.state) {
    case "succeeded":
      return "ok"
    case "failed":
    case "unknown":
      return "err"
    case "abandoned":
    case "superseded":
      return "neutral"
    case "leased":
    case "running":
      return "run"
    default:
      return "warn"
  }
}

function stateVariant(state: Run["state"]): "ok" | "warn" | "err" | "brand" | "neutral" {
  switch (state) {
    case "succeeded":
      return "ok"
    case "failed":
    case "unknown":
      return "err"
    case "waiting":
      return "warn"
    case "cancelled":
      return "neutral"
    default:
      return "brand"
  }
}
