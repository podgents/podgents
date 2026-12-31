import { useCallback, useEffect, useRef, useState } from "react"

import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog"
import { StatePanel } from "@/components/ui/state-panel"
import { Button } from "@/components/ui/button"
import { useToast } from "@/components/ui/toast"
import { useAgents, useMachines } from "@/hooks/useCatalog"
import { useTopicRun } from "@/hooks/useRunDetail"
import type { ClientConfig } from "@/lib/api"
import { enqueueDraftSnippet, focusDraftComposer } from "@/lib/composerDraft"
import { cancelRun, listTopicRuns, type Run, type TopicParticipant } from "@/lib/conversation"
import { ApiFailure } from "@/lib/errors"
import { errorReasonKey } from "@/lib/messages"
import { useI18n } from "@/lib/i18n"
import { latestAttemptOf, readReviewCheckpoint, reviewCheckpointScope } from "@/lib/reviewDelta"
import { useOptionalSession } from "@/lib/session"
import { RunDetail, type RunDetailTab } from "./RunDetail"

const TOPIC_RUNS_PAGE_SIZE = 30
const MAX_BASELINE_PAGES = 5

/** Fetches details and logs only while mounted; releases subscriptions and returns focus to the opener on close. */
export function RunDetailDialog({ topicId, runId, config, participants, initialTab, onClose }: {
  topicId: string
  runId: string
  config: ClientConfig
  /** Topic participants (or current agent hint) used to resolve archived or private agents missing from `useAgents`. */
  participants?: readonly TopicParticipant[]
  initialTab?: RunDetailTab
  onClose: () => void
}) {
  const { t } = useI18n()
  const { toast } = useToast()
  const session = useOptionalSession()
  const draftScope = { userId: session?.user?.id, workspaceId: config.workspaceId ?? session?.workspace?.id }
  const view = useTopicRun(config, topicId, runId)
  const [stopPending, setStopPending] = useState(false)
  const [topicRuns, setTopicRuns] = useState<Run[]>([])
  const agents = useAgents(config)
  const machines = useMachines(config)
  const returnFocus = useRef(document.activeElement instanceof HTMLElement ? document.activeElement : null)
  const closingForQuote = useRef(false)
  const contentRef = useRef<HTMLDivElement>(null)
  const run = view.run
  const resolveAgentName = useCallback(
    (agentId: string) => {
      const matchedParticipant = participants?.find((item) => item.kind === "agent" && item.id === agentId)
      if (matchedParticipant?.name) return matchedParticipant.name
      const matchedAgent = (agents.data ?? []).find((item) => item.id === agentId)
      return matchedAgent?.name
    },
    [participants, agents.data],
  )
  const participant = participants?.find((item) => item.kind === "agent" && item.id === run?.agent_id)
  const agent = (agents.data ?? []).find((item) => item.id === run?.agent_id)
  const agentName = participant?.name || agent?.name || "Agent"
  const agentAvatar = participant?.avatar || agent?.avatar
  const machineId = run?.machine_id ?? latestAttemptOf(run ?? ({ attempts: [] } as unknown as Run))?.machine_id
  const machineName = (machines.data ?? []).find((machine) => machine.id === machineId)?.name

  // Load recent topic runs and paginate further when needed to recover an older reviewed baseline.
  useEffect(() => {
    if (!config.workspaceId || !config.token || !topicId) return
    const controller = new AbortController()
    const checkpoint = readReviewCheckpoint(reviewCheckpointScope(config.workspaceId, topicId))
    const targetBaselineId = checkpoint?.runId

    void (async () => {
      try {
        const collected: Run[] = []
        const seen = new Set<string>()
        let beforeId: string | undefined

        for (let pageIndex = 0; pageIndex < MAX_BASELINE_PAGES; pageIndex += 1) {
          const page = await listTopicRuns(config, topicId, TOPIC_RUNS_PAGE_SIZE, controller.signal, beforeId)
          if (controller.signal.aborted) return
          for (const item of page) {
            if (!seen.has(item.id)) {
              seen.add(item.id)
              collected.push(item)
            }
          }
          setTopicRuns([...collected])
          if (!targetBaselineId || seen.has(targetBaselineId) || page.length < TOPIC_RUNS_PAGE_SIZE) {
            break
          }
          const nextCursor = page.at(-1)?.id
          if (!nextCursor || nextCursor === beforeId) break
          beforeId = nextCursor
        }
      } catch {
        /* Degrade gracefully to whatever pages were loaded */
      }
    })()

    return () => controller.abort()
  }, [config, topicId, run?.updated_at])

  const quoteToDraft = useCallback(
    (snippet: { text: string; mentionName?: string }) => {
      closingForQuote.current = true
      enqueueDraftSnippet(topicId, snippet, draftScope)
      toast({ message: t("run.changes.quotedToast") })
      onClose()
      // Re-focus the composer after dialog teardown completes if Radix unmounts before onCloseAutoFocus fires.
      window.setTimeout(() => focusDraftComposer(topicId, draftScope), 0)
    },
    [topicId, draftScope.userId, draftScope.workspaceId, toast, t, onClose],
  )

  const handleReviewed = useCallback(() => {
    toast({ message: t("run.changes.reviewedToast") })
  }, [toast, t])

  // Stopping a run that already asked to cancel is allowed again: a silent executor still needs settling.
  const stop = async () => {
    if (!run || stopPending) return
    setStopPending(true)
    try {
      await cancelRun(config, run.id)
      await view.reload()
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null
      const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null
      toast({ message: t(reason ?? failure?.messageKey ?? "chat.stopFailed"), tone: "error" })
    } finally {
      setStopPending(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent ref={contentRef} showClose={false} aria-describedby={undefined}
        onOpenAutoFocus={(event) => { event.preventDefault(); contentRef.current?.focus() }}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          if (closingForQuote.current) {
            closingForQuote.current = false
            focusDraftComposer(topicId, draftScope)
            return
          }
          returnFocus.current?.focus()
        }}
        className="flex h-[calc(100dvh-24px)] w-full max-w-[860px] flex-col gap-0 overflow-hidden rounded-xl p-0 desk:h-[min(620px,calc(100dvh-48px))]">
        <DialogTitle className="sr-only">{t("chat.run.debugTitle", { name: agentName })}</DialogTitle>
        {run ? (
          <RunDetail
            run={run}
            config={config}
            agentName={agentName}
            agentAvatar={agentAvatar}
            isDirectModel={Boolean(participant?.is_direct_model)}
            machineName={machineName}
            topicRuns={topicRuns}
            resolveAgentName={resolveAgentName}
            initialTab={initialTab}
            onQuoteToDraft={quoteToDraft}
            onReviewed={handleReviewed}
            onBack={onClose}
            onReload={() => void view.reload()}
            onStop={() => void stop()}
          />
        ) : (
          <div className="grid min-h-0 flex-1 place-items-center p-6">
            <StatePanel kind={view.loading ? "loading" : view.missing ? "notFound" : "error"}
              title={view.loading ? t("common.loading") : view.missing ? t("run.notFound") : t("state.error.title")}
              body={view.failure ? t(view.failure.messageKey) : undefined}
              action={<div className="flex gap-2"><Button onClick={() => void view.reload()}>{t("common.refresh")}</Button><Button variant="ghost" onClick={onClose}>{t("common.close")}</Button></div>} />
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
